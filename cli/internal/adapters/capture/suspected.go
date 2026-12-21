package capture

import (
	"regexp"
	"strings"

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
// there to find: the caller passes text after that scrub.
func FindSuspected(s string, found map[string]SuspectedKind) {
	if s == "" {
		return
	}
	// The values the assignment rules found in s: a run that holds one is the
	// same secret with its name, as in NAME=value, and is not counted again.
	var assigned []string
	add := func(value string, kind SuspectedKind) {
		if value == "" {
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
	env := scrubStrictPatterns[0].re
	if env.MatchString(s) {
		for _, at := range env.FindAllStringSubmatchIndex(s, -1) {
			// The value follows the name, its = and an optional quote.
			add(s[at[5]:at[1]], SuspectedEnv)
		}
	}
	for _, at := range suspectedAssignmentRe.FindAllStringSubmatchIndex(s, -1) {
		if value := s[at[2]:at[3]]; suspectedLettersAndDigits(value) {
			add(value, SuspectedAssignment)
		}
	}
	for _, run := range entropyRunRe.FindAllString(s, -1) {
		if isLikelySecretRun(run) && !suspectedHoldsAny(run, assigned) {
			add(run, SuspectedEntropy)
		}
	}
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

// SuspectedInDoc returns the suspected strings in the text of a conversation
// as it is uploaded but for the tier: the same strings the scrub masks (every
// text but the bytes of an image or a document), after the local paths are
// hidden as the repository says and the standard patterns are masked. The
// values listed in .cxtsecrets are masked before a conversation is decoded,
// so cir holds them masked already.
func SuspectedInDoc(cir domain.CIRDocument, repoRoot string) map[string]SuspectedKind {
	found := map[string]SuspectedKind{}
	var paths *domain.UploadPaths
	if !LoadScrubOptions(repoRoot).KeepLocalPaths {
		paths = UploadPathsFor(repoRoot)
	}
	look := func(s string) string {
		if paths != nil {
			s = hidePaths(paths, s)
		}
		FindSuspected(maskString(s, ScrubStandard), found)
		return s
	}
	scrubEvents(cir.Events, masks{text: look, media: func(s string) string { return s }})
	return found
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
