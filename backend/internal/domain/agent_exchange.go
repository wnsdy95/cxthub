package domain

import (
	"bytes"
	"encoding/json"
)

// The lists and rules in this file and in harness_text.go are shared with the
// CLI and the web through schemas/fixtures/harness-text-v1.json. Each copy
// has a parity test against that file, so change the file and every copy
// together. The web keeps the same list of agent tools in
// frontend/web/src/agentExchange.ts.

// agentExchangeTools are the canonical names of the tool calls that are what
// agents say to each other: a sub-agent asked for, a workflow started, a
// message sent, a report given back. A page of a conversation sends them in
// full, as it sends messages, so a reader sees the exchange without opening
// each call. Calls that only show an agent at work stay described.
var agentExchangeTools = map[string]struct{}{
	"unknown:Agent":               {},
	"unknown:Task":                {},
	"unknown:SendMessage":         {},
	"unknown:SubagentHandback":    {},
	"unknown:StructuredOutput":    {},
	"unknown:Workflow":            {},
	"unknown:collabAgentToolCall": {},
}

// AgentExchangeTool reports whether a tool call of this canonical name is an
// exchange between agents.
func AgentExchangeTool(toolName string) bool {
	_, ok := agentExchangeTools[toolName]
	return ok
}

// What a message of a conversation is, as a search hit names it: words of
// another agent, a notice the coding tool itself wrote, a summary of an
// earlier context (the one a provider wrote of the context it compacted, or
// the one cxt seeded a session with), or else the role of its speaker.
const (
	ConversationSpeakerAgent   = "agent"
	ConversationSpeakerNotice  = "notice"
	ConversationSpeakerSummary = "summary"
)

// ConversationSpeaker names who said a message: ConversationSpeakerNotice for
// what the coding tool wrote (a system or developer message, or one whose
// agent_author names the tool), ConversationSpeakerAgent for another agent's
// message, ConversationSpeakerSummary for a compaction summary or a summary
// cxt seeded, and otherwise the role. A user message that carries no agent
// mark is read by the shared text rules, the fallback for conversations
// converted before the marks were read. Both summaries are stored as user
// messages, and the search index does not keep their compact_summary flag,
// so a compaction summary is known by the line the provider writes above it
// (the shared opener prefixes), and a seed summary by the line cxt begins it
// with, as the range index knows it (seedSummaryPrefixes).
func ConversationSpeaker(role Role, agentMessage bool, author, text string) string {
	switch {
	case role == RoleSystem || role == RoleDeveloper:
		return ConversationSpeakerNotice
	case agentMessage && HarnessAuthor(author):
		return ConversationSpeakerNotice
	case agentMessage:
		return ConversationSpeakerAgent
	case role == RoleUser && HarnessText(text):
		return ConversationSpeakerNotice
	case role == RoleUser && (startsWithAny(leftTrimmedText(text), summaryOpenerPrefixes) || seedSummaryText(text)):
		return ConversationSpeakerSummary
	case role == RoleUser:
		if _, forwarded := ForwardedAgentMessage(text); forwarded {
			return ConversationSpeakerAgent
		}
	}
	return string(role)
}

// SubSessionSpeaker names who said a message of a Claude sub-session as
// ConversationSpeaker does, except that a user message neither a mark nor the
// text rules tell apart is the parent's: nobody types into a sub-agent, and a
// CLI that converted the conversation before it read the marks left the
// parent's request and messages as the user's. A compaction summary or a
// summary cxt seeded is not the parent's: it is named a summary, as in any
// other conversation. The web reads a sub-session's conversation by the same
// rule.
func SubSessionSpeaker(role Role, agentMessage bool, author, text string) string {
	if speaker := ConversationSpeaker(role, agentMessage, author, text); speaker != string(RoleUser) {
		return speaker
	}
	return ConversationSpeakerAgent
}

// CIREventAgentMarks reads the agent fields of a message event from the
// beginning of its canonical JSON. The canonical form sorts its keys, so
// agent_author and agent_message come before every other key, and a prefix
// of an event that is too large to read whole still holds them. It answers
// false for an event without them, and for bytes it cannot read that far.
func CIREventAgentMarks(prefix []byte) (agentMessage bool, author string) {
	decoder := json.NewDecoder(bytes.NewReader(prefix))
	if open, err := decoder.Token(); err != nil || open != json.Delim('{') {
		return false, ""
	}
	for {
		key, err := decoder.Token()
		if err != nil || (key != "agent_author" && key != "agent_message") {
			return false, ""
		}
		value, err := decoder.Token()
		if err != nil {
			return false, ""
		}
		if key == "agent_author" {
			author, _ = value.(string)
			continue
		}
		agentMessage, _ = value.(bool)
		return agentMessage, author
	}
}
