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
	if s == "" {
		return
	}
	// The values the assignment rules found in s: a run that holds one is the
	// same secret with its name, as in NAME=value, and is not counted again.
	var assigned []string
	add := func(value string, kind SuspectedKind) {
		if value == "" || strings.Contains(value, scrubMark) {
			return
		}
		if kind != SuspectedEntropy {
			assigned = append(assigned, value)
		}
		if earlier, ok := found[value]; ok && suspectedRank(earlier) <= suspectedRank(kind) {
			return
		}
		found[value] = kind
	}
	for _, at := range suspectedEnvMatches(s) {
		// The value follows the name, its = and an optional quote.
		add(s[at[5]:at[1]], SuspectedEnv)
	}
	for _, at := range suspectedAssignmentMatches(s) {
		if value := s[at[2]:at[3]]; suspectedLettersAndDigits(value) {
			add(value, SuspectedAssignment)
		}
	}
	for _, run := range suspectedEntropyRuns(s) {
		if isLikelySecretRun(run) && !suspectedHoldsAny(run, assigned) {
			add(run, SuspectedEntropy)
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
// as FindAllStringSubmatchIndex gives it. Every match begins with one of its
// keys, so the expression is tried, held to begin there, only where a key
// begins and \b holds, from left to right and past each match as the whole
// search goes. The keys are found in the ASCII lower case of s; a text with
// the two letters outside ASCII that (?i) also takes for s and k is searched
// whole.
func suspectedAssignmentMatches(s string) [][]int {
	if strings.Contains(s, "\u017f") || strings.Contains(s, "\u212a") {
		return suspectedAssignmentRe.FindAllStringSubmatchIndex(s, -1)
	}
	lower := strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
	var starts []int
	for _, key := range []string{"pass", "pwd", "secret", "token", "api", "access", "client", "auth", "private"} {
		for at := 0; ; {
			i := strings.Index(lower[at:], key)
			if i < 0 {
				break
			}
			starts = append(starts, at+i)
			at += i + 1
		}
	}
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
		if start > 0 && suspectedWord(s[start-1]) {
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

// suspectedWord is a word character as \b means it.
func suspectedWord(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// suspectedEntropyRuns returns what entropyRunRe finds in s: every longest
// stretch of 40 or more of its characters, all of them ASCII.
func suspectedEntropyRuns(s string) []string {
	var out []string
	start := -1
	for i := 0; i <= len(s); i++ {
		if i < len(s) && suspectedRunByte(s[i]) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 && i-start >= 40 {
			out = append(out, s[start:i])
		}
		start = -1
	}
	return out
}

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

// suspectedSourceOf is the place an event's text is in: a person's message,
// the agent's own text, the input of a tool that writes files, what a
// command printed, what a tool that reads files returned, or what any other
// tool took or gave. calls names the tool of each call seen so far.
func suspectedSourceOf(ev domain.Event, calls map[string]string) SuspectedSource {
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
	var paths *domain.UploadPaths
	if !LoadScrubOptions(repoRoot).KeepLocalPaths {
		paths = UploadPathsFor(repoRoot)
	}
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
			if ev.Kind == domain.EventToolCall && ev.CallID != "" {
				calls[ev.CallID] = ev.ToolName
			}
			replacement := ev.Replacement
			ev.Replacement = nil
			events = append(events, placed{ev, suspectedSourceOf(ev, calls)})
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
			var from SuspectedSource
			look := func(s string) string {
				hide := paths != nil && !dataURI(s)
				if hide {
					s = paths.HideRoots(s)
				}
				if !suspectedMayFind(s) {
					return s
				}
				if hide {
					s = paths.HideHomes(s)
				}
				clear(found)
				FindSuspected(maskString(s, ScrubStandard), found)
				for value, kind := range found {
					suspectedAddHit(hits, value, SuspectedHit{Kind: kind, From: from})
				}
				return s
			}
			m := masks{text: look, media: func(s string) string { return s }}
			for index := worker; index < len(events); index += workers {
				from = events[index].from
				scrubEvents([]domain.Event{events[index].ev}, m)
			}
			results[worker] = hits
		}()
	}
	wg.Wait()
	hits := results[0]
	for _, more := range results[1:] {
		for value, hit := range more {
			suspectedAddHit(hits, value, hit)
		}
	}
	return hits
}

// suspectedAddHit keeps, of a string found again, the first kind and the
// first place, whatever order they were found in.
func suspectedAddHit(hits map[string]SuspectedHit, value string, hit SuspectedHit) {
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
// its place text that starts with ~, <, « or the separator before it, so
// neither makes a name, a key or a longer run of run characters. FindSuspected
// needs one of the names of scrubStrictPatterns[0], or one of the keys of
// suspectedAssignmentRe, or a run of 40 or more run characters with an upper
// case letter, a lower case letter and a digit (isLikelySecretRun); a text
// with none of them is not searched. The names and keys are looked for
// without case, which finds every name too; a text with the two letters
// outside ASCII that (?i) also takes for s and k may hold a key and is
// searched.
func suspectedMayFind(s string) bool {
	if strings.Contains(s, "\u017f") || strings.Contains(s, "\u212a") {
		return true
	}
	run, upper, lower, digit := 0, false, false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if suspectedRunByte(c) {
			run++
			upper = upper || c >= 'A' && c <= 'Z'
			lower = lower || c >= 'a' && c <= 'z'
			digit = digit || c >= '0' && c <= '9'
			if run >= 40 && upper && lower && digit {
				return true
			}
		} else {
			run, upper, lower, digit = 0, false, false, false
		}
		switch c | 0x20 {
		case 'p', 's', 't', 'a', 'c':
			for _, key := range suspectedKeys {
				if suspectedHasFold(s[i:], key) {
					return true
				}
			}
		}
	}
	return false
}

// suspectedKeys are the beginnings of the names of scrubStrictPatterns[0]
// and of the keys of suspectedAssignmentRe, in lower case.
var suspectedKeys = []string{"pass", "pwd", "secret", "token", "api", "access", "client", "auth", "private", "credential"}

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

// SuspectedPlaceholder reports whether a suspected string stands for a value
// rather than being one.
func SuspectedPlaceholder(value string) bool { return suspectedPlaceholderRe.MatchString(value) }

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
