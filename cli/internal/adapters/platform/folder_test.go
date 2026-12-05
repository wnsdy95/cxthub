package platform

import (
	"runtime"
	"strings"
	"testing"
)

func TestWindowsFolderKeyGivesEverySpellingOfAFolderOneKey(t *testing.T) {
	same := []struct {
		key       string
		spellings []string
	}{
		{"C:/Users/Jane Doe/repo", []string{
			`C:\Users\Jane Doe\repo`, `C:/Users/Jane Doe/repo`, `c:\Users\Jane Doe\repo\`,
			`\\?\C:\Users\Jane Doe\repo`, `//?/C:/Users/Jane Doe/repo`, `C:\Users\\Jane Doe\.\repo`,
		}},
		{"//server/share/repo", []string{`\\server\share\repo`, `//server/share/repo/`, `\\?\UNC\server\share\repo`, `\\?\unc\server\share\repo`, `//?/UNC/server/share/repo`}},
		{"C:/repo", []string{`\\.\C:\repo`, `//./C:/repo`, `\\?\c:\repo`}},
		{"C:/", []string{`C:\`, `c:/`, `\\?\C:\`}},
		{"", []string{""}},
	}
	for _, group := range same {
		for _, folder := range group.spellings {
			if got := windowsFolderKey(folder); got != group.key {
				t.Errorf("windowsFolderKey(%q) = %q, want %q", folder, got, group.key)
			}
		}
	}
	root, inside := windowsFolderKey(`C:/Users/Jane Doe/repo`), windowsFolderKey(`c:\Users\Jane Doe\repo\cli`)
	if !strings.HasPrefix(inside, root+"/") {
		t.Errorf("%q is not under %q", inside, root)
	}
	// The case of the names is kept, for the domain to compare without case.
	if got := windowsFolderKey(`c:\users\jane doe\Repo`); got != "C:/users/jane doe/Repo" {
		t.Errorf("windowsFolderKey kept the wrong case: %q", got)
	}
}

func TestFolderKeyChangesNoUnixFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		if FolderKey(`c:\Users\me\repo\`) != "C:/Users/me/repo" || !FoldersIgnoreCase {
			t.Fatalf("FolderKey on Windows = %q", FolderKey(`c:\Users\me\repo\`))
		}
		if got := HookProgramPath(`C:\Users\Jane Doe\cxt.exe`); got != "C:/Users/Jane Doe/cxt.exe" {
			t.Fatalf("HookProgramPath = %q", got)
		}
		return
	}
	for _, folder := range []string{"/Users/jane/Repo", "/home/jane/repo/", "/a//b/./c", `/odd\name`, "relative", ""} {
		if got := FolderKey(folder); got != folder {
			t.Errorf("FolderKey(%q) = %q; a Unix folder must not change", folder, got)
		}
		if got := HookProgramPath(folder); got != folder {
			t.Errorf("HookProgramPath(%q) = %q; a Unix path must not change", folder, got)
		}
	}
	if FoldersIgnoreCase {
		t.Fatal("FoldersIgnoreCase on Unix")
	}
}
