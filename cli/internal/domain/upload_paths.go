package domain

import (
	"slices"
	"sort"
	"strings"
)

// UploadPaths hides where a conversation was held on its computer before the
// conversation is uploaded: a path inside a checkout of the repository is
// written relative to that checkout's root (src/a.go), and any other path
// under the writer's home folder as ~/... (WithoutLocalPaths).
//
// The checkouts are the repository's roots: the main working tree and every
// linked worktree the writer knows of. A folder under a root's
// .claude/worktrees/<name> (where Claude Code puts its worktrees) is taken
// for a root too, whether or not it is still there, so that what a session
// in such a worktree wrote is written the same way after the worktree is
// removed.
//
// Hide is deterministic and idempotent: the same text with the same roots
// and home gives the same result, and hiding what it gave changes nothing.
type UploadPaths struct {
	// roots are the spellings of every root, longest first.
	roots []string
	// short are the roots no other root begins: a text with none of them
	// holds no root.
	short []string
	// homes are the spellings of the writer's home folder, and forms the other
	// ways tools write it.
	homes []string
	forms []homeForm
}

// NewUploadPaths returns what hides the given roots and home. Roots and home
// are absolute folders as the system names them; empty ones are left out.
func NewUploadPaths(roots []string, home string) *UploadPaths {
	homes := driveCaseSpellings(HomeSpellings(home))
	seen := map[string]bool{}
	var spellings []string
	add := func(s string) {
		if len(s) >= 2 && !seen[s] {
			seen[s] = true
			spellings = append(spellings, s)
		}
	}
	for _, root := range roots {
		if !privateRoot(root, homes) {
			continue
		}
		for _, spelling := range driveCaseSpellings(HomeSpellings(root)) {
			add(spelling)
			// A root under home, as a repository whose .cxtsecrets lists the
			// home folder with secrets.redact '~' has it written already.
			for _, h := range homes {
				if rest, ok := strings.CutPrefix(spelling, h); ok && rest != "" && (rest[0] == '/' || rest[0] == '\\') {
					add("~" + rest)
				}
			}
		}
	}
	sort.Slice(spellings, func(i, j int) bool {
		if len(spellings[i]) != len(spellings[j]) {
			return len(spellings[i]) > len(spellings[j])
		}
		return spellings[i] < spellings[j]
	})
	var short []string
	for index := len(spellings) - 1; index >= 0; index-- {
		if !slices.ContainsFunc(short, func(kept string) bool { return strings.HasPrefix(spellings[index], kept) }) {
			short = append(short, spellings[index])
		}
	}
	return &UploadPaths{roots: spellings, short: short, homes: homes, forms: homeForms(homes)}
}

// privateRoot says whether a root tells where something private is kept: it
// is under the home folder, or it has at least two folder names. A root of
// one folder name (/app, /workspace, C:\app) names nothing private and is
// common in code itself (WORKDIR /app), so it is left as written.
func privateRoot(root string, homes []string) bool {
	root = strings.TrimRight(root, `/\`)
	for _, h := range homes {
		if rest, ok := strings.CutPrefix(root, h); ok && (rest == "" || rest[0] == '/' || rest[0] == '\\') {
			return true
		}
	}
	if len(root) >= 2 && root[1] == ':' && asciiLetter(root[0]) {
		root = root[2:]
	}
	names := 0
	for _, name := range strings.FieldsFunc(root, func(r rune) bool { return r == '/' || r == '\\' }) {
		if name != "" {
			names++
		}
	}
	return names >= 2
}

// driveCaseSpellings adds, for a spelling on a Windows drive, the same
// spelling with the drive letter in the other case: tools write both.
func driveCaseSpellings(spellings []string) []string {
	out := append([]string(nil), spellings...)
	for _, s := range spellings {
		if len(s) >= 2 && s[1] == ':' && asciiLetter(s[0]) {
			other := s[0] ^ 0x20
			out = append(out, string(other)+s[1:])
		}
	}
	return out
}

// Hide writes the paths in text as UploadPaths says: checkout roots first,
// the longest first, then the home folder.
func (p *UploadPaths) Hide(text string) string {
	return p.HideHomes(p.HideRoots(text))
}

// HideRoots is the first step of Hide: the checkout roots, the longest
// first.
func (p *UploadPaths) HideRoots(text string) string {
	if p == nil || text == "" {
		return text
	}
	if !slices.ContainsFunc(p.short, func(root string) bool { return strings.Contains(text, root) }) {
		return text
	}
	for _, root := range p.roots {
		if strings.Contains(text, root) {
			text = withoutRoot(text, root)
		}
	}
	return text
}

// RootBegins says whether text begins with one of the roots.
func (p *UploadPaths) RootBegins(text string) bool {
	return slices.ContainsFunc(p.short, func(root string) bool { return strings.HasPrefix(text, root) })
}

// HoldLineEnd says whether a root or a home holds a line end.
func (p *UploadPaths) HoldLineEnd() bool {
	holds := func(folder string) bool { return strings.ContainsAny(folder, "\r\n") }
	return slices.ContainsFunc(p.roots, holds) || slices.ContainsFunc(p.homes, holds)
}

// HideHomes is the second step of Hide: the home folders. It only takes out
// text and writes ~ or <project> in its place, after the separator before
// it, if any; it joins no two parts of the text.
func (p *UploadPaths) HideHomes(text string) string {
	if p == nil || text == "" {
		return text
	}
	if mayHoldHome(text, p.homes) || slices.ContainsFunc(p.forms, func(form homeForm) bool { return strings.Contains(text, form.find) }) {
		text = withoutLocalPaths(text, p.homes, p.forms)
	}
	return text
}

// mayHoldHome is a quick check that text could hold a path withoutLocalPaths
// writes otherwise, so that most text is not searched with its expressions:
// every such path holds one of these words with a separator after it. The
// forms of the writer's own home are looked for on their own.
func mayHoldHome(text string, homes []string) bool {
	for _, home := range homes {
		if strings.Contains(text, home) {
			return true
		}
	}
	for _, word := range []string{"/root", "/home/", "-home-", "-Users-"} {
		if strings.Contains(text, word) {
			return true
		}
	}
	return holdsUsersFolder(text)
}

// holdsUsersFolder says whether text holds "users" in any case followed by
// a separator, as every /Users and C:\Users path does.
func holdsUsersFolder(text string) bool { return usersFolderAt(text) >= 0 }

// usersFolderAt is where the first of them begins, or -1.
//
// It looks at the character that would be the separator, and where that is
// none, at how far on the word could begin at the earliest.
func usersFolderAt(text string) int {
	for i := 0; i+5 < len(text); {
		skip := usersFolderSkip[text[i+5]]
		if skip > 0 {
			i += int(skip)
			continue
		}
		if text[i]|0x20 == 'u' && text[i+1]|0x20 == 's' && text[i+2]|0x20 == 'e' && text[i+3]|0x20 == 'r' && text[i+4]|0x20 == 's' {
			return i
		}
		i += 6
	}
	return -1
}

// usersFolderSkip is, for the character five after a place, how much further
// on "users" and a separator can begin at the earliest: nothing for a
// separator itself.
var usersFolderSkip = func() (skip [256]uint8) {
	for c := range skip {
		skip[c] = 6
	}
	for at, c := range []byte("users") {
		skip[c], skip[c-'a'+'A'] = uint8(5-at), uint8(5-at)
	}
	skip['/'], skip['\\'] = 0, 0
	return skip
}()

// withoutRoot writes a path that starts with root relative to it: the
// separator after root goes with it, and so does a Claude Code worktree
// folder (.claude/worktrees/<name>) right under it. A root that is the whole
// path is written as ".". Root is taken only where a path starts with it and
// where its last folder ends, so /repo is not taken from /repo2.
func withoutRoot(text, root string) string {
	var b strings.Builder
	rest := text
	for {
		at := strings.Index(rest, root)
		if at < 0 {
			break
		}
		before := len(text) - len(rest) + at
		end := at + len(root)
		if before > 0 && pathByte(text[before-1]) {
			b.WriteString(rest[:end])
			rest = rest[end:]
			continue
		}
		after, ok := pathAfterRoot(rest[end:])
		if !ok {
			b.WriteString(rest[:end])
			rest = rest[end:]
			continue
		}
		b.WriteString(rest[:at])
		if after == len(rest[end:]) || !nameByte(rest[end+after]) {
			b.WriteByte('.')
		}
		rest = rest[end+after:]
	}
	if b.Len() == 0 && rest == text {
		return text
	}
	b.WriteString(rest)
	return b.String()
}

// pathAfterRoot says how much of what follows a root goes with it: its
// separator and a Claude Code worktree folder under it. It is false where
// the root's last folder name goes on (repo2).
func pathAfterRoot(s string) (int, bool) {
	if s == "" || !nameByte(s[0]) && s[0] != '/' && s[0] != '\\' {
		return 0, true
	}
	sep := separatorAt(s)
	if sep == "" {
		return 0, false
	}
	n := len(sep)
	// .claude/worktrees/<name>, written with the same separator.
	inner := ".claude" + sep + "worktrees" + sep
	if strings.HasPrefix(s[n:], inner) {
		name := n + len(inner)
		end := name
		for end < len(s) && nameByte(s[end]) {
			end++
		}
		if end > name {
			switch {
			case end == len(s):
				return end, true
			case strings.HasPrefix(s[end:], sep):
				return end + len(sep), true
			case s[end] != '/' && s[end] != '\\':
				return end, true
			}
		}
	}
	return n, true
}

// separatorAt is the separator s starts with: /, \ or \\ as JSON writes it.
func separatorAt(s string) string {
	switch {
	case strings.HasPrefix(s, `\\`):
		return `\\`
	case strings.HasPrefix(s, `\`):
		return `\`
	case strings.HasPrefix(s, "/"):
		return "/"
	}
	return ""
}
