package platform

import (
	"path/filepath"
	"strings"
)

// FolderKey is the spelling of a folder that cxt compares folders by when it
// decides whether a session worked inside a repository. Every folder that
// reaches the domain from Git, Claude Code or Codex goes through it first.
//
// On Unix it returns folder unchanged. On Windows the same folder is written
// C:\Users\me\repo by Claude Code and Codex, C:/Users/me/repo by Git,
// c:\Users\me\repo by a terminal that was given the drive in lower case, and
// \\?\C:\Users\me\repo by a program that asked for the long-path form. The
// key drops the \\?\ prefix, writes every separator as '/', collapses
// repeated separators, writes the drive letter in upper case and drops a
// trailing separator, so the domain's root+"/" prefix rule holds. The rest of
// the name keeps its case: NTFS compares names without case, which the domain
// does when FoldersIgnoreCase is true, and a person reads the names cxt
// prints in the case they were written.
func FolderKey(folder string) string {
	if !FoldersIgnoreCase {
		return folder
	}
	return windowsFolderKey(folder)
}

// HookProgramPath is how a Git hook script names the cxt program. On Unix it
// is the program's path unchanged. Git for Windows runs hooks with its MSYS
// sh, which takes C:/... paths everywhere a path is expected; written with
// '/' the name also contains a slash, so that `command -v` looks at that file
// instead of searching PATH for a command named C:\Users\...\cxt.exe.
func HookProgramPath(program string) string {
	if !FoldersIgnoreCase {
		return program
	}
	return filepath.ToSlash(program)
}

// windowsFolderKey is FolderKey on Windows. It works on any system, so that
// its tests run everywhere.
func windowsFolderKey(folder string) string {
	if folder == "" {
		return folder
	}
	// The long-path (\\?\) and device (\\.\) prefixes, in either separator,
	// and UNC in any case: \\?\UNC\server\share is \\server\share.
	if len(folder) >= 4 && isSeparator(folder[0]) && isSeparator(folder[1]) && (folder[2] == '?' || folder[2] == '.') && isSeparator(folder[3]) {
		rest := folder[4:]
		if len(rest) >= 4 && strings.EqualFold(rest[:3], "UNC") && isSeparator(rest[3]) {
			folder = `//` + rest[4:]
		} else {
			folder = rest
		}
	}
	folder = strings.ReplaceAll(folder, `\`, "/")
	unc := strings.HasPrefix(folder, "//")
	for strings.Contains(folder, "//") {
		folder = strings.ReplaceAll(folder, "//", "/")
	}
	if unc {
		folder = "/" + folder
	}
	// Drop "." components and trailing separators, but never the separator
	// of a drive's root folder ("C:/") or the whole of "/".
	parts := strings.Split(folder, "/")
	kept := parts[:0]
	for index, part := range parts {
		if part == "." && index > 0 {
			continue
		}
		kept = append(kept, part)
	}
	folder = strings.Join(kept, "/")
	for len(folder) > 1 && strings.HasSuffix(folder, "/") && !isDriveRoot(folder) {
		folder = folder[:len(folder)-1]
	}
	if len(folder) >= 2 && folder[1] == ':' && isASCIILetter(folder[0]) {
		folder = strings.ToUpper(folder[:1]) + folder[1:]
	}
	return folder
}

func isSeparator(b byte) bool { return b == '\\' || b == '/' }

func isDriveRoot(folder string) bool {
	return len(folder) == 3 && folder[1] == ':' && folder[2] == '/' && isASCIILetter(folder[0])
}

func isASCIILetter(b byte) bool {
	return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
}
