package capture

import (
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A suspected secret is text that looks like a secret but is neither a value
// listed in .cxtsecrets nor a format the standard scrub masks
// (docs/SUSPECTED_SECRETS.md). Nothing here masks anything: it only finds
// such text, for the count of what the step would ask about.

// SuspectedKind is the rule that found a suspected string.
type SuspectedKind string

const (
	// SuspectedEnv is the value of a secret-named NAME=value, the strict
	// tier's rule (scrubStrictPatterns).
	SuspectedEnv SuspectedKind = "env_assignment"
	// SuspectedEntropy is a high-entropy run, the strict tier's rule
	// (entropyRunRe, isLikelySecretRun).
	SuspectedEntropy SuspectedKind = "entropy_run"
	// SuspectedAssignment is the value of a settings-style assignment such as
	// password: … or "api_key": "…".
	SuspectedAssignment SuspectedKind = "config_assignment"
)

// SuspectedKinds lists the kinds in the order they are reported, which is
// also the order a string found by several rules is counted under the first.
var SuspectedKinds = []SuspectedKind{SuspectedEnv, SuspectedAssignment, SuspectedEntropy}

// suspectedAssignmentRe is a settings-style assignment: a secret-like key in
// any case, optionally quoted, then : or =, then the value, optionally quoted.
var suspectedAssignmentRe = regexp.MustCompile(`(?i)\b(?:password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|client[_-]?secret|auth[_-]?token|private[_-]?key)["']?\s*[:=]\s*["']?([^\s"',;]{8,})`)

// suspectedPlaceholderRe is text that stands for a value rather than being
// one.
var suspectedPlaceholderRe = regexp.MustCompile(`(?i)x{4,}|example|changeme|placeholder|dummy|redacted|your[_-]|[<>${}()*]`)

// suspectedLettersAndDigits reports whether s holds both a letter and a digit.
func suspectedLettersAndDigits(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r >= '0' && r <= '9' }) >= 0 &&
		strings.IndexFunc(s, func(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }) >= 0
}

// FindSuspected returns the suspected strings in s, each with the first kind
// of SuspectedKinds that found it. Text the standard scrub masked is no longer
// there to find: the caller passes text after that scrub, and a value that
// holds one of its marks is masked already and not found.
//
// It finds what the expressions find (scrubStrictPatterns[0],
// suspectedAssignmentRe, entropyRunRe), but runs them only where they can
// match (suspectedEnvMatches, suspectedAssignmentMatches,
// suspectedEntropyRuns), as running them over all of a long text is slow.
func FindSuspected(s string, found map[string]SuspectedKind) {
	finder := suspectedFinder{found: found}
	finder.look(s)
	finder.end()
}

// suspectedFinder finds the suspected strings of one text, given whole or
// piece by piece.
type suspectedFinder struct {
	found map[string]SuspectedKind
	// assigned are the values the assignment rules found: a run that holds
	// one is the same secret with its name, as in NAME=value, and is not
	// counted again, nor is one that lies within one. So runs wait until all of
	// the text is looked through.
	assigned, runs []string
	// places, where it is given, says of each string where it was found.
	places map[string]suspectedPlace
}

func (f *suspectedFinder) add(value string, kind SuspectedKind) {
	if value == "" || strings.Contains(value, scrubMark) {
		return
	}
	if kind != SuspectedEntropy {
		f.assigned = append(f.assigned, value)
	}
	if earlier, ok := f.found[value]; ok && suspectedRank(earlier) <= suspectedRank(kind) {
		return
	}
	// A copy: the text may be large, or in memory that is used again.
	f.found[strings.Clone(value)] = kind
}

func (f *suspectedFinder) look(s string) {
	// What the scrub masks by its name (maskNamed) is asked about as well, so
	// that the answer masks it wherever it stands or releases it. Where the
	// expressions below take more or less of the text for the same value, the
	// value is what the scrub takes.
	spans := namedSpans(s)
	asked := make([]bool, len(spans))
	var values []namedSpan
	add := func(start, end int, kind SuspectedKind, named bool) {
		value := s[start:end]
		f.place(value, start, named)
		if named || !SuspectedPlaceholder(value) {
			values = append(values, namedSpan{start, end})
		}
		f.add(value, kind)
	}
	rule := func(start, end int, kind SuspectedKind) {
		index := sort.Search(len(spans), func(i int) bool { return spans[i].start >= start })
		if index == len(spans) || spans[index].start >= end || !suspectedBeforeRe.MatchString(s[start:spans[index].start]) {
			add(start, end, kind, false)
			return
		}
		asked[index] = true
		start, named := spans[index].start, true
		if held := spans[index].end; held >= end || suspectedRestRe.MatchString(s[held:end]) {
			end = held
		} else {
			named = false
		}
		add(start, end, kind, named)
	}
	for _, at := range suspectedEnvMatches(s) {
		// The value follows the name, its = and an optional quote.
		rule(at[5], at[1], SuspectedEnv)
	}
	for _, at := range suspectedAssignmentMatches(s) {
		if suspectedLettersAndDigits(s[at[2]:at[3]]) {
			rule(at[2], at[3], SuspectedAssignment)
		}
	}
	for index, at := range spans {
		if !asked[index] {
			add(at.start, at.end, SuspectedAssignment, true)
		}
	}
	// A run within one of these values, as the end of a key with a dot in it,
	// is a part of the same secret. held is where those that begin before it end.
	sort.Slice(values, func(i, j int) bool { return values[i].start < values[j].start })
	from, next, held := 0, 0, 0
	for _, run := range suspectedEntropyRuns(s) {
		at := from + strings.Index(s[from:], run)
		from = at + len(run)
		for ; next < len(values) && values[next].start <= at; next++ {
			held = max(held, values[next].end)
		}
		if from > held && isLikelySecretRun(run) && !suspectedGoSum(s[:at], run) {
			f.runs = append(f.runs, run)
			f.place(run, at, false)
		}
	}
}

var (
	// suspectedBeforeRe is what a rule may take before a value for a part of it.
	suspectedBeforeRe = regexp.MustCompile("^(?:[=>`*\\\\\"']|u002[27])*$")
	// suspectedRestRe is what follows a named value up to where another rule
	// ends it, and is not of it: what closes a sentence, an escaped character,
	// another name=value, the rest of an address, code, a mark.
	suspectedRestRe = regexp.MustCompile("^(?:[,.)\\]}!?;\"'`*]*$|\\\\+(?:[nrt\"'`]|u00)|[&#\x00-\x1f]|[;,][\\w.%\\[\\]-]+[=:])|[<>${}()*]|" + scrubMark)
)

// suspectedPlace is where in a text a string was found, and whether the scrub
// masks it there by its name.
type suspectedPlace struct {
	at    int
	named bool
}

// place notes where value was found first, but the place it has a name at
// before one without.
func (f *suspectedFinder) place(value string, at int, named bool) {
	if f.places == nil {
		return
	}
	if held, ok := f.places[value]; !ok || named && !held.named {
		f.places[strings.Clone(value)] = suspectedPlace{at, named}
	}
}

// key finds a value that stands under the name of a secret, as where a tool
// was given {"password": "…"}.
func (f *suspectedFinder) key(name, value string) {
	if maskNamedValue(name, value, nil) != value {
		value = strings.TrimRight(value, "\r\n")
		f.place(value, 0, true)
		f.add(value, SuspectedAssignment)
	}
}

func (f *suspectedFinder) end() {
	for _, run := range f.runs {
		if !suspectedHoldsAny(run, f.assigned) {
			f.add(run, SuspectedEntropy)
		}
	}
}

// scrubMark begins every mark the pattern scrub writes («redacted:<kind>»).
const scrubMark = "«redacted:"

// suspectedEnvNames are the words scrubStrictPatterns[0] needs in a name.
var suspectedEnvNames = []string{"SECRET", "TOKEN", "PASSWORD", "PASSWD", "APIKEY", "API_KEY", "PRIVATE_KEY", "CREDENTIAL"}

// suspectedEnvMatches returns what scrubStrictPatterns[0] finds in s, as
// FindAllStringSubmatchIndex gives it. A match holds no white space and
// holds one of suspectedEnvNames, so it lies in a run of text without white
// space (as \s means it) that holds one; the expression is run on those
// runs alone. A match's \b is at the start of such a run or within it, and
// white space is no word character, so a run alone gives the matches the
// whole text gives in it.
func suspectedEnvMatches(s string) [][]int {
	type span struct{ start, end int }
	var spans []span
	for _, name := range suspectedEnvNames {
		for at := 0; ; {
			i := strings.Index(s[at:], name)
			if i < 0 {
				break
			}
			i += at
			start, end := i, i+len(name)
			for start > 0 && !suspectedSpace(s[start-1]) {
				start--
			}
			for end < len(s) && !suspectedSpace(s[end]) {
				end++
			}
			spans = append(spans, span{start, end})
			at = end
		}
	}
	if len(spans) == 0 {
		return nil
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	env := scrubStrictPatterns[0].re
	var out [][]int
	last := -1
	for _, run := range spans {
		if run.start == last {
			continue
		}
		last = run.start
		for _, at := range env.FindAllStringSubmatchIndex(s[run.start:run.end], -1) {
			for i := range at {
				if at[i] >= 0 {
					at[i] += run.start
				}
			}
			out = append(out, at)
		}
	}
	return out
}

// suspectedSpace is white space as \s means it in Go's expressions.
func suspectedSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

// suspectedAssignmentAt is suspectedAssignmentRe held to begin where it is
// run.
var suspectedAssignmentAt = regexp.MustCompile(`^` + suspectedAssignmentRe.String())

// suspectedAssignmentMatches returns what suspectedAssignmentRe finds in s,
// as FindAllStringSubmatchIndex gives it. Every match has one of its keys
// before a : or =, so the expression is tried, held to begin there, only
// where such a key begins and \b holds, from left to right and past each
// match as the whole search goes. A text with the two letters outside ASCII
// that (?i) also takes for s and k is searched whole.
func suspectedAssignmentMatches(s string) [][]int {
	if suspectedOddFold(s) {
		return suspectedAssignmentRe.FindAllStringSubmatchIndex(s, -1)
	}
	var starts []int
	suspectedSeparators(s, func(at int) bool {
		starts = suspectedKeyStarts(s, at, starts)
		return true
	})
	if len(starts) == 0 {
		return nil
	}
	sort.Ints(starts)
	var out [][]int
	end := 0
	for index, start := range starts {
		if start < end || index > 0 && start == starts[index-1] {
			continue
		}
		at := suspectedAssignmentAt.FindStringSubmatchIndex(s[start:])
		if at == nil {
			continue
		}
		for i := range at {
			if at[i] >= 0 {
				at[i] += start
			}
		}
		out = append(out, at)
		end = at[1]
	}
	return out
}

// suspectedOddFold reports whether s holds one of the two letters outside
// ASCII that (?i) takes for s and k.
func suspectedOddFold(s string) bool {
	return strings.Contains(s, "\u017f") || strings.Contains(s, "\u212a")
}

// suspectedSeparators calls do with the place of every = and then every : in
// s, until do answers false.
func suspectedSeparators(s string, do func(at int) bool) {
	for _, separator := range []byte{'=', ':'} {
		for from := 0; ; {
			at := strings.IndexByte(s[from:], separator)
			if at < 0 {
				break
			}
			if !do(from + at) {
				return
			}
			from += at + 1
		}
	}
}

// suspectedAssignmentKeys are the keys of suspectedAssignmentRe in lower
// case, without the separator some have before their last word (second).
var suspectedAssignmentKeys = []struct{ first, second string }{
	{"password", ""}, {"passwd", ""}, {"pwd", ""}, {"secret", ""}, {"token", ""},
	{"api", "key"}, {"access", "key"}, {"client", "secret"}, {"auth", "token"}, {"private", "key"},
}

// suspectedKeyStarts adds to starts where the keys begin that the separator
// at follows, with a quote and white space between them or not, and that no
// word character comes before.
func suspectedKeyStarts(s string, at int, starts []int) []int {
	end := at
	for end > 0 && suspectedSpace(s[end-1]) {
		end--
	}
	if end > 0 && (s[end-1] == '"' || s[end-1] == '\'') {
		end--
	}
	if end < 3 {
		return starts
	}
	// Every key ends with one of these letters.
	switch s[end-1] | 0x20 {
	case 'd', 't', 'n', 'y':
	default:
		return starts
	}
	add := func(start int) {
		if start == 0 || !suspectedWord(s[start-1]) {
			starts = append(starts, start)
		}
	}
	for _, key := range suspectedAssignmentKeys {
		if key.second == "" {
			if start := end - len(key.first); start >= 0 && suspectedHasFold(s[start:], key.first) {
				add(start)
			}
			continue
		}
		second := end - len(key.second)
		if second < 0 || !suspectedHasFold(s[second:], key.second) {
			continue
		}
		if start := second - len(key.first); start >= 0 && suspectedHasFold(s[start:], key.first) {
			add(start)
		}
		if start := second - 1 - len(key.first); start >= 0 && (s[second-1] == '_' || s[second-1] == '-') && suspectedHasFold(s[start:], key.first) {
			add(start)
		}
	}
	return starts
}

// suspectedWord is a word character as \b means it.
func suspectedWord(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// suspectedEntropyRuns returns what entropyRunRe finds in s: every longest
// stretch of 40 or more of its characters, all of them ASCII.
func suspectedEntropyRuns(s string) []string {
	var out []string
	suspectedLongRuns(s, func(run string) bool {
		out = append(out, run)
		return true
	})
	return out
}

// suspectedLongRuns calls do with each longest stretch of 40 or more run
// characters, until do answers false. Such a stretch holds one of every 40
// characters in a row, so most of s is passed over.
func suspectedLongRuns(s string, do func(run string) bool) {
	const long = 40
	for from := 0; from+long <= len(s); {
		last := from + long - 1
		at := last
		for at >= from && suspectedRunByteAt[s[at]] {
			at--
		}
		if at >= from {
			// Not all of them are: the next stretch begins after that one.
			from = at + 1
			continue
		}
		end := last + 1
		for end < len(s) && suspectedRunByteAt[s[end]] {
			end++
		}
		if !do(s[from:end]) {
			return
		}
		from = end + 1
	}
}

var suspectedRunByteAt = func() (is [256]bool) {
	for c := range is {
		is[c] = suspectedRunByte(byte(c))
	}
	return is
}()

func suspectedRunByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '_' || c == '=' || c == '-'
}

func suspectedHoldsAny(run string, values []string) bool {
	for _, value := range values {
		if strings.Contains(run, value) {
			return true
		}
	}
	return false
}

func suspectedRank(kind SuspectedKind) int {
	for index, k := range SuspectedKinds {
		if k == kind {
			return index
		}
	}
	return len(SuspectedKinds)
}

// SuspectedSource is the place in a conversation a suspected string was
// seen in.
type SuspectedSource string

const (
	SuspectedFromUser    SuspectedSource = "user_prompt"
	SuspectedFromAgent   SuspectedSource = "agent_text"
	SuspectedFromWrite   SuspectedSource = "file_write"
	SuspectedFromCommand SuspectedSource = "command_output"
	SuspectedFromRead    SuspectedSource = "file_read"
	SuspectedFromTool    SuspectedSource = "other_tool"
	SuspectedFromOther   SuspectedSource = "other"
)

// SuspectedSources lists the places in the order they are reported. A string
// seen in several places is counted under the first of them.
var SuspectedSources = []SuspectedSource{SuspectedFromUser, SuspectedFromAgent, SuspectedFromWrite, SuspectedFromCommand, SuspectedFromRead, SuspectedFromTool, SuspectedFromOther}

// SuspectedHit is how a suspected string was found.
type SuspectedHit struct {
	Kind SuspectedKind
	From SuspectedSource
}

// SuspectedSourceOf is the place an event's text is in: a person's message,
// the agent's own text, the input of a tool that writes files, what a
// command printed, what a tool that reads files returned, or what any other
// tool took or gave. calls names the tool of each call seen so far; the
// call an event makes is added to it.
func SuspectedSourceOf(ev domain.Event, calls map[string]string) SuspectedSource {
	if ev.Kind == domain.EventToolCall && ev.CallID != "" {
		calls[ev.CallID] = ev.ToolName
	}
	switch ev.Kind {
	case domain.EventMessage:
		switch ev.Role {
		case "user":
			return SuspectedFromUser
		case "assistant":
			return SuspectedFromAgent
		}
	case domain.EventReasoning:
		return SuspectedFromAgent
	case domain.EventToolCall:
		if ev.ToolName == "apply_patch" {
			return SuspectedFromWrite
		}
		return SuspectedFromTool
	case domain.EventToolResult:
		switch calls[ev.CallID] {
		case "shell":
			return SuspectedFromCommand
		case "read_file":
			return SuspectedFromRead
		}
		return SuspectedFromTool
	}
	return SuspectedFromOther
}

// SuspectedInDoc returns the suspected strings in the text of a conversation
// as it is uploaded but for the tier: the same strings the scrub masks (every
// text but the bytes of an image or a document), after the local paths are
// hidden as the repository says and the standard patterns are masked. The
// values listed in .cxtsecrets are masked before a conversation is decoded,
// so cir holds them masked already. Each string comes with the first kind
// that found it and the first place, in the order of SuspectedSources, it
// was seen in.
func SuspectedInDoc(cir domain.CIRDocument, repoRoot string) map[string]SuspectedHit {
	looker := NewSuspectedLooker(repoRoot)
	// Each event's place is known from the calls before it, so the events
	// are first put in order with their places; what each holds is then
	// looked at on its own, several at a time.
	type placed struct {
		ev   domain.Event
		from SuspectedSource
	}
	var events []placed
	calls := map[string]string{}
	var walk func([]domain.Event)
	walk = func(list []domain.Event) {
		for _, ev := range list {
			from := SuspectedSourceOf(ev, calls)
			replacement := ev.Replacement
			ev.Replacement = nil
			events = append(events, placed{ev, from})
			walk(replacement)
		}
	}
	walk(cir.Events)

	workers := min(runtime.GOMAXPROCS(0), max(1, len(events)/64))
	results := make([]map[string]SuspectedHit, workers)
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hits := map[string]SuspectedHit{}
			found := map[string]SuspectedKind{}
			for index := worker; index < len(events); index += workers {
				clear(found)
				looker.Event(events[index].ev, found)
				for value, kind := range found {
					AddSuspectedHit(hits, value, SuspectedHit{Kind: kind, From: events[index].from})
				}
			}
			results[worker] = hits
		}()
	}
	wg.Wait()
	hits := results[0]
	for _, more := range results[1:] {
		for value, hit := range more {
			AddSuspectedHit(hits, value, hit)
		}
	}
	return hits
}

// SuspectedLooker looks for suspected strings in text as a repository
// uploads it. Several goroutines can use one.
type SuspectedLooker struct {
	paths *domain.UploadPaths
	// piece is about how long the pieces of a text are, and cuts whether a
	// text is cut into them: not where a hidden folder holds a line end.
	piece int
	cuts  bool
}

// NewSuspectedLooker reads what the repository at repoRoot hides.
func NewSuspectedLooker(repoRoot string) *SuspectedLooker {
	looker := &SuspectedLooker{piece: suspectedPiece, cuts: true}
	if !LoadScrubOptions(repoRoot).KeepLocalPaths {
		looker.paths = UploadPathsFor(repoRoot)
		looker.cuts = !looker.paths.HoldLineEnd()
	}
	return looker
}

// Text adds to found the suspected strings in one text of an event, each
// with the first kind that found it. It keeps nothing of s itself.
func (l *SuspectedLooker) Text(s string, found map[string]SuspectedKind) {
	finder := suspectedFinder{found: found}
	hide := l.paths != nil && !dataURI(s)
	// Hiding, masking and searching take longer than finding out that a
	// piece of a text holds nothing to find, and most pieces do not.
	l.pieces(s, func(piece string) {
		if hide {
			piece = l.paths.HideRoots(piece)
		}
		if !suspectedMayFind(piece) {
			return
		}
		if hide {
			piece = l.paths.HideHomes(piece)
		}
		if suspectedMayMask(piece) {
			piece = maskString(piece, ScrubStandard)
		}
		finder.look(piece)
	})
	finder.end()
}

// Named adds to found the value of a tool's input, or of what a tool gave,
// where name, the key it stands under, is the name of a secret.
func (l *SuspectedLooker) Named(name, value string, found map[string]SuspectedKind) {
	if is, _ := readSecretName(name); is == notSecret {
		return
	}
	if l.paths != nil {
		value = hidePaths(l.paths, value)
	}
	finder := suspectedFinder{found: found}
	finder.key(name, maskString(value, ScrubStandard))
}

// suspectedMasked are, for the first character of each, the literal texts one
// of which every match of a standard pattern holds (scrubStandardPatterns),
// bearer in lower case.
var suspectedMasked = [256][]string{
	'-': {"-----BEGIN "}, 'A': {"AKIA", "ASIA", "AIza", "AQ."}, 'c': {"cxt_up_"}, 'G': {"GOCSPX-"},
	'g': {"github_pat_", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "glpat-", "gldt-", "glrt-", "glrtr-", "glcbt-", "glptt-", "glft-", "glimt-", "glagent-", "glwt-", "gloas-", "glsoat-", "glffct-"},
	's': {"sk-", "sk_"}, 'r': {"rk_"}, 'w': {"whsec_"}, 'n': {"npm_"}, 'p': {"pypi-AgE"}, 'h': {"hf_"},
	'x': {"xoxb", "xoxa", "xoxp", "xoxr", "xoxs", "xoxe", "xapp-"}, 'e': {"eyJ"}, 'b': {"bearer"}, 'B': {"bearer"}, ':': {"://"},
}

// suspectedMayMask reports whether maskString could change s at the standard
// tier. A pattern this does not know makes it say so of every text.
func suspectedMayMask(s string) bool {
	if !suspectedMaskedKnown {
		return true
	}
	for i := 0; i < len(s); i++ {
		for _, held := range suspectedMasked[s[i]] {
			if strings.HasPrefix(s[i:], held) || held == "bearer" && suspectedHasFold(s[i:], held) {
				return true
			}
		}
	}
	return false
}

// suspectedMaskedKnown says whether the standard patterns are the ones
// suspectedMasked was written for.
var suspectedMaskedKnown = func() bool {
	known := []string{"«redacted:private-key»", "«redacted:aws-key»", "«redacted:aws-key»", "«redacted:cxthub-upload-token»", "«redacted:github-token»", "«redacted:github-token»",
		"«redacted:api-key»", "«redacted:slack-token»", "«redacted:slack-token»", "«redacted:jwt»", "«redacted:stripe-key»", "«redacted:stripe-key»", "«redacted:stripe-key»",
		"«redacted:google-key»", "«redacted:google-key»", "«redacted:google-key»", "«redacted:gitlab-token»", "«redacted:npm-token»", "«redacted:pypi-token»", "«redacted:huggingface-token»",
		"${1}«redacted:bearer»", "${1}«redacted:password»@"}
	if len(known) != len(scrubStandardPatterns) {
		return false
	}
	for index, pattern := range scrubStandardPatterns {
		if pattern.repl != known[index] {
			return false
		}
	}
	return true
}()

// suspectedPiece is about how long the pieces of a text are.
const suspectedPiece = 512

// pieces calls do with the pieces of s, in order, cut so that each gives
// alone what it gives in s. They are cut at line ends that no rule reaches
// across: a checkout, a home and every expression but three hold no line
// end, and take one before or after them for the edge of a text. The three
// are a private key, whose text is not cut at all; the word bearer, which may
// be followed by one; and an assignment, which may have one before or after
// its : or =. A checkout that begins a line is taken out, and what follows it
// then begins the line, so no text is cut before one either.
func (l *SuspectedLooker) pieces(s string, do func(piece string)) {
	size := l.piece
	if len(s) <= size || !l.cuts || strings.Contains(s, "-----BEGIN ") {
		do(s)
		return
	}
	start := 0
	for from := size; from < len(s); {
		at := strings.IndexByte(s[from:], '\n')
		if at < 0 {
			break
		}
		at += from
		if !l.cutAt(s, at) {
			from = at + 1
			continue
		}
		do(s[start:at])
		start, from = at+1, at+1+size
	}
	do(s[start:])
}

// cutAt says whether s can be cut at the line end at.
func (l *SuspectedLooker) cutAt(s string, at int) bool {
	before, after := at, at+1
	for before > 0 && suspectedSpace(s[before-1]) {
		before--
	}
	for after < len(s) && suspectedSpace(s[after]) {
		after++
	}
	if before > 0 && (s[before-1] == ':' || s[before-1] == '=') || after < len(s) && (s[after] == ':' || s[after] == '=') {
		return false
	}
	if before >= len("bearer") && suspectedHasFold(s[before-len("bearer"):], "bearer") {
		return false
	}
	return l.paths == nil || !l.paths.RootBegins(s[after:])
}

// Event adds to found the suspected strings in every text of an event the
// scrub masks.
func (l *SuspectedLooker) Event(ev domain.Event, found map[string]SuspectedKind) {
	scrubEvents([]domain.Event{ev}, masks{
		text:  func(s string) string { l.Text(s, found); return s },
		media: func(s string) string { return s },
		named: func(name, value string) string { l.Named(name, value, found); return value },
	})
}

// AddSuspectedHit keeps, of a string found again, the first kind and the
// first place, whatever order they were found in.
func AddSuspectedHit(hits map[string]SuspectedHit, value string, hit SuspectedHit) {
	kept, seen := hits[value]
	if !seen {
		hits[value] = hit
		return
	}
	if suspectedRank(hit.Kind) < suspectedRank(kept.Kind) {
		kept.Kind = hit.Kind
	}
	if suspectedSourceRank(hit.From) < suspectedSourceRank(kept.From) {
		kept.From = hit.From
	}
	hits[value] = kept
}

// suspectedMayFind reports whether FindSuspected could find anything in s
// once its home folders are hidden and the standard patterns are masked
// (UploadPaths.HideHomes, maskString). Both only take out text and write in
// its place text that starts with ~, <, « or the separator before it, and
// none of it takes out a word character and leaves the one after it. So
// neither makes a name or a key before a separator, or a longer run of run
// characters. FindSuspected needs a name of scrubStrictPatterns[0] right
// before a =, or a key of suspectedAssignmentRe or a name of a secret
// (namesNamed) before a : or =, or a run of 40 or more run characters with an upper case letter, a lower case letter
// and a digit (isLikelySecretRun); a text with none of them is not searched.
// A text with the two letters outside ASCII that (?i) also takes for s and k
// may hold a key and is searched.
func suspectedMayFind(s string) bool {
	may := false
	suspectedLongRuns(s, func(run string) bool {
		upper, lower, digit := false, false, false
		for i := 0; i < len(run); i++ {
			c := run[i]
			upper = upper || c >= 'A' && c <= 'Z'
			lower = lower || c >= 'a' && c <= 'z'
			digit = digit || c >= '0' && c <= '9'
		}
		may = upper && lower && digit
		return !may
	})
	if may {
		return true
	}
	var held [4]int
	suspectedSeparators(s, func(at int) bool {
		may = s[at] == '=' && suspectedEnvNameBefore(s, at) || len(suspectedKeyStarts(s, at, held[:0])) > 0 || namesNamed(s, at)
		return !may
	})
	return may || suspectedOddFold(s)
}

// suspectedEnvNameBefore reports whether a name of scrubStrictPatterns[0]
// ends at at.
func suspectedEnvNameBefore(s string, at int) bool {
	start := at
	for start > 0 && (s[start-1] >= 'A' && s[start-1] <= 'Z' || s[start-1] >= '0' && s[start-1] <= '9' || s[start-1] == '_') {
		start--
	}
	if at-start < 5 {
		return false
	}
	for _, name := range suspectedEnvNames {
		if strings.Contains(s[start:at], name) {
			return true
		}
	}
	return false
}

// suspectedHasFold reports whether s begins with key, a lower case ASCII
// word, in any case.
func suspectedHasFold(s, key string) bool {
	if len(s) < len(key) {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != key[i] {
			return false
		}
	}
	return true
}

func suspectedSourceRank(source SuspectedSource) int {
	for index, each := range SuspectedSources {
		if each == source {
			return index
		}
	}
	return len(SuspectedSources)
}

// SuspectedPathLike reports whether a suspected string is a path: it holds
// two or more slashes.
func SuspectedPathLike(value string) bool { return strings.Count(value, "/") >= 2 }

// SuspectedPath reports whether a suspected string is left out as a path. A
// random-looking one is when it is path-like. The value of a secret-named
// assignment also has to read as a path (suspectedReadsAsPath): base64 often
// holds two slashes.
func SuspectedPath(kind SuspectedKind, value string) bool {
	return SuspectedPathLike(value) && (kind == SuspectedEntropy || suspectedReadsAsPath(value))
}

// SuspectedPlaceholder reports whether a suspected string stands for a value
// rather than being one.
func SuspectedPlaceholder(value string) bool {
	return suspectedPlaceholderRe.MatchString(value) || suspectedShortenedRe.MatchString(value)
}

// suspectedShortenedRe is a string as cxt shows it in a question
// (domain.ShortenSuspected), with whatever stands right behind it: the agent
// repeats the question in the conversation, and it is not asked about.
var suspectedShortenedRe = regexp.MustCompile(`^(?:●●●|.{1,4}….{1,4}(?:[^\pL\pN].*)?$)`)

// SuspectedRegistered returns the values of found that .cxtsecrets lists, as
// LoadSecrets reads it.
func SuspectedRegistered(repoRoot string, values []string) (map[string]bool, error) {
	listed, err := LoadSecrets(repoRoot)
	if err != nil {
		return nil, err
	}
	set := make(map[string]bool, len(listed))
	for _, value := range listed {
		set[value] = true
	}
	out := map[string]bool{}
	for _, value := range values {
		if set[value] {
			out[value] = true
		}
	}
	return out, nil
}

// The shapes of a random-looking string, in the order they are reported and
// tried: the first that fits is its shape.
const (
	// SuspectedShapeKeyPrefix begins as some services' keys do.
	SuspectedShapeKeyPrefix = "key_prefix"
	// SuspectedShapeWordParts has two or more parts of letters only, three
	// or more of them, between separators: a test name, a generated
	// identifier.
	SuspectedShapeWordParts = "word_parts"
	// SuspectedShapeUnbroken has no _ or -: base64, a hash, a raw key.
	SuspectedShapeUnbroken = "unbroken"
	SuspectedShapeOther    = "other"
)

// SuspectedShapes lists the shapes in the order they are reported.
var SuspectedShapes = []string{SuspectedShapeKeyPrefix, SuspectedShapeWordParts, SuspectedShapeUnbroken, SuspectedShapeOther}

// suspectedKeyPrefixRe is the beginning of some services' keys that the
// standard patterns do not mask.
var suspectedKeyPrefixRe = regexp.MustCompile(`^(?:(?:sk|pk|rk|whsec|glpat|npm|pypi|hf|dop_v1|shpat|shpss|lin_api|ntn|sbp|xapp)[_-]|AIza|ASIA)`)

// SuspectedShape names the shape of a random-looking string, and nothing for
// a string of another kind.
func SuspectedShape(kind SuspectedKind, value string) string {
	if kind != SuspectedEntropy {
		return ""
	}
	if suspectedKeyPrefixRe.MatchString(value) {
		return SuspectedShapeKeyPrefix
	}
	words := 0
	for _, part := range strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune("_-./+=", r) }) {
		if len(part) >= 3 && strings.IndexFunc(part, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') }) < 0 {
			words++
		}
	}
	switch {
	case words >= 2:
		return SuspectedShapeWordParts
	case !strings.ContainsAny(value, "_-"):
		return SuspectedShapeUnbroken
	}
	return SuspectedShapeOther
}
