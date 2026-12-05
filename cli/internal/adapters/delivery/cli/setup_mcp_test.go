package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

const hostedMCP = "https://mcp.cxthub.io/mcp"

// The MCP server is the one the web shows for the server the repository URL
// names.
func TestMCPServerURLFollowsTheRepositoryURL(t *testing.T) {
	for repository, want := range map[string]string{
		"https://cxthub.io/alice/app":               hostedMCP,
		"https://CXTHub.io/alice/app/":              hostedMCP,
		"https://cxthub.example/alice/platform":     "https://cxthub.example/mcp",
		"http://127.0.0.1:8080/alice/app":           "http://127.0.0.1:8080/mcp",
		"https://Hub.Example.com:8443/team/a/b?x#y": "https://hub.example.com:8443/mcp",
	} {
		if got, err := mcpServerURL(repository); err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", repository, got, err, want)
		}
	}
	for _, repository := range []string{"", "cxthub.io/alice/app", "ssh://cxthub.io/alice/app", "https://alice:secret@cxthub.example/alice/app", "https:///alice/app"} {
		if got, err := mcpServerURL(repository); err == nil {
			t.Errorf("%q gave %q", repository, got)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Claude Code's .mcp.json gets the server once, beside everything the file
// already holds; a server of that address, or another one named cxt, is
// left as it is.
func TestMergeClaudeMCPKeepsWhatTheFileHolds(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".mcp.json")

	outcome, err := mergeClaudeMCP(path, hostedMCP)
	if err != nil || outcome.State != mcpAdded {
		t.Fatalf("a new file: %+v %v", outcome, err)
	}
	var written map[string]map[string]map[string]string
	if err := json.Unmarshal([]byte(readFile(t, path)), &written); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"type": "http", "url": hostedMCP}; !reflect.DeepEqual(written["mcpServers"]["cxt"], want) {
		t.Fatalf("written: %v", written)
	}
	before := readFile(t, path)
	if outcome, err := mergeClaudeMCP(path, hostedMCP); err != nil || outcome != (mcpOutcome{State: mcpPresent, Name: "cxt"}) || readFile(t, path) != before {
		t.Fatalf("again: %+v %v", outcome, err)
	}

	// Another server and another key of the file are kept.
	existing := `{"mcpServers": {"docs": {"command": "docs-server", "args": ["--port", "1"]}}, "custom": {"keep": true}}`
	if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	if outcome, err := mergeClaudeMCP(path, hostedMCP); err != nil || outcome.State != mcpAdded {
		t.Fatalf("beside another server: %+v %v", outcome, err)
	}
	var merged map[string]interface{}
	if err := json.Unmarshal([]byte(readFile(t, path)), &merged); err != nil {
		t.Fatal(err)
	}
	servers := merged["mcpServers"].(map[string]interface{})
	if !reflect.DeepEqual(merged["custom"], map[string]interface{}{"keep": true}) ||
		!reflect.DeepEqual(servers["docs"], map[string]interface{}{"command": "docs-server", "args": []interface{}{"--port", "1"}}) ||
		!reflect.DeepEqual(servers["cxt"], map[string]interface{}{"type": "http", "url": hostedMCP}) || len(servers) != 2 {
		t.Fatalf("merged: %v", merged)
	}

	for name, c := range map[string]struct {
		file string
		want mcpOutcome
	}{
		"the address under another name": {`{"mcpServers":{"cxthub":{"type":"http","url":"https://mcp.cxthub.io/mcp/"}}}`, mcpOutcome{State: mcpPresent, Name: "cxthub"}},
		"cxt pointing elsewhere":         {`{"mcpServers":{"cxt":{"type":"http","url":"https://other.example/mcp"}}}`, mcpOutcome{State: mcpNamedElsewhere, URL: "https://other.example/mcp"}},
		"cxt running a command":          {`{"mcpServers":{"cxt":{"command":"cxt-mcp"}}}`, mcpOutcome{State: mcpNamedElsewhere}},
	} {
		if err := os.WriteFile(path, []byte(c.file), 0o644); err != nil {
			t.Fatal(err)
		}
		if outcome, err := mergeClaudeMCP(path, hostedMCP); err != nil || outcome != c.want || readFile(t, path) != c.file {
			t.Errorf("%s: %+v %v\n%s", name, outcome, err, readFile(t, path))
		}
	}

	// A file that cannot be read as JSON is not replaced.
	for _, broken := range []string{`{"mcpServers": `, `{"mcpServers": []}`, `[1]`} {
		if err := os.WriteFile(path, []byte(broken), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := mergeClaudeMCP(path, hostedMCP); err == nil || readFile(t, path) != broken {
			t.Errorf("%s: %v", broken, err)
		}
	}
	// Nor is a link to another file.
	if runtime.GOOS != "windows" {
		target := filepath.Join(dir, "elsewhere.json")
		if err := os.WriteFile(target, []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "link", ".mcp.json")
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if _, err := mergeClaudeMCP(link, hostedMCP); err == nil || readFile(t, target) != `{}` {
			t.Fatalf("a link: %v", err)
		}
	}
}

// Codex's config.toml gets the server as a table of its own at the end, the
// rest of the file kept byte for byte; a server already there, in any form
// TOML writes it, is left as it is, and so is a file that declares
// mcp_servers in a form a table cannot be added to.
func TestMergeCodexMCPAddsATableOfItsOwn(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")

	outcome, err := mergeCodexMCP(path, hostedMCP)
	if err != nil || outcome.State != mcpAdded {
		t.Fatalf("a new file: %+v %v", outcome, err)
	}
	if want := codexMCPMark + "\n[mcp_servers.cxt]\nurl = \"https://mcp.cxthub.io/mcp\"\n"; readFile(t, path) != want {
		t.Fatalf("written:\n%s", readFile(t, path))
	}
	if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("a new file's mode: %v %v", info.Mode(), err)
	}
	before := readFile(t, path)
	if outcome, err := mergeCodexMCP(path, hostedMCP); err != nil || outcome != (mcpOutcome{State: mcpPresent, Name: "cxt"}) || readFile(t, path) != before {
		t.Fatalf("again: %+v %v", outcome, err)
	}

	existing := "model = \"o4\"\n# [mcp_servers.cxt] is only a comment\nnotes = \"\"\"\n[mcp_servers.cxt]\nurl = \"https://mcp.cxthub.io/mcp\"\n\"\"\"\n\n[mcp_servers.docs]\ncommand = \"docs-server\"\nenv = { TOKEN_FILE = \"~/.docs\" }\n\n[profiles.fast]\nmodel = \"o4-mini\""
	if err := os.WriteFile(path, []byte(existing), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if outcome, err := mergeCodexMCP(path, hostedMCP); err != nil || outcome.State != mcpAdded {
		t.Fatalf("beside other settings: %+v %v", outcome, err)
	}
	text := readFile(t, path)
	if want := existing + "\n\n" + codexMCPMark + "\n[mcp_servers.cxt]\nurl = \"https://mcp.cxthub.io/mcp\"\n"; text != want {
		t.Fatalf("written:\n%s", text)
	}
	if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o640) {
		t.Fatalf("the file's mode was not kept: %v %v", info.Mode(), err)
	}
	if servers, unedited := codexMCPServers(text); unedited || !reflect.DeepEqual(servers, map[string]string{"docs": "", "cxt": hostedMCP}) {
		t.Fatalf("read back: %v %v", servers, unedited)
	}

	for name, c := range map[string]struct {
		file string
		want mcpOutcome
	}{
		"cxt pointing elsewhere":                {"[mcp_servers.cxt]\nurl = \"https://other.example/mcp\"\n", mcpOutcome{State: mcpNamedElsewhere, URL: "https://other.example/mcp"}},
		"cxt running a command":                 {"[mcp_servers.cxt]\ncommand = \"cxt-mcp\"\n", mcpOutcome{State: mcpNamedElsewhere}},
		"a sub-table of cxt":                    {"[mcp_servers.cxt.env]\nA = \"1\"\n", mcpOutcome{State: mcpNamedElsewhere}},
		"cxt with a quoted name":                {"[ mcp_servers . \"cxt\" ] # a comment\nurl = 'https://other.example/mcp'\n", mcpOutcome{State: mcpNamedElsewhere, URL: "https://other.example/mcp"}},
		"cxt as dotted keys":                    {"mcp_servers.cxt.command = \"cxt-mcp\"\n", mcpOutcome{State: mcpNamedElsewhere}},
		"cxt as an inline table":                {"[mcp_servers]\ncxt = { url = 'https://other.example/mcp', enabled = true }\n", mcpOutcome{State: mcpNamedElsewhere, URL: "https://other.example/mcp"}},
		"the address under another name":        {"[mcp_servers.cxthub]\nurl = \"https://mcp.cxthub.io/mcp/\"\n", mcpOutcome{State: mcpPresent, Name: "cxthub"}},
		"the address as dotted keys":            {"mcp_servers.hub.url = \"https://mcp.cxthub.io/mcp\"\n", mcpOutcome{State: mcpPresent, Name: "hub"}},
		"the address in an inline table":        {"[mcp_servers]\nhub = { url = \"https://mcp.cxthub.io/mcp\" }\n", mcpOutcome{State: mcpPresent, Name: "hub"}},
		"mcp_servers as one inline table":       {"mcp_servers = { docs = { command = \"docs-server\" } }\n", mcpOutcome{State: mcpUnedited}},
		"mcp_servers as an array of tables":     {"[[mcp_servers]]\nname = \"docs\"\n", mcpOutcome{State: mcpUnedited}},
		"the address in a file cxt cannot edit": {"mcp_servers = { hub = { url = \"https://mcp.cxthub.io/mcp\" } }\n", mcpOutcome{State: mcpUnedited}},
	} {
		if err := os.WriteFile(path, []byte(c.file), 0o600); err != nil {
			t.Fatal(err)
		}
		if outcome, err := mergeCodexMCP(path, hostedMCP); err != nil || outcome != c.want || readFile(t, path) != c.file {
			t.Errorf("%s: %+v %v\n%s", name, outcome, err, readFile(t, path))
		}
	}
}

// Each outcome is one line with its mark; a failure is a missing step.
func TestSetupMCPLineSaysWhatWasDone(t *testing.T) {
	for name, c := range map[string]struct {
		outcome mcpOutcome
		err     error
		mark    string
		says    string
	}{
		"added":         {mcpOutcome{State: mcpAdded}, nil, setupDone, "CXTHub MCP server added for Codex (~/.codex/config.toml; sign in once: codex mcp login cxt)"},
		"present":       {mcpOutcome{State: mcpPresent, Name: "hub"}, nil, setupDone, `already there as "hub"`},
		"elsewhere":     {mcpOutcome{State: mcpNamedElsewhere, URL: "https://other.example/mcp"}, nil, setupToKnow, `another MCP server "cxt" (https://other.example/mcp) — left as it is`},
		"a command":     {mcpOutcome{State: mcpNamedElsewhere}, nil, setupToKnow, `another MCP server "cxt" — left as it is; the CXTHub MCP server is ` + hostedMCP},
		"unedited":      {mcpOutcome{State: mcpUnedited}, nil, setupToKnow, `add the CXTHub MCP server yourself: [mcp_servers.cxt] url = "` + hostedMCP + `"`},
		"a failed read": {mcpOutcome{}, errors.New("permission denied"), setupMissing, "(~/.codex/config.toml): permission denied"},
	} {
		mark, line := setupMCPLine("Codex", "~/.codex/config.toml", "sign in once: codex mcp login cxt", hostedMCP, c.outcome, c.err)
		if mark != c.mark || !strings.Contains(line, c.says) {
			t.Errorf("%s: %s %s", name, mark, line)
		}
	}
}
