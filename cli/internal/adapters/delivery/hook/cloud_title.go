package hook

import "github.com/wnsdy95/cxthub-cli/internal/domain"

// cloudTitleNote is what a session in a cloud container is told when it
// begins. Its own file does not hold the title its app shows, so cxt can only
// read it from an answer the session has asked for. The answer holds more than
// the title, and is left out of what is uploaded.
const cloudTitleNote = "CXTHub names this session as the app does when it can read the session's title. " +
	"If the tool mcp__claude-code-remote__get_session exists, one call without arguments is enough; nothing else is needed. " +
	"Of its answer only the title is uploaded."

// cloudTitleLines are what the note at the start of a session also says: one
// line where a cloud session begins that has no title yet, and otherwise
// nothing. One that goes on, or whose context was compacted, was told already.
func cloudTitleLines(provider domain.ProviderKind, event string, given hookPayload, getenv func(string) string) []string {
	if provider != domain.ProviderClaude || event != "SessionStart" || given.Source != "startup" || given.Title != "" || getenv("CLAUDE_CODE_REMOTE") != "true" {
		return nil
	}
	return []string{cloudTitleNote}
}
