package sessionrecords

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/codec"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A session that cxt 0.5.0 continued in Codex, or that a later cxt wrote for a
// Codex that keeps no history database, is a "legacy" thread: Codex lists none
// of its items, and everything is in the session's file alone. cxt began that
// file itself, so its beginning is known, and what Codex adds to it holds every
// message, every call and every result. Such a file is read here.
//
// It is read whole or not at all. A kind of line or of record this cxt does
// not know could be part of the conversation, so it is an error, and the
// thread is reported as not read. Other legacy threads are left alone.

// errCodexNotOurs says that a session file is not one that cxt wrote as a
// legacy thread.
var errCodexNotOurs = errors.New("not a session file that cxt wrote")

// codexWriter is the originator cxt names itself by in a session file.
const codexWriter = "cxt"

// codexRolloutItem is one record of such a thread: what the report takes of it
// and what its conversation is made of.
type codexRolloutItem struct {
	item    domain.RecordedItem
	content codec.CodexItem
}

// codexRolloutPaths names the session files under a Codex home by thread.
func codexRolloutPaths(home string) map[string]string {
	paths := map[string]string{}
	found, err := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*.jsonl"))
	if err != nil {
		return paths
	}
	for _, path := range found {
		if id := providerfs.SessionIDFromPath(path); id != "" {
			paths[id] = path
		}
	}
	return paths
}

// addRollouts reads the threads of the batch that have no items because Codex
// keeps them in the older form, where cxt wrote them. It runs after the cache:
// the file is what tells whether such a thread changed.
func (r *CodexRecords) addRollouts(batch *domain.SessionRecordBatch) {
	var paths map[string]string
	for index := range batch.Sessions {
		session := &batch.Sessions[index]
		if len(session.Items) > 0 {
			continue
		}
		at := -1
		for position, unread := range batch.Unread {
			if unread.Reason == codexLegacyReason(session.ID) {
				at = position
			}
		}
		if at < 0 {
			continue
		}
		if paths == nil {
			paths = codexRolloutPaths(r.home)
		}
		items, err := readCodexRollout(paths[session.ID], session.ID)
		if errors.Is(err, errCodexNotOurs) {
			continue
		}
		unread := append([]domain.UnreadSessionRecord(nil), batch.Unread...)
		if err != nil {
			unread[at].Reason = "thread " + session.ID + ", which cxt continued from another session, was not read: " + err.Error()
			batch.Unread = unread
			continue
		}
		batch.Unread = append(unread[:at], unread[at+1:]...)
		if len(batch.Unread) == 0 {
			batch.Unread = nil
		}
		for _, item := range items {
			session.Items = append(session.Items, item.item)
		}
	}
}

// rolloutItems gives the content of such a thread by record, or nothing for
// any other thread.
func rolloutItems(home, id string) (map[string]codec.CodexItem, error) {
	read, err := readCodexRollout(codexRolloutPaths(home)[id], id)
	if errors.Is(err, errCodexNotOurs) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	items := make(map[string]codec.CodexItem, len(read))
	for _, each := range read {
		items[each.item.ID] = each.content
	}
	return items, nil
}

type codexRolloutCall struct {
	id, name, namespace string
	arguments           json.RawMessage
	at                  int64
}

type codexRollout struct {
	id    string
	turn  string
	cwd   string
	line  int
	at    int64
	used  bool
	items []codexRolloutItem
	calls []codexRolloutCall
}

// readCodexRollout reads the session file at path. The records of the copied
// part come first; the thread counts only once it was used, as an unused one
// holds nothing of its own. A last line that is still being written is left
// for the next read.
func readCodexRollout(path, id string) ([]codexRolloutItem, error) {
	if path == "" {
		return nil, errCodexNotOurs
	}
	file, err := providerfs.OpenRegularFile(path)
	if err != nil {
		return nil, fmt.Errorf("its session file could not be opened")
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 64<<10)
	read := codexRollout{id: id, turn: id + "-copied"}
	for {
		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("its session file could not be read")
		}
		read.line++
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if err := read.add(line); err != nil {
			return nil, err
		}
	}
	if !read.used {
		return nil, nil
	}
	return read.items, nil
}

func (r *codexRollout) add(line []byte) error {
	var in struct {
		Timestamp string          `json:"timestamp"`
		Type      string          `json:"type"`
		Payload   json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(line, &in); err != nil {
		return fmt.Errorf("line %d of its session file is not a record", r.line)
	}
	if at, err := time.Parse(time.RFC3339Nano, in.Timestamp); err == nil {
		r.at = at.UnixMilli()
	}
	if r.line == 1 || in.Type == "session_meta" {
		var meta struct {
			ID          string `json:"id"`
			Originator  string `json:"originator"`
			HistoryMode string `json:"history_mode"`
			Cwd         string `json:"cwd"`
		}
		if in.Type != "session_meta" || json.Unmarshal(in.Payload, &meta) != nil || meta.ID != r.id || meta.Originator != codexWriter ||
			(meta.HistoryMode != "" && meta.HistoryMode != "legacy") {
			return errCodexNotOurs
		}
		r.cwd = meta.Cwd
		return nil
	}
	switch in.Type {
	case "turn_context":
		var context struct {
			Cwd string `json:"cwd"`
		}
		if json.Unmarshal(in.Payload, &context) == nil && context.Cwd != "" {
			r.cwd = context.Cwd
		}
	case "world_state", "token_usage_record", "dynamic_tools_updated", "compacted":
		// The state of the program, and what the model is given in place of
		// the conversation so far, which stands before it.
	case "event_msg":
		return r.event(in.Payload)
	case "response_item":
		return r.response(in.Payload)
	default:
		return fmt.Errorf("its session file holds a kind of record this cxt does not know (%s)", codexKindName(in.Type))
	}
	return nil
}

var codexKind = regexp.MustCompile(`^[a-z_]{1,48}$`)

// codexKindName names a kind in a message; anything that is no name is not
// repeated.
func codexKindName(kind string) string {
	if codexKind.MatchString(kind) {
		return kind
	}
	return "without a readable name"
}

func (r *codexRollout) event(payload json.RawMessage) error {
	var event struct {
		Type        string            `json:"type"`
		TurnID      string            `json:"turn_id"`
		Message     string            `json:"message"`
		Images      []json.RawMessage `json:"images"`
		LocalImages []string          `json:"local_images"`
		Item        struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"item"`
	}
	if err := json.Unmarshal(payload, &event); err != nil {
		return fmt.Errorf("line %d of its session file is not a record this cxt reads", r.line)
	}
	switch event.Type {
	case "task_started", "turn_started":
		r.flush()
		if event.TurnID == "" {
			return fmt.Errorf("line %d of its session file begins a turn without a name", r.line)
		}
		r.turn, r.used = event.TurnID, true
	case "task_complete", "turn_complete", "turn_aborted":
		r.flush()
	case "user_message":
		if !r.used && codexCopiedNotice(event.Message) {
			r.keep(r.lineID(), map[string]any{"type": "hookPrompt", "fragments": []any{map[string]any{"text": event.Message}}}, r.at, nil)
			return nil
		}
		content := []any{map[string]any{"type": "text", "text": event.Message}}
		for range event.Images {
			content = append(content, map[string]any{"type": "image"})
		}
		for _, path := range event.LocalImages {
			content = append(content, map[string]any{"type": "localImage", "path": path})
		}
		r.keep(r.lineID(), map[string]any{"type": "userMessage", "content": content}, r.at, nil)
	case "agent_message":
		r.keep(r.lineID(), map[string]any{"type": "agentMessage", "text": event.Message}, r.at, nil)
	case "item_completed":
		// In the older form only a plan is kept so.
		if event.Item.Type != "Plan" {
			return fmt.Errorf("its session file holds an item this cxt does not know there")
		}
		r.keep(r.lineID(), map[string]any{"type": "plan", "text": event.Item.Text}, r.at, nil)
	}
	// Every other event repeats a call that has its own record, or tells of
	// the program.
	return nil
}

// codexCopiedNotice reports whether a message of the copied part is one the
// other tool or another agent wrote: cxt 0.5.0 copied those as if the person
// had typed them.
func codexCopiedNotice(text string) bool {
	_, forwarded := domain.ForwardedAgentMessage(text)
	return forwarded || domain.HarnessText(text)
}

func (r *codexRollout) response(payload json.RawMessage) error {
	var item struct {
		Type      string          `json:"type"`
		Name      string          `json:"name"`
		Namespace string          `json:"namespace"`
		ID        string          `json:"id"`
		CallID    string          `json:"call_id"`
		Arguments json.RawMessage `json:"arguments"`
		Input     json.RawMessage `json:"input"`
		Action    json.RawMessage `json:"action"`
		Output    json.RawMessage `json:"output"`
		Summary   []struct {
			Text string `json:"text"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(payload, &item); err != nil {
		return fmt.Errorf("line %d of its session file is not a record this cxt reads", r.line)
	}
	open := func(name string, arguments json.RawMessage) {
		id := item.CallID
		if id == "" {
			id = r.lineID()
		}
		r.calls = append(r.calls, codexRolloutCall{id: id, name: name, namespace: item.Namespace, arguments: arguments, at: r.at})
	}
	switch item.Type {
	case "message", "ghost_snapshot", "compaction", "context_compaction":
		// What was said stands in the display events; a message without one
		// is context Codex wrote.
	case "reasoning":
		var texts []string
		for _, part := range item.Summary {
			if part.Text != "" {
				texts = append(texts, part.Text)
			}
		}
		if len(texts) > 0 {
			r.keep(r.lineID(), map[string]any{"type": "reasoning", "summary": texts}, r.at, nil)
		}
	case "function_call":
		open(item.Name, item.Arguments)
	case "custom_tool_call":
		open(item.Name, item.Input)
	case "local_shell_call":
		open("local_shell", item.Action)
	case "function_call_output", "custom_tool_call_output":
		r.result(item.CallID, item.Output)
	case "web_search_call":
		var action struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(item.Action, &action)
		r.keep(r.lineID(), map[string]any{"type": "webSearch", "query": action.Query, "action": item.Action}, r.at, nil)
	default:
		return fmt.Errorf("its session file holds a kind of record this cxt does not know (%s)", codexKindName(item.Type))
	}
	return nil
}

func (r *codexRollout) lineID() string { return "line-" + strconv.Itoa(r.line) }

func (r *codexRollout) keep(id string, body map[string]any, at int64, command *domain.RecordedCommand) {
	body["id"] = id
	raw, err := json.Marshal(body)
	if err != nil {
		return // made of strings and JSON that was read
	}
	record := domain.RecordedItem{ID: r.turn + "/" + id, Turn: r.turn, AtMs: at}
	if command != nil {
		record.Commands, record.Folder = []domain.RecordedCommand{*command}, command.Folder
	}
	r.items = append(r.items, codexRolloutItem{item: record, content: codec.CodexItem{TurnID: r.turn, CreatedAtMs: at, JSON: raw}})
}

// flush keeps the calls that got no result before their turn ended.
func (r *codexRollout) flush() {
	for _, call := range r.calls {
		r.call(call, nil)
	}
	r.calls = nil
}

func (r *codexRollout) result(id string, output json.RawMessage) {
	for index, call := range r.calls {
		if call.id == id {
			r.calls = append(r.calls[:index:index], r.calls[index+1:]...)
			r.call(call, output)
			return
		}
	}
}

// codexShellTools are the tools whose result is what a command printed.
var codexShellTools = map[string]bool{"exec_command": true, "write_stdin": true, "shell": true, "shell_command": true, "local_shell": true, "container.exec": true}

// call keeps a call with its result. A command that ran since the session was
// continued is a command of this session. One in the copied part is not: it
// ran, and committed, in the session it was copied from.
func (r *codexRollout) call(call codexRolloutCall, output json.RawMessage) {
	arguments := codexCallArguments(call.arguments)
	status := "completed"
	if output == nil {
		status = "failed"
	}
	if !r.used || !codexShellTools[call.name] {
		body := map[string]any{"type": "dynamicToolCall", "tool": call.name, "arguments": arguments, "status": status}
		if call.namespace != "" {
			body["namespace"] = call.namespace
		}
		if output != nil {
			body["contentItems"] = output
		}
		r.keep(call.id, body, r.at, nil)
		return
	}
	fields, _ := arguments.(map[string]any)
	folder := r.cwd
	for _, name := range []string{"workdir", "working_directory"} {
		if value, _ := fields[name].(string); value != "" {
			if folder = value; !filepath.IsAbs(value) {
				folder = filepath.Join(r.cwd, value)
			}
		}
	}
	printed, exit := codexPrinted(output)
	key := platform.FolderKey(folder)
	command := domain.RecordedCommand{StartedMs: call.at, EndedMs: r.at, Folder: key, Tokens: domain.CommitNumberTokens(printed)}
	body := map[string]any{"type": "commandExecution", "command": codexCommandText(call.name, fields, arguments), "status": status}
	if output != nil {
		body["aggregatedOutput"] = printed
	}
	if exit != nil {
		body["exitCode"] = *exit
	}
	r.keep(call.id, body, r.at, &command)
}

// codexCallArguments reads the arguments of a call: an object, or a text that
// holds one, or a text that is itself the input.
func codexCallArguments(raw json.RawMessage) any {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	if text, ok := value.(string); ok {
		var inner map[string]any
		if json.Unmarshal([]byte(text), &inner) == nil {
			return inner
		}
	}
	return value
}

func codexCommandText(tool string, fields map[string]any, arguments any) string {
	for _, name := range []string{"cmd", "command"} {
		switch value := fields[name].(type) {
		case string:
			return value
		case []any:
			var words []string
			for _, word := range value {
				words = append(words, fmt.Sprint(word))
			}
			return strings.Join(words, " ")
		}
	}
	raw, err := json.Marshal(arguments)
	if err != nil {
		return tool
	}
	return tool + " " + string(raw)
}

var codexExitLine = regexp.MustCompile(`(?m)^(?:Process exited with code|Exit code:) (-?\d+)$`)

// codexPrinted gives what a command printed and its exit code, without the
// lines Codex puts before it.
func codexPrinted(output json.RawMessage) (string, *int) {
	var text string
	if json.Unmarshal(output, &text) != nil {
		return string(output), nil
	}
	var wrapped struct {
		Output   *string `json:"output"`
		Metadata struct {
			ExitCode *int `json:"exit_code"`
		} `json:"metadata"`
	}
	if json.Unmarshal([]byte(text), &wrapped) == nil && wrapped.Output != nil {
		return *wrapped.Output, wrapped.Metadata.ExitCode
	}
	head, printed, found := strings.Cut(text, "\nOutput:\n")
	if !found {
		return text, nil
	}
	if match := codexExitLine.FindStringSubmatch(head); match != nil {
		if code, err := strconv.Atoi(match[1]); err == nil {
			return printed, &code
		}
	}
	return printed, nil
}
