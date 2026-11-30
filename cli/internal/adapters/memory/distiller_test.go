package memory

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// claude distillation empirical form (cumulative version): Previous generation summary + latest summary coexist in one text.
// Extraction should use only the "last" occurrence of each section.
const structuredSummary = `This session is being continued from a previous conversation.

Summary:
1. Primary Request and Intent:
   old intent
2. Key Technical Concepts:
   - stale fact from older generation
7. Pending Tasks:
   - stale task

This session is being continued from a previous conversation.

Summary:
1. Primary Request and Intent:
   The user is dogfooding cxthub.
2. Key Technical Concepts:
   - **Overlay graft**: appendDiverged never rewrites Parents; reachability = Parents ∪ GraftParents.
   - Reflog: append-only ref-move log (FS reflog.jsonl / PG reflog table 0028).
     nested detail line that must not become its own fact
     - nested bullet that must not become its own fact
3. Files and Code Sections:
   - backend/internal/domain/entities.go — ReachabilityParents()
4. Errors and fixes:
   - zsh word-split issue → python3 script.
5. Problem Solving:
   - Root-caused sync-conflict saga.
6. All user messages:
   - "continue"
7. Pending Tasks:
   - **(active)** Fix empty [reasoning] viewer rendering.
   - Graph 3-tier: Push - No Push - No Commit.
8. Current Work:
   Immediately before this summary...`

func distillWithSummary(t *testing.T, summary string) domain.MemoryDigest {
	t.Helper()
	cir := domain.CIRDocument{}
	cir.Envelope.SourceProvider = domain.ProviderClaude
	cir.Events = []domain.Event{
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "do work"}}},
		{Kind: domain.EventToolCall, ToolName: "apply_patch"},
		{Kind: domain.EventMessage, Role: "user", CompactSummary: true,
			Blocks: []domain.ContentBlock{{Type: "text", Text: summary}}},
	}
	d, err := NewRuleDistiller().Distill(context.Background(), cir, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDistillRejectsAgentSummaryContainingNestedSeed(t *testing.T) {
	nested := "Agent summary of current work.\n\n[cxt] This session was resumed from a branch context seed. 200 events were omitted.\nold inherited summary"
	cir := domain.CIRDocument{Envelope: domain.Envelope{SourceProvider: domain.ProviderCodex}, Events: []domain.Event{
		{Kind: domain.EventMessage, Role: "user", CompactSummary: true, Blocks: []domain.ContentBlock{{Type: "text", Text: nested}}},
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "Fix the pull continuity regression."}}},
		{Kind: domain.EventMessage, Role: "assistant", Blocks: []domain.ContentBlock{{Type: "text", Text: "The exact-session pending test now passes."}}},
	}}
	d, err := NewRuleDistiller().Distill(context.Background(), cir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(d.Summary, "resumed from a branch context seed") || strings.Contains(d.Summary, "old inherited summary") {
		t.Fatalf("nested seed was re-ingested:\n%s", d.Summary)
	}
	if !strings.Contains(d.Summary, "Fix the pull continuity regression.") {
		t.Fatalf("real recent conversation was lost:\n%s", d.Summary)
	}
}

func TestDistillRejectsSummaryContainingStructuredInputPackage(t *testing.T) {
	cir := domain.CIRDocument{Envelope: domain.Envelope{SourceProvider: domain.ProviderCodex}, Events: []domain.Event{
		{Kind: domain.EventMessage, Role: "user", CompactSummary: true, Blocks: []domain.ContentBlock{{Type: "text", Text: "Prior work:\n[cxt context package v1]\n{\"stale\":\"nested-project-memory\"}"}}},
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "Keep the exact new publication receipt."}}},
	}}
	d, err := NewRuleDistiller().Distill(context.Background(), cir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(d.Summary, "nested-project-memory") || strings.Contains(d.Summary, "[cxt context package v1]") || !strings.Contains(d.Summary, "Keep the exact new publication receipt.") {
		t.Fatalf("structured input was promoted to new memory, or fresh instruction lost: %s", d.Summary)
	}
}

func TestDistillAcceptsCleanLatestGenerationAfterSyntheticOlderGeneration(t *testing.T) {
	old := `This session is being continued from a previous conversation.

Summary:
[cxt] This session was resumed from a branch context seed. 200 events were omitted.
old inherited summary`
	latest := `This session is being continued from a previous conversation.

Summary:
1. Primary Request and Intent:
   Current provider request.
2. Key Technical Concepts:
   - Current provider fact remains.
7. Pending Tasks:
   - Current provider task remains.`
	d := distillWithSummary(t, old+"\n\n"+latest)
	if strings.Contains(d.Summary, "old inherited summary") || !strings.Contains(d.Summary, "Current provider request") {
		t.Fatalf("clean latest provider generation was not selected:\n%s", d.Summary)
	}
	if !d.TasksAuthoritative || len(d.OpenTasks) != 1 || d.OpenTasks[0] != "Current provider task remains." {
		t.Fatalf("latest provider structure = authority:%v tasks:%v", d.TasksAuthoritative, d.OpenTasks)
	}
}

// TestDistillExtractsStructuredFacts fixes distillation extraction:
// KeyFacts ← "Key Technical Concepts" top-level bullet (last occurrence, emphasis markers removed),
// OpenTasks ← "Pending Tasks" bullet. Tool name is not mixed with KeyFacts.
func TestDistillExtractsStructuredFacts(t *testing.T) {
	d := distillWithSummary(t, structuredSummary)
	if count := strings.Count(d.Summary, "This session is being continued from a previous conversation."); count != 1 {
		t.Fatalf("cumulative provider summary generations = %d, want 1:\n%s", count, d.Summary)
	}
	if strings.Contains(d.Summary, "stale fact from older generation") || strings.Contains(d.Summary, "stale task") {
		t.Fatalf("older cumulative provider generation survived:\n%s", d.Summary)
	}

	if len(d.KeyFacts) != 2 {
		t.Fatalf("KeyFacts = %d items %v (want 2 — latest generation top-level bullet only)", len(d.KeyFacts), d.KeyFacts)
	}
	if !strings.HasPrefix(d.KeyFacts[0], "Overlay graft:") {
		t.Fatalf("emphasis marker not removed/ordering issue: %q", d.KeyFacts[0])
	}
	for _, f := range d.KeyFacts {
		if strings.Contains(f, "stale") {
			t.Fatalf("previous generation section mixed: %q", f)
		}
		if f == "apply_patch" {
			t.Fatal("tool name mixed with KeyFacts")
		}
		if strings.Contains(f, "nested detail") {
			t.Fatalf("Nested detail extracted as fact: %q", f)
		}
	}
	if len(d.OpenTasks) != 2 || !strings.Contains(d.OpenTasks[0], "[reasoning]") {
		t.Fatalf("OpenTasks extraction failed: %v", d.OpenTasks)
	}
	if !d.TasksAuthoritative {
		t.Fatal("Structural extraction successful but TasksAuthoritative not set — ancestor completed tasks are inherited in merge")
	}
	for _, task := range d.OpenTasks {
		if strings.Contains(task, "stale") {
			t.Fatalf("Previous generation task mixed: %q", task)
		}
	}
}

// TestDistillUnstructuredSummaryFallsBack ensures that the existing behavior (tool name fallback, no OpenTasks) is preserved.
func TestDistillUnstructuredSummaryFallsBack(t *testing.T) {
	d := distillWithSummary(t, "just a plain free-form summary without numbered sections")

	if len(d.KeyFacts) != 1 || d.KeyFacts[0] != "apply_patch" {
		t.Fatalf("Unstructured fallback broken: %v", d.KeyFacts)
	}
	if len(d.OpenTasks) != 0 {
		t.Fatalf("OpenTasks appears in unstructured summary: %v", d.OpenTasks)
	}
	if d.TasksAuthoritative {
		t.Fatal("Unstructured summary but TasksAuthoritative set")
	}
}

func TestDistillPreservesFullAgentCompactionSummary(t *testing.T) {
	summary := "OLDEST-COMPACTION-HEAD\n" + strings.Repeat("é", 20_000) + "\nNEWEST-COMPACTION-TAIL"
	d := distillWithSummary(t, summary)

	if d.Summary != summary {
		t.Fatalf("agent compaction summary was truncated: bytes=%d want=%d tail=%v",
			len(d.Summary), len(summary), strings.Contains(d.Summary, "NEWEST-COMPACTION-TAIL"))
	}
}

func TestDistillPreservesConversationAfterLatestCompactionSummary(t *testing.T) {
	cir := domain.CIRDocument{Envelope: domain.Envelope{SourceProvider: domain.ProviderClaude}, Events: []domain.Event{
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "ARCHIVAL TURN BEFORE COMPACTION"}}},
		{Kind: domain.EventMessage, Role: "user", CompactSummary: true, Blocks: []domain.ContentBlock{{Type: "text", Text: "PROVIDER COMPACT BASELINE"}}},
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "POST-COMPACTION DECISION"}}},
		{Kind: domain.EventMessage, Role: "assistant", Blocks: []domain.ContentBlock{{Type: "text", Text: "POST-COMPACTION OUTCOME"}}},
	}}

	d, err := NewRuleDistiller().Distill(context.Background(), cir, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"PROVIDER COMPACT BASELINE", "POST-COMPACTION DECISION", "POST-COMPACTION OUTCOME"} {
		if !strings.Contains(d.Summary, want) {
			t.Fatalf("distilled memory lost %q:\n%s", want, d.Summary)
		}
	}
	if strings.Contains(d.Summary, "ARCHIVAL TURN BEFORE COMPACTION") {
		t.Fatalf("distilled memory resurrected context replaced by the provider:\n%s", d.Summary)
	}
}

func TestDistillPreservesConversationAlongsideNativeMemory(t *testing.T) {
	cir := domain.CIRDocument{Envelope: domain.Envelope{SourceProvider: domain.ProviderClaude}, Events: []domain.Event{
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "CURRENT SESSION DECISION"}}},
		{Kind: domain.EventMessage, Role: "assistant", Blocks: []domain.ContentBlock{{Type: "text", Text: "CURRENT SESSION RESULT"}}},
	}}
	native := &domain.NativeMemory{Source: "claude:MEMORY.md", Text: "NATIVE PROJECT BASELINE"}

	d, err := NewRuleDistiller().Distill(context.Background(), cir, native)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"NATIVE PROJECT BASELINE", "CURRENT SESSION DECISION", "CURRENT SESSION RESULT"} {
		if !strings.Contains(d.Summary, want) {
			t.Fatalf("distilled native memory lost %q:\n%s", want, d.Summary)
		}
	}

	empty, err := NewRuleDistiller().Distill(context.Background(), domain.CIRDocument{}, native)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Summary != native.Text {
		t.Fatalf("native-only memory changed: got %q want %q", empty.Summary, native.Text)
	}
}

// TestDistillNoProvenanceMarkerInFacts ensures that native-memory source
// metadata does not mix with KeyFacts. Provenance controls prompt projection;
// it is not project knowledge.
func TestDistillNoProvenanceMarkerInFacts(t *testing.T) {
	cir := domain.CIRDocument{}
	cir.Envelope.SourceProvider = domain.ProviderClaude
	cir.Events = []domain.Event{
		{Kind: domain.EventMessage, Role: "user", CompactSummary: true,
			Blocks: []domain.ContentBlock{{Type: "text", Text: structuredSummary}}},
	}
	native := &domain.NativeMemory{Source: "claude:MEMORY.md", Text: "memory body"}
	d, err := NewRuleDistiller().Distill(context.Background(), cir, native)
	if err != nil {
		t.Fatal(err)
	}
	for _, fact := range d.KeyFacts {
		if strings.HasPrefix(fact, "native memory:") || strings.HasPrefix(fact, "absorbed from") ||
			strings.HasPrefix(fact, "ingested from") {
			t.Fatalf("native-memory provenance mixed with structured KeyFacts: %q", fact)
		}
	}

	nativeOnly, err := NewRuleDistiller().Distill(context.Background(), domain.CIRDocument{}, native)
	if err != nil {
		t.Fatal(err)
	}
	if len(nativeOnly.KeyFacts) != 0 {
		t.Fatalf("native-memory provenance mixed with KeyFacts: %v", nativeOnly.KeyFacts)
	}
}

func TestDistillExtractiveFallbackPreservesRecentIntentAndOutcomes(t *testing.T) {
	cir := domain.CIRDocument{}
	cir.Envelope.SourceProvider = domain.ProviderCodex
	cir.Envelope.CompactionCount = 2 // plaintext message unavailable (encrypted provider payload)
	cir.Events = []domain.Event{
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "[cxt seed] Branch-switch context: main → fix/x\n" + strings.Repeat("old seed ", 5000)}}},
		{Kind: domain.EventToolCall, ToolName: "apply_patch"},
		{Kind: domain.EventToolResult, Output: "noisy tool output"},
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "Find why compacted memory is lost."}}},
		{Kind: domain.EventMessage, Role: "assistant", Blocks: []domain.ContentBlock{{Type: "text", Text: "Chunk storage is lossless; the plaintext compaction message is empty."}}},
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "Fix it without decrypting provider content."}}},
		{Kind: domain.EventMessage, Role: "assistant", Blocks: []domain.ContentBlock{{Type: "text", Text: "Use a deterministic extractive fallback from preserved CIR."}}},
	}

	d, err := NewRuleDistiller().Distill(context.Background(), cir, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Recent user intent",
		"Find why compacted memory is lost.",
		"Fix it without decrypting provider content.",
		"Recent assistant outcomes",
		"Chunk storage is lossless",
		"deterministic extractive fallback",
	} {
		if !strings.Contains(d.Summary, want) {
			t.Fatalf("summary missing %q:\n%s", want, d.Summary)
		}
	}
	for _, unwanted := range []string{"[cxt seed]", "apply_patch", "noisy tool output", "tools ["} {
		if strings.Contains(d.Summary, unwanted) {
			t.Fatalf("summary contains noise %q:\n%s", unwanted, d.Summary)
		}
	}
	if len([]rune(d.Summary)) > extractiveDigestMaxRunes {
		t.Fatalf("summary exceeds bound: %d", len([]rune(d.Summary)))
	}
	if len(d.KeyFacts) != 0 {
		t.Fatalf("tool names leaked into key facts: %v", d.KeyFacts)
	}
}

func TestDistillExtractiveFallbackIsRecentBoundedAndDeterministic(t *testing.T) {
	cir := domain.CIRDocument{}
	cir.Envelope.SourceProvider = domain.ProviderCodex
	for i := 0; i < 20; i++ {
		cir.Events = append(cir.Events,
			domain.Event{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: fmt.Sprintf("request-%02d %s", i, strings.Repeat("x", 3000))}}},
			domain.Event{Kind: domain.EventMessage, Role: "assistant", Blocks: []domain.ContentBlock{{Type: "text", Text: fmt.Sprintf("outcome-%02d %s", i, strings.Repeat("y", 3000))}}},
		)
	}
	first, err := NewRuleDistiller().Distill(context.Background(), cir, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewRuleDistiller().Distill(context.Background(), cir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.Summary != second.Summary {
		t.Fatal("extractive fallback is not deterministic")
	}
	if strings.Contains(first.Summary, "request-00") || !strings.Contains(first.Summary, "request-19") {
		t.Fatalf("fallback did not retain the recent bounded window")
	}
	if len([]rune(first.Summary)) > extractiveDigestMaxRunes {
		t.Fatalf("summary exceeds bound: %d", len([]rune(first.Summary)))
	}
}

// TestExtractiveDigestSkipsResumeSeedAndEnvironmentContext (#32): resume-seed
// boilerplate loses its CompactSummary marking after materialize→re-capture and
// harness environment_context blocks are machine state — neither may consume
// the bounded per-role slots of the extractive fallback.
func TestExtractiveDigestSkipsResumeSeedAndEnvironmentContext(t *testing.T) {
	cir := domain.CIRDocument{}
	cir.Envelope.SourceProvider = domain.ProviderCodex
	cir.Events = []domain.Event{
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text",
			Text: "[cxt] This session was resumed from a branch context seed. 601 older events were omitted." + strings.Repeat(" boilerplate", 300)}}},
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text",
			Text: "<environment_context>\n<cwd>/tmp/x</cwd>\n</environment_context>"}}},
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "Fix findings one and two."}}},
		{Kind: domain.EventMessage, Role: "assistant", Blocks: []domain.ContentBlock{{Type: "text", Text: "Budgeted the seed prompt sections."}}},
	}
	d, err := NewRuleDistiller().Distill(context.Background(), cir, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Fix findings one and two.", "Budgeted the seed prompt sections."} {
		if !strings.Contains(d.Summary, want) {
			t.Fatalf("summary missing %q:\n%s", want, d.Summary)
		}
	}
	for _, unwanted := range []string{"This session was resumed from a branch context seed", "<environment_context>"} {
		if strings.Contains(d.Summary, unwanted) {
			t.Fatalf("summary contains noise %q:\n%s", unwanted, d.Summary)
		}
	}
}

// TestDistillDoesNotPromoteSeedDigestAsAgentCompaction (#38): cxt-synthesized
// seed digests carry the CompactSummary marking but are bounded copies of
// inherited memory. They must not be selected as the agent's own compression
// summary; a real agent summary must still win when both are present.
func TestDistillDoesNotPromoteSeedDigestAsAgentCompaction(t *testing.T) {
	seedText := "[cxt] This session was resumed from a branch context seed. 2819 older events were omitted." + strings.Repeat(" inherited", 200)
	cir := domain.CIRDocument{}
	cir.Envelope.SourceProvider = domain.ProviderClaude
	cir.Events = []domain.Event{
		{Kind: domain.EventMessage, Role: "user", CompactSummary: true,
			Blocks: []domain.ContentBlock{{Type: "text", Text: seedText}}},
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "Relabel the seed summary rows."}}},
		{Kind: domain.EventMessage, Role: "assistant", Blocks: []domain.ContentBlock{{Type: "text", Text: "Excluded seed digests from the priority path."}}},
	}
	d, err := NewRuleDistiller().Distill(context.Background(), cir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(d.Summary, "resumed from a branch context seed") {
		t.Fatalf("seed digest promoted to agent compaction summary:\n%s", d.Summary[:200])
	}
	if !strings.Contains(d.Summary, "Relabel the seed summary rows.") {
		t.Fatalf("extractive fallback missing real conversation:\n%s", d.Summary)
	}

	agent := structuredSummary
	cir.Events = append(cir.Events, domain.Event{Kind: domain.EventMessage, Role: "user", CompactSummary: true,
		Blocks: []domain.ContentBlock{{Type: "text", Text: agent}}})
	d2, err := NewRuleDistiller().Distill(context.Background(), cir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d2.Summary, "The user is dogfooding cxthub.") {
		t.Fatalf("real agent summary lost priority:\n%s", d2.Summary[:200])
	}
}

// providerClosing is what Claude Code writes under its compaction summary for
// the session it compacted.
const providerClosing = `

If you need specific details from before compaction (like exact code snippets, error messages, or content you generated), read the full transcript at: /home/alice/.claude/projects/-home-alice-app/s1.jsonl
Continue the conversation from where it left off without asking the user any further questions.

The messages after this summary are the most recent messages from before compaction.`

// The closing paragraphs are not memory: they are cut, and the conversation
// after the summary follows under a header that says the summary is there.
func TestDistillCutsTheProviderClosingBlockAndHeadsTheDelta(t *testing.T) {
	cir := domain.CIRDocument{Envelope: domain.Envelope{SourceProvider: domain.ProviderClaude}, Events: []domain.Event{
		{Kind: domain.EventMessage, Role: "user", CompactSummary: true, Blocks: []domain.ContentBlock{{Type: "text", Text: structuredSummary + providerClosing}}},
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "Also handle inline tables."}}},
		{Kind: domain.EventMessage, Role: "assistant", Blocks: []domain.ContentBlock{{Type: "text", Text: "Inline tables are parsed."}}},
	}}
	d, err := NewRuleDistiller().Distill(context.Background(), cir, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"If you need specific details", "read the full transcript", "Continue the conversation", "The messages after this summary", "extractive fallback; provider compaction summary unavailable"} {
		if strings.Contains(d.Summary, gone) {
			t.Fatalf("%q survived:\n%s", gone, d.Summary)
		}
	}
	if !strings.Contains(d.Summary, "   Immediately before this summary...\n\n[cxt conversation delta v1]\nConversation after the summary above:\n") ||
		!strings.Contains(d.Summary, "- Also handle inline tables.") || !strings.Contains(d.Summary, "- Inline tables are parsed.") {
		t.Fatalf("summary and delta:\n%s", d.Summary)
	}
	if !d.TasksAuthoritative || len(d.OpenTasks) != 2 || len(d.KeyFacts) != 2 {
		t.Fatalf("structure: facts %v, tasks %v, %v", d.KeyFacts, d.OpenTasks, d.TasksAuthoritative)
	}
	// Without a compaction summary the digest keeps the fallback header.
	plain := cir
	plain.Events = cir.Events[1:]
	if d, err := NewRuleDistiller().Distill(context.Background(), plain, nil); err != nil || !strings.HasPrefix(d.Summary, domain.ExtractiveFallbackHeader) {
		t.Fatalf("fallback: %v\n%s", err, d.Summary)
	}
}

// Recent user intent is what the session was asked: the person's words, and
// in a sub-session its parent's messages. Notices, sub-agents' reports and
// other sessions' messages are not, whether the CLI marked them (role system,
// a harness author, an agent message without a recipient) or they are older
// unmarked text. Messages between agents are no assistant outcome either.
func TestDistillKeepsNoticesAndForwardedMessagesOutOfUserIntent(t *testing.T) {
	text := func(role, text string) domain.Event {
		return domain.Event{Kind: domain.EventMessage, Role: role, Blocks: []domain.ContentBlock{{Type: "text", Text: text}}}
	}
	agent := func(role, author, recipient, body string) domain.Event {
		ev := text(role, body)
		ev.AgentMessage, ev.AgentAuthor, ev.AgentRecipient = true, author, recipient
		return ev
	}
	cir := domain.CIRDocument{Envelope: domain.Envelope{SourceProvider: domain.ProviderClaude}, Events: []domain.Event{
		text("user", "Add TOML support to the parser."),
		text("system", "<system-reminder>A Codex-style system notice.</system-reminder>"),
		agent("user", domain.ClaudeCodeHarnessAuthor, "", "Base directory for this skill: /work/skills/review"),
		agent("user", "a1", "", "Another Claude session sent a message:\n<agent-message from=\"a1\">\n[Subagent hand-back] The report follows:\n  MARKED HAND-BACK\n</agent-message>"),
		agent("user", "bridge:session_X", "", "[A message from another Claude session: n]"),
		agent("user", "parent-session", "a1", "PARENT REQUEST to the sub-agent."),
		text("user", "<task-notification>\n<task-id>b1</task-id>\n<status>completed</status>\n</task-notification>"),
		text("user", "Another Claude session sent a message: <agent-message from=\"a2\"> [Subagent hand-back] OLD HAND-BACK </agent-message>"),
		text("user", "The coordinator sent a message while you were working:\nOLD COORDINATOR MESSAGE."),
		text("user", "[Request interrupted by user]"),
		agent("assistant", "/root/reviewer", "/root", "PROVIDER-INTERNAL AGENT MESSAGE"),
		text("assistant", "The parser reads TOML."),
	}}
	d, err := NewRuleDistiller().Distill(context.Background(), cir, nil)
	if err != nil {
		t.Fatal(err)
	}
	users := d.Summary[strings.Index(d.Summary, "Recent user intent:"):strings.Index(d.Summary, "Recent assistant outcomes:")]
	if got := strings.Count(users, "\n- "); got != 3 {
		t.Fatalf("%d user intent items:\n%s", got, d.Summary)
	}
	for _, kept := range []string{"Add TOML support to the parser.", "PARENT REQUEST to the sub-agent.", "OLD COORDINATOR MESSAGE."} {
		if !strings.Contains(users, kept) {
			t.Fatalf("%q was lost:\n%s", kept, d.Summary)
		}
	}
	for _, gone := range []string{"system notice", "Base directory", "MARKED HAND-BACK", "A message from another Claude session", "task-notification", "OLD HAND-BACK", "Request interrupted", "PROVIDER-INTERNAL"} {
		if strings.Contains(d.Summary, gone) {
			t.Fatalf("%q is in the digest:\n%s", gone, d.Summary)
		}
	}
	// A conversation of notices alone falls back to the diagnostic line, which
	// counts and quotes no notice as a request.
	notices := domain.CIRDocument{Envelope: domain.Envelope{SourceProvider: domain.ProviderClaude}, Events: cir.Events[6:7]}
	if d, err := NewRuleDistiller().Distill(context.Background(), notices, nil); err != nil || !strings.Contains(d.Summary, "0 user / 0 assistant messages") || strings.Contains(d.Summary, "task-notification") {
		t.Fatalf("notices alone: %v\n%s", err, d.Summary)
	}
}

// Only top-level bullets of a section become facts: the nested ones are
// indented five spaces, the top-level ones three.
func TestDistillTakesTopLevelBulletsOnly(t *testing.T) {
	d := distillWithSummary(t, `Summary:
2. Key Technical Concepts:
   - Top-level fact one.
     - Nested bullet one.
    - Four spaces still count as top level.
      - Nested bullet two.
   - Top-level fact two.`)
	if strings.Join(d.KeyFacts, "|") != "Top-level fact one.|Four spaces still count as top level.|Top-level fact two." {
		t.Fatalf("facts: %v", d.KeyFacts)
	}
}
