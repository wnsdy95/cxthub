package domain

import (
	"strings"
	"testing"
)

// carriedBody is a stored summary in the shape a provider and the distiller
// write it: the provider's opening line and frame, nine numbered sections
// with lists nested in them, the closing paragraphs, and the conversation
// after the summary, whose user lines were stored before notices and
// forwarded messages were told apart.
const carriedBody = `This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.

<system-reminder>
<tools-used-before-summary>Bash, Edit, Read</tools-used-before-summary>
</system-reminder>

Summary:
1. Primary Request and Intent:
**Repository and branch.** The only branch I may push to is ` + "`feature/toml`" + `.
- Pull requests go up as drafts.
  - After each merge I restart from main.
2. Key Technical Concepts:
   - The parser reads TOML tables in order.
     - Arrays of tables are read as lists.
   - Writes go through a temporary file.
3. Files and Code Sections:
   - /home/alice/src/app/parser.go
     - Added readTable.
4. Errors and fixes:
   - A write to a nil map in readTable; the map is now made first.
5. Problem Solving:
   - Streaming was chosen over reading the whole file.
6. All user messages:
   - "Please add TOML support."
   - "Push it to feature/toml."
7. Pending Tasks:
   - Document the parser.
     1. Write the README section.
     2. Add an example.
8. Current Work:
   Writing the README section for the parser.
9. Optional Next Step:
   Push the branch and open the pull request:
   1. Run the tests.
   2. Push to feature/toml.
   3. Open the pull request.
   4. Ask for a review.
   5. Merge it.

If you need specific details from before compaction (like exact code snippets, error messages, or content you generated), read the full transcript at: /home/alice/.claude/projects/-home-alice-src-app/0d3b6f0e.jsonl
Continue the conversation from where it left off without asking the user any further questions. Resume directly, and pick up the last task as if the break never happened.

The messages after this summary are the most recent messages from before compaction.

[cxt conversation delta v1]
Conversation after the summary above:


Recent user intent:
- <task-notification> <task-id>b1</task-id> <status>completed</status> </task-notification>
- Another Claude session sent a message: <agent-message from="a1"> [Subagent hand-back] The report follows: Done. </agent-message>
- Stop hook feedback: [command hook]: The tests failed.
- Also handle inline tables.


Recent assistant outcomes:
- Inline tables are parsed; the tests pass.`

func TestWithoutProviderContinuationCutsTheClosingParagraphs(t *testing.T) {
	got := WithoutProviderContinuation(carriedBody)
	for _, gone := range []string{"If you need specific details", "read the full transcript", "Continue the conversation from where it left off", "The messages after this summary"} {
		if strings.Contains(got, gone) {
			t.Fatalf("%q survived:\n%s", gone, got)
		}
	}
	// What comes before the closing block and the delta after it are kept.
	for _, kept := range []string{"5. Merge it.\n\n[cxt conversation delta v1]\nConversation after the summary above:", "Also handle inline tables.", "- Inline tables are parsed; the tests pass."} {
		if !strings.Contains(got, kept) {
			t.Fatalf("%q was lost:\n%s", kept, got)
		}
	}
	// Without a delta the cut runs to the end.
	alone := carriedBody[:strings.Index(carriedBody, "[cxt conversation delta v1]")]
	if got := WithoutProviderContinuation(alone); !strings.HasSuffix(got, "   5. Merge it.") {
		t.Fatalf("summary without a delta:\n%s", got)
	}
	// A line that only quotes such a paragraph is kept: indented, or in a
	// section before the last. A text without the block is given back as it is.
	quoted := "1. Primary Request and Intent:\nContinue the conversation from where it left off is what the tool writes.\n2. Problem Solving:\n   Continue the conversation from where it left off, said the note.\n\n"
	if got := WithoutProviderContinuation(quoted); got != quoted {
		t.Fatalf("quoted lines changed:\n%q", got)
	}
}

func TestWithoutNumberedSectionsKeepsNestedListsInsideTheirSection(t *testing.T) {
	drop := func(title string) bool {
		return strings.HasPrefix(title, "all user messages") || strings.HasPrefix(title, "current work") || strings.HasPrefix(title, "optional next step")
	}
	got := WithoutNumberedSections(carriedBody, drop)
	for _, gone := range []string{"6. All user messages", "Please add TOML support.", "8. Current Work", "Writing the README section", "9. Optional Next Step", "Run the tests.", "Push to feature/toml.", "Merge it.", "If you need specific details"} {
		if strings.Contains(got, gone) {
			t.Fatalf("%q survived:\n%s", gone, got)
		}
	}
	// The nested list of a kept section stays, and the delta ends the last
	// dropped section.
	for _, kept := range []string{"5. Problem Solving:", "7. Pending Tasks:", "     1. Write the README section.", "     2. Add an example.", "[cxt conversation delta v1]", "Also handle inline tables."} {
		if !strings.Contains(got, kept) {
			t.Fatalf("%q was lost:\n%s", kept, got)
		}
	}
	// A numbered list inside a kept section is not a section of its own, even
	// when an item reads like the title of one.
	nested := "2. Key Technical Concepts:\n   1. Current work is kept in a journal.\n   2. The journal is append-only.\n3. Current Work:\n   Gone."
	if got := WithoutNumberedSections(nested, drop); got != "2. Key Technical Concepts:\n   1. Current work is kept in a journal.\n   2. The journal is append-only." {
		t.Fatalf("nested list:\n%s", got)
	}
	// Each header of a cxt digest, and a provider's continuation header, ends a
	// dropped section.
	for _, header := range []string{extractiveFallbackDeltaMarker, extractiveFallbackHeader, extractiveConversationDeltaHeader, "This session is being continued from a previous conversation."} {
		text := "9. Optional Next Step:\n   Push.\n" + header + "\nAfter."
		if got := WithoutNumberedSections(text, drop); got != header+"\nAfter." {
			t.Fatalf("after %q:\n%s", header, got)
		}
	}
}

func TestWithoutHarnessIntentDropsWhatAToolOrAnotherAgentWrote(t *testing.T) {
	got := WithoutHarnessIntent(carriedBody)
	for _, gone := range []string{"<task-notification>", "[Subagent hand-back]", "Stop hook feedback"} {
		if strings.Contains(got, gone) {
			t.Fatalf("%q survived:\n%s", gone, got)
		}
	}
	if !strings.Contains(got, "Recent user intent:\n- Also handle inline tables.\n") || !strings.Contains(got, "- Inline tables are parsed") {
		t.Fatalf("the person's words or the outcomes were lost:\n%s", got)
	}
	// A parent's message to its sub-agent is the sub-session's intent; another
	// session's message, collapsed as it is stored, is not. A heading left
	// with no item goes with them.
	stored := RenderExtractiveConversation(extractiveConversationDeltaHeader, []string{
		"The coordinator sent a message while you were working: Stop after the parser.",
		`Another Claude session sent a message: <cross-session-message from="bridge:session_X" from-name="n"> Hello. </cross-session-message>`,
	}, []string{"Stopped."})
	if got := WithoutHarnessIntent(stored); !strings.Contains(got, "- The coordinator sent a message") || strings.Contains(got, "cross-session-message") {
		t.Fatalf("parent and peer messages:\n%s", got)
	}
	onlyNotices := RenderExtractiveFallbackSummary([]string{"[Request interrupted by user]"}, []string{"Stopped."})
	if got := WithoutHarnessIntent(onlyNotices); strings.Contains(got, extractiveFallbackUsersHeader) || !strings.Contains(got, "- Stopped.") {
		t.Fatalf("an empty heading was kept:\n%s", got)
	}
	// Outside the user lines nothing is read, and a digest of the person's
	// words alone is given back as it is.
	plain := "Notes:\n- <task-notification> is a tag Claude Code writes.\n\n" + RenderExtractiveFallbackSummary([]string{"Fix the parser."}, nil)
	if got := WithoutHarnessIntent(plain); got != plain {
		t.Fatalf("changed:\n%s", got)
	}
}

// What the text rules call the user's intent follows the shared fixture: a
// notice is not, and a forwarded message is not unless it names no sender
// (the parent's coordinator line).
func TestUserIntentTextFollowsTheSharedFixture(t *testing.T) {
	for _, c := range readHarnessTextFixture(t).Cases {
		want := !*c.Harness && (c.Forwarded == nil || *c.Forwarded == "")
		if got := UserIntentText(c.Text); got != want {
			t.Errorf("%s: user intent %v, want %v", c.Name, got, want)
		}
	}
}

func TestSummaryForAnotherSessionKeepsTheRecordOfWorkOnly(t *testing.T) {
	got := SummaryForAnotherSession(carriedBody)
	for _, gone := range []string{
		"This session is being continued", "<system-reminder>", "tools-used-before-summary", "Summary:",
		"1. Primary Request", "The only branch I may push to", "Pull requests go up as drafts",
		"6. All user messages", "7. Pending Tasks", "Document the parser.", "Write the README section", "8. Current Work", "9. Optional Next Step", "Open the pull request",
		"If you need specific details", "Continue the conversation", "The messages after this summary",
		"<task-notification>", "[Subagent hand-back]", "Stop hook feedback",
	} {
		if strings.Contains(got, gone) {
			t.Fatalf("%q survived:\n%s", gone, got)
		}
	}
	if !strings.HasPrefix(got, "2. Key Technical Concepts:\n") {
		t.Fatalf("the text does not start at the first section of work:\n%s", got)
	}
	for _, kept := range []string{"     - Arrays of tables are read as lists.", "3. Files and Code Sections:", "4. Errors and fixes:", "5. Problem Solving:", "the whole file.\n\n[cxt conversation delta v1]\nConversation after the summary above:\n", "- Also handle inline tables.", "- Inline tables are parsed; the tests pass."} {
		if !strings.Contains(got, kept) {
			t.Fatalf("%q was lost:\n%s", kept, got)
		}
	}
	if again := SummaryForAnotherSession(got); again != got {
		t.Fatalf("a second projection changed the text:\n%s", again)
	}
	// A block without its closing tag, and an opening line elsewhere in prose,
	// are not frames to drop.
	open := "2. Key Technical Concepts:\n   - A <system-reminder> tag without an end."
	if got := SummaryForAnotherSession(open); got != open {
		t.Fatalf("unclosed block:\n%s", got)
	}
}

func TestFitSummarySectionsDropsTheLeastUsefulSectionFirst(t *testing.T) {
	body := SummaryForAnotherSession(carriedBody)
	withoutFiles := WithoutNumberedSections(body, func(title string) bool { return strings.HasPrefix(title, "files") })
	withoutErrors := WithoutNumberedSections(withoutFiles, func(title string) bool { return strings.HasPrefix(title, "errors") })
	if got := FitSummarySections(body, len(body)); got != body {
		t.Fatalf("a summary that fits changed:\n%s", got)
	}
	if got := FitSummarySections(body, len(body)-1); got != withoutFiles || strings.Contains(got, "parser.go") || !strings.Contains(got, "4. Errors and fixes:") {
		t.Fatalf("one byte too long:\n%s", got)
	}
	if got := FitSummarySections(body, len(withoutFiles)-1); got != withoutErrors {
		t.Fatalf("without files still too long:\n%s", got)
	}
	// When no section of work is left the rest is given back, for the caller
	// to cut: the conversation after the summary is kept whole.
	got := FitSummarySections(body, 1)
	if strings.Contains(got, "2. Key Technical Concepts") || strings.Contains(got, "5. Problem Solving") || !strings.HasPrefix(got, extractiveFallbackDeltaMarker) || !strings.HasSuffix(got, "the tests pass.") {
		t.Fatalf("nothing left to drop:\n%s", got)
	}
}

func TestWithoutLocalPathsMasksHomesAndTheFolderNamesToolsDerive(t *testing.T) {
	for in, want := range map[string]string{
		"/Users/a/src/x/main.go":                            "~/src/x/main.go",
		"edited /home/b/app and /home/b":                    "edited ~/app and ~",
		`C:\Users\c\src\x`:                                  `~\src\x`,
		`"C:\\Users\\c\\src"`:                               `"~\\src"`,
		"C:/Users/c/src":                                    "~/src",
		"(/home/b)":                                         "(~)",
		"file:///home/b/notes.md":                           "file://~/notes.md",
		"~/.claude/projects/-Users-a-src-x/s.jsonl":         "~/.claude/projects/<project>/s.jsonl",
		"/tmp/claude-0/-home-user/0d3b6f0e-1c2d/scratchpad": "/tmp/claude-0/<project>/0d3b6f0e-1c2d/scratchpad",
		`C:\Users\c\.claude\projects\C--Users-c-src`:        `~\.claude\projects\<project>`,
		"read /root/.claude/settings.json":                  "read ~/.claude/settings.json",
		"cd /root":                                          "cd ~",
		"the writer's /srv/people/q/app":                    "the writer's ~/app",
		// A path that only continues another one is a project path.
		"app/home/page.tsx and src/Users/List.tsx": "app/home/page.tsx and src/Users/List.tsx",
		"/rootfs/etc, /srv/root/x and ~/home/x":    "/rootfs/etc, /srv/root/x and ~/home/x",
		"/srv/people/qa/app":                       "/srv/people/qa/app",
		"no path here":                             "no path here",
	} {
		if got := WithoutLocalPaths(in, "/srv/people/q/"); got != want {
			t.Errorf("WithoutLocalPaths(%q) = %q, want %q", in, got, want)
		}
	}
	// A home of one character, or none, masks nothing of its own.
	if got := WithoutLocalPaths("/a/b", "/", ""); got != "/a/b" {
		t.Fatalf("a root home: %q", got)
	}
}
