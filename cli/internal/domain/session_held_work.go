package domain

import (
	"sort"
	"strings"
)

// linkHeldWork applies SegmentLinkHeldWork: a commit made in a worktree of
// this computer that no session made, such as one made in a terminal or an
// editor after the session's turn, is linked to a root session whose work it
// holds.
//
// The commits are taken in the order their worktrees' HEAD logs say they were
// made, and only those no other rule linked to any session and that have one
// parent. A root session's records since its last link are held by such a
// commit through the end of the last of their turns that wrote a file of the
// repository with the tool's own file-writing calls, so long as that turn and
// every turn before it since the last link ended before the commit was made,
// and every file those turns wrote inside the repository's worktrees is in
// the worktree the commit was made in and is a file the commit changed. A file
// outside every worktree is not the repository's and is left aside. Turns
// after the last one that wrote such a file stay after the commit. One file
// the commit did not change, or one in another worktree, ends the work it
// holds there. Several sessions can be held by one commit.
//
// A sub-session is not linked this way: it opens with its parent at the point
// it was spawned. Nothing else is guessed: work done only by shell commands
// names no file, and a commit the files cannot be read of links nothing.
func linkHeldWork(states []*segmentSessionState, worktrees []RecordedWorktree, roots worktreeRoots, commits commitIndex, files func(sha string) ([]string, bool)) {
	if files == nil {
		return
	}
	linked := map[string]bool{}
	for _, state := range states {
		for sha := range state.links {
			linked[sha] = true
		}
	}
	type made struct {
		worktree int
		commit   MadeCommit
	}
	var order []made
	for index, worktree := range worktrees {
		for _, commit := range worktree.Made {
			order = append(order, made{index, commit})
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return order[i].commit.AtSec < order[j].commit.AtSec })
	for _, next := range order {
		sha := next.commit.SHA
		if linked[sha] {
			continue
		}
		linked[sha] = true
		if position, known := commits.bySHA[sha]; !known || commits.commits[position].Parents != 1 {
			continue
		}
		var changed []string
		read, readable := false, false
		changedFiles := func() ([]string, bool) {
			if !read {
				read = true
				changed, readable = files(sha)
			}
			return changed, readable
		}
		for _, state := range states {
			if state.record.Sub {
				continue
			}
			if position, held := state.heldBy(next.worktree, next.commit.AtSec, roots, changedFiles); held {
				state.links[sha] = segmentLink{position, SegmentLinkHeldWork}
			}
		}
	}
}

// heldBy returns the own position where the work a commit made in worktree at
// atSec holds of this session ends (linkHeldWork), and false when it holds
// none of it.
func (s *segmentSessionState) heldBy(worktree int, atSec int64, roots worktreeRoots, changedFiles func() ([]string, bool)) (int, bool) {
	// Only what ended before the second the commit was made in counts: its
	// time is kept to the second.
	before := atSec * 1000
	items := s.record.Items
	last := -1
	for _, link := range s.links {
		if link.position > last && items[s.own[link.position]].AtMs < before {
			last = link.position
		}
	}
	held := -1
	for first := last + 1; first < len(s.own); {
		end := first
		turn := items[s.own[first]].Turn
		for turn != "" && end+1 < len(s.own) && items[s.own[end+1]].Turn == turn {
			end++
		}
		wrote := 0
		for position := first; position <= end; position++ {
			item := items[s.own[position]]
			if item.AtMs >= before {
				return held, held >= 0
			}
			for _, file := range item.Wrote() {
				switch name, place := roots.repositoryFile(file, worktree); place {
				case fileOutside:
				case fileHere:
					changed, readable := changedFiles()
					if !readable || !containsFile(changed, name, roots.caseInsensitive) {
						return held, held >= 0
					}
					wrote++
				default:
					return held, held >= 0
				}
			}
		}
		if wrote > 0 {
			held = end
		}
		first = end + 1
	}
	return held, held >= 0
}

type filePlace int

const (
	// fileOutside is a file outside every worktree of the repository.
	fileOutside filePlace = iota
	// fileHere is a file of the worktree asked about.
	fileHere
	// fileElsewhere is a file of another worktree, or of a folder inside a
	// worktree where worktrees are kept that holds none now.
	fileElsewhere
)

// repositoryFile places a file a tool wrote, as a folder key, against the
// worktree a commit was made in, and returns its path relative to that
// worktree with forward slashes when it is there.
func (r worktreeRoots) repositoryFile(file string, worktree int) (string, filePlace) {
	deepest, end := r.deepest(file)
	switch {
	case deepest < 0:
		return "", fileOutside
	case deepest != worktree || r.holding(file) != worktree:
		return "", fileElsewhere
	}
	name := strings.TrimPrefix(file[end:], "/")
	if name == "" {
		return "", fileElsewhere
	}
	return name, fileHere
}

// containsFile reports whether files names file, without regard to case when
// caseInsensitive is set.
func containsFile(files []string, file string, caseInsensitive bool) bool {
	for _, name := range files {
		if name == file {
			return true
		}
		if caseInsensitive {
			if end, ok := upperCasePrefix(file, name); ok && end == len(file) {
				return true
			}
		}
	}
	return false
}
