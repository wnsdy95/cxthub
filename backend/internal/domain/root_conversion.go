package domain

// RootConversionItem is a conversation document in the earlier manifest-root
// format that stored session reports of a repository still name, with what
// those reports say of it.
type RootConversionItem struct {
	Repo ContentHash `json:"repo"`
	Root ContentHash `json:"root"`
	// Parts is the number of report parts that name it, and MinEvents and
	// MaxEvents the fewest and most events one of them gives it.
	Parts     int `json:"parts"`
	MinEvents int `json:"min_events"`
	MaxEvents int `json:"max_events"`
}

// AnchoredSessionName names one stored session report of a repository.
type AnchoredSessionName struct {
	Provider  ProviderKind `json:"provider"`
	SessionID string       `json:"session_id"`
}
