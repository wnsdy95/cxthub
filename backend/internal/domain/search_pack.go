package domain

// SearchPack names a stored pack of a repository (ConversationPack), with
// about how much memory it takes once it is read.
type SearchPack struct {
	ID   int64
	Size int
}

// StoredSearchPack is a pack as it is read, but for its groups.
type StoredSearchPack struct {
	ID                  int64
	Docs, Words, Starts []byte
}

// SearchPackGroup names a group of the lists of a pack, or of its marks.
type SearchPackGroup struct {
	Pack  int64
	Marks bool
	Place int
}

// ConversationEventPlace names an event by its place in its document.
type ConversationEventPlace struct {
	Doc   ContentHash
	Event int
}
