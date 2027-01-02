package domain

import (
	"math/rand"
	"strings"
	"testing"
)

func TestUploadPathsHidesCheckoutsAndHomeOnEveryOS(t *testing.T) {
	cases := []struct {
		name  string
		roots []string
		home  string
		in    map[string]string
	}{{
		name:  "macOS",
		roots: []string{"/Users/alex/code/repo", "/Users/alex/code/repo-feature"},
		home:  "/Users/alex",
		in: map[string]string{
			"/Users/alex/code/repo/src/a.go":                                                             "src/a.go",
			`{"file_path":"/Users/alex/code/repo/src/a.go"}`:                                             `{"file_path":"src/a.go"}`,
			"cd /Users/alex/code/repo && go test ./...":                                                  "cd . && go test ./...",
			`cd "/Users/alex/code/repo/" && ls`:                                                          `cd "." && ls`,
			"/Users/alex/code/repo-feature/b.go":                                                         "b.go",
			"/Users/alex/code/repo/.claude/worktrees/fix-login/src/a.go":                                 "src/a.go",
			"/Users/alex/code/repo/.claude/worktrees/fix-login":                                          ".",
			"/Users/alex/code/repo2/x.go":                                                                "~/code/repo2/x.go",
			"/Users/alex/Downloads/notes.txt and /Users/alex":                                            "~/Downloads/notes.txt and ~",
			"see /Users/Shared/build.log":                                                                "see /Users/Shared/build.log",
			"/Users/alexandra/x":                                                                         "~/x",
			"/data/Users/alex/code/repo/a":                                                               "/data/Users/alex/code/repo/a",
			"app/Users/alex/code/repo/page.tsx":                                                          "app/Users/alex/code/repo/page.tsx",
			"-rw-r--r--  1 alex  staff  12 Dec  1 10:00 a.go":                                            "-rw-r--r--  1 alex  staff  12 Dec  1 10:00 a.go",
			"read the full transcript at: /Users/alex/.claude/projects/-Users-alex-code-repo/0b1c.jsonl": "read the full transcript at: ~/.claude/projects/<project>/0b1c.jsonl",
			"Output too large. Full output saved to: /Users/alex/.claude/projects/-Users-alex-code-repo/0b1c/tool-results/toolu_01.txt": "Output too large. Full output saved to: ~/.claude/projects/<project>/0b1c/tool-results/toolu_01.txt",
		},
	}, {
		name:  "Linux, repository outside home, linked worktree",
		roots: []string{"/srv/build/repo", "/srv/build/repo/.git-wt/feature"},
		home:  "/home/alex",
		in: map[string]string{
			"/srv/build/repo/cmd/main.go":                 "cmd/main.go",
			"/srv/build/repo/.git-wt/feature/cmd/x.go":    "cmd/x.go",
			"/srv/build/repo2/cmd/main.go":                "/srv/build/repo2/cmd/main.go",
			"/srv/build/repository":                       "/srv/build/repository",
			"/home/alex/.cache/go-build":                  "~/.cache/go-build",
			"/home/alex2/x is not /home/alex/x":           "~/x is not ~/x",
			"/home/alex/.claude/projects/-srv-build-repo": "~/.claude/projects/-srv-build-repo",
			"/srv/build/repo/.claude/worktrees/a/b.go":    "b.go",
		},
	}, {
		name:  "Windows",
		roots: []string{`C:\Users\alex\code\repo`},
		home:  `C:\Users\alex`,
		in: map[string]string{
			`C:\Users\alex\code\repo\src\a.go`:                                                         `src\a.go`,
			`c:\Users\alex\code\repo\src\a.go`:                                                         `src\a.go`,
			`{"path":"C:\\Users\\alex\\code\\repo\\src\\a.go"}`:                                        `{"path":"src\\a.go"}`,
			`C:/Users/alex/code/repo/src/a.go`:                                                         `src/a.go`,
			`/c/Users/alex/code/repo/src/a.go`:                                                         `src/a.go`,
			`/mnt/c/Users/alex/code/repo/src/a.go`:                                                     `src/a.go`,
			`C:\Users\alex\code\repo\.claude\worktrees\fix\a.go`:                                       `a.go`,
			`C:\\Users\\alex\\code\\repo\\.claude\\worktrees\\fix\\a`:                                  `a`,
			`C:\Users\alex\AppData\Local\Temp\x.txt`:                                                   `~\AppData\Local\Temp\x.txt`,
			`C:\Users\Public\Documents`:                                                                `C:\Users\Public\Documents`,
			`saved to: C:\Users\alex\.claude\projects\C--Users-alex-code-repo\0b1c\tool-results\t.txt`: `saved to: ~\.claude\projects\<project>\0b1c\tool-results\t.txt`,
		},
	}, {
		name:  "a home already written as ~ by .cxtsecrets",
		roots: []string{"/Users/alex/code/repo"},
		home:  "/Users/alex",
		in: map[string]string{
			"~/code/repo/src/a.go": "src/a.go",
			"~/code/repo":          ".",
			"~/notes/todo.md":      "~/notes/todo.md",
			"~":                    "~",
		},
	}}
	for _, c := range cases {
		paths := NewUploadPaths(c.roots, c.home)
		for in, want := range c.in {
			got := paths.Hide(in)
			if got != want {
				t.Errorf("%s: Hide(%q) = %q, want %q", c.name, in, got, want)
			}
			if again := paths.Hide(got); again != got {
				t.Errorf("%s: Hide is not idempotent on %q: %q then %q", c.name, in, got, again)
			}
			if other := NewUploadPaths(c.roots, c.home).Hide(in); other != got {
				t.Errorf("%s: Hide(%q) is not deterministic: %q and %q", c.name, in, got, other)
			}
		}
	}
}

func TestUploadPathsLeavesARootOfOneFolderName(t *testing.T) {
	for _, c := range []struct {
		roots   []string
		home    string
		in, out string
	}{
		{[]string{"/app"}, "/home/alex", "WORKDIR /app\nCOPY . /app", "WORKDIR /app\nCOPY . /app"},
		{[]string{"/app"}, "/home/alex", "/app/src/a.go", "/app/src/a.go"},
		{[]string{"/workspace"}, "", "cd /workspace && make", "cd /workspace && make"},
		{[]string{`C:\app`}, `C:\Users\alex`, `C:\app\src\a.go`, `C:\app\src\a.go`},
		// Two folder names, or under home, are roots.
		{[]string{"/srv/app"}, "/home/alex", "/srv/app/src/a.go", "src/a.go"},
		{[]string{"/home/alex"}, "/home/alex", "/home/alex/src/a.go", "src/a.go"},
		// The home rule still applies.
		{[]string{"/app"}, "/home/alex", "/home/alex/notes.md", "~/notes.md"},
	} {
		if got := NewUploadPaths(c.roots, c.home).Hide(c.in); got != c.out {
			t.Errorf("roots %v: Hide(%q) = %q, want %q", c.roots, c.in, got, c.out)
		}
	}
}

func TestUploadPathsWithoutRootsOrHome(t *testing.T) {
	var none *UploadPaths
	if got := none.Hide("/Users/alex/a"); got != "/Users/alex/a" {
		t.Fatalf("nil hid %q", got)
	}
	// Without a home or a root, the homes anyone can spell are still hidden.
	if got := NewUploadPaths(nil, "").Hide("/home/alex/a and /tmp/b"); got != "~/a and /tmp/b" {
		t.Fatalf("got %q", got)
	}
	if got := NewUploadPaths([]string{"", "/"}, "").Hide("/a/b"); got != "/a/b" {
		t.Fatalf("an empty or one-letter root hid %q", got)
	}
}

// withoutLocalPathsPlain is WithoutLocalPaths without the checks that keep
// its expressions off text they cannot match.
func withoutLocalPathsPlain(text string, homes ...string) string {
	for _, home := range append(append([]string(nil), homes...), wellKnownHomes...) {
		text = withoutHome(text, home)
	}
	text = encodedFolderName.ReplaceAllString(text, "${1}<project>")
	text = withoutAnyHome(driveHome, text)
	return withoutAnyHome(unixHome, text)
}

// The checks before the expressions change nothing they write.
func TestWithoutLocalPathsWritesWhatThePlainExpressionsWrite(t *testing.T) {
	pieces := []string{"/Users/alex", "/Users/alex/", "/Users/Shared/x", "/users/bo/", "/Uſers/cy/", "/home/dee/", "/home", "/root/",
		"C:\\Users\\eve\\", "c:/users/fay/", "C:\\\\Users\\\\gus\\\\", "/c/Users/hal/", "/mnt/d/users/ida/", "-Users-alex-code-repo",
		"-home-dee-x", "C--Users-eve-y", "//", "/", "\\", " ", "\n", ".", "~", "-", "app/home/page.tsx", "users", "Users", "home", "x", "\"", "é"}
	var seed uint32 = 1
	next := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>8) % n
	}
	for round := 0; round < 200000; round++ {
		var b strings.Builder
		for range 1 + next(12) {
			b.WriteString(pieces[next(len(pieces))])
		}
		text := b.String()
		if got, want := withoutLocalPaths(text, []string{"/Users/alex"}, nil), withoutLocalPathsPlain(text, "/Users/alex"); got != want {
			t.Fatalf("%q: %q, the plain expressions %q", text, got, want)
		}
	}
}

// usersFolderAt finds what looking at every place finds.
func TestUsersFolderAtFindsTheFirst(t *testing.T) {
	plain := func(text string) int {
		for i := 0; i+5 < len(text); i++ {
			if strings.EqualFold(text[i:i+5], "users") && !strings.Contains(text[i:i+5], "\u017f") && (text[i+5] == '/' || text[i+5] == '\\') {
				return i
			}
		}
		return -1
	}
	random := rand.New(rand.NewSource(4))
	pieces := []string{"u", "s", "e", "r", "s", "U", "S", "users", "Users", "USERS", "user", "/", "\\", "x", " ", "é", "sers/", "\u0013", "\u0015sers/"}
	found := 0
	for range 300000 {
		var b strings.Builder
		for range random.Intn(12) {
			b.WriteString(pieces[random.Intn(len(pieces))])
		}
		got, want := usersFolderAt(b.String()), plain(b.String())
		if got != want {
			t.Fatalf("%q: %d, want %d", b.String(), got, want)
		}
		if want >= 0 {
			found++
		}
	}
	if found == 0 {
		t.Fatal("no text held one")
	}
}
