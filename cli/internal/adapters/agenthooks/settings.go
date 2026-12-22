package agenthooks

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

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

// IsCommand says whether command mentions a cxt hook command for the
// provider and scope: an entry that holds it runs cxt's hook, so nothing is
// added beside it. The scope is read from the --event value itself, so that
// "@user" elsewhere, as in the program's path, says nothing. Only a command
// cxt owns (Owned) is ever rewritten or removed.
func IsCommand(command, provider string, scope Scope) bool {
	if !strings.Contains(command, "cxt hook --provider "+provider+" ") {
		return false
	}
	return userEvent.MatchString(command) == (scope == ScopeUser)
}

// userEvent is an --event value of a user-level entry.
var userEvent = regexp.MustCompile(`--event \S+@user(\s|;|$)`)

// Owned returns the event of command when it is exactly a command cxt
// writes for the provider and scope (Command, or ProgramCommand for some
// program), and the program it names, if any.
func Owned(command, provider string, scope Scope) (event, program string, ok bool) {
	plain := "cxt hook --provider " + provider + " --event "
	if rest, found := strings.CutPrefix(command, plain); found {
		if event, ok := eventOf(rest, scope); ok && command == Command(provider, event, scope) {
			return event, "", true
		}
		return "", "", false
	}
	at := strings.LastIndex(command, "; exec "+plain)
	if at < 0 || !strings.HasPrefix(command, "if [ -x '") {
		return "", "", false
	}
	event, ok = eventOf(command[at+len("; exec "+plain):], scope)
	if !ok {
		return "", "", false
	}
	program, ok = shellUnquote(strings.TrimPrefix(command, "if [ -x ")[:max(0, strings.Index(strings.TrimPrefix(command, "if [ -x "), " ]; then exec "))])
	if !ok || command != ProgramCommand(program, provider, event, scope) {
		return "", "", false
	}
	return event, program, true
}

// eventOf reads an event name, with the scope's suffix, that is the whole
// of value.
func eventOf(value string, scope Scope) (string, bool) {
	event, user := ParseEvent(value)
	if event == "" || strings.ContainsAny(event, " \t;'\"") || user != (scope == ScopeUser) {
		return "", false
	}
	return event, true
}

// shellUnquote reads one single-quoted shell word as ProgramCommand writes it.
func shellUnquote(word string) (string, bool) {
	if len(word) < 2 || word[0] != '\'' || word[len(word)-1] != '\'' {
		return "", false
	}
	return strings.ReplaceAll(word[1:len(word)-1], `'"'"'`, "'"), true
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

// errEndsEarly is what is said of a file that was cut off. Go names it in
// several ways, which differ from one version to the next.
var errEndsEarly = errors.New("the file ends too early")

func endsEarly(err error) bool {
	var syntax *json.SyntaxError
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.As(err, &syntax) && syntax.Error() == "unexpected end of JSON input"
}

func parseObject(data []byte) (*object, error) {
	out, err := readObject(data)
	if endsEarly(err) {
		return nil, errEndsEarly
	}
	return out, err
}

func readObject(data []byte) (*object, error) {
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
		if data, err = settingsText(data); err != nil {
			return nil, fmt.Errorf("%s %v; nothing was changed, save it as UTF-8 and run the command again", path, err)
		}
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

// settingsText is the text of a settings file as an editor saved it.
// Windows editors save UTF-8 with a byte order mark, and Windows PowerShell
// 5 writes UTF-16 with one (`>`, Out-File): both are read, and the file is
// written back as UTF-8 without a mark, which every tool reads. UTF-16
// without a mark cannot be told from other bytes for sure and is refused,
// said so, rather than said not to be JSON.
func settingsText(data []byte) ([]byte, error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		return data[3:], nil
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}), bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		var order binary.ByteOrder = binary.LittleEndian
		if data[0] == 0xFE {
			order = binary.BigEndian
		}
		body := data[2:]
		if len(body)%2 != 0 {
			return nil, errors.New("is not valid UTF-16 (it has an odd number of bytes)")
		}
		units := make([]uint16, len(body)/2)
		for i := range units {
			units[i] = order.Uint16(body[2*i:])
		}
		text := string(utf16.Decode(units))
		if strings.ContainsRune(text, utf8.RuneError) {
			return nil, errors.New("is not valid UTF-16")
		}
		return []byte(text), nil
	case bytes.IndexByte(data, 0) >= 0:
		return nil, errors.New("is not UTF-8 text (it holds NUL characters: UTF-16 without a byte order mark?)")
	}
	return data, nil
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

// itemOwned says whether an item is exactly a command cxt writes.
func itemOwned(raw json.RawMessage, provider string, scope Scope) bool {
	var item hookItem
	if json.Unmarshal(raw, &item) != nil || item.Type != "command" {
		return false
	}
	_, _, ok := Owned(item.Command, provider, scope)
	return ok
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
				if itemOwned(item, provider, scope) {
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

// RetiredEvents are events an earlier cxt wrote entries for and this one
// no longer uses; Ensure removes cxt's own commands under them. A cxt
// command under any other event this version does not know is left alone:
// a newer cxt may have written it.
var RetiredEvents = []string{}

// EnsureMode says what Ensure may do.
type EnsureMode int

const (
	// RepairOnly repairs cxt's own entries in events that already hold
	// one, and adds nothing: cxt update and the collector.
	RepairOnly EnsureMode = iota
	// AddMissing adds an entry to each event that holds none, and leaves
	// every existing one as it is: Codex, which asks for a changed hook to
	// be approved again.
	AddMissing
	// AddAndRepair does both: cxt setup and cxt hooks install --user for
	// Claude Code.
	AddAndRepair
)

// EnsureResult counts what Ensure changed.
type EnsureResult struct {
	Added, Repaired, Removed int
}

// Changed says whether the file changed.
func (r EnsureResult) Changed() bool { return r.Added+r.Repaired+r.Removed > 0 }

// wantEntry is the entry this version writes for the event.
func wantEntry(program, provider string, event struct{ Name, Matcher string }, scope Scope) json.RawMessage {
	return jsonValue(hookEntry{Matcher: event.Matcher, Hooks: []hookTimedCmd{{"command", ProgramCommand(program, provider, event.Name, scope), hookTimeout}}})
}

// executable says whether program is a file this computer can run.
func executable(program string) bool {
	info, err := os.Stat(program)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode().Perm()&0o111 != 0
}

// entryState is what Ensure makes of an entry that holds only one command
// cxt owns: current, stale (a shape an earlier version wrote, or a program
// that is gone from this computer) or unknown (left alone: a person or a
// newer cxt made it).
type entryState int

const (
	entryUnknown entryState = iota
	entryCurrent
	entryStale
)

func classify(raw json.RawMessage, provider string, event struct{ Name, Matcher string }, scope Scope) entryState {
	var entry struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Type    string `json:"type"`
			Command string `json:"command"`
			Timeout int    `json:"timeout"`
		} `json:"hooks"`
	}
	var keys map[string]json.RawMessage
	if json.Unmarshal(raw, &entry) != nil || json.Unmarshal(raw, &keys) != nil || len(entry.Hooks) != 1 {
		return entryUnknown
	}
	for key := range keys {
		if key != "matcher" && key != "hooks" {
			return entryUnknown
		}
	}
	item := entry.Hooks[0]
	owned, program, ok := Owned(item.Command, provider, scope)
	if !ok || owned != event.Name || item.Type != "command" || item.Timeout != hookTimeout || entry.Matcher != event.Matcher {
		// Every shape cxt has written (HooksVersion 1: the plain command,
		// timeout 10, these matchers) is the current one with another
		// command; anything else is not cxt's to change.
		return entryUnknown
	}
	if program != "" && !executable(program) {
		return entryStale
	}
	return entryCurrent
}

// Ensure keeps cxt's entries for the provider and scope in the settings at
// path, and touches nothing else of the file. Depending on mode:
//
//   - an event that holds no cxt command gets this version's entry
//     (AddMissing, AddAndRepair);
//   - an entry of cxt's own that names a program no longer on this computer
//     gets this version's (RepairOnly, AddAndRepair). The plain command and
//     a program that is still here are current: a settings file a dotfile
//     manager shares between computers is not rewritten back and forth;
//   - a second identical cxt entry for an event goes, and so do cxt's own
//     commands under RetiredEvents.
//
// Only a command that is exactly one cxt writes is ever rewritten or
// removed, and only in an entry of the shape cxt writes; a command that only
// mentions cxt counts as present, so nothing is added beside it. program is
// the installed cxt new entries run (ProgramCommand); empty for a file the
// team shares, and ignored for a file reached through a symbolic link.
func Ensure(path, provider string, scope Scope, program string, mode EnsureMode) (EnsureResult, error) {
	var result EnsureResult
	follow := inHome(path)
	file, err := readSettings(path, follow)
	if err != nil {
		return result, err
	}
	if filepath.Clean(file.target) != filepath.Clean(path) {
		program = ""
	}
	repair := mode != AddMissing
	for _, event := range Events {
		list, err := file.entries(event.Name)
		if err != nil {
			return EnsureResult{}, fmt.Errorf("%s: %v; nothing was changed", path, err)
		}
		want := wantEntry(program, provider, event, scope)
		if !holdsCxt(list, provider, scope) {
			if mode == RepairOnly {
				continue
			}
			file.hooks.set(event.Name, jsonList(append(list, want)))
			result.Added++
			continue
		}
		if !repair {
			continue
		}
		changed := false
		out := make([]json.RawMessage, 0, len(list))
		var kept []json.RawMessage
		for _, raw := range list {
			switch classify(raw, provider, event, scope) {
			case entryStale:
				raw = want
				result.Repaired++
				changed = true
			case entryCurrent:
			default:
				out = append(out, raw)
				continue
			}
			duplicate := false
			for _, earlier := range kept {
				duplicate = duplicate || sameEntry(earlier, raw)
			}
			if duplicate {
				result.Removed++
				changed = true
				continue
			}
			kept = append(kept, raw)
			out = append(out, raw)
		}
		if changed {
			file.hooks.set(event.Name, jsonList(out))
		}
	}
	if repair {
		for _, event := range RetiredEvents {
			list, err := file.entries(event)
			if err != nil || len(list) == 0 {
				continue
			}
			kept, removed := withoutOwned(list, provider, scope)
			if removed == 0 {
				continue
			}
			result.Removed += removed
			if len(kept) == 0 {
				file.hooks.remove(event)
			} else {
				file.hooks.set(event, jsonList(kept))
			}
		}
	}
	if !result.Changed() {
		return result, nil
	}
	return result, file.write()
}

// sameEntry says whether two entries are the same, whatever their layout.
func sameEntry(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return bytes.Equal(jsonValue(x), jsonValue(y))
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

// withoutOwned takes the commands cxt owns out of the entries and drops an
// entry left with none.
func withoutOwned(list []json.RawMessage, provider string, scope Scope) ([]json.RawMessage, int) {
	out := make([]json.RawMessage, 0, len(list))
	removed := 0
	for _, raw := range list {
		entry, items, ok := entryItems(raw)
		if !ok {
			out = append(out, raw)
			continue
		}
		left := make([]json.RawMessage, 0, len(items))
		for _, item := range items {
			if itemOwned(item, provider, scope) {
				removed++
			} else {
				left = append(left, item)
			}
		}
		switch {
		case len(left) == len(items):
			out = append(out, raw)
		case len(left) > 0:
			entry.set("hooks", jsonList(left))
			out = append(out, entry.marshal())
		}
	}
	return out, removed
}
