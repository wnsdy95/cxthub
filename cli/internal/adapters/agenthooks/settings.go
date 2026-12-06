package agenthooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
)

// Scope says which settings file a hook entry is written to.
type Scope int

const (
	// ScopeProject is a repository's .claude/settings.json, which the team
	// shares, and ~/.codex/hooks.json, where Codex has always had cxt's
	// hooks under the same command.
	ScopeProject Scope = iota
	// ScopeUser is ~/.claude/settings.json: Claude Code loads it in every
	// folder, so a session started above a repository runs it too.
	ScopeUser
)

// UserFlag is what the command of a user-level Claude Code entry carries,
// so that the hook knows it may step aside for the project's entry.
const UserFlag = "--scope user"

// Events are the events at which a tool runs `cxt hook`, with the matcher
// of each.
var Events = []struct{ Name, Matcher string }{
	{"SessionStart", "startup|resume"},
	{"UserPromptSubmit", ""},
	{"Stop", ""},
	{"SessionEnd", ""},
}

// Command is the hook command cxt writes for the provider, event and scope.
func Command(provider, event string, scope Scope) string {
	command := fmt.Sprintf("cxt hook --provider %s --event %s", provider, event)
	if scope == ScopeUser {
		command += " " + UserFlag
	}
	return command
}

// IsCommand says whether command is one cxt wrote for the provider and
// scope, by this version or an earlier one.
func IsCommand(command, provider string, scope Scope) bool {
	if !strings.Contains(command, "cxt hook --provider "+provider) {
		return false
	}
	return strings.Contains(command, UserFlag) == (scope == ScopeUser)
}

// object is a JSON object that keeps the order of its keys, so that a
// settings file keeps its layout of keys when cxt adds or removes its own.
type object struct {
	keys []string
	vals map[string]json.RawMessage
}

func newObject() *object { return &object{vals: map[string]json.RawMessage{}} }

func parseObject(data []byte) (*object, error) {
	out := newObject()
	if len(bytes.TrimSpace(data)) == 0 {
		return out, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("not a JSON object")
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok {
			return nil, errors.New("a key is not a string")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		out.set(key, raw)
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("text after the JSON object")
	}
	return out, nil
}

func (o *object) set(key string, raw json.RawMessage) {
	if _, ok := o.vals[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = raw
}

func (o *object) remove(key string) {
	if _, ok := o.vals[key]; !ok {
		return
	}
	delete(o.vals, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

func (o *object) marshal() json.RawMessage {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, key := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		name, _ := json.Marshal(key)
		buf.Write(name)
		buf.WriteByte(':')
		buf.Write(o.vals[key])
	}
	buf.WriteByte('}')
	return buf.Bytes()
}

// hookItem is one command of an entry.
type hookItem struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

// settingsFile is a settings file as read, and where it is written back.
type settingsFile struct {
	target string
	mode   os.FileMode
	root   *object
	hooks  *object
}

// readSettings reads the settings at path. A user-level file may be a
// symbolic link, as dotfile managers make: it is then read and written
// where the link points. A repository's file is never followed.
func readSettings(path string, scope Scope) (*settingsFile, error) {
	file := &settingsFile{target: path, mode: 0o644}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if scope != ScopeUser {
			return nil, fmt.Errorf("%s is a symbolic link; edit it by hand", path)
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
		file.target = real
	}
	data, err := providerfs.ReadRegularFile(file.target)
	switch {
	case err == nil:
		if info, err := os.Stat(file.target); err == nil {
			file.mode = info.Mode().Perm()
		}
	case errors.Is(err, os.ErrNotExist):
		data = nil
	default:
		return nil, err
	}
	if file.root, err = parseObject(data); err != nil {
		return nil, fmt.Errorf("%s is not JSON cxt can read (%v); nothing was changed, add the hooks by hand or fix the file", path, err)
	}
	file.hooks = newObject()
	if raw, ok := file.root.vals["hooks"]; ok && string(bytes.TrimSpace(raw)) != "null" {
		if file.hooks, err = parseObject(raw); err != nil {
			return nil, fmt.Errorf("%s: \"hooks\" is not a JSON object (%v); nothing was changed", path, err)
		}
	}
	return file, nil
}

func (f *settingsFile) write() error {
	if len(f.hooks.keys) == 0 {
		f.root.remove("hooks")
	} else {
		f.root.set("hooks", f.hooks.marshal())
	}
	var out bytes.Buffer
	if err := json.Indent(&out, f.root.marshal(), "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	if err := os.MkdirAll(filepath.Dir(f.target), 0o755); err != nil {
		return err
	}
	return providerfs.WriteRegularFileAtomic(f.target, out.Bytes(), f.mode)
}

// entries reads an event's list of entries; each is kept as an object.
func (f *settingsFile) entries(event string) ([]json.RawMessage, error) {
	raw, ok := f.hooks.vals[event]
	if !ok || string(bytes.TrimSpace(raw)) == "null" {
		return nil, nil
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("hooks.%s is not a list", event)
	}
	return list, nil
}

// entryCommands returns the commands of an entry, and its items as read.
func entryItems(raw json.RawMessage) (*object, []json.RawMessage, bool) {
	entry, err := parseObject(raw)
	if err != nil {
		return nil, nil, false
	}
	var items []json.RawMessage
	if json.Unmarshal(entry.vals["hooks"], &items) != nil {
		return entry, nil, false
	}
	return entry, items, true
}

func itemIsCxt(raw json.RawMessage, provider string, scope Scope) bool {
	var item hookItem
	return json.Unmarshal(raw, &item) == nil && item.Type == "command" && IsCommand(item.Command, provider, scope)
}

// Present returns the events whose entries in the settings at path hold a
// cxt command for the provider and scope. A missing file holds none.
func Present(path, provider string, scope Scope) (map[string]bool, error) {
	file, err := readSettings(path, scope)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, event := range file.hooks.keys {
		list, err := file.entries(event)
		if err != nil {
			continue
		}
		for _, raw := range list {
			if _, items, ok := entryItems(raw); ok {
				for _, item := range items {
					if itemIsCxt(item, provider, scope) {
						out[event] = true
					}
				}
			}
		}
	}
	return out, nil
}

// Merge adds, for each event that has none, an entry with the cxt command
// to the settings at path. Every other key, event, entry and hook of the
// file is kept, in its order. It reports whether the file changed; a file
// that is not a JSON object is left as it is and is an error.
func Merge(path, provider string, scope Scope) (bool, error) {
	file, err := readSettings(path, scope)
	if err != nil {
		return false, err
	}
	changed := false
	for _, event := range Events {
		list, err := file.entries(event.Name)
		if err != nil {
			return false, fmt.Errorf("%s: %v; nothing was changed", path, err)
		}
		exists := false
		for _, raw := range list {
			if _, items, ok := entryItems(raw); ok {
				for _, item := range items {
					exists = exists || itemIsCxt(item, provider, scope)
				}
			}
		}
		if exists {
			continue
		}
		entry := struct {
			Matcher string `json:"matcher,omitempty"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		}{Matcher: event.Matcher}
		entry.Hooks = append(entry.Hooks, struct {
			Type    string `json:"type"`
			Command string `json:"command"`
			Timeout int    `json:"timeout"`
		}{"command", Command(provider, event.Name, scope), 10})
		raw, _ := json.Marshal(entry)
		list = append(list, raw)
		rawList, _ := json.Marshal(list)
		file.hooks.set(event.Name, rawList)
		changed = true
	}
	if !changed {
		return false, nil
	}
	return true, file.write()
}

// Remove takes the cxt commands for the provider and scope out of the
// settings at path, and nothing else: an entry left without a command, an
// event left without an entry and a "hooks" left empty go too. It returns
// how many commands it removed; a missing file holds none.
func Remove(path, provider string, scope Scope) (int, error) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	file, err := readSettings(path, scope)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, event := range append([]string(nil), file.hooks.keys...) {
		list, err := file.entries(event)
		if err != nil {
			continue
		}
		kept := make([]json.RawMessage, 0, len(list))
		before := removed
		for _, raw := range list {
			entry, items, ok := entryItems(raw)
			if !ok {
				kept = append(kept, raw)
				continue
			}
			left := make([]json.RawMessage, 0, len(items))
			for _, item := range items {
				if itemIsCxt(item, provider, scope) {
					removed++
					continue
				}
				left = append(left, item)
			}
			switch {
			case len(left) == len(items):
				kept = append(kept, raw)
			case len(left) > 0:
				rawItems, _ := json.Marshal(left)
				entry.set("hooks", rawItems)
				kept = append(kept, entry.marshal())
			}
		}
		if removed == before {
			continue
		}
		if len(kept) == 0 {
			file.hooks.remove(event)
		} else {
			rawList, _ := json.Marshal(kept)
			file.hooks.set(event, rawList)
		}
	}
	if removed == 0 {
		return 0, nil
	}
	return removed, file.write()
}
