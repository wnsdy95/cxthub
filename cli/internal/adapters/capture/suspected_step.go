package capture

import (
	"context"
	"errors"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// The fourth masking step (docs/SUSPECTED_SECRETS.md): a string that looks
// like a secret, is not listed in .cxtsecrets and is no format the standard
// scrub masks leaves the computer only as suspectedMark until a person says
// that it is no secret. It is off unless the repository asks for it
// (secrets.suspected).

// suspectedMark is what is written in place of a suspected string.
const suspectedMark = "«redacted:suspected»"

// The values of ScrubOptions.Suspected.
const (
	SuspectedAsk = "ask"
	// SuspectedOff is written when the setting was turned off while strings
	// were held masked. No value at all is off as well.
	SuspectedOff = "off"
	// SuspectedUnknown says the repository's settings could not be read.
	SuspectedUnknown = "unknown"
)

// SuspectedStateFound says what was there when the state was read.
type SuspectedStateFound int

const (
	SuspectedStateMissing SuspectedStateFound = iota
	SuspectedStateRead
	// SuspectedStateBroken is a file that is there and holds no state.
	SuspectedStateBroken
)

// SuspectedStore keeps the state of suspected strings of a clone.
type SuspectedStore interface {
	// Load reads the state. An error says it is there and could not be read.
	Load(repoRoot string) (domain.SuspectedState, SuspectedStateFound, error)
	// Update changes the state as one step no other cxt comes between, and
	// makes it when it is missing. A broken one is set aside for a new one
	// that keeps asking. Nothing is written when change fails.
	Update(repoRoot string, change func(*domain.SuspectedState) error) error
	// Tracked answers which values a file the repository tracks holds.
	Tracked(ctx context.Context, repoRoot string, values []string) (map[string]bool, error)
}

// SuspectedStrings is the store of the step. The composition root (cmd/cxt)
// sets it; without one a repository that asks for the step uploads no
// conversation.
var SuspectedStrings SuspectedStore

var errSuspectedStore = errors.New("the suspected strings of this clone cannot be read, so nothing is uploaded until they can")

// SuspectedMode is whether the step runs in a repository and how.
type SuspectedMode struct {
	// Ask masks and asks about strings not met before.
	Ask bool
	// Active says the step runs: it asks, or a person answered or was asked
	// about a string, which turning the setting off does not take back.
	Active bool
	State  domain.SuspectedState
	found  SuspectedStateFound
}

// LoadSuspectedMode reads the setting and the state of repoRoot.
func LoadSuspectedMode(repoRoot string) (SuspectedMode, error) {
	opt := LoadScrubOptions(repoRoot)
	if opt.Tier == ScrubOff {
		return SuspectedMode{}, nil
	}
	if SuspectedStrings == nil {
		if opt.Suspected == SuspectedAsk {
			return SuspectedMode{}, errSuspectedStore
		}
		return SuspectedMode{}, nil
	}
	state, found, err := SuspectedStrings.Load(repoRoot)
	if err != nil {
		return SuspectedMode{}, errors.Join(errSuspectedStore, err)
	}
	mode := SuspectedMode{State: state, found: found}
	switch {
	case opt.Suspected == SuspectedAsk, found == SuspectedStateBroken, state.Asking,
		// What was held masked is not known any more.
		opt.Suspected == SuspectedOff && found == SuspectedStateMissing,
		opt.Suspected == SuspectedUnknown && found == SuspectedStateRead:
		mode.Ask = true
	}
	mode.Active = mode.Ask || state.HoldsAny() || state.ReleasedDigest() != ""
	return mode, nil
}

// suspectedKnown keeps, for the run of this process, the strings held masked
// that were met or read back, by repository and HMAC. They are never written
// anywhere.
var suspectedKnown = struct {
	sync.Mutex
	values map[string]map[string]string
}{values: map[string]map[string]string{}}

func knowSuspected(root, sum, value string) {
	suspectedKnown.Lock()
	defer suspectedKnown.Unlock()
	if suspectedKnown.values[root] == nil {
		suspectedKnown.values[root] = map[string]string{}
	}
	suspectedKnown.values[root][sum] = strings.Clone(value)
}

func knownSuspected(root, sum string) (string, bool) {
	suspectedKnown.Lock()
	defer suspectedKnown.Unlock()
	value, ok := suspectedKnown.values[root][sum]
	return value, ok
}

// SuspectedReading is the step for one read of one session's conversation.
type SuspectedReading struct {
	root     string
	provider domain.ProviderKind
	id       string
	mode     SuspectedMode
	tier     ScrubTier
	paths    *domain.UploadPaths
	// uploaded is when the last record uploaded before the setting was
	// turned on was written; records up to it are not looked through, but for
	// those Part is told of.
	uploaded time.Time
	strings  map[string]*domain.SuspectedString
	passed   map[string]bool
}

// OpenSuspected begins the step for a session. It returns nil when the step
// does not run in the repository: the conversation is then scrubbed by
// ScrubDoc, as it always was.
func OpenSuspected(repoRoot string, provider domain.ProviderKind, sessionID string) (*SuspectedReading, error) {
	mode, err := LoadSuspectedMode(repoRoot)
	if err != nil || !mode.Active {
		return nil, err
	}
	if mode.found != SuspectedStateRead {
		// The key has to be there before the first string is compared.
		if err := SuspectedStrings.Update(repoRoot, func(*domain.SuspectedState) error { return nil }); err != nil {
			return nil, errors.Join(errSuspectedStore, err)
		}
		state, found, err := SuspectedStrings.Load(repoRoot)
		if err != nil || found != SuspectedStateRead {
			return nil, errors.Join(errSuspectedStore, err)
		}
		mode.State = state
	}
	opt := LoadScrubOptions(repoRoot)
	r := &SuspectedReading{root: repoRoot, provider: provider, id: sessionID, mode: mode, tier: opt.Tier,
		strings: map[string]*domain.SuspectedString{}, passed: map[string]bool{}}
	if !opt.KeepLocalPaths {
		r.paths = UploadPathsFor(repoRoot)
	}
	if at := mode.State.Uploaded[r.key()]; at != "" {
		r.uploaded, _ = time.Parse(time.RFC3339Nano, at)
	}
	for q := range mode.State.Questions {
		for i := range mode.State.Questions[q].Strings {
			held := &mode.State.Questions[q].Strings[i]
			r.strings[held.HMAC] = held
		}
	}
	for _, sum := range mode.State.Passed {
		r.passed[sum] = true
	}
	return r, nil
}

func (r *SuspectedReading) key() string { return domain.CollectorSessionKey(r.provider, r.id) }

// Unknown lists the held strings whose value this process has not met, with
// the places they can be read back from: this session's first.
func (r *SuspectedReading) Unknown() []domain.SuspectedString {
	var out []domain.SuspectedString
	for sum, held := range r.strings {
		if _, known := knownSuspected(r.root, sum); known || !held.Held() {
			continue
		}
		each := *held
		each.Places = append([]domain.SuspectedPlace(nil), held.Places...)
		sort.SliceStable(each.Places, func(i, j int) bool {
			return each.Places[i].SessionID == r.id && each.Places[j].SessionID != r.id
		})
		out = append(out, each)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].HMAC < out[j].HMAC })
	return out
}

// Learn looks in the events of a record for a held string by its HMAC: at
// the offset its place names, then among what the rules find.
func (r *SuspectedReading) Learn(events []domain.Event, held domain.SuspectedString, place domain.SuspectedPlace) bool {
	value, ok := FindSuspectedAgain(r.mode.State, r.Part(domain.CIRDocument{Events: events}, nil).Events, held, place)
	if ok {
		knowSuspected(r.root, held.HMAC, value)
	}
	return ok
}

// FindSuspectedAgain returns the value of a string of the state from events
// that were scrubbed as the step scrubs them before it masks.
func FindSuspectedAgain(state domain.SuspectedState, events []domain.Event, held domain.SuspectedString, place domain.SuspectedPlace) (string, bool) {
	value, ok := "", false
	eachSuspectedText(events, func(s string) {
		if end := place.At + held.Length; !ok && place.At >= 0 && held.Length > 0 && end <= len(s) && state.Of(s[place.At:end]) == held.HMAC {
			value, ok = s[place.At:end], true
		}
	})
	if ok {
		return value, true
	}
	found := map[string]SuspectedKind{}
	eachSuspectedText(events, func(s string) { FindSuspected(s, found) })
	for each := range found {
		if len(each) == held.Length && state.Of(each) == held.HMAC {
			return each, true
		}
	}
	return "", false
}

func eachSuspectedText(events []domain.Event, do func(s string)) {
	scrubEvents(events, masks{text: func(s string) string { do(s); return s }, media: func(s string) string { return s }})
}

// SuspectedPart is a part of a conversation scrubbed by the steps before this
// one, with what looks like a secret in it.
type SuspectedPart struct {
	Events []domain.Event
	found  map[string]suspectedFind
}

// suspectedFind is how a string was found: the first rule, and the first
// event that holds it. looked says that one of the events is to be looked
// through; the event is then the first of those.
// at is where in a text of the event it is.
type suspectedFind struct {
	kind   SuspectedKind
	event  int
	at     int
	looked bool
	// named says that the scrub masks it by its name, whose rules say
	// themselves what stands for a value rather than being one.
	named bool
}

// Part scrubs a part of the conversation up to this step and looks through
// it. Parts are independent: several goroutines can each scrub one. always,
// where it is given, names the events that are looked through although they
// are older than what was uploaded before the setting was turned on: their
// time does not say that they were uploaded. What is found there may still have
// been, and is marked so (SuspectedString.MaybeSent).
func (r *SuspectedReading) Part(doc domain.CIRDocument, always func(event int) bool) *SuspectedPart {
	part := &SuspectedPart{Events: r.scrub(doc), found: map[string]suspectedFind{}}
	found, places := map[string]SuspectedKind{}, map[string]suspectedPlace{}
	look := masks{media: func(s string) string { return s }}
	look.text = func(s string) string {
		if suspectedMayFind(s) {
			finder := suspectedFinder{found: found, places: places}
			finder.look(s)
			finder.end()
		}
		return s
	}
	look.named = func(name, value string) string {
		finder := suspectedFinder{found: found, places: places}
		finder.key(name, value)
		return value
	}
	for index := range part.Events {
		clear(found)
		clear(places)
		scrubEvents(part.Events[index:index+1], look)
		if len(found) == 0 {
			continue
		}
		looked := r.looks(part.Events[index].Ts) || r.mode.Ask && always != nil && always(index)
		for value, kind := range found {
			seen, ok := part.found[value]
			if !ok || looked && !seen.looked {
				seen.event, seen.at, seen.looked = index, places[value].at, looked
			}
			if !ok || suspectedRank(kind) < suspectedRank(seen.kind) {
				seen.kind = kind
			}
			seen.named = seen.named || places[value].named
			part.found[value] = seen
		}
	}
	return part
}

// scrub applies the steps before this one: the local paths and the standard
// patterns.
func (r *SuspectedReading) scrub(doc domain.CIRDocument) []domain.Event {
	standard := func(s string) string { return maskString(s, ScrubStandard) }
	text := standard
	if r.paths != nil {
		text = func(s string) string { return standard(hidePaths(r.paths, s)) }
	}
	return scrubEvents(doc.Events, masks{text: text, media: standard})
}

// looks reports whether new strings are looked for in what was written at at.
func (r *SuspectedReading) looks(at string) bool {
	if !r.mode.Ask {
		return false
	}
	if r.uploaded.IsZero() {
		return true
	}
	written, err := time.Parse(time.RFC3339Nano, at)
	return err != nil || written.After(r.uploaded)
}

// sentBefore reports whether what was written at at was uploaded before the
// step looked for the string there: certainly where those records were looked
// through since, and maybe where they were not. held is what is known of the
// string, nil when it is met for the first time. The marks kept for one asked
// about before the setting was last turned on speak also of a session the new
// marks do not name, as after its copy under .cxt/sessions was deleted.
func (r *SuspectedReading) sentBefore(at string, held *domain.SuspectedString) (sent, maybe bool) {
	written, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return false, false
	}
	state := r.mode.State
	until := func(marks map[string]string) bool {
		last, err := time.Parse(time.RFC3339Nano, state.UploadedBefore(held, r.key(), marks[r.key()]))
		return err == nil && !written.After(last)
	}
	return state.Sent[r.key()] != "" && until(state.Sent), r.mode.Ask && until(state.Uploaded)
}

// suspectedDecision is what becomes of the strings of a read.
type suspectedDecision struct {
	// masked and released are values with their HMACs. fresh are the masked
	// ones nobody was asked about yet, passed the ones a tracked file holds.
	masked, released map[string]string
	fresh            map[string]suspectedFresh
	passed           []string
}

type suspectedFresh struct {
	kind            SuspectedKind
	part, event, at int
}

// decide applies the answers and the filters. A string held masked stays
// so whatever a filter says.
func (r *SuspectedReading) decide(ctx context.Context, parts []*SuspectedPart) suspectedDecision {
	d := suspectedDecision{masked: map[string]string{}, released: map[string]string{}, fresh: map[string]suspectedFresh{}}
	for index, part := range parts {
		for value, find := range part.found {
			sum := r.mode.State.Of(value)
			if held := r.strings[sum]; held != nil {
				if held.Held() {
					d.masked[value] = sum
				} else {
					d.released[value] = sum
				}
				continue
			}
			if !find.looked || r.passed[sum] || !find.named && SuspectedPlaceholder(value) {
				continue
			}
			first, seen := d.fresh[value]
			if !seen {
				first = suspectedFresh{kind: find.kind, part: index, event: find.event, at: find.at}
			} else if suspectedRank(find.kind) < suspectedRank(first.kind) {
				first.kind = find.kind
			}
			d.fresh[value] = first
		}
	}
	for value, first := range d.fresh {
		if SuspectedPath(first.kind, value) || SuspectedNamed(first.kind, value) {
			delete(d.fresh, value)
		}
	}
	if len(d.fresh) > 0 {
		values := make([]string, 0, len(d.fresh))
		for value := range d.fresh {
			values = append(values, value)
		}
		sort.Strings(values)
		// When Git cannot say, every string is asked about: nothing leaves
		// because a check failed.
		tracked, _ := SuspectedStrings.Tracked(ctx, r.root, values)
		for _, value := range values {
			sum := r.mode.State.Of(value)
			if tracked[value] {
				delete(d.fresh, value)
				d.passed = append(d.passed, sum)
				continue
			}
			d.masked[value] = sum
		}
	}
	return d
}

// Finish masks the suspected strings in the parts of one read, in every text
// of them, and opens the questions about those nobody was asked about. locate
// names the place of an event of a part. resumed says that the read goes on
// from parts uploaded before; earlier then answers whether the records of
// those hold one of the given byte strings, and before is the note they were
// read with.
//
// The note returned goes with the parts to the read that goes on from them.
// again asks for the conversation to be read from its start: a string masked
// now stands as written in a part uploaded before. Nothing was changed then.
// An error means that nothing of the read may be uploaded.
func (r *SuspectedReading) Finish(ctx context.Context, parts []*SuspectedPart, locate func(part, event int) domain.SuspectedPlace, resumed bool, before string, earlier func(forms [][]byte) (bool, error)) (note string, again bool, err error) {
	d := r.decide(ctx, parts)
	for value, sum := range d.masked {
		if _, fresh := d.fresh[value]; !fresh {
			knowSuspected(r.root, sum, value)
		}
	}
	mask := map[string]string{}
	for sum, held := range r.strings {
		if value, known := knownSuspected(r.root, sum); known && held.Held() {
			mask[value] = sum
		}
	}
	if resumed {
		if before == "" && r.uploaded.IsZero() || before != "" && !r.mode.State.SameKey(before) {
			// This conversation was never looked through, or what was known
			// of it is lost.
			return "", true, nil
		}
		var search []string
		if before != r.mode.State.HeldDigest() {
			for value := range mask {
				search = append(search, value)
			}
		}
		for value := range d.fresh {
			search = append(search, value)
		}
		if len(search) > 0 {
			if held, err := earlier(listedForms(search, 1)); err != nil || held {
				return "", held, err
			}
		}
	}
	for value, sum := range d.masked {
		mask[value] = sum
	}
	met := r.maskParts(parts, mask, d.released)

	// What was met is written down before anything is uploaded.
	fresh := make([]string, 0, len(d.fresh))
	for value := range d.fresh {
		fresh = append(fresh, value)
	}
	sort.Slice(fresh, func(i, j int) bool {
		a, b := d.fresh[fresh[i]], d.fresh[fresh[j]]
		if a.part != b.part {
			return a.part < b.part
		}
		if a.event != b.event {
			return a.event < b.event
		}
		return a.at < b.at
	})
	places := map[string]domain.SuspectedPlace{}
	var sent, maybe []string
	for value, first := range met {
		sum := mask[value]
		// Where it was met first: a later record may be the one asked about.
		at := parts[first.part].Events[first.event].Ts
		held := r.strings[sum]
		if was, may := r.sentBefore(at, held); was && (held == nil || !held.Sent) {
			sent = append(sent, sum)
		} else if may && (held == nil || held.Answer == "" && !held.Sent && !held.MaybeSent) {
			maybe = append(maybe, sum)
		}
		if _, isFresh := d.fresh[value]; !isFresh && r.hasPlace(sum) {
			continue
		}
		if found, isFresh := d.fresh[value]; isFresh {
			// The question names where the rules found it, with what stands
			// beside it, not a bare mention before that.
			first = suspectedMet{part: found.part, event: found.event, at: found.at}
		}
		place := locate(first.part, first.event)
		place.At = first.at
		places[value] = place
	}
	// A string another run asks about meanwhile was not looked for here: the
	// note is of what this read masked.
	var opened []string
	for _, value := range fresh {
		opened = append(opened, mask[value])
	}
	note = r.mode.State.HeldDigest(opened...)
	if len(fresh) == 0 && len(places) == 0 && len(d.passed) == 0 && len(sent) == 0 && len(maybe) == 0 {
		return note, false, nil
	}
	err = SuspectedStrings.Update(r.root, func(state *domain.SuspectedState) error {
		if state.Key != r.mode.State.Key {
			return errors.New("the state of suspected strings was replaced while it was used")
		}
		for _, value := range fresh {
			place, ok := places[value]
			if !ok {
				continue
			}
			openSuspected(state, r.key(), mask[value], string(d.fresh[value].kind), len(value), place)
		}
		for value, place := range places {
			if held := state.String(mask[value]); held != nil && !placedIn(held.Places, place) {
				held.Places = append(held.Places, place)
			}
		}
		for _, sum := range sent {
			if held := state.String(sum); held != nil {
				held.FoundSent()
			}
		}
		for _, sum := range maybe {
			if held := state.String(sum); held != nil {
				held.MaybeSent = true
			}
		}
		kept := map[string]bool{}
		for _, sum := range state.Passed {
			kept[sum] = true
		}
		for _, sum := range d.passed {
			if !kept[sum] {
				state.Passed = append(state.Passed, sum)
			}
		}
		return nil
	})
	if err != nil {
		return "", false, errors.Join(errSuspectedStore, err)
	}
	for _, value := range fresh {
		knowSuspected(r.root, mask[value], value)
	}
	return note, false, nil
}

func (r *SuspectedReading) hasPlace(sum string) bool {
	held := r.strings[sum]
	return held == nil || placedIn(held.Places, domain.SuspectedPlace{Provider: r.provider, SessionID: r.id})
}

func placedIn(places []domain.SuspectedPlace, place domain.SuspectedPlace) bool {
	for _, each := range places {
		if each.Provider == place.Provider && each.SessionID == place.SessionID {
			return true
		}
	}
	return false
}

// openSuspected adds a string to the question about its record, unless
// another run asked about it meanwhile.
func openSuspected(state *domain.SuspectedState, session, sum, kind string, length int, place domain.SuspectedPlace) {
	if state.String(sum) != nil {
		return
	}
	at := -1
	for index := range state.Questions {
		if state.Questions[index].Session == session && state.Questions[index].Record == place.Record {
			at = index
		}
	}
	if at < 0 {
		state.Questions = append(state.Questions, domain.SuspectedQuestion{Code: newSuspectedCode(state), Session: session, Record: place.Record,
			OpenedAt: time.Now().UTC().Format(time.RFC3339)})
		at = len(state.Questions) - 1
	}
	question := &state.Questions[at]
	question.Strings = append(question.Strings, domain.SuspectedString{Number: len(question.Strings) + 1, HMAC: sum, Kind: kind, Length: length,
		Places: []domain.SuspectedPlace{place}})
}

// suspectedMet is the first place a masked string was met in.
type suspectedMet struct{ part, event, at int }

// maskParts masks the values in every text of the parts, several parts at a
// time, and applies the strict tier's patterns and the rule for named secrets
// to what is left: the step masks what a scrub without it masks, but for the
// values a person said are no secrets.
func (r *SuspectedReading) maskParts(parts []*SuspectedPart, mask, released map[string]string) map[string]suspectedMet {
	masker := newSuspectedMasker(mask)
	var keep []string
	for value := range released {
		keep = append(keep, value)
	}
	sort.Slice(keep, func(i, j int) bool {
		return len(keep[i]) > len(keep[j]) || len(keep[i]) == len(keep[j]) && keep[i] < keep[j]
	})
	met := make([]map[string]suspectedMet, len(parts))
	do := func(index int) {
		met[index] = map[string]suspectedMet{}
		part := parts[index]
		for at := range part.Events {
			text := func(s string) string {
				return masker.mask(s, func(value string, offset int) {
					if _, seen := met[index][value]; !seen {
						met[index][value] = suspectedMet{part: index, event: at, at: offset}
					}
				})
			}
			strict := func(s string) string { return s }
			if r.tier == ScrubStrict {
				strict = func(s string) string { return maskStrictBut(s, keep) }
			}
			out := scrubEvents(part.Events[at:at+1], masks{text: func(s string) string { return strict(text(s)) }, media: strict}.withNamed(keep))
			part.Events[at] = out[0]
		}
	}
	workers := min(runtime.GOMAXPROCS(0), max(1, len(parts)))
	next := make(chan int, len(parts))
	for index := range parts {
		next <- index
	}
	close(next)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range next {
				do(index)
			}
		}()
	}
	wg.Wait()
	all := map[string]suspectedMet{}
	for index := range met {
		for value, first := range met[index] {
			if _, seen := all[value]; !seen {
				all[value] = first
			}
		}
	}
	return all
}

// suspectedMasker writes suspectedMark in place of values, the longest first.
type suspectedMasker struct {
	values []string
	any    func([]byte) bool
}

func newSuspectedMasker(mask map[string]string) suspectedMasker {
	m := suspectedMasker{}
	for value := range mask {
		m.values = append(m.values, value)
	}
	sort.Slice(m.values, func(i, j int) bool {
		return len(m.values[i]) > len(m.values[j]) || len(m.values[i]) == len(m.values[j]) && m.values[i] < m.values[j]
	})
	var forms [][]byte
	for _, value := range m.values {
		forms = append(forms, []byte(value))
	}
	m.any = anyOf(forms)
	return m
}

// mask replaces the values in s and tells met where each is first in s.
// Values that overlap are replaced together, so that no end of one is left.
func (m suspectedMasker) mask(s string, met func(value string, at int)) string {
	if len(m.values) == 0 || !m.any([]byte(s)) {
		return s
	}
	type span struct{ from, to int }
	var spans []span
	for _, value := range m.values {
		// Eight characters with letters and digits are a value wherever they
		// stand. A weaker one, such as the word in PASSWORD=letmein, is taken
		// only where it stands alone, not inside another word.
		alone := len(value) < 8 || !suspectedLettersAndDigits(value)
		for at := indexSuspected(s, value, 0, alone); at >= 0; at = indexSuspected(s, value, at+1, alone) {
			met(value, at)
			spans = append(spans, span{at, at + len(value)})
		}
	}
	if len(spans) == 0 {
		return s
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].from < spans[j].from })
	var b strings.Builder
	from := 0
	for index := 0; index < len(spans); {
		joined := spans[index]
		for index++; index < len(spans) && spans[index].from < joined.to; index++ {
			joined.to = max(joined.to, spans[index].to)
		}
		b.WriteString(s[from:joined.from])
		b.WriteString(suspectedMark)
		from = joined.to
	}
	b.WriteString(s[from:])
	return b.String()
}

func indexSuspected(s, value string, from int, alone bool) int {
	for from <= len(s) {
		at := strings.Index(s[from:], value)
		if at < 0 {
			return -1
		}
		at += from
		end := at + len(value)
		if !alone || (at == 0 || !suspectedWord(s[at-1]) || !suspectedWord(value[0])) && (end == len(s) || !suspectedWord(s[end]) || !suspectedWord(value[len(value)-1])) {
			return at
		}
		from = at + 1
	}
	return -1
}

// maskStrictBut applies the strict tier's patterns to s but for the values a
// person said are no secrets, and leaves the marks of this step.
func maskStrictBut(s string, keep []string) string {
	for index, value := range keep {
		if before, after, held := strings.Cut(s, value); held {
			return maskStrictBut(before, keep[index:]) + value + maskStrictBut(after, keep[index:])
		}
	}
	for _, p := range scrubStrictPatterns {
		if p.re.MatchString(s) {
			s = replaceUnlessSuspected(p.re, p.repl, s)
		}
	}
	return entropyRunRe.ReplaceAllStringFunc(s, func(run string) string {
		if isLikelySecretRun(run) {
			return "«redacted:high-entropy»"
		}
		return run
	})
}

// replaceUnlessSuspected is re.ReplaceAllString for a pattern of the strict
// tier, but that it leaves the marks of this step and of maskNamed, so that
// text masked before stays as it is.
func replaceUnlessSuspected(re *regexp.Regexp, repl, s string) string {
	var b strings.Builder
	from := 0
	for _, at := range re.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(s[from:at[0]])
		value := s[at[5]:at[1]]
		behind, held := strings.CutPrefix(value, suspectedMark)
		after, named := strings.CutPrefix(value, namedMark)
		switch {
		case held && holdsText(behind):
			// What the pattern takes behind the string asked about goes as well.
			b.WriteString(s[at[0]:at[5]] + suspectedMark + scrubMark + "env»")
		case held, named && (after == "" || !wordByte(after[0])):
			b.WriteString(s[at[0]:at[1]])
		default:
			b.Write(re.ExpandString(nil, repl, s, at))
		}
		from = at[1]
	}
	b.WriteString(s[from:])
	return b.String()
}

// maskSuspectedMemory masks the suspected strings in text cxt itself makes
// of a tool's memory. Nobody is asked about a string met only there: it
// stays masked.
func maskSuspectedMemory(repoRoot string) (func(string) string, error) {
	r, err := OpenSuspected(repoRoot, "", "")
	if err != nil || r == nil {
		return nil, err
	}
	return func(s string) string {
		part := r.Part(domain.CIRDocument{Events: []domain.Event{{Kind: domain.EventMessage, Blocks: []domain.ContentBlock{{Text: s}}}}}, nil)
		d := r.decide(context.Background(), []*SuspectedPart{part})
		for sum, held := range r.strings {
			if value, known := knownSuspected(repoRoot, sum); known && held.Held() {
				d.masked[value] = sum
			}
		}
		r.maskParts([]*SuspectedPart{part}, d.masked, d.released)
		return part.Events[0].Blocks[0].Text
	}, nil
}

// HoldsAny returns a check for bytes that hold one of forms.
func HoldsAny(forms [][]byte) func(raw []byte) bool { return anyOf(forms) }
