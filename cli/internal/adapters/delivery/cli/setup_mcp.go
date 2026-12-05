// setup_mcp.go is the step of `cxt setup` that connects the agent tools to
// the CXTHub MCP server: Claude Code through the project's .mcp.json, which
// the team shares like .claude/settings.json, and Codex through
// ~/.codex/config.toml, which its app and CLI share like ~/.codex/hooks.json.
// The server is added under the name cxt. A file that already names a server
// of that address, or a server named cxt, is left as it is, and so is every
// other server and setting. Removing the server is removing the entry setup
// added, as for the agent hooks.

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
)

// cxtMCPServerName is the name setup gives the CXTHub MCP server.
const cxtMCPServerName = "cxt"

// mcpServerURL is the MCP server of the cxthub server a repository URL
// names. The hosted service serves it from its own host; a self-hosted server
// serves it beside its web app (the web's mcpServerUrl in
// frontend/web/src/urls.ts). Only an address that can be written into a
// tool's settings as it is gives one.
func mcpServerURL(repositoryURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(repositoryURL))
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return "", fmt.Errorf("the repository URL names no server")
	}
	if strings.EqualFold(parsed.Hostname(), "cxthub.io") {
		return "https://mcp.cxthub.io/mcp", nil
	}
	server := strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host) + "/mcp"
	if !plainMCPURL.MatchString(server) {
		return "", fmt.Errorf("the server address %q cannot be written into a tool's settings", parsed.Host)
	}
	return server, nil
}

// plainMCPURL is an address that needs no quoting in JSON or TOML.
var plainMCPURL = regexp.MustCompile(`^https?://[a-z0-9.\-\[\]:]+/mcp$`)

// sameMCPURL says whether two addresses name the same server.
func sameMCPURL(a, b string) bool {
	trim := func(s string) string { return strings.TrimRight(strings.TrimSpace(s), "/") }
	return a != "" && strings.EqualFold(trim(a), trim(b))
}

// mcpOutcome is what setup did with a tool's MCP settings.
type mcpOutcome struct {
	// State is mcpAdded, mcpPresent, mcpNamedElsewhere or mcpUnedited.
	State string
	// Name is the server that already has the address (mcpPresent); URL is
	// where the server named cxt points (mcpNamedElsewhere), empty when it
	// runs a command.
	Name, URL string
}

const (
	mcpAdded          = "added"
	mcpPresent        = "present"
	mcpNamedElsewhere = "named-elsewhere"
	mcpUnedited       = "unedited"
)

// readSettingsFile reads a tool's settings file; a file that does not exist
// is empty. A file that cannot be read as a regular file is an error, so it
// is never replaced.
func readSettingsFile(path string) ([]byte, bool, error) {
	data, err := providerfs.ReadRegularFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return data, err == nil, err
}

// mergeClaudeMCP adds the server to a Claude Code .mcp.json under the name
// cxt, as an HTTP server. Every other key and server of the file is kept.
func mergeClaudeMCP(path, serverURL string) (mcpOutcome, error) {
	data, exists, err := readSettingsFile(path)
	if err != nil {
		return mcpOutcome{}, err
	}
	root := map[string]json.RawMessage{}
	if exists && strings.TrimSpace(string(data)) != "" {
		if err := json.Unmarshal(data, &root); err != nil {
			return mcpOutcome{}, fmt.Errorf("%s parsing failed (manual verification required): %w", path, err)
		}
	}
	servers := map[string]json.RawMessage{}
	if raw, ok := root["mcpServers"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return mcpOutcome{}, fmt.Errorf("%s mcpServers parsing failed: %w", path, err)
		}
	}
	urlOf := func(raw json.RawMessage) string {
		var server struct {
			URL string `json:"url"`
		}
		_ = json.Unmarshal(raw, &server)
		return server.URL
	}
	for name, raw := range servers {
		if sameMCPURL(urlOf(raw), serverURL) {
			return mcpOutcome{State: mcpPresent, Name: name}, nil
		}
	}
	if raw, ok := servers[cxtMCPServerName]; ok {
		return mcpOutcome{State: mcpNamedElsewhere, URL: urlOf(raw)}, nil
	}
	server, _ := json.Marshal(map[string]string{"type": "http", "url": serverURL})
	servers[cxtMCPServerName] = server
	rawServers, _ := json.Marshal(servers)
	root["mcpServers"] = rawServers
	out, _ := json.MarshalIndent(root, "", "  ")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return mcpOutcome{}, err
	}
	if err := providerfs.WriteRegularFileAtomic(path, append(out, '\n'), 0o644); err != nil {
		return mcpOutcome{}, err
	}
	return mcpOutcome{State: mcpAdded}, nil
}

// codexMCPMark is the comment above the table setup adds to config.toml.
const codexMCPMark = "# Added by cxt setup: the CXTHub MCP server. Delete this table to remove it."

// mergeCodexMCP adds the server to Codex's config.toml as a table of its own,
// [mcp_servers.cxt], at the end of the file. The rest of the file is kept
// byte for byte. The file is read as text: a server is found by its table,
// its dotted keys or its inline table, and a file that declares mcp_servers
// as one inline table or as an array is not changed.
func mergeCodexMCP(path, serverURL string) (mcpOutcome, error) {
	data, exists, err := readSettingsFile(path)
	if err != nil {
		return mcpOutcome{}, err
	}
	text := string(data)
	servers, unedited := codexMCPServers(text)
	for name, address := range servers {
		if sameMCPURL(address, serverURL) {
			return mcpOutcome{State: mcpPresent, Name: name}, nil
		}
	}
	if address, ok := servers[cxtMCPServerName]; ok {
		return mcpOutcome{State: mcpNamedElsewhere, URL: address}, nil
	}
	if unedited {
		return mcpOutcome{State: mcpUnedited}, nil
	}
	var b strings.Builder
	b.WriteString(text)
	if text != "" && !strings.HasSuffix(text, "\n") {
		b.WriteString("\n")
	}
	if strings.TrimSpace(text) != "" {
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "%s\n[mcp_servers.%s]\nurl = %q\n", codexMCPMark, cxtMCPServerName, serverURL)
	perm := os.FileMode(0o600)
	if exists {
		if info, err := os.Stat(path); err == nil {
			perm = info.Mode().Perm()
		}
	}
	if err := providerfs.WriteRegularFileAtomic(path, []byte(b.String()), perm); err != nil {
		return mcpOutcome{}, err
	}
	return mcpOutcome{State: mcpAdded}, nil
}

// tomlTableHeader is a line that opens a table or an array of tables.
var tomlTableHeader = regexp.MustCompile(`^(\[\[?)\s*([A-Za-z0-9_\-."' ]+?)\s*\]\]?\s*(#.*)?$`)

// tomlInlineURL is the url key of an inline table.
var tomlInlineURL = regexp.MustCompile(`(?:^|[{,\s])url\s*=\s*("(?:[^"\\]|\\.)*"|'[^']*')`)

// codexMCPServers reads the MCP servers a config.toml names, with the url
// each has ("" when it has none, or it cannot be read), and whether the file
// declares mcp_servers in a form setup does not add a table to: one inline
// table or an array of tables.
func codexMCPServers(text string) (map[string]string, bool) {
	servers := map[string]string{}
	unedited := false
	var table []string
	open := "" // the quotes of a multi-line string that is open
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if open != "" {
			if strings.Count(line, open)%2 == 1 {
				open = ""
			}
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if match := tomlTableHeader.FindStringSubmatch(line); match != nil {
			table = tomlKeyPath(match[2])
			if len(table) >= 1 && table[0] == "mcp_servers" && match[1] == "[[" {
				unedited = true
			}
			if len(table) >= 2 && table[0] == "mcp_servers" {
				if _, ok := servers[table[1]]; !ok {
					servers[table[1]] = ""
				}
			}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		for _, quotes := range []string{`"""`, `'''`} {
			if strings.HasPrefix(value, quotes) && strings.Count(value, quotes) == 1 {
				open = quotes
			}
		}
		path := append(append([]string(nil), table...), tomlKeyPath(key)...)
		if len(path) == 0 || path[0] != "mcp_servers" {
			continue
		}
		switch len(path) {
		case 1:
			unedited = true
		case 2:
			address := ""
			if match := tomlInlineURL.FindStringSubmatch(value); match != nil {
				address = tomlString(match[1])
			}
			servers[path[1]] = address
		default:
			if _, ok := servers[path[1]]; !ok {
				servers[path[1]] = ""
			}
			if len(path) == 3 && path[2] == "url" {
				servers[path[1]] = tomlString(value)
			}
		}
	}
	return servers, unedited
}

// tomlKeyPath splits a TOML key on the dots outside its quotes, and takes the
// quotes and spaces off each part.
func tomlKeyPath(key string) []string {
	var parts []string
	var part strings.Builder
	quote := rune(0)
	flush := func() {
		parts = append(parts, strings.Trim(strings.TrimSpace(part.String()), `"'`))
		part.Reset()
	}
	for _, r := range key {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '.':
			flush()
			continue
		}
		part.WriteRune(r)
	}
	flush()
	return parts
}

// tomlString reads the string a TOML value begins with; a value that is not
// a one-line string reads as "".
func tomlString(value string) string {
	value = strings.TrimSpace(value)
	switch {
	case strings.HasPrefix(value, `'`):
		if end := strings.Index(value[1:], `'`); end >= 0 {
			return value[1 : 1+end]
		}
	case strings.HasPrefix(value, `"`):
		for index := 1; index < len(value); index++ {
			switch value[index] {
			case '\\':
				index++
			case '"':
				if text, err := strconv.Unquote(value[:index+1]); err == nil {
					return text
				}
				return ""
			}
		}
	}
	return ""
}

// setupMCPLine is what cxt setup says of a tool's MCP settings: the mark of
// the line and the line.
func setupMCPLine(tool, file, signIn, serverURL string, outcome mcpOutcome, err error) (string, string) {
	switch {
	case err != nil:
		return setupMissing, fmt.Sprintf("CXTHub MCP server for %s (%s): %v", tool, file, err)
	case outcome.State == mcpAdded:
		return setupDone, fmt.Sprintf("CXTHub MCP server added for %s (%s; %s)", tool, file, signIn)
	case outcome.State == mcpPresent:
		return setupDone, fmt.Sprintf("CXTHub MCP server for %s (%s — already there as %q)", tool, file, outcome.Name)
	case outcome.State == mcpNamedElsewhere && outcome.URL != "":
		return setupToKnow, fmt.Sprintf("%s names another MCP server %q (%s) — left as it is; the CXTHub MCP server is %s", file, cxtMCPServerName, outcome.URL, serverURL)
	case outcome.State == mcpNamedElsewhere:
		return setupToKnow, fmt.Sprintf("%s names another MCP server %q — left as it is; the CXTHub MCP server is %s", file, cxtMCPServerName, serverURL)
	default:
		return setupToKnow, fmt.Sprintf("%s declares mcp_servers in a form cxt setup does not change — add the CXTHub MCP server yourself: [mcp_servers.%s] url = %q", file, cxtMCPServerName, serverURL)
	}
}
