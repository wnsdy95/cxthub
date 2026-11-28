package domain

import (
	"reflect"
	"strings"
	"testing"
)

// carriedTestCompaction is a synthetic body in the shape a CLI stores from a
// provider's compaction summary followed by its own digest of what came
// after.
const carriedTestCompaction = `This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.

<system-reminder>
<tools-used-before-summary>Read, Edit, Bash</tools-used-before-summary>
</system-reminder>

Summary:
1. Primary Request and Intent:
   - The only branch I may push to is feature/parser.
   - Pull requests go up as drafts.

2. Key Technical Concepts:
   - The parser reads TOML.
     - Tables are read in order.

3. Files and Code Sections:
   - parser.go: added Parse.

4. Errors and fixes:
   - A nil map; fixed by making it first.

5. Problem Solving:
   Solved the ordering problem in two steps:
   1. Sorted the keys.
   2. Kept the tables stable.

6. All user messages (this window):
   - "Fix the parser"
   - "Push it"

7. Pending Tasks:
   - Document the parser.

8. Current Work:
   Writing tests for Parse.

9. Optional Next Step:
   Run the suite:
   1. go test ./...
   2. Commit the change.

If you need specific details from before compaction (like exact code snippets or error messages), read the full transcript at: /home/dev/.claude/projects/-home-dev-app/session.jsonl
Continue the conversation from where it left off without asking the user any further questions. Pick up the last task as if the break never happened.

The messages after this summary are the most recent messages from before compaction.

[cxt conversation delta v1]
Conversation after the summary above:

Recent user intent:
- <task-notification> <task-id>b1</task-id> <status>completed</status> </task-notification>
- Stop hook feedback: [command hook]: Commit and push these changes.
- Another Claude session sent a message: <agent-message from="a1"> [Subagent hand-back] The report follows: Done.
- Make the parser strict.

Recent assistant outcomes:
- Made the parser strict.`

const carriedTestCompactionGiven = `Summary:
2. Key Technical Concepts:
   - The parser reads TOML.
     - Tables are read in order.

3. Files and Code Sections:
   - parser.go: added Parse.

4. Errors and fixes:
   - A nil map; fixed by making it first.

5. Problem Solving:
   Solved the ordering problem in two steps:
   1. Sorted the keys.
   2. Kept the tables stable.

[cxt conversation delta v1]
Conversation after the summary above:

Recent user intent:
- Make the parser strict.

Recent assistant outcomes:
- Made the parser strict.`

func TestCarriedSummaryKeepsTheWorkAndLeavesOutWhatWasThatSessionsOwn(t *testing.T) {
	for name, c := range map[string]struct{ stored, given string }{
		"a compaction summary with the CLI's digest after it": {carriedTestCompaction, carriedTestCompactionGiven},
		// Without sections 6 to 9 the closing paragraphs follow section 5
		// and are cut on their own; a line in a section that quotes one, or
		// an indented one, is kept.
		"a closing block after the last kept section": {
			"1. Key Technical Concepts:\n   - Continue the conversation from where it left off is what the provider writes.\n\n" +
				"2. Problem Solving:\n   Done.\n\n  Continue the conversation from where it left off, said an indented line.\n\n" +
				"Continue the conversation from where it left off without asking the user any further questions.\n\n" +
				"The messages after this summary are the most recent messages from before compaction.\n\n" +
				"[cxt conversation delta v1]\nConversation digest (extractive fallback; provider compaction summary unavailable):\n\nRecent assistant outcomes:\n- Shipped it.",
			"1. Key Technical Concepts:\n   - Continue the conversation from where it left off is what the provider writes.\n\n" +
				"2. Problem Solving:\n   Done.\n\n  Continue the conversation from where it left off, said an indented line.\n\n" +
				"[cxt conversation delta v1]\nConversation digest (extractive fallback; provider compaction summary unavailable):\n\nRecent assistant outcomes:\n- Shipped it.",
		},
		// A digest that only a tool's notices made says nothing of the
		// person's intent, and loses that list.
		"a digest of notices only": {
			"Conversation digest (extractive fallback; provider compaction summary unavailable):\n\nRecent user intent:\n" +
				"- [Request interrupted by user]\n- The coordinator sent a message while you were working: Stop.\n" +
				"- Another Claude session sent a message: <cross-session-message from=\"bridge:session_X\" from-name=\"n\"> Can you rebase?\n\n" +
				"Recent assistant outcomes:\n- Rebased the branch.",
			"Conversation digest (extractive fallback; provider compaction summary unavailable):\n\nRecent assistant outcomes:\n- Rebased the branch.",
		},
		"a summary a person would write": {"Added the parser.\n\nIt reads TOML.", "Added the parser.\n\nIt reads TOML."},
		// A reminder is cut where it starts a line; a mention of the tag in
		// the text is not a reminder.
		"a reminder inside a section": {
			"2. Key Technical Concepts:\n   - Why does the log say <system-reminder>?\n   <system-reminder>Plan mode is on.</system-reminder>\n   - TOML.",
			"2. Key Technical Concepts:\n   - Why does the log say <system-reminder>?\n   - TOML.",
		},
		// A dropped section ends where the digest begins, even when no
		// numbered line follows it.
		"a digest right after a dropped section": {
			"3. Files:\n   - parser.go\n\n8. Current Work:\n   Tests.\n\n[cxt conversation delta v1]\nConversation after the summary above:\n\nRecent assistant outcomes:\n- Tested.",
			"3. Files:\n   - parser.go\n\n[cxt conversation delta v1]\nConversation after the summary above:\n\nRecent assistant outcomes:\n- Tested.",
		},
		"a title in bold with its number": {
			"2. **Key Technical Concepts**:\n   - TOML.\n7. **Pending Tasks**:\n   - Docs.\n3. Files:\n   - parser.go",
			"2. **Key Technical Concepts**:\n   - TOML.\n3. Files:\n   - parser.go",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := CarriedSummaryText(c.stored)
			if got != c.given {
				t.Fatalf("given:\n%s\n--- want:\n%s", got, c.given)
			}
			if again := CarriedSummaryText(got); again != got {
				t.Fatalf("projected twice:\n%s\n--- once:\n%s", again, got)
			}
		})
	}
	given := CarriedSummaryText(carriedTestCompaction)
	for _, gone := range []string{"This session is being continued", "system-reminder", "The only branch I may push", "Fix the parser", "Document the parser",
		"Writing tests", "go test", "/home/dev", "Continue the conversation", "most recent messages", "task-notification", "Stop hook", "agent-message"} {
		if strings.Contains(given, gone) {
			t.Errorf("%q is still given", gone)
		}
	}
}

// The body given along a branch keeps the facts and the tasks, but the tasks
// are never the tool's own list any more; the stored body is not changed.
func TestCarriedBodyMarksTheTasksAsNotTheToolsOwnList(t *testing.T) {
	stored := AnchoredSummaryBody{Summary: carriedTestCompaction, KeyFacts: []string{"It reads TOML."}, OpenTasks: []string{"Document the parser."}, TasksAuthoritative: true}
	given := stored.Carried()
	if given.Summary != carriedTestCompactionGiven || given.TasksAuthoritative || !reflect.DeepEqual(given.KeyFacts, stored.KeyFacts) || !reflect.DeepEqual(given.OpenTasks, stored.OpenTasks) {
		t.Fatalf("given: %+v", given)
	}
	given.KeyFacts[0] = "changed"
	if stored.Summary != carriedTestCompaction || !stored.TasksAuthoritative || stored.KeyFacts[0] != "It reads TOML." {
		t.Fatalf("the stored body was changed: %+v", stored)
	}
	if again := given.Carried(); again.Summary != given.Summary || again.TasksAuthoritative {
		t.Fatalf("carried twice: %+v", again)
	}
	if empty := (AnchoredSummaryBody{}).Carried(); empty.KeyFacts == nil || empty.OpenTasks == nil || empty.Summary != "" {
		t.Fatalf("an empty body: %+v", empty)
	}
}
