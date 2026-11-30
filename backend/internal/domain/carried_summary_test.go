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

const carriedTestCompactionGiven = `2. Key Technical Concepts:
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

Recent assistant outcomes:
- Made the parser strict.`

func TestCarriedSummaryKeepsTheWorkAndLeavesOutWhatWasThatSessionsOwn(t *testing.T) {
	given := CarriedSummaryText(carriedTestCompaction)
	if given != carriedTestCompactionGiven {
		t.Fatalf("given:\n%s\n--- want:\n%s", given, carriedTestCompactionGiven)
	}
	if again := CarriedSummaryText(given); again != given {
		t.Fatalf("projected twice:\n%s\n--- once:\n%s", again, given)
	}
	// What the session was asked after its summary was that session's too,
	// whoever asked it: the person's own request goes with the notices.
	for _, gone := range []string{"This session is being continued", "system-reminder", "Summary:", "The only branch I may push", "Fix the parser", "Document the parser",
		"Writing tests", "go test", "/home/dev", "Continue the conversation", "most recent messages", "Recent user intent", "task-notification", "Stop hook",
		"agent-message", "Make the parser strict."} {
		if strings.Contains(given, gone) {
			t.Errorf("%q is still given", gone)
		}
	}
}

// Every summary of the shared fixture's summary_projection_cases is given as
// the case says: what the CLI gives another session of it
// (SummaryForAnotherSession in cli/internal/domain), which is held to the
// same cases. Given again, it stays as it is, so the CLI's own projection of
// the server's answer changes nothing.
func TestCarriedSummaryFollowsTheSharedCases(t *testing.T) {
	cases := readHarnessTextFixture(t).SummaryProjectionCases
	if len(cases) == 0 {
		t.Fatal("the fixture has no summary_projection_cases")
	}
	names := map[string]bool{}
	for _, c := range cases {
		if c.Name == "" || names[c.Name] {
			t.Fatalf("case name %q is empty or repeated", c.Name)
		}
		names[c.Name] = true
		t.Run(c.Name, func(t *testing.T) {
			if got := CarriedSummaryText(c.Input); got != c.Output {
				t.Fatalf("given:\n%s\n--- the fixture says:\n%s", got, c.Output)
			}
			if again := CarriedSummaryText(c.Output); again != c.Output {
				t.Fatalf("projected twice:\n%s", again)
			}
			if body := (AnchoredSummaryBody{Summary: c.Input}).Carried(); body.Summary != c.Output {
				t.Fatalf("the carried body:\n%s", body.Summary)
			}
		})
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

// A body tells another session something only by a line of its summary that
// is not a heading, or by a key fact: the other session's tasks are never
// given to it.
func TestCarriedBodyTellsAnotherSessionOnlyByItsTextAndFacts(t *testing.T) {
	for name, c := range map[string]struct {
		body  AnchoredSummaryBody
		tells bool
	}{
		"nothing":                        {AnchoredSummaryBody{}, false},
		"a summary a person would write": {AnchoredSummaryBody{Summary: "Added the parser."}, true},
		"a key fact only":                {AnchoredSummaryBody{KeyFacts: []string{"It reads TOML."}}, true},
		"tasks only":                     {AnchoredSummaryBody{OpenTasks: []string{"Merge."}}, false},
		// Every section of a compaction summary is the other session's own:
		// the heading above them is left, and its tasks.
		"a compaction of that session's own sections": {AnchoredSummaryBody{
			Summary:   "Summary:\n1. Primary Request and Intent:\n   - Merge it.\n\n7. Pending Tasks:\n   - Merge.\n\n8. Current Work:\n   Merging.",
			OpenTasks: []string{"Merge."}, TasksAuthoritative: true}.Carried(), false},
		"a digest of notices only": {AnchoredSummaryBody{
			Summary: "[cxt conversation delta v1]\nConversation after the summary above:\n\nRecent user intent:\n- [Request interrupted by user]"}.Carried(), false},
		"an empty list under a digest": {AnchoredSummaryBody{
			Summary: "Conversation digest (extractive fallback; provider compaction summary unavailable):\n\nRecent assistant outcomes:"}, false},
		"a kept section": {AnchoredSummaryBody{Summary: "Summary:\n2. Key Technical Concepts:\n   - TOML.\n\n8. Current Work:\n   Merging."}.Carried(), true},
	} {
		if got := c.body.TellsAnotherSession(); got != c.tells {
			t.Errorf("%s: %+v tells another session something: %v", name, c.body, got)
		}
	}
}
