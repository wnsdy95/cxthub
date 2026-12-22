package sessionrecords

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// ClaudeAnswers reads from Claude Code's session files what a person answered
// about suspected strings (docs/SUSPECTED_SECRETS.md, "Trust").
type ClaudeAnswers struct{ projects string }

// NewClaudeAnswers creates the reader over Claude Code's projects folder.
func NewClaudeAnswers(projects string) *ClaudeAnswers { return &ClaudeAnswers{projects: projects} }

// claudeQuestionTool is the tool an agent asks the person with.
const claudeQuestionTool = "AskUserQuestion"

// claudeAnswerEntry is what is read of a line. The fields that say who
// answered were checked with Claude Code 2.1.355; a line without them is no
// person's.
type claudeAnswerEntry struct {
	Type         string `json:"type"`
	SessionID    string `json:"sessionId"`
	Timestamp    string `json:"timestamp"`
	Entrypoint   string `json:"entrypoint"`
	IsMeta       bool   `json:"isMeta"`
	IsSidechain  bool   `json:"isSidechain"`
	PromptSource string `json:"promptSource"`
	TextNotTyped any    `json:"textNotTyped"`
	Origin       struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	Permission struct {
		Decision string `json:"decision"`
		Source   string `json:"source"`
	} `json:"permissionDecision"`
	// ExecutedInput is there when something other than the agent and the
	// person changed what the tool ran with.
	ExecutedInput   json.RawMessage `json:"executedInput"`
	ToolResultParts []struct {
		Kind string `json:"kind"`
	} `json:"toolResultParts"`
	ToolUseResult json.RawMessage `json:"toolUseResult"`
	Message       struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type claudeAnswerBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
}

type claudeAskedQuestions struct {
	Questions []struct {
		Question string             `json:"question"`
		Options  claudeAskedOptions `json:"options"`
	} `json:"questions"`
	Answers      map[string]any `json:"answers"`
	AfkTimeoutMs any            `json:"afkTimeoutMs"`
}

// claudeAskedOptions are options of a label and a description only. One that
// shows the person anything more, such as a preview, is not cxt's, and none
// of them is taken.
type claudeAskedOptions []domain.SuspectedOption

func (o *claudeAskedOptions) UnmarshalJSON(raw []byte) error {
	var options []domain.SuspectedOption
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&options) == nil {
		*o = options
	}
	return nil
}

// Files lists the files that hold a session.
func (a *ClaudeAnswers) Files(session string) []string {
	if !domain.ValidAnchoredSessionID(session) {
		return nil
	}
	folders, err := os.ReadDir(a.projects)
	if err != nil {
		return nil
	}
	var out []string
	for _, folder := range folders {
		path := filepath.Join(a.projects, folder.Name(), session+".jsonl")
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			out = append(out, path)
		}
	}
	return out
}

// Place is where the next records of a session are written.
func (a *ClaudeAnswers) Place(session string) (file string, offset int64) {
	for _, path := range a.Files(session) {
		if info, err := os.Lstat(path); err == nil && (file == "" || info.Size() > offset) {
			file, offset = path, info.Size()
		}
	}
	return file, offset
}

// Replies reads what was answered in a session: only lines that hold one of
// codes are decoded. from names where in a file to begin; a file it does not
// name, or that is shorter now, is read whole.
func (a *ClaudeAnswers) Replies(ctx context.Context, session string, from map[string]int64, codes []string) ([]domain.SuspectedReply, error) {
	var forms [][]byte
	for _, code := range codes {
		forms = append(forms, []byte(code))
	}
	var out []domain.SuspectedReply
	for _, path := range a.Files(session) {
		file, err := providerfs.OpenRegularFile(path)
		if err != nil {
			return nil, err
		}
		if info, err := file.Stat(); err == nil && from[path] > 0 && from[path] <= info.Size() {
			if _, err := file.Seek(from[path], io.SeekStart); err != nil {
				file.Close()
				return nil, err
			}
		}
		replies, err := claudeReplies(ctx, file, session, forms)
		file.Close()
		if err != nil {
			return nil, err
		}
		out = append(out, replies...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}

func claudeReplies(ctx context.Context, source io.Reader, session string, forms [][]byte) ([]domain.SuspectedReply, error) {
	reader := bufio.NewReaderSize(source, 1<<20)
	calls := map[string]claudeAskedQuestions{}
	var out []domain.SuspectedReply
	var line []byte
	for count := 0; ; count++ {
		if count%256 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		piece, err := reader.ReadSlice('\n')
		line = append(line, piece...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == io.EOF {
			// A line without its end is still being written.
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if holdsAnyForm(line, forms) {
			out = append(out, claudeReplyOf(line, session, calls)...)
		}
		line = line[:0]
	}
}

func holdsAnyForm(line []byte, forms [][]byte) bool {
	for _, form := range forms {
		if bytes.Contains(line, form) {
			return true
		}
	}
	return false
}

// claudeReplyOf reads the answers of one line, and remembers in calls what
// the agent asked with its question tool.
func claudeReplyOf(line []byte, session string, calls map[string]claudeAskedQuestions) []domain.SuspectedReply {
	var entry claudeAnswerEntry
	if json.Unmarshal(line, &entry) != nil || entry.SessionID != session || entry.IsSidechain || entry.IsMeta {
		return nil
	}
	var text string
	var blocks []claudeAnswerBlock
	if json.Unmarshal(entry.Message.Content, &text) != nil && json.Unmarshal(entry.Message.Content, &blocks) != nil {
		return nil
	}
	if entry.Type == "assistant" {
		for _, block := range blocks {
			var asked claudeAskedQuestions
			if block.Type == "tool_use" && block.Name == claudeQuestionTool && block.ID != "" && json.Unmarshal(block.Input, &asked) == nil {
				calls[block.ID] = asked
			}
		}
		return nil
	}
	at, err := time.Parse(time.RFC3339Nano, entry.Timestamp)
	if entry.Type != "user" || err != nil {
		return nil
	}
	doubt := domain.SuspectedDoubt("")
	if !domain.SuspectedPersonAnswers(entry.Entrypoint) {
		doubt = domain.SuspectedNoTerminal
	}
	if len(blocks) == 1 && blocks[0].Type == "text" {
		text, blocks = blocks[0].Text, nil
	}
	if len(blocks) == 0 {
		if doubt == "" && (!domain.SuspectedPersonTyped(entry.Entrypoint, entry.PromptSource) || entry.Origin.Kind != "human" || entry.TextNotTyped != nil) {
			doubt = domain.SuspectedAutomatic
		}
		return []domain.SuspectedReply{{At: at, Text: text, Typed: true, Doubt: doubt}}
	}
	// The result of one call of the question tool, and of nothing else.
	if len(blocks) != 1 || blocks[0].Type != "tool_result" || blocks[0].IsError {
		return nil
	}
	call, asked := calls[blocks[0].ToolUseID]
	var result claudeAskedQuestions
	if !asked || json.Unmarshal(entry.ToolUseResult, &result) != nil {
		return nil
	}
	answered := false
	for _, part := range entry.ToolResultParts {
		answered = answered || part.Kind == "answer"
	}
	// A hook that answers leaves its mark in the decision and the input; one
	// that rewrites the answer afterwards, and a card that timed out, leave
	// no part that is the person's answer.
	if doubt == "" && (entry.Permission.Decision != "accept" || entry.Permission.Source != "user_temporary" || len(entry.ExecutedInput) > 0 || result.AfkTimeoutMs != nil || !answered) {
		doubt = domain.SuspectedAutomatic
	}
	// Answers are kept by the question's text: with the same text twice in a
	// call it is not known under which options the person picked.
	times := map[string]int{}
	for _, question := range call.Questions {
		times[question.Question]++
	}
	var out []domain.SuspectedReply
	for _, question := range call.Questions {
		if times[question.Question] > 1 {
			question.Options = nil
		}
		if picked, ok := result.Answers[question.Question].(string); ok {
			out = append(out, domain.SuspectedReply{At: at, Text: picked, Question: question.Question, Options: question.Options, Doubt: doubt})
		}
	}
	return out
}
