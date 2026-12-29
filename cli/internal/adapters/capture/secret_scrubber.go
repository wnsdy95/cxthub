package capture

import (
	"math"
	"regexp"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// ScrubTier is a secret scrub strength tier (capture path).
type ScrubTier string

const (
	// ScrubOff does not perform scrubbing (local trusted environment only).
	ScrubOff ScrubTier = "off"
	// ScrubStandard masks known key formats + URL qualifications + PEM/JWT/Bearer,
	// and the value that stands after the name of a secret (maskNamed).
	// Default value for auto hooks.
	ScrubStandard ScrubTier = "standard"
	// ScrubStrict adds standard + entropy heuristic + secret env-var substitution masking.
	// Recommended for push target repos. Note: may also mask quoted normal base64 (e.g., signature samples) in conversation bodies, opt-in.
	ScrubStrict ScrubTier = "strict"
)

// Masking format: «redacted:<kind>» (capture path).
// Pattern uses value-type (prefix fixed) only — must not conflict with JSON structure/keys and is deterministic.
// (Same input → same output → content-addressed dedup stable).
var scrubStandardPatterns = []struct {
	re   *regexp.Regexp
	repl string
}{
	// PEM private key block (multi-line) — first (before partial matching by other patterns).
	{regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]+?-----END [A-Z ]*PRIVATE KEY-----`), "«redacted:private-key»"},
	{regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), "«redacted:aws-key»"},
	{regexp.MustCompile(`\bASIA[0-9A-Z]{16}\b`), "«redacted:aws-key»"},
	{regexp.MustCompile(`\bcxt_up_[0-9a-f]{64}\b`), "«redacted:cxthub-upload-token»"},
	{regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{22,}\b`), "«redacted:github-token»"},
	{regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}\b`), "«redacted:github-token»"},
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`), "«redacted:api-key»"},
	{regexp.MustCompile(`\bxox[abeprs](?:\.xox[bp])?-[A-Za-z0-9-]{10,}\b`), "«redacted:slack-token»"},
	{regexp.MustCompile(`\bxapp-[0-9]-[A-Za-z0-9-]{10,}\b`), "«redacted:slack-token»"},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`), "«redacted:jwt»"},
	{regexp.MustCompile(`\bsk_(?:(?:org_)?(?:live|test|prod)|org)_[A-Za-z0-9]{16,}\b`), "«redacted:stripe-key»"},
	{regexp.MustCompile(`\brk_(?:live|test|prod)_[A-Za-z0-9]{16,}\b`), "«redacted:stripe-key»"},
	{regexp.MustCompile(`\bwhsec_[A-Za-z0-9+/=]{24,}`), "«redacted:stripe-key»"},
	{regexp.MustCompile(`\bAIza[A-Za-z0-9_-]{35,}`), "«redacted:google-key»"},
	{regexp.MustCompile(`\bAQ\.[A-Za-z0-9_-]{30,}`), "«redacted:google-key»"},
	{regexp.MustCompile(`\bGOCSPX-[A-Za-z0-9_-]{20,}`), "«redacted:google-key»"},
	{regexp.MustCompile(`\bgl(?:pat|dt|rt|rtr|cbt|ptt|ft|imt|agent|wt|oas|soat|ffct)-[A-Za-z0-9_-]{20,}(?:\.[0-9a-z]{2}\.?[0-9a-z]{7,9}\b)?`), "«redacted:gitlab-token»"},
	{regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36,}\b`), "«redacted:npm-token»"},
	{regexp.MustCompile(`\bpypi-AgE[A-Za-z0-9_-]{50,}`), "«redacted:pypi-token»"},
	{regexp.MustCompile(`\bhf_[A-Za-z0-9]{30,}\b`), "«redacted:huggingface-token»"},
	{regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{16,}`), "${1}«redacted:bearer»"},
	// URL credentials: scheme://user:password@host → only masks password.
	{regexp.MustCompile("\\b([a-z][a-z0-9+.-]*://[^/\\s:@\"'`]+:)[^@/\\s\"'`]+@"), "${1}«redacted:password»@"},
}

// Dropping only a leading word-boundary assertion makes the precheck broader,
// never narrower, and lets regexp search literal prefixes without a per-rune
// boundary scan. The original expression still performs every replacement.
var scrubStandardMatchers = func() []*regexp.Regexp {
	matchers := make([]*regexp.Regexp, len(scrubStandardPatterns))
	for i, p := range scrubStandardPatterns {
		matchers[i] = regexp.MustCompile(strings.TrimPrefix(p.re.String(), `\b`))
	}
	return matchers
}()

var scrubStrictPatterns = []struct {
	re   *regexp.Regexp
	repl string
}{
	// Env-var substitution for secret names (SECRET/TOKEN/PASSWORD/…=value). Excludes general variables like PATH=.
	{regexp.MustCompile(`\b([A-Z0-9_]*(?:SECRET|TOKEN|PASSWORD|PASSWD|APIKEY|API_KEY|PRIVATE_KEY|CREDENTIAL)[A-Z0-9_]*=)(["']?)[^\s"']{6,}`), "${1}${2}«redacted:env»"},
}

// Entropy candidate: base64 series of 40 or more consecutive runs. Pure hex is excluded —
// Development conversations are filled with git sha/sha256 hashes, hex masking destroys the body.
var entropyRunRe = regexp.MustCompile(`[A-Za-z0-9+/_=-]{40,}`)

// Scrub returns a new CIRDocument with sensitive information masked from the original (capture path).
//
// Masked targets: message blocks, tool_call input, tool_result output, and reasoning
// redacted_summary. reasoning.locked.blob is not masked because it is already opaque
// signature/ciphertext data, and modifying it would break full-fidelity rehydration.
func Scrub(cir domain.CIRDocument, tier ScrubTier) domain.CIRDocument {
	return scrubWith(cir, tier, nil)
}

// scrubWith is Scrub that also writes local paths as paths says (nil keeps
// them). Paths are hidden whatever the tier: secrets.scrub off trusts the
// computer with secrets, not the readers of the upload with its folders.
func scrubWith(cir domain.CIRDocument, tier ScrubTier, paths *domain.UploadPaths) domain.CIRDocument {
	switch tier {
	case ScrubOff:
		if paths == nil {
			return cir
		}
	case ScrubStandard, ScrubStrict:
	default:
		tier = ScrubStandard // Default to safe base value
	}
	secrets := func(s string) string {
		if tier == ScrubOff {
			return s
		}
		return maskString(s, tier)
	}
	m := masks{text: secrets, media: secrets}
	if paths != nil {
		m.text = func(s string) string { return secrets(hidePaths(paths, s)) }
	}
	if tier != ScrubOff {
		m = m.withNamed(nil)
	}
	out := cir
	out.Events = scrubEvents(cir.Events, m)
	return out
}

// masks are what a scrub does to a string: text to every string but the
// bytes of an image or a document, which get media, so that a path the
// scrub hides is never looked for in them.
type masks struct {
	text, media func(string) string
	// named, where it is given, is what a scrub does after text to a string
	// that stands under a name, as in the input of a tool.
	named func(name, value string) string
}

// withNamed also masks the named secrets, as the last step, but for the
// values in keep.
func (m masks) withNamed(keep []string) masks {
	text := m.text
	m.text = func(s string) string { return maskNamed(text(s), keep) }
	m.named = func(name, value string) string { return maskNamedValue(name, value, keep) }
	return m
}

// hidePaths hides the local paths in s, except in a data: URL, whose bytes
// are no text.
func hidePaths(paths *domain.UploadPaths, s string) string {
	if dataURI(s) {
		return s
	}
	return paths.Hide(s)
}

// dataURI reports whether s is the bytes of a file written as a data: URI,
// whose paths hidePaths leaves as they are.
func dataURI(s string) bool {
	return strings.HasPrefix(s, "data:") && strings.Contains(s[:min(len(s), 128)], ";base64,")
}

func scrubEvents(input []domain.Event, m masks) []domain.Event {
	evs := make([]domain.Event, len(input))
	copy(evs, input)
	for i := range evs {
		ev := &evs[i]
		if ev.Replacement != nil {
			ev.Replacement = scrubEvents(ev.Replacement, m)
		}
		if len(ev.Blocks) > 0 {
			bs := make([]domain.ContentBlock, len(ev.Blocks))
			copy(bs, ev.Blocks)
			for j := range bs {
				bs[j].Text = m.text(bs[j].Text)
			}
			ev.Blocks = bs
		}
		if ev.RedactedSummary != "" {
			ev.RedactedSummary = m.text(ev.RedactedSummary)
		}
		if ev.Input != nil {
			ev.Input = maskValue(ev.Input, m).(map[string]interface{})
		}
		if ev.Output != nil {
			ev.Output = maskValue(ev.Output, m)
		}
	}
	return evs
}

// ScrubDoc is a common entry point for executing Scrub based on the repoRoot setting (secrets.scrub — off|standard|strict, default standard).
// It also writes the local paths in what is uploaded relative to the
// repository's checkouts or under ~ (domain.UploadPaths), unless the
// repository keeps them (segments.hide_paths off).
func ScrubDoc(cir domain.CIRDocument, repoRoot string) domain.CIRDocument {
	opt := LoadScrubOptions(repoRoot)
	tier := opt.Tier
	if tier == "" {
		tier = ScrubStandard
	}
	var paths *domain.UploadPaths
	if !opt.KeepLocalPaths {
		paths = UploadPathsFor(repoRoot)
	}
	return scrubWith(cir, tier, paths)
}

// LoadLocalPaths names, for repoRoot, the roots of the repository's
// checkouts (its main working tree and linked worktrees) and the home folder
// of the person on this computer. The composition root (cmd/cxt) replaces
// it with one that asks Git and the system; the default knows only repoRoot.
var LoadLocalPaths = func(repoRoot string) (roots []string, home string) {
	if repoRoot == "" {
		return nil, ""
	}
	return []string{repoRoot}, ""
}

// UploadPathsFor is what hides the local paths of repoRoot's conversations.
func UploadPathsFor(repoRoot string) *domain.UploadPaths {
	roots, home := LoadLocalPaths(repoRoot)
	return domain.NewUploadPaths(roots, home)
}

// scrubStandardNeeds holds, for a standard pattern with no literal text to
// begin with (which regexp would search for itself), a check for text every
// one of its matches holds, so that a text without it is not searched with
// the expression: "bearer" in any case (no letter of it has a form outside
// ASCII that (?i) takes for it), and "://". A pattern is known by its
// expression; one that is changed loses its check and is searched as before.
var scrubStandardNeeds = func() []func(string) bool {
	bySource := map[string]func(string) bool{
		`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{16,}`:               func(s string) bool { return containsFoldASCII(s, "bearer") },
		"\\b([a-z][a-z0-9+.-]*://[^/\\s:@\"'`]+:)[^@/\\s\"'`]+@": func(s string) bool { return strings.Contains(s, "://") },
	}
	needs := make([]func(string) bool, len(scrubStandardPatterns))
	for i, p := range scrubStandardPatterns {
		needs[i] = bySource[p.re.String()]
	}
	return needs
}()

// containsFoldASCII reports whether s holds word, a lower case ASCII word,
// in any case.
func containsFoldASCII(s, word string) bool {
	upper := word[0] - ('a' - 'A')
	for i := 0; i+len(word) <= len(s); i++ {
		if c := s[i]; c != word[0] && c != upper {
			continue
		}
		match := true
		for j := 1; j < len(word); j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != word[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func maskString(s string, tier ScrubTier) string {
	if s == "" {
		return s
	}
	// ReplaceAllString copies even unmatched input. Avoid those full-text copies
	// while keeping each exact pattern and its replacement order.
	for i, p := range scrubStandardPatterns {
		if need := scrubStandardNeeds[i]; need != nil && !need(s) {
			continue
		}
		if scrubStandardMatchers[i].MatchString(s) {
			s = p.re.ReplaceAllString(s, p.repl)
		}
	}
	if tier == ScrubStrict {
		for _, p := range scrubStrictPatterns {
			if p.re.MatchString(s) {
				s = replaceUnlessSuspected(p.re, p.repl, s)
			}
		}
		s = entropyRunRe.ReplaceAllStringFunc(s, func(run string) string {
			if isLikelySecretRun(run) {
				return "«redacted:high-entropy»"
			}
			return run
		})
	}
	return s
}

// isLikelySecretRun determines the likelihood of a base64 run being a secret:
// Mixed case·numbers + not pure hex + Shannon entropy ≥ 4.2 bits/char.
func isLikelySecretRun(run string) bool {
	var hasUpper, hasLower, hasDigit, nonHex bool
	for _, r := range run {
		switch {
		case r >= 'A' && r <= 'Z':
			hasUpper = true
			if r > 'F' {
				nonHex = true
			}
		case r >= 'a' && r <= 'z':
			hasLower = true
			if r > 'f' {
				nonHex = true
			}
		case r >= '0' && r <= '9':
			hasDigit = true
		default:
			nonHex = true
		}
	}
	if !hasUpper || !hasLower || !hasDigit || !nonHex {
		return false
	}
	return shannonEntropy(run) >= 4.2
}

func shannonEntropy(s string) float64 {
	freq := map[rune]float64{}
	for _, r := range s {
		freq[r]++
	}
	n := float64(len([]rune(s)))
	e := 0.0
	for _, c := range freq {
		p := c / n
		e -= p * math.Log2(p)
	}
	return e
}

func maskValue(v interface{}, m masks) interface{} {
	switch t := v.(type) {
	case string:
		return m.text(t)
	case map[string]interface{}:
		_, media := t["media_type"]
		out := make(map[string]interface{}, len(t))
		for k, vv := range t {
			text, ok := vv.(string)
			if ok && media && k == "data" {
				// The bytes of an image or a document (base64).
				out[k] = m.media(text)
				continue
			}
			out[k] = maskValue(vv, m)
			if ok && m.named != nil {
				out[k] = m.named(k, out[k].(string))
			}
		}
		return out
	case []interface{}:
		l := make([]interface{}, len(t))
		for i, vv := range t {
			l[i] = maskValue(vv, m)
		}
		return l
	default:
		return v
	}
}
