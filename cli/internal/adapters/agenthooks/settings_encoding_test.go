package agenthooks

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func utf16File(order string, text string) []byte {
	var out []byte
	if order == "le" {
		out = []byte{0xFF, 0xFE}
	} else {
		out = []byte{0xFE, 0xFF}
	}
	for _, r := range text {
		if order == "le" {
			out = append(out, byte(r), byte(r>>8))
		} else {
			out = append(out, byte(r>>8), byte(r))
		}
	}
	return out
}

// A settings file a Windows editor saved with a byte order mark, or that
// Windows PowerShell 5 wrote as UTF-16, gets the hooks; it is written back as
// UTF-8 without a mark, with all it held.
func TestHooksGoIntoSettingsFilesWindowsSaved(t *testing.T) {
	const held = `{
    "permissions": {"allow": ["Bash(ls)"]}
}`
	for name, data := range map[string][]byte{
		"utf-8 with a byte order mark": append([]byte{0xEF, 0xBB, 0xBF}, held...),
		"utf-16 little-endian":         utf16File("le", held),
		"utf-16 big-endian":            utf16File("be", held),
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
			if present, err := Present(path, "claude", ScopeProject); err != nil || len(present) != 0 {
				t.Fatalf("before: %v %v", present, err)
			}
			result, err := Ensure(path, "claude", ScopeProject, "", AddAndRepair)
			if err != nil || result.Added == 0 {
				t.Fatalf("%+v %v", result, err)
			}
			written, _ := os.ReadFile(path)
			if !bytes.HasPrefix(written, []byte("{\n    \"permissions\"")) || !strings.Contains(string(written), `"Bash(ls)"`) || !strings.Contains(string(written), "cxt hook --provider claude") {
				t.Fatalf("written back: %q", written)
			}
			if present, err := Present(path, "claude", ScopeProject); err != nil || len(present) != 4 {
				t.Fatalf("after: %v %v", present, err)
			}
		})
	}
}

// What cannot be read as text is said to be so, and left as it was.
func TestSettingsFilesThatAreNotTextAreSaidSo(t *testing.T) {
	for name, tc := range map[string]struct {
		data []byte
		want string
	}{
		"utf-16 without a byte order mark": {[]byte("{\x00}\x00"), "UTF-16 without a byte order mark"},
		"utf-16 with an odd byte":          {append(utf16File("le", "{}"), 0x20), "odd number of bytes"},
		"utf-16 with a lone surrogate":     {[]byte{0xFF, 0xFE, '{', 0, 0x00, 0xD8, '}', 0}, "not valid UTF-16"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(path, tc.data, 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Ensure(path, "claude", ScopeProject, "", AddAndRepair)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "save it as UTF-8") {
				t.Fatalf("%v", err)
			}
			if errors.Is(err, ErrNotJSON) {
				t.Fatalf("said not to be JSON: %v", err)
			}
			if after, _ := os.ReadFile(path); !bytes.Equal(after, tc.data) {
				t.Fatalf("changed: %q", after)
			}
		})
	}
}
