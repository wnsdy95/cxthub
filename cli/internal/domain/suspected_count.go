package domain

// SuspectedCount is what `cxt secrets suspected --count` reports: how many
// distinct strings that look like secrets the conversations of a repository's
// sessions hold, and how many each filter leaves to be asked about
// (docs/SUSPECTED_SECRETS.md). It holds counts only, never a string.
type SuspectedCount struct {
	Version int `json:"version"`
	// Tier is the repository's secrets.scrub tier. The count reads the
	// conversations after the standard scrub whatever the tier.
	Tier string `json:"tier"`
	// Sessions is how many sessions were read, Unread how many could not be.
	Sessions int                  `json:"sessions"`
	Unread   int                  `json:"unread"`
	Kinds    []SuspectedKindCount `json:"kinds"`
	Total    SuspectedKindCount   `json:"total"`
}

// SuspectedKindCount counts the distinct strings one rule found, across the
// repository's sessions, and what remains after each filter in turn.
type SuspectedKindCount struct {
	Kind string `json:"kind"`
	// Found is every distinct string the rule found; Sessions is how many
	// sessions hold at least one of them.
	Found    int `json:"found"`
	Sessions int `json:"sessions"`
	// AfterPathLike, AfterPlaceholder, AfterTracked and AfterRegistered are
	// what remains once strings that look like a path, placeholders, strings
	// the repository tracks at HEAD and values listed in .cxtsecrets are
	// left out, in that order.
	AfterPathLike    int `json:"after_path_like"`
	AfterPlaceholder int `json:"after_placeholder"`
	AfterTracked     int `json:"after_tracked"`
	AfterRegistered  int `json:"after_registered"`
	// RemainingSessions is how many sessions hold at least one string that
	// remains after every filter.
	RemainingSessions int `json:"remaining_sessions"`
}
