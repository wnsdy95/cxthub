package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"
)

// Codex keeps a thread's history in one of two ways, and the first line of the
// thread's file says which. "paginated": every message and every tool call is
// also written as an item, which Codex lists in its history database, and it
// is from there that cxt reads a thread. Without that word the thread stays
// "legacy" for good: Codex lists no item of it, not even of what is done after
// it was resumed, and records the commands nowhere as items.
//
// Checked with real programs: Codex 0.143 to 0.180 (see codexKeepsPages).

// codexKeepsPages reports whether the Codex used here keeps paginated threads.
// Codex 0.148 and later begin every thread so and create this database for
// them; 0.143 and 0.144 have no such database and refuse to open such a thread.
// A Codex that has not kept one yet is given the older form, which every
// version opens and of which cxt reads the file itself.
func codexKeepsPages(home string) bool {
	databases, err := filepath.Glob(filepath.Join(home, "thread_history_*.sqlite"))
	return err == nil && len(databases) > 0
}

// pagedCodexSession turns the older form of a session file, as the codec
// writes it, into a paginated one: every line is numbered, the messages are
// shown by items instead of the older display events, every tool call gets an
// item too, and the items stand in turns. What the model is given stays as it
// is, byte for byte.
//
// A turn is named after the session, because cxt knows a Codex record by its
// turn and item alone. The calls are written as calls of a tool, not as
// commands Codex ran: the commits they made belong to the session they were
// made in.
func pagedCodexSession(raw []byte, id string) ([]byte, error) {
	p := codexPager{id: id, calls: map[string]codexPagedCall{}}
	for number, line := range bytes.Split(raw, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var in codexPagedLine
		if err := json.Unmarshal(line, &in); err != nil {
			return nil, fmt.Errorf("line %d of the new Codex session: %w", number+1, err)
		}
		if err := p.add(in); err != nil {
			return nil, fmt.Errorf("line %d of the new Codex session: %w", number+1, err)
		}
	}
	if err := p.endTurn(); err != nil {
		return nil, err
	}
	return p.out.Bytes(), nil
}

type codexPagedLine struct {
	Timestamp string          `json:"timestamp"`
	Ordinal   int             `json:"ordinal"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexPagedCall struct {
	name, arguments string
}

type codexPager struct {
	id    string
	out   bytes.Buffer
	lines int
	turns int
	items int
	turn  string
	// at is the time of the line being written.
	at string
	// calls are those whose result was not met yet, in order.
	calls map[string]codexPagedCall
	order []string
}

func (p *codexPager) add(in codexPagedLine) error {
	p.at = in.Timestamp
	switch in.Type {
	case "session_meta":
		var meta map[string]json.RawMessage
		if err := json.Unmarshal(in.Payload, &meta); err != nil {
			return err
		}
		meta["history_mode"] = json.RawMessage(`"paginated"`)
		return p.write(in.Type, meta)
	case "event_msg":
		var event struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(in.Payload, &event); err != nil {
			return err
		}
		switch event.Type {
		case "user_message":
			if err := p.endTurn(); err != nil {
				return err
			}
			return p.item(p.itemID(), "UserMessage", map[string]any{"content": []any{map[string]any{"type": "text", "text": event.Message, "text_elements": []any{}}}})
		case "agent_message":
			return p.item(p.itemID(), "AgentMessage", map[string]any{"content": []any{map[string]any{"type": "Text", "text": event.Message}}})
		}
	case "response_item":
		if err := p.write(in.Type, in.Payload); err != nil {
			return err
		}
		return p.responseItem(in.Payload)
	}
	return p.write(in.Type, in.Payload)
}

func (p *codexPager) responseItem(payload json.RawMessage) error {
	var item struct {
		Type      string          `json:"type"`
		Name      string          `json:"name"`
		Arguments string          `json:"arguments"`
		CallID    string          `json:"call_id"`
		Output    json.RawMessage `json:"output"`
		Summary   []struct {
			Text string `json:"text"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(payload, &item); err != nil {
		return err
	}
	switch item.Type {
	case "function_call":
		if _, open := p.calls[item.CallID]; !open {
			p.order = append(p.order, item.CallID)
		}
		p.calls[item.CallID] = codexPagedCall{name: item.Name, arguments: item.Arguments}
	case "function_call_output":
		if _, open := p.calls[item.CallID]; open {
			return p.call(item.CallID, "completed", codexPagedOutput(item.Output))
		}
	case "reasoning":
		texts := []string{}
		for _, part := range item.Summary {
			if part.Text != "" {
				texts = append(texts, part.Text)
			}
		}
		if len(texts) > 0 {
			return p.item(p.itemID(), "Reasoning", map[string]any{"summary_text": texts, "raw_content": []any{}})
		}
	}
	return nil
}

// call writes the item of a call. Whether it succeeded is not known here, so
// nothing is said of it.
func (p *codexPager) call(id, status string, output any) error {
	call := p.calls[id]
	delete(p.calls, id)
	var arguments any
	if json.Unmarshal([]byte(call.arguments), &arguments) != nil {
		arguments = call.arguments
	}
	return p.item(id, "DynamicToolCall", map[string]any{"namespace": nil, "tool": call.name, "arguments": arguments,
		"status": status, "content_items": output, "success": nil, "error": nil, "duration": nil})
}

// codexPagedOutput gives a result as the texts it holds, and a short mark for
// what is not text.
func codexPagedOutput(raw json.RawMessage) []any {
	text := func(value string) any { return map[string]any{"type": "inputText", "text": value} }
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return []any{text(plain)}
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return []any{text(string(raw))}
	}
	out := make([]any, 0, len(blocks))
	for _, block := range blocks {
		if block.Text == "" && block.Type != "input_text" {
			block.Text = "[" + block.Type + "]"
		}
		out = append(out, text(block.Text))
	}
	return out
}

func (p *codexPager) itemID() string {
	p.items++
	return fmt.Sprintf("item-%d", p.items)
}

// item writes an item, in a turn of its own when none is open: a conversation
// that was cut may begin with the agent.
func (p *codexPager) item(id, kind string, fields map[string]any) error {
	at, err := time.Parse(time.RFC3339Nano, p.at)
	if err != nil {
		return fmt.Errorf("no time Codex reads: %w", err)
	}
	if p.turn == "" {
		p.turns++
		p.turn = fmt.Sprintf("%s-%d", p.id, p.turns)
		if err := p.write("event_msg", map[string]any{"type": "task_started", "turn_id": p.turn, "started_at": at.Unix(),
			"model_context_window": nil, "collaboration_mode_kind": "default"}); err != nil {
			return err
		}
	}
	fields["type"], fields["id"] = kind, id
	return p.write("event_msg", map[string]any{"type": "item_completed", "thread_id": p.id, "turn_id": p.turn, "item": fields, "completed_at_ms": at.UnixMilli()})
}

// endTurn closes the open turn. A call without a result is written as one
// that failed: nothing will come of it any more.
func (p *codexPager) endTurn() error {
	for _, id := range p.order {
		if _, open := p.calls[id]; open {
			if err := p.call(id, "failed", nil); err != nil {
				return err
			}
		}
	}
	p.order = nil
	if p.turn == "" {
		return nil
	}
	at, err := time.Parse(time.RFC3339Nano, p.at)
	if err != nil {
		return fmt.Errorf("no time Codex reads: %w", err)
	}
	turn := p.turn
	p.turn = ""
	return p.write("event_msg", map[string]any{"type": "task_complete", "turn_id": turn, "last_agent_message": nil, "completed_at": at.Unix()})
}

func (p *codexPager) write(kind string, payload any) error {
	encoder := json.NewEncoder(&p.out)
	encoder.SetEscapeHTML(false)
	body, isRaw := payload.(json.RawMessage)
	if !isRaw {
		var held bytes.Buffer
		inner := json.NewEncoder(&held)
		inner.SetEscapeHTML(false)
		if err := inner.Encode(payload); err != nil {
			return err
		}
		body = bytes.TrimSpace(held.Bytes())
	}
	err := encoder.Encode(codexPagedLine{Timestamp: p.at, Ordinal: p.lines, Type: kind, Payload: body})
	p.lines++
	return err
}
