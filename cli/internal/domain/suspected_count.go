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
	// Left breaks down what remains of each kind, in the order of Kinds
	// (version 2).
	Left []SuspectedLeft `json:"left"`
}

// SuspectedCountVersion is the version of SuspectedCount's JSON form.
const SuspectedCountVersion = 3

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
	// AfterWords is what remains of those once random-looking strings that are
	// names made of words are left out, before the tracked ones (version 3).
	AfterWords      int `json:"after_words"`
	AfterTracked    int `json:"after_tracked"`
	AfterRegistered int `json:"after_registered"`
	// RemainingSessions is how many sessions hold at least one string that
	// remains after every filter.
	RemainingSessions int `json:"remaining_sessions"`
}

// SuspectedLeft breaks down the strings one rule found that remain after
// every filter: by their shape, and by the place in a conversation they were
// seen in. Each string is counted once in each breakdown, so each one's
// counts add up to the rule's AfterRegistered.
type SuspectedLeft struct {
	Kind     string            `json:"kind"`
	ByShape  []SuspectedBucket `json:"by_shape,omitempty"`
	BySource []SuspectedBucket `json:"by_source"`
}

// SuspectedBucket is how many remaining strings are of one shape or were
// seen in one place, and how many sessions hold them.
type SuspectedBucket struct {
	Name     string `json:"name"`
	Count    int    `json:"count"`
	Sessions int    `json:"sessions"`
}
