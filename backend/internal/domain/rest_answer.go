package domain

import (
	"encoding/json"
	"strings"
)

// answerSearchEvents is how far back from the end an answer is looked for.
const answerSearchEvents = 200

// AnswerSearch looks for the agent's last answer in a conversation that is
// read from its end backwards: the last thing the agent wrote before its
// person, or what started the agent, spoke again or the conversation ended.
// What it wrote before it went on with a tool is none. Summaries of the
// earlier conversation are not to be given to it.
type AnswerSearch struct {
	working bool
	looked  int
}

// Look takes the next event further back, as its JSON; item is its place in
// the index of its document. It is done when it has the answer, or when none
// is near enough.
func (a *AnswerSearch) Look(raw []byte, item DocEventIndex) (answer string, done bool, err error) {
	if HashContent(raw) != item.Hash {
		return "", true, ErrIntegrity
	}
	if a.looked++; a.looked > answerSearchEvents {
		return "", true, nil
	}
	kind := docRangeJSONField(raw, "kind")
	if docRangeJSONTextEquals(kind, string(EventToolCall)) || docRangeJSONTextEquals(kind, string(EventToolResult)) {
		a.working = true
		return "", false, nil
	}
	if !docRangeJSONTextEquals(kind, string(EventMessage)) {
		return "", false, nil
	}
	var message struct {
		Role         Role           `json:"role"`
		Blocks       []ContentBlock `json:"blocks"`
		AgentMessage bool           `json:"agent_message"`
	}
	if err := json.Unmarshal(raw, &message); err != nil {
		return "", true, err
	}
	switch {
	case message.Role == RoleUser:
		a.working = false
	case message.Role == RoleAssistant && !message.AgentMessage && !a.working:
		texts := make([]string, 0, len(message.Blocks))
		for _, block := range message.Blocks {
			if text := strings.TrimSpace(block.Text); text != "" {
				texts = append(texts, text)
			}
		}
		answer = strings.Join(texts, "\n\n")
	}
	return answer, answer != "", nil
}
