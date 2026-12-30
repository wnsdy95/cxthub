package sessionrecords

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// What a person shows teammates before it is pushed was said in this
// repository (domain.AnchoredSaidMark). The readers find here which folders
// were another one's, as only they can look at a folder. One that cannot be
// looked at may be, and counts as such.

// foreign says whether folder is, or may be, in a checkout of another
// repository: one with another Git directory than this repository's, also when
// it stands inside this one or a link leads there, or a folder outside this one
// that is gone. A folder in no checkout is not.
func (m *scopeMemo) foreign(folder string) bool {
	if folder == "" {
		return false
	}
	other, known := m.others[folder]
	if known {
		return other
	}
	inside := m.holds(folder)
	dir, read := checkoutNow(folder)
	if other = !inside && !read; dir != "" {
		shares, _ := m.sharesRepository(dir)
		other = !shares && (!inside || m.holds(dir))
	}
	if !other {
		linked, read := checkoutThroughLink(folder)
		if other = !read; linked != "" {
			shares, _ := m.sharesRepository(linked)
			other = !shares
		}
	}
	m.others[folder] = other
	return other
}

// checkoutNow is checkoutHolding, and whether folder could be looked at. A
// network folder is not (linkedWorktree).
func checkoutNow(folder string) (dir string, read bool) {
	if !filepath.IsAbs(folder) || strings.HasPrefix(filepath.ToSlash(folder), "//") {
		return "", false
	}
	info, err := os.Stat(folder)
	return checkoutHolding(folder), err == nil && info.IsDir()
}

// checkoutThroughLink is the checkout that holds the place a link on the way to
// folder leads to, where none stands between the two: checkoutHolding goes up
// by the name of the folder and does not see it. It is empty when there is no
// such link, or no checkout there. read is false when a link cannot be
// followed.
func checkoutThroughLink(folder string) (dir string, read bool) {
	if !filepath.IsAbs(folder) || strings.HasPrefix(filepath.ToSlash(folder), "//") {
		return "", true
	}
	links := 0
	for dir = filepath.Clean(folder); ; {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			if links == 0 {
				dir = ""
			}
			return dir, true
		}
		// A junction of Windows is irregular, and EvalSymlinks leaves it.
		if info, err := os.Lstat(dir); err == nil && info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			follow := filepath.EvalSymlinks
			if info.Mode()&os.ModeSymlink == 0 {
				follow = os.Readlink
			}
			to, err := follow(dir)
			if links++; err != nil || !filepath.IsAbs(to) || links > maxSpawnDepth {
				return "", false
			}
			dir = filepath.Clean(to)
			continue
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", true
		}
		dir = parent
	}
}

// sameRepository says whether two checkouts have one Git common directory.
func sameRepository(one, other string) bool {
	if one == "" || other == "" {
		return false
	}
	mine, err := os.Stat(gitCommonDir(one))
	if err != nil {
		return false
	}
	theirs, err := os.Stat(gitCommonDir(other))
	return err == nil && os.SameFile(mine, theirs)
}

// foreignFolders lists the folders of a session that are another repository's.
// A session that is this repository's by the remote address alone began in a
// checkout of it that is not one of the scope's.
func (m *scopeMemo) foreignFolders(session domain.RecordedSession) []string {
	clone, own := "", domain.SessionRecordScope{CaseInsensitive: m.scope.CaseInsensitive}
	if session.Scope == domain.SessionScopeOriginURL && session.StartFolder != "" {
		own.Folders = []string{strings.TrimRight(session.StartFolder, "/")}
		if clone, _ = checkoutNow(session.StartFolder); clone != "" {
			own.Folders = append(own.Folders, platform.FolderKey(clone))
		}
	}
	return slices.DeleteFunc(session.Folders(), func(folder string) bool {
		if !own.Holds(folder) {
			return !m.foreign(folder)
		}
		if linked, read := checkoutThroughLink(folder); !read || linked != "" && !sameRepository(linked, clone) {
			return false
		}
		dir, _ := checkoutNow(folder)
		return dir == "" || !own.Holds(platform.FolderKey(dir)) || sameRepository(dir, clone)
	})
}

// saidFile is what tells whether the records it shares with another file were
// said in it.
type saidFile struct {
	path  string
	items []domain.RecordedItem
	ids   map[string]bool
}

// began says whether what both files hold was surely said in this one and
// copied into other: this one begins earlier, or it ends where other goes on.
// When both went on, nothing tells which of them is the copy.
func (f saidFile) began(other saidFile) bool {
	if mine, theirs := f.items[0].AtMs, other.items[0].AtMs; mine != theirs {
		return mine < theirs
	}
	return other.ids[f.items[len(f.items)-1].ID] && !f.ids[other.items[len(other.items)-1].ID]
}

// markClaudeCopies marks the records that a file of this repository's sessions
// shares with a session file that holds them as said in another repository,
// unless they were surely said here first. Claude Code copies them when a
// session goes on from another folder, and writes the new folder on each, so
// nothing in the record itself says it.
func markClaudeCopies(files map[string][]claudeFile, inScope *scopeMemo) {
	since := func(item domain.RecordedItem) bool { return item.AtMs >= domain.SaidSinceMs }
	foldersOf := func(items ...domain.RecordedItem) []string { return domain.RecordedSession{Items: items}.Folders() }
	notHere := func(folder string) bool { return !inScope.holds(folder) || inScope.foreign(folder) }
	var here, others []saidFile
	for _, group := range files {
		for _, file := range group {
			if !slices.ContainsFunc(file.items, since) {
				continue
			}
			if claudeFileWorksIn(file, inScope) {
				here = append(here, saidFile{path: file.path, items: file.items})
			}
			if slices.ContainsFunc(foldersOf(file.items...), inScope.foreign) {
				others = append(others, saidFile{path: file.path, items: file.items})
			}
		}
	}
	if len(here) == 0 || len(others) == 0 {
		return
	}
	type shared struct{ file, item int }
	holders := map[string][]shared{}
	for at := range here {
		here[at].ids = make(map[string]bool, len(here[at].items))
		for index, item := range here[at].items {
			here[at].ids[item.ID] = true
			if since(item) {
				holders[item.ID] = append(holders[item.ID], shared{at, index})
			}
		}
	}
	for _, other := range others {
		other.ids = make(map[string]bool, len(other.items))
		for _, item := range other.items {
			other.ids[item.ID] = true
		}
		for _, item := range other.items {
			if folders := foldersOf(item); len(folders) > 0 && !slices.ContainsFunc(folders, notHere) {
				continue
			}
			for _, holder := range holders[item.ID] {
				if mine := here[holder.file]; mine.path != other.path && !mine.began(other) {
					mine.items[holder.item].SetSaidElsewhere()
				}
			}
		}
	}
}
