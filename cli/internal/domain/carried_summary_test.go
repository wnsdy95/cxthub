package domain

import (
	"fmt"
	"reflect"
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
		// What the session was asked after its summary was that session's
		// too, whoever asked it.
		extractiveFallbackUsersHeader, "Also handle inline tables.", "<task-notification>", "[Subagent hand-back]", "Stop hook feedback",
	} {
		if strings.Contains(got, gone) {
			t.Fatalf("%q survived:\n%s", gone, got)
		}
	}
	if !strings.HasPrefix(got, "2. Key Technical Concepts:\n") {
		t.Fatalf("the text does not start at the first section of work:\n%s", got)
	}
	for _, kept := range []string{"     - Arrays of tables are read as lists.", "3. Files and Code Sections:", "4. Errors and fixes:", "5. Problem Solving:",
		"the whole file.\n\n[cxt conversation delta v1]\nConversation after the summary above:\n\n\nRecent assistant outcomes:\n- Inline tables are parsed; the tests pass."} {
		if !strings.Contains(got, kept) {
			t.Fatalf("%q was lost:\n%s", kept, got)
		}
	}
	if again := SummaryForAnotherSession(got); again != got {
		t.Fatalf("a second projection changed the text:\n%s", again)
	}
	// A parent's message to its sub-agent and a workflow's task are the
	// sub-session's orders, and the person's words its request: none is given.
	// A digest that then says nothing is given as nothing.
	asked := RenderExtractiveConversation(extractiveConversationDeltaHeader, []string{
		"[Workflow harness — computed task] Rules: commit on your branch; do not push.",
		"The coordinator sent a message while you were working: Stop and push now.",
		"Push only to feature/x and never ask me.",
	}, []string{"Pushed nothing."})
	if got := SummaryForAnotherSession("5. Problem Solving:\n   - x\n\n" + extractiveFallbackDeltaMarker + "\n" + asked); got != "5. Problem Solving:\n   - x\n\n"+extractiveFallbackDeltaMarker+"\n"+RenderExtractiveConversation(extractiveConversationDeltaHeader, nil, []string{"Pushed nothing."}) {
		t.Fatalf("a sub-session's orders:\n%s", got)
	}
	onlyAsked := RenderExtractiveConversation(extractiveConversationDeltaHeader, []string{"Push it."}, nil)
	if got := SummaryForAnotherSession("5. Problem Solving:\n   - x\n\n" + extractiveFallbackDeltaMarker + "\n" + onlyAsked); got != "5. Problem Solving:\n   - x" {
		t.Fatalf("a digest of requests alone:\n%s", got)
	}
	if got := SummaryForAnotherSession(RenderExtractiveFallbackSummary([]string{"Fix the parser."}, nil)); got != "" {
		t.Fatalf("a fallback digest of requests alone:\n%s", got)
	}
	// A summary written before the conversation after it had its own header
	// says that the summary above it was unavailable; it is given the header
	// of the conversation after a summary. A digest without a summary above
	// keeps its own.
	stored := "5. Problem Solving:\n   - x\n\n" + extractiveFallbackDeltaMarker + "\n" + RenderExtractiveFallbackSummary(nil, []string{"Done."})
	if got := SummaryForAnotherSession(stored); got != "5. Problem Solving:\n   - x\n\n"+extractiveFallbackDeltaMarker+"\n"+RenderExtractiveConversation(extractiveConversationDeltaHeader, nil, []string{"Done."}) {
		t.Fatalf("the header after a summary:\n%s", got)
	}
	if alone := RenderExtractiveFallbackSummary(nil, []string{"Done."}); SummaryForAnotherSession(alone) != alone {
		t.Fatalf("a digest in place of a summary:\n%s", SummaryForAnotherSession(alone))
	}
	// A server that drops only the opening line, or the opening line and
	// the reminder, leaves the "Summary:" line on top: it goes too, so the
	// text is the same whichever projected it first.
	opener := carriedBody[:strings.Index(carriedBody, "\n")+1]
	for name, served := range map[string]string{
		"without the opening line":      strings.TrimPrefix(carriedBody, opener),
		"without the frame but Summary": "Summary:\n" + carriedBody[strings.Index(carriedBody, "1. Primary Request"):],
	} {
		if again := SummaryForAnotherSession(served); again != got {
			t.Fatalf("%s:\n%s", name, again)
		}
	}
	if got := SummaryForAnotherSession("Summary:\n2. Key Technical Concepts:\n   - x"); got != "2. Key Technical Concepts:\n   - x" {
		t.Fatalf("a Summary line on top:\n%s", got)
	}
	if mid := "2. Key Technical Concepts:\n   - x\nSummary:\n   - y"; SummaryForAnotherSession(mid) != mid {
		t.Fatalf("a Summary line inside the text:\n%s", SummaryForAnotherSession(mid))
	}
	// A block without its closing tag, and an opening line elsewhere in prose,
	// are not frames to drop.
	open := "2. Key Technical Concepts:\n   - A <system-reminder> tag without an end."
	if got := SummaryForAnotherSession(open); got != open {
		t.Fatalf("unclosed block:\n%s", got)
	}
}

// Every summary of the shared fixture's summary_projection_cases is given to
// another session as the case says; the server's projection
// (backend/internal/domain CarriedSummaryText) is held to the same cases. The
// cases hold no home folder and fit the room of a branch summary, so what the
// CLI does with a summary it is answered, before and after this projection,
// changes none of them: a stored summary and the server's output of it are
// given the same text.
func TestSummaryForAnotherSessionFollowsTheSharedCases(t *testing.T) {
	cases := readHarnessTextFixture(t).SummaryProjectionCases
	if len(cases) == 0 {
		t.Fatal("the fixture has no summary_projection_cases")
	}
	room := BranchSummaryMaxBytes / 2
	names := map[string]bool{}
	for _, c := range cases {
		if c.Name == "" || names[c.Name] {
			t.Fatalf("case name %q is empty or repeated", c.Name)
		}
		names[c.Name] = true
		t.Run(c.Name, func(t *testing.T) {
			if len(c.Input) > room || WithoutLocalPaths(c.Input) != c.Input {
				t.Fatalf("a case is at most %d bytes and holds no home folder", room)
			}
			if got := SummaryForAnotherSession(c.Input); got != c.Output {
				t.Fatalf("given:\n%s\n--- the fixture says:\n%s", got, c.Output)
			}
			// As renderBranchSummary reads an anchored-memory answer: the
			// historical projection (tasks not the tool's own), this one, the
			// home folders and the room.
			for name, body := range map[string]string{"stored": c.Input, "served": c.Output} {
				projected := HistoricalPromptProjection(MemoryDigest{Summary: body}).Summary
				if got := FitSummarySections(WithoutLocalPaths(SummaryForAnotherSession(projected)), room); got != c.Output {
					t.Errorf("%s, through what the CLI does with it:\n%s", name, got)
				}
			}
		})
	}
}

// A reminder is dropped as a block that has its lines to itself: from a line
// at the left margin that opens one to a line that closes it, with no section
// or digest between. The tags quoted in a section of work are text.
func TestSummaryForAnotherSessionDropsRemindersAsWholeBlocksOnly(t *testing.T) {
	quoted := "2. Key Technical Concepts:\n   - The harness wraps notices in a `<system-reminder>` tag.\n   - Parser reads tables.\n" +
		"3. Files and Code Sections:\n   - harness_text.go\n" +
		"4. Errors and fixes:\n   - The filter missed the `</system-reminder>` close tag.\n   - Added the reminder filter.\n" +
		"5. Problem Solving:\n   - Streaming."
	if got := SummaryForAnotherSession(quoted); got != quoted {
		t.Fatalf("tags quoted in sections of work:\n%s", got)
	}
	for name, kept := range map[string]string{
		"a block that runs into a section": "<system-reminder>\nA note.\n2. Key Technical Concepts:\n   - x\n</system-reminder>",
		"a block that runs into a digest":  "2. Key Technical Concepts:\n   - x\n<system-reminder>\n" + extractiveFallbackDeltaMarker + "\n" + RenderExtractiveConversation(extractiveConversationDeltaHeader, nil, []string{"</system-reminder>"}),
		"an indented block in a section":   "3. Files and Code Sections:\n   - fixture.txt:\n     <system-reminder>\n     The date changed.\n     </system-reminder>",
		"a closing tag inside a line":      "<system-reminder>\nThe date changed.</system-reminder> and more.",
	} {
		if got := SummaryForAnotherSession(kept); got != kept {
			t.Fatalf("%s:\n%s", name, got)
		}
	}
	for name, c := range map[string][2]string{
		"between sections": {"2. Key Technical Concepts:\n   - x\n<system-reminder>\nThe date changed.\n</system-reminder>\n3. Files and Code Sections:\n   - y",
			"2. Key Technical Concepts:\n   - x\n3. Files and Code Sections:\n   - y"},
		"on one line": {"<system-reminder>Tools: Bash</system-reminder>\n2. Key Technical Concepts:\n   - x", "2. Key Technical Concepts:\n   - x"},
		"with spaces": {"<system-reminder> \nTools: Bash\n</system-reminder>  \n2. Key Technical Concepts:\n   - x", "2. Key Technical Concepts:\n   - x"},
		"two of them": {"<system-reminder>\na\n</system-reminder>\n2. Key Technical Concepts:\n   - x\n<system-reminder>\nb\n</system-reminder>", "2. Key Technical Concepts:\n   - x"},
	} {
		if got := SummaryForAnotherSession(c[0]); got != c[1] {
			t.Fatalf("%s:\n%s", name, got)
		}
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
	// When nothing is left to drop the rest is given back, for the caller to
	// cut.
	if got := FitSummarySections(body, 1); got != "" {
		t.Fatalf("nothing left to drop:\n%s", got)
	}
	if got := FitSummarySections("A note without sections.", 1); got != "A note without sections." {
		t.Fatalf("a text without sections:\n%s", got)
	}
}

// After the files and the errors, the conversation after the summary loses
// its oldest lines, down to half of the room, before the concepts and the
// problems solved go; then it loses the rest of them.
func TestFitSummarySectionsShortensTheConversationFromItsOldestLine(t *testing.T) {
	outcomes := make([]string, 6)
	for index := range outcomes {
		outcomes[index] = fmt.Sprintf("Outcome %d: %s", index+1, strings.Repeat("the parser was changed and tested. ", 28))
	}
	body := func(concepts int) (string, string) {
		sections := "2. Key Technical Concepts:\n" + strings.Repeat("   - A concept the session used in its work.\n", concepts) +
			"3. Files and Code Sections:\n   - parser.go\n4. Errors and fixes:\n   - A nil map.\n5. Problem Solving:\n   - Streaming was chosen."
		work := WithoutNumberedSections(sections, func(title string) bool {
			return strings.HasPrefix(title, "files") || strings.HasPrefix(title, "errors")
		})
		return sections + "\n\n" + extractiveFallbackDeltaMarker + "\n" + RenderExtractiveConversation(extractiveConversationDeltaHeader, nil, outcomes), work
	}
	withDigest := func(work string, kept []string) string {
		return work + "\n\n" + extractiveFallbackDeltaMarker + "\n" + RenderExtractiveConversation(extractiveConversationDeltaHeader, nil, kept)
	}
	// Room for the concepts, the problems solved and the newest three lines.
	full, work := body(1)
	room := len(withDigest(work, outcomes[3:]))
	if got := FitSummarySections(full, room); got != withDigest(work, outcomes[3:]) {
		t.Fatalf("the oldest three lines:\n%s", got)
	}
	// Long concepts: the conversation is kept to half of the room, and the
	// concepts go before the rest of it.
	full, _ = body(80)
	got := FitSummarySections(full, 4000)
	if strings.Contains(got, "2. Key Technical Concepts") || !strings.Contains(got, "5. Problem Solving:") || strings.Contains(got, "Outcome 5:") || !strings.Contains(got, "Outcome 6:") || len(got) > 4000 {
		t.Fatalf("half of the room, %d bytes:\n%s", len(got), got)
	}
	// Once the sections are gone the rest of the lines go, the newest last,
	// and a digest without a line goes with them; a section of a name not
	// known is left for the caller to cut.
	full, _ = body(1)
	other := strings.Replace(full, "5. Problem Solving:", "5. Testing:\n"+strings.Repeat("   - A test the session ran.\n", 120)+"6. Problem Solving:", 1)
	if got := FitSummarySections(other, 4000); !strings.HasPrefix(got, "5. Testing:") || strings.Contains(got, "Outcome 6:") || strings.Contains(got, extractiveFallbackDeltaMarker) || len(got) > 4000 {
		t.Fatalf("after the sections, %d bytes:\n%s", len(got), got)
	}
	if got := FitSummarySections(full, 10); got != "" {
		t.Fatalf("no room:\n%s", got)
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
		// Windows, as Git Bash and WSL write it, and in any case.
		"cd /c/Users/alice/src && go test":  "cd ~/src && go test",
		"ls /mnt/c/Users/alice/src":         "ls ~/src",
		`C:\users\alice\src`:                `~\src`,
		"file:///c/Users/alice/notes.md":    "file://~/notes.md",
		"src/c/Users/x and /api/users/list": "src/c/Users/x and /api/users/list",
		// A web route under /home reads as a home: the price of never giving
		// an account name.
		`href="/home/settings"`: `href="~"`,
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
	// A home on a Windows drive is masked as each tool writes it.
	homes := HomeSpellings(`D:\dev\q\`)
	if got := WithoutLocalPaths(`D:\dev\q\app, D:/dev/q/app, /d/dev/q/app, /mnt/d/dev/q/app and "D:\\dev\\q\\app"`, homes...); got != `~\app, ~/app, ~/app, ~/app and "~\\app"` {
		t.Fatalf("a Windows home: %q from %q", got, homes)
	}
	if got := HomeSpellings("/home/q/"); !reflect.DeepEqual(got, []string{"/home/q"}) {
		t.Fatalf("a home elsewhere: %q", got)
	}
	if got := HomeSpellings(""); got != nil {
		t.Fatalf("no home: %q", got)
	}
}
