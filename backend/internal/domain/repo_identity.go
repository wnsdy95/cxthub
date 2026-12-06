package domain

// AssignedRepoID is the content ID of a repository whose connection address
// hashes to another repository's ID: the address belonged to that repository
// before it moved, and was taken over. Every cxt derives a content ID from an
// address; this one is given by the server, and only a cxt that keeps the ID
// it is given can use it. repositoryID is the repository the ID belongs to
// and normalizedURL the address it was first connected at.
func AssignedRepoID(repositoryID, normalizedURL string) ContentHash {
	return HashContent([]byte("cxt-repo-assigned-v1\x00" + repositoryID + "\x00" + normalizedURL))
}
