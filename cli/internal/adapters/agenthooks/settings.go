package agenthooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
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

// UserSuffix marks the event of a user-level Claude Code entry
// (`--event Stop@user`), so that the hook knows it may step aside for the
// project's entry. It rides on the event, not on a flag of its own: a cxt
// older than this one rejects an unknown flag with exit status 2, which
// Claude Code reads as "block this prompt" and "do not stop", and takes an
// event it does not know as nothing to do, with exit status 0.
const UserSuffix = "@user"

// ParseEvent splits what --event carries into the event and whether the
// entry is the user-level one.
func ParseEvent(value string) (string, bool) {
	event, user := strings.CutSuffix(value, UserSuffix)
	return event, user
}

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
	if scope == ScopeUser {
		event += UserSuffix
	}
	return fmt.Sprintf("cxt hook --provider %s --event %s", provider, event)
}

// HooksVersion is the version of the hook entries cxt writes: their events,
// matchers, timeouts and commands. A change to any of them raises it, so that
// cxt update and the collector repair the entries an earlier version wrote.
const HooksVersion = 2

// hookTimeout is the time limit, in seconds, of every entry.
const hookTimeout = 10

// ProgramCommand is the hook command for the provider, event and scope that
// runs program, the absolute path of the installed cxt, and cxt from PATH
// when program is gone: a desktop app may start hooks without the PATH of
// a terminal. It still holds Command's text, so that every cxt, this one and
// earlier ones, finds and removes it. Without a program, and on Windows,
// it is Command.
func ProgramCommand(program, provider, event string, scope Scope) string {
	plain := Command(provider, event, scope)
	if program == "" || !filepath.IsAbs(program) || runtime.GOOS == "windows" || strings.ContainsAny(program, "\n\r") {
		return plain
	}
	quoted := "'" + strings.ReplaceAll(program, "'", `'"'"'`) + "'"
	return fmt.Sprintf("if [ -x %s ]; then exec %s%s; fi; exec %s", quoted, quoted, strings.TrimPrefix(plain, "cxt"), plain)
}

// IsCommand says whether command is one cxt wrote for the provider and
// scope.
func IsCommand(command, provider string, scope Scope) bool {
	if !strings.Contains(command, "cxt hook --provider "+provider+" ") {
		return false
	}
	return strings.Contains(command, UserSuffix) == (scope == ScopeUser)
}

// jsonValue encodes v without escaping <, > and &, as a person writes them.
func jsonValue(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// jsonList joins raw values into a JSON list as they are.
func jsonList(items []json.RawMessage) json.RawMessage {
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, item := range items {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(item)
	}
	buf.WriteByte(']')
	return buf.Bytes()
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
		buf.Write(jsonValue(key))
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

// ErrNotJSON is the error of a settings file that is not a JSON object cxt
// can read; cxt leaves such a file as it is.
var ErrNotJSON = errors.New("not JSON cxt can read")

// ErrChanged is the error of a settings file that changed while cxt was
// editing it, as when the tool wrote it at the same moment.
var ErrChanged = errors.New("the file changed while cxt was editing it; nothing was written, run the command again")

// settingsMax bounds what is read of a settings file.
const settingsMax = 4 << 20

// settingsFile is a settings file as read, and where it is written back.
type settingsFile struct {
	target string
	mode   os.FileMode
	read   os.FileInfo // nil when the file did not exist
	indent string
	root   *object
	hooks  *object
}

// inHome says whether path is one of the hook settings files in the home
// folder: ~/.claude/settings.json or ~/.codex/hooks.json. Dotfile managers
// make those, or their folders, symbolic links, and cxt follows them; a
// repository's file is never followed.
func inHome(path string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	clean := filepath.Clean(path)
	return clean == UserClaudeSettings(home) || clean == CodexHooks(home)
}

// settingsTarget is where the settings at path are read and written. A file
// in the home folder may be a symbolic link, or sit in a linked folder: it
// is then read and written where the links point. Any other file that is a
// symbolic link is refused.
func settingsTarget(path string, follow bool) (string, error) {
	if !follow {
		if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%s is a symbolic link; edit it by hand", path)
		}
		return path, nil
	}
	target := path
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		target = filepath.Join(dir, filepath.Base(path))
	}
	if info, err := os.Lstat(target); err == nil && info.Mode()&os.ModeSymlink != 0 {
		real, err := filepath.EvalSymlinks(target)
		if err != nil {
			return "", err
		}
		target = real
	}
	return target, nil
}

// readSettings reads the settings at path.
func readSettings(path string, follow bool) (*settingsFile, error) {
	target, err := settingsTarget(path, follow)
	if err != nil {
		return nil, err
	}
	file := &settingsFile{target: target, mode: 0o644, indent: "  "}
	var data []byte
	f, err := providerfs.OpenRegularFile(target)
	switch {
	case err == nil:
		defer f.Close()
		if file.read, err = f.Stat(); err != nil {
			return nil, err
		}
		if file.read.Size() > settingsMax {
			return nil, fmt.Errorf("%s is larger than %d bytes; nothing was changed", path, settingsMax)
		}
		if data, err = io.ReadAll(io.LimitReader(f, settingsMax+1)); err != nil {
			return nil, err
		}
		file.mode = file.read.Mode().Perm()
		file.indent = indentOf(data)
	case errors.Is(err, os.ErrNotExist):
	default:
		return nil, err
	}
	if file.root, err = parseObject(data); err != nil {
		return nil, fmt.Errorf("%s: %w (%v); nothing was changed, add the hooks by hand or fix the file", path, ErrNotJSON, err)
	}
	file.hooks = newObject()
	if raw, ok := file.root.vals["hooks"]; ok && string(bytes.TrimSpace(raw)) != "null" {
		if file.hooks, err = parseObject(raw); err != nil {
			return nil, fmt.Errorf("%s: \"hooks\" is %w: it is not a JSON object (%v); nothing was changed", path, ErrNotJSON, err)
		}
	}
	return file, nil
}

// indentOf is the indentation of the first indented line of data, which is
// one level deep in a settings file: two spaces when there is none.
func indentOf(data []byte) string {
	for _, line := range bytes.Split(data, []byte("\n"))[1:] {
		trimmed := bytes.TrimLeft(line, " \t")
		if len(trimmed) == 0 || len(trimmed) == len(line) {
			continue
		}
		return string(line[:len(line)-len(trimmed)])
	}
	return "  "
}

func (f *settingsFile) write() error {
	if len(f.hooks.keys) == 0 {
		f.root.remove("hooks")
	} else {
		f.root.set("hooks", f.hooks.marshal())
	}
	var out bytes.Buffer
	if err := json.Indent(&out, f.root.marshal(), "", f.indent); err != nil {
		return err
	}
	out.WriteByte('\n')
	if err := os.MkdirAll(filepath.Dir(f.target), 0o755); err != nil {
		return err
	}
	// The tool may have written the file since it was read: then it is
	// not replaced with what was read before.
	now, err := os.Lstat(f.target)
	switch {
	case f.read == nil && err == nil:
		return ErrChanged
	case f.read != nil && (err != nil || !os.SameFile(f.read, now) || now.Size() != f.read.Size() || !now.ModTime().Equal(f.read.ModTime())):
		return ErrChanged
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
	file, err := readSettings(path, inHome(path))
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
	file, err := readSettings(path, inHome(path))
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
		list = append(list, jsonValue(entry))
		file.hooks.set(event.Name, jsonList(list))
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
	file, err := readSettings(path, inHome(path))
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
				entry.set("hooks", jsonList(left))
				kept = append(kept, entry.marshal())
			}
		}
		if removed == before {
			continue
		}
		if len(kept) == 0 {
			file.hooks.remove(event)
		} else {
			file.hooks.set(event, jsonList(kept))
		}
	}
	if removed == 0 {
		return 0, nil
	}
	return removed, file.write()
}

// hookEntry is an entry as cxt writes it.
type hookEntry struct {
	Matcher string         `json:"matcher,omitempty"`
	Hooks   []hookTimedCmd `json:"hooks"`
}

type hookTimedCmd struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

// wantEntry is the entry this version writes for the event.
func wantEntry(program, provider string, event struct{ Name, Matcher string }, scope Scope) json.RawMessage {
	return jsonValue(hookEntry{Matcher: event.Matcher, Hooks: []hookTimedCmd{{"command", ProgramCommand(program, provider, event.Name, scope), hookTimeout}}})
}

// sameEntry says whether raw is the entry want, whatever its layout.
func sameEntry(raw, want json.RawMessage) bool {
	var a, b any
	if json.Unmarshal(raw, &a) != nil || json.Unmarshal(want, &b) != nil {
		return false
	}
	return bytes.Equal(jsonValue(a), jsonValue(b))
}

// Ensure makes the cxt entries for the provider and scope in the settings at
// path the ones this version writes, and touches nothing else of the file:
//
//   - an event without a cxt entry gets one, as Merge adds it;
//   - with rewrite, an event whose cxt entry is not this version's (another
//     matcher, timeout or command, or more than one cxt entry) gets this
//     version's in place of the first, and the cxt commands of an event cxt no
//     longer uses go. An entry that also holds someone else's command keeps
//     it and loses only cxt's.
//
// Without rewrite, an existing cxt entry is left as it is: Codex asks the
// person to approve a hook again once its command changes. program is the
// installed cxt the commands run (ProgramCommand); empty for a file the team
// shares. It reports whether the file changed.
func Ensure(path, provider string, scope Scope, program string, rewrite bool) (bool, error) {
	file, err := readSettings(path, inHome(path))
	if err != nil {
		return false, err
	}
	changed := false
	wanted := map[string]bool{}
	for _, event := range Events {
		wanted[event.Name] = true
		list, err := file.entries(event.Name)
		if err != nil {
			return false, fmt.Errorf("%s: %v; nothing was changed", path, err)
		}
		want := wantEntry(program, provider, event, scope)
		ours := 0
		current := false
		for _, raw := range list {
			if _, items, ok := entryItems(raw); ok {
				for _, item := range items {
					if itemIsCxt(item, provider, scope) {
						ours++
						current = sameEntry(raw, want)
						break
					}
				}
			}
		}
		switch {
		case ours == 0:
			list = append(list, want)
		case !rewrite || ours == 1 && current:
			continue
		default:
			list = replaceCxt(list, provider, scope, want)
		}
		file.hooks.set(event.Name, jsonList(list))
		changed = true
	}
	if rewrite {
		for _, event := range append([]string(nil), file.hooks.keys...) {
			if wanted[event] {
				continue
			}
			list, err := file.entries(event)
			if err != nil {
				continue
			}
			kept := replaceCxt(list, provider, scope, nil)
			if len(kept) == len(list) && !holdsCxt(list, provider, scope) {
				continue
			}
			if len(kept) == 0 {
				file.hooks.remove(event)
			} else {
				file.hooks.set(event, jsonList(kept))
			}
			changed = true
		}
	}
	if !changed {
		return false, nil
	}
	return true, file.write()
}

// holdsCxt says whether one of the entries holds a cxt command.
func holdsCxt(list []json.RawMessage, provider string, scope Scope) bool {
	for _, raw := range list {
		if _, items, ok := entryItems(raw); ok {
			for _, item := range items {
				if itemIsCxt(item, provider, scope) {
					return true
				}
			}
		}
	}
	return false
}

// replaceCxt takes the cxt commands out of the entries, drops an entry left
// with none, and puts want, when given, where the first cxt entry was.
func replaceCxt(list []json.RawMessage, provider string, scope Scope, want json.RawMessage) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(list)+1)
	placed := want == nil
	for _, raw := range list {
		entry, items, ok := entryItems(raw)
		if !ok {
			out = append(out, raw)
			continue
		}
		left := make([]json.RawMessage, 0, len(items))
		for _, item := range items {
			if !itemIsCxt(item, provider, scope) {
				left = append(left, item)
			}
		}
		if len(left) == len(items) {
			out = append(out, raw)
			continue
		}
		if !placed && len(left) == 0 {
			out = append(out, want)
			placed = true
			continue
		}
		if len(left) > 0 {
			entry.set("hooks", jsonList(left))
			out = append(out, entry.marshal())
		}
	}
	if !placed {
		out = append(out, want)
	}
	return out
}
