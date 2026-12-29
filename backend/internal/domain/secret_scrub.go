package domain

import "regexp"

// secretScrubRules are the known secret formats and what replaces each. They
// are the patterns the CLI applies to a captured session at its standard tier
// (cli/internal/adapters/capture/secret_scrubber.go), in the same order; a
// test in the CLI compares the two lists.
var secretScrubRules = [][2]string{
	{`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]+?-----END [A-Z ]*PRIVATE KEY-----`, "«redacted:private-key»"},
	{`\bAKIA[0-9A-Z]{16}\b`, "«redacted:aws-key»"},
	{`\bASIA[0-9A-Z]{16}\b`, "«redacted:aws-key»"},
	{`\bcxt_up_[0-9a-f]{64}\b`, "«redacted:cxthub-upload-token»"},
	{`\bgithub_pat_[A-Za-z0-9_]{22,}\b`, "«redacted:github-token»"},
	{`\bgh[pousr]_[A-Za-z0-9]{36,}\b`, "«redacted:github-token»"},
	{`\bsk-[A-Za-z0-9_-]{20,}\b`, "«redacted:api-key»"},
	{`\bxox[abeprs](?:\.xox[bp])?-[A-Za-z0-9-]{10,}\b`, "«redacted:slack-token»"},
	{`\bxapp-[0-9]-[A-Za-z0-9-]{10,}\b`, "«redacted:slack-token»"},
	{`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`, "«redacted:jwt»"},
	{`\bsk_(?:(?:org_)?(?:live|test|prod)|org)_[A-Za-z0-9]{16,}\b`, "«redacted:stripe-key»"},
	{`\brk_(?:live|test|prod)_[A-Za-z0-9]{16,}\b`, "«redacted:stripe-key»"},
	{`\bwhsec_[A-Za-z0-9+/=]{24,}`, "«redacted:stripe-key»"},
	{`\bAIza[A-Za-z0-9_-]{35,}`, "«redacted:google-key»"},
	{`\bAQ\.[A-Za-z0-9_-]{30,}`, "«redacted:google-key»"},
	{`\bGOCSPX-[A-Za-z0-9_-]{20,}`, "«redacted:google-key»"},
	{`\bgl(?:pat|dt|rt|rtr|cbt|ptt|ft|imt|agent|wt|oas|soat|ffct)-[A-Za-z0-9_-]{20,}(?:\.[0-9a-z]{2}\.?[0-9a-z]{7,9}\b)?`, "«redacted:gitlab-token»"},
	{`\bnpm_[A-Za-z0-9]{36,}\b`, "«redacted:npm-token»"},
	{`\bpypi-AgE[A-Za-z0-9_-]{50,}`, "«redacted:pypi-token»"},
	{`\bhf_[A-Za-z0-9]{30,}\b`, "«redacted:huggingface-token»"},
	{`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{16,}`, "${1}«redacted:bearer»"},
	{"\\b([a-z][a-z0-9+.-]*://[^/\\s:@\"'`]+:)[^@/\\s\"'`]+@", "${1}«redacted:password»@"},
}

var secretScrubPatterns = func() []*regexp.Regexp {
	patterns := make([]*regexp.Regexp, len(secretScrubRules))
	for index, rule := range secretScrubRules {
		patterns[index] = regexp.MustCompile(rule[0])
	}
	return patterns
}()

// ScrubSecretPatterns masks known secret formats in text a person typed into
// the product, the way a captured session is masked before it is stored.
//
// The CLI also replaces the literal values a repository lists in its own
// secrets file. Those values never reach the server, so only the patterns can
// be applied here.
func ScrubSecretPatterns(text string) string {
	for index, pattern := range secretScrubPatterns {
		text = pattern.ReplaceAllString(text, secretScrubRules[index][1])
	}
	return text
}
