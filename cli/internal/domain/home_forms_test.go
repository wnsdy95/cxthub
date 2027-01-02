package domain

import (
	"strings"
	"testing"
)

// What a tool writes of a writer's own home without its whole path is hidden
// too, and words that only look like it stay.
func TestUploadPathsHidesTheOtherFormsOfTheOwnHome(t *testing.T) {
	cases := []struct {
		name string
		home string
		in   map[string]string
	}{{
		name: "macOS",
		home: "/Users/alex",
		in: map[string]string{
			// ls ~/.claude/projects, also inside JSON with its line ends written out.
			"-Users-alex-code-repo": "<project>",
			"-Users-alex":           "<project>",
			"total 0\n-Users-alex-code-repo\n-Users-alex-x.y\n": "total 0\n<project>\n<project>\n",
			`{"out":"a\n-Users-alex-code-repo\nb"}`:             `{"out":"a\n<project>\nb"}`,
			"drwx------  9 x staff 288 -Users-alex-code":        "drwx------  9 x staff 288 <project>",
			"/tmp/claude-501/-Users-alex-code-repo/a/b":         "/tmp/claude-501/<project>/a/b",
			"-Users-alexandra-code":                             "-Users-alexandra-code",
			"-Users-alex.b-code":                                "-Users-alex.b-code",
			// An archive, a diff from elsewhere, a path from a folder beside it.
			"x Users/alex/notes.txt":       "x ~/notes.txt",
			"Users/alex":                   "~",
			"../../Users/alex/notes.txt":   "~/notes.txt",
			`"../../../Users/alex/a", "b"`: `"~/a", "b"`,
			"Users/alexandra/a":            "Users/alexandra/a",
			"src/Users/alex/a.ts":          "src/Users/alex/a.ts",
			"src/../../Users/alex/a.ts":    "src/../../Users/alex/a.ts",
			// An address with the path in it.
			"vscode://open?file=%2FUsers%2Falex%2Fcode%2Fa.go": "vscode://open?file=~%2Fcode%2Fa.go",
			"?p=%2fUsers%2falex&b":                             "?p=~&b",
			"%2FUsers%2Falexandra%2Fx":                         "%2FUsers%2Falexandra%2Fx",
			// The Library of a home named from the folder of all homes.
			"--exclude-dir=/alex/Library/Containers '--exclude-dir=/alex/Library/Group Containers'": "--exclude-dir=~/Library/Containers '--exclude-dir=~/Library/Group Containers'",
			"/alex/library/x and /alex/code": "/alex/library/x and /alex/code",
			"app/alex/Library/x":             "app/alex/Library/x",
			"written by alex":                "written by alex",
		},
	}, {
		name: "Linux",
		home: "/home/alex",
		in: map[string]string{
			"-home-alex-code-repo":     "<project>",
			"ls: -home-alex":           "ls: <project>",
			"my-home-alex-guide":       "my-home-alex-guide",
			"../../home/alex/a":        "~/a",
			"home/alex/page.tsx":       "home/alex/page.tsx",
			"src/home/alex/page.tsx":   "src/home/alex/page.tsx",
			"?next=%2Fhome%2Falex%2Fa": "?next=~%2Fa",
			"/alex/Library/Containers": "/alex/Library/Containers",
			"-Users-alex-code":         "-Users-alex-code",
		},
	}, {
		name: "a name with other signs",
		home: "/Users/alex.b_c",
		in: map[string]string{
			"-Users-alex-b-c-code-repo": "<project>",
			"Users/alex.b_c/x":          "~/x",
			"Users/alex.b/x":            "Users/alex.b/x",
		},
	}, {
		name: "Windows",
		home: `C:\Users\alex`,
		in: map[string]string{
			"C--Users-alex-code-repo":                        "<project>",
			"\nc--Users-alex-code-repo ":                     "\n<project> ",
			"ABC--Users-alex-code-repo":                      "ABC-<project>",
			`C:\Users\alex\.claude\projects\C--Users-alex-a`: `~\.claude\projects\<project>`,
			"c%3A%5CUsers%5Calex%5Ccode":                     "c%3A~%5Ccode",
		},
	}, {
		name: "homes that name no account",
		home: "/root",
		in: map[string]string{
			"-root-code":  "-root-code",
			"root/code/a": "root/code/a",
		},
	}, {
		name: "a shared folder",
		home: "/Users/Shared",
		in:   map[string]string{"-Users-Shared-demo": "-Users-Shared-demo", "Users/Shared/demo": "Users/Shared/demo"},
	}}
	for _, c := range cases {
		paths := NewUploadPaths(nil, c.home)
		for in, want := range c.in {
			got := paths.Hide(in)
			if got != want {
				t.Errorf("%s: Hide(%q) = %q, want %q", c.name, in, got, want)
			}
			if again := paths.Hide(got); again != got {
				t.Errorf("%s: Hide is not idempotent on %q: %q then %q", c.name, in, got, again)
			}
			if summary := WithoutLocalPaths(in, HomeSpellings(c.home)...); summary != got && c.home != "/root" {
				t.Errorf("%s: WithoutLocalPaths(%q) = %q, Hide gives %q", c.name, in, summary, got)
			}
		}
	}
}

// The account's name is left in no form, whatever stands around it.
func TestUploadPathsLeavesNoFormOfTheOwnHome(t *testing.T) {
	pieces := []string{"-Users-quill-code", "-Users-quill", "Users/quill/", "../", "%2FUsers%2Fquill", "/quill/Library/", "/Users/quill/",
		" ", "\n", "\"", "=", "C-", "\\n", "-", "x", "a.b", "~", "<project>"}
	paths := NewUploadPaths(nil, "/Users/quill")
	var seed uint32 = 7
	next := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>8) % n
	}
	for round := 0; round < 100000; round++ {
		var b strings.Builder
		for range 1 + next(8) {
			b.WriteString(pieces[next(len(pieces))])
		}
		text := b.String()
		got := paths.Hide(text)
		if strings.Contains(got, "%2FUsers%2Fquill ") || strings.Contains(" "+got, " Users/quill/") || strings.Contains(" "+got, " -Users-quill ") {
			t.Fatalf("Hide(%q) = %q", text, got)
		}
		if again := paths.Hide(got); again != got {
			t.Fatalf("Hide is not idempotent on %q: %q then %q", text, got, again)
		}
	}
}
