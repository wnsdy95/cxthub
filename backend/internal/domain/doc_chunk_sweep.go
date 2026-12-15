package domain

import "strings"

// DocChunkCleanup is what the orphan document chunk cleanup is allowed to do.
type DocChunkCleanup string

const (
	// DocChunkCleanupOff runs no cleanup at all.
	DocChunkCleanupOff DocChunkCleanup = "off"
	// DocChunkCleanupReport looks for orphans and checks them under the same
	// locks a deletion takes, then rolls back instead of deleting and reports
	// what it would have removed.
	DocChunkCleanupReport DocChunkCleanup = "report"
	// DocChunkCleanupDelete removes the orphans.
	DocChunkCleanupDelete DocChunkCleanup = "delete"
)

// ParseDocChunkCleanup reads a configured cleanup mode. An empty value is the
// default, report, so that nothing is deleted until an operator asks for it.
// Any other value that is not a mode is refused.
func ParseDocChunkCleanup(value string) (DocChunkCleanup, error) {
	switch mode := DocChunkCleanup(strings.TrimSpace(value)); mode {
	case "":
		return DocChunkCleanupReport, nil
	case DocChunkCleanupOff, DocChunkCleanupReport, DocChunkCleanupDelete:
		return mode, nil
	}
	return "", ErrValidation
}

// DocChunkSweep reports one repository visit of the orphan document chunk
// cleanup. An orphan is a chunk the repository owns that no stored document
// manifest of that repository and no pending finalization job names.
type DocChunkSweep struct {
	// Repo is empty when the pass had no repository left to visit.
	Repo ContentHash
	// Orphans counts the unreferenced chunk grants seen in this visit.
	Orphans int
	// Waiting counts the orphans whose grace period has not elapsed, or that
	// this process is not tracking yet.
	Waiting int
	// Untracked counts those of Waiting that this process is not tracking,
	// because the repository has more orphans than it tracks. Their grace
	// period has not started; they are tracked once tracked ones are gone.
	Untracked int
	// Removed counts the repository's chunk grants deleted in this visit.
	Removed int
	// Bodies and Bytes describe the stored chunk bodies deleted because no
	// repository owned them any more. A body another repository still owns
	// stays, so Bodies can be smaller than Removed.
	Bodies int
	Bytes  int64
	// In report mode nothing is deleted and Removed, Bodies and Bytes stay
	// zero. WouldRemove, WouldFreeBodies and WouldFreeBytes count instead
	// what a deletion would have removed at the point where the visit rolled
	// back: the grants that passed every check under the locks, and the
	// bodies no other grant names.
	WouldRemove     int
	WouldFreeBodies int
	WouldFreeBytes  int64
	// Deferred counts orphans that were due but left for a later visit: in use
	// by a concurrent writer, named again in the meantime, or out of time.
	Deferred int
	// Read counts the stored documents whose objects this visit read to learn
	// which chunks they name: documents not read before, or not in their
	// current version. What was read is kept for later visits.
	Read int
	// Unread counts the stored documents this visit found and had no time to
	// read. A repository with more documents than one visit can read is read
	// over several visits; until a visit leaves none unread it lists no
	// orphans, and Orphans and every count of them stay zero.
	Unread int
	// Listing is set when the visit ran out of its reading budget before it
	// had listed every stored document of the repository: a large
	// repository's listing goes on in the next visit, from the last document
	// it listed. Listed counts the documents that listing has gone through so
	// far. While Listing is set no orphan is listed.
	Listing bool
	Listed  int
}
