package domain

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

// ToolUse is an MCP server or a skill by the name the conversation holds, and
// how many tool calls named it.
type ToolUse struct {
	Name  string `json:"name"`
	Calls int    `json:"calls"`
}

// ToolsUsed is which MCP servers and which skills a stretch of a conversation
// called, the most called first. Next is the event the count goes on at, or
// -1 when all that was asked for is counted.
//
// The names are as private as the conversation: they are answered to those
// who may read it, and never logged.
type ToolsUsed struct {
	MCP    []ToolUse `json:"mcp"`
	Skills []ToolUse `json:"skills"`
	Next   int       `json:"next"`
}

// ToolUseCount counts the MCP servers and the skills events called.
type ToolUseCount struct{ mcp, skills map[string]int }

// NewToolUseCount returns a count of nothing.
func NewToolUseCount() *ToolUseCount {
	return &ToolUseCount{mcp: map[string]int{}, skills: map[string]int{}}
}

// Add counts one event by its stored JSON. An event that is no call of an MCP
// tool or a skill counts for nothing.
func (count *ToolUseCount) Add(raw []byte) error {
	// Most of a conversation is messages and results, which need no parsing.
	if !bytes.Contains(raw, []byte(`"`+string(EventToolCall)+`"`)) {
		return nil
	}
	var call struct {
		Kind     EventKind       `json:"kind"`
		ToolName string          `json:"tool_name"`
		Input    json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(raw, &call); err != nil {
		return err
	}
	if call.Kind != EventToolCall {
		return nil
	}
	if tool, isMCP := strings.CutPrefix(call.ToolName, "mcp:"); isMCP {
		server, _, found := strings.Cut(tool, ":")
		if !found {
			// Codex can record a tool by its namespace, mcp__<server>, and its
			// name, which are joined by a dot.
			server, _, _ = strings.Cut(tool, ".")
		}
		if server != "" {
			count.mcp[server]++
		}
	} else if call.ToolName == "unknown:Skill" {
		var input map[string]any
		_ = json.Unmarshal(call.Input, &input)
		// Claude Code named the field `command` before it named it `skill`.
		skill, _ := input["skill"].(string)
		if skill == "" {
			skill, _ = input["command"].(string)
		}
		if skill = strings.TrimPrefix(strings.TrimSpace(skill), "/"); skill != "" {
			count.skills[skill]++
		}
	}
	return nil
}

// Used is what was counted. Next is -1.
func (count *ToolUseCount) Used() ToolsUsed {
	return ToolsUsed{MCP: sortedToolUse(count.mcp), Skills: sortedToolUse(count.skills), Next: -1}
}

func sortedToolUse(calls map[string]int) []ToolUse {
	used := make([]ToolUse, 0, len(calls))
	for name, count := range calls {
		used = append(used, ToolUse{Name: name, Calls: count})
	}
	sort.Slice(used, func(a, b int) bool {
		if used[a].Calls != used[b].Calls {
			return used[a].Calls > used[b].Calls
		}
		return used[a].Name < used[b].Name
	})
	return used
}
