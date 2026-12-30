package memory

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// RuleDistiller is the deterministic, rule-based MemoryDistiller implementation (compatibility rules).
//
// A provider compact summary or native memory is the long-term baseline. The
// meaningful conversation accumulated after that baseline is retained as a
// deterministic bounded delta. The same (cir, native) pair always produces
// the same digest.
type RuleDistiller struct{}

// NewRuleDistiller creates a RuleDistiller.
func NewRuleDistiller() *RuleDistiller { return &RuleDistiller{} }

// Distill generates a MemoryDigest from CIR(+native). Deterministic.
//
// Summary baseline priority:
//  1. The agent's latest context-compression summary (Claude isCompactSummary / Codex compacted.message).
//  2. Native memory ingestion (memory file created by the provider CLI).
//  3. Rules-based self-distillation (statistical summary — fallback).
//
// Baselines do not replace later conversation. A bounded extractive delta is
// appended after the latest valid compaction summary, or after native memory
// when no valid provider summary exists.
//
// SessionSummarizer gives it a segment without compaction summaries
// (domain.SegmentConversation), so a commit's summary never stands on one.
func (d *RuleDistiller) Distill(_ context.Context, cir domain.CIRDocument, native *domain.NativeMemory) (domain.MemoryDigest, error) {
	compactSummary := ""
	compactSummaryAt := -1
	var userMsgs, asstMsgs int
	firstUser := ""
	toolSet := map[string]struct{}{}
	for i, ev := range cir.Events {
		switch ev.Kind {
		case domain.EventMessage:
			if ev.CompactSummary && len(ev.Blocks) > 0 && ev.Blocks[0].Text != "" {
				// cxt-synthesized seed digests carry the CompactSummary marking but
				// are bounded copies of inherited memory, not the agent's cumulative
				// compression — promoting one here would source memorize from
				// boilerplate and mislabel it as agent-written (#38).
				// The provider's closing paragraphs speak to the session it
				// compacted, not to any reader of its memory.
				candidate := domain.WithoutProviderContinuation(domain.LatestProviderCompactionGeneration(ev.Blocks[0].Text))
				if !containsSyntheticSeedText(candidate) {
					compactSummary = candidate // last wins: newest cumulative summary
					compactSummaryAt = i
				}
			}
			if ev.Role == "user" && userIntent(ev, messageText(ev.Blocks)) {
				userMsgs++
				if firstUser == "" && len(ev.Blocks) > 0 {
					firstUser = ev.Blocks[0].Text
				}
			} else if ev.Role == "assistant" {
				asstMsgs++
			}
		case domain.EventToolCall:
			toolSet[ev.ToolName] = struct{}{}
		}
	}
	tools := make([]string, 0, len(toolSet))
	for t := range toolSet {
		tools = append(tools, t)
	}
	sort.Strings(tools)

	if compactSummary != "" {
		// Claude compression summaries usually contain stable numbered sections
		// (empirically 42/43 samples used "Key Technical Concepts" and "Pending Tasks").
		// Parse the latest occurrence because summaries are cumulative.
		facts, tasks := extractSummarySections(compactSummary)
		structured := len(facts) > 0 || len(tasks) > 0
		if len(facts) == 0 {
			facts = tools // unstructured summary (different format) — maintain existing fallback
		}
		// The conversation after the summary follows it under its own header.
		// Native memory is not read here: the provider's summary is the
		// baseline, and native provenance never becomes a key fact.
		suffix := extractiveConversationDigest(cir.Events[compactSummaryAt+1:], domain.ExtractiveConversationDeltaHeader)
		return domain.MemoryDigest{
			// Provider-written compaction memory is already the authoritative
			// distilled state. Keep it as the provider wrote it, less its
			// closing paragraphs; seed and instruction-file renderers apply
			// their own prompt budgets.
			Summary:  domain.AppendExtractiveConversationDelta(compactSummary, suffix),
			KeyFacts: facts,
			// When structure extraction succeeds, this list becomes the merge authority (parent completion not inherited).
			OpenTasks:          tasks,
			TasksAuthoritative: structured,
		}, nil
	}
	if native != nil {
		// Native memory is a baseline, not a replacement for work performed in
		// the current session after that memory was produced. Scope is consumed by
		// the app layer; the immutable digest keeps the baseline for portability.
		return domain.MemoryDigest{
			Summary: domain.AppendExtractiveConversationDelta(native.Text, extractiveConversationDigest(cir.Events, domain.ExtractiveFallbackHeader)),
		}, nil
	}
	// Codex compaction bodies can be provider-encrypted while payload.message is
	// empty. The raw CIR is still losslessly available, so preserve a bounded
	// extractive digest of meaningful conversation instead of reducing memory to
	// counters and tool names. This is intentionally deterministic: content hashes
	// must not depend on an external model or provider-owned decryption.
	summary := extractiveConversationDigest(cir.Events, domain.ExtractiveFallbackHeader)
	if summary == "" {
		// Empty/non-conversational documents retain the old diagnostic fallback.
		// Storage artifacts are the English data layer, independent of UI language.
		summary = fmt.Sprintf("session summary: branch %q · %d user / %d assistant messages · tools %v · first request: %q",
			cir.Envelope.GitBranch, userMsgs, asstMsgs, tools, truncate(firstUser, 120))
	}
	return domain.MemoryDigest{
		Summary: summary,
	}, nil
}

const (
	extractiveDigestMaxRunes = 16000
	extractiveItemsPerRole   = 6
)

// extractiveConversationDigest preserves recent user intent and assistant
// outcomes, under header: after the provider's compaction summary, or in
// place of one that is unavailable. Tool calls/results and compact-summary
// events are excluded; the latter already have a higher-priority path above
// and synthetic branch seeds can be very large. So are the user-side
// messages that are not what the session was asked (userIntent: notices,
// sub-agents' reports, other sessions' messages) and messages between agents
// on the assistant's side. Of the assistant's texts only the answers that
// close a turn are taken (sessionTurn). Selection is recent-first but
// rendered chronologically.
func extractiveConversationDigest(events []domain.Event, header string) string {
	var users []string
	// The first events may continue a turn that began before them.
	turns, last := []sessionTurn{{asked: true}}, ""
	for _, ev := range events {
		turn := &turns[len(turns)-1]
		if ev.Kind == domain.EventToolCall {
			turn.answer, turn.wrote = "", turn.wrote || writesWork(ev)
			continue
		}
		if ev.Kind != domain.EventMessage || ev.CompactSummary {
			continue
		}
		text := messageText(ev.Blocks)
		if text == "" || isSyntheticSeedText(text) {
			continue
		}
		switch ev.Role {
		case "user":
			asked := userIntent(ev, text)
			if asked {
				users = appendRecentDistinct(users, text, extractiveItemsPerRole)
			}
			turns = append(turns, sessionTurn{asked: asked})
		case "assistant":
			if !ev.AgentMessage {
				turn.answer, last = text, text
			}
		}
	}
	var assistants []string
	for index, turn := range turns {
		// A segment ends with the turn its commit was made in.
		if turn.asked || turn.wrote || index == len(turns)-1 {
			assistants = appendRecentDistinct(assistants, turn.answer, extractiveItemsPerRole)
		}
	}
	if len(assistants) == 0 {
		assistants = appendRecentDistinct(assistants, last, extractiveItemsPerRole)
	}
	if len(users) == 0 && len(assistants) == 0 {
		return ""
	}
	for {
		digest := domain.RenderExtractiveConversation(header, users, assistants)
		if utf8.RuneCountInString(digest) <= extractiveDigestMaxRunes {
			return digest
		}
		// The oldest go: the last answer tells how the conversation ended.
		if len(users) >= len(assistants) {
			users = users[1:]
		} else {
			assistants = assistants[1:]
		}
	}
}

// sessionTurn is what runs from one user-side message to the next. answer is
// the text that closes it: a text with a tool call after it is a note on what
// comes next. The answer counts when a person or a parent agent began the
// turn (asked), or when the turn wrote a file or made a commit (wrote);
// otherwise it answers a notice after which nothing was done.
type sessionTurn struct {
	asked, wrote bool
	answer       string
}

// writesWork reports whether a tool call writes a file or makes a commit.
func writesWork(call domain.Event) bool {
	if call.ToolName == "apply_patch" {
		return true
	}
	command, _ := call.Input["command"].(string)
	return call.ToolName == "shell" && domain.MakesCommit(command)
}

// userIntent reports whether a user-role message is what the session was
// asked: the person's words or, in a sub-session, its parent's request or
// message, which names the sub-agent as its recipient. A notice the tool
// wrote (a harness author), a sub-agent's report and another session's
// message are not. Messages converted without these marks are told apart by
// their text, the single fallback (domain.UserIntentText).
func userIntent(ev domain.Event, text string) bool {
	if ev.AgentMessage {
		return ev.AgentRecipient != "" && !domain.HarnessAuthor(ev.AgentAuthor)
	}
	return domain.UserIntentText(text)
}

func messageText(blocks []domain.ContentBlock) string {
	var parts []string
	for _, block := range blocks {
		if block.Type != "text" || strings.TrimSpace(block.Text) == "" {
			continue
		}
		parts = append(parts, strings.TrimSpace(block.Text))
	}
	return strings.Join(parts, "\n")
}

func isSyntheticSeedText(text string) bool {
	t := strings.TrimSpace(text)
	// Resume seeds start life as CompactSummary events, but materializing into a
	// provider rollout and re-capturing them yields plain user messages (measured
	// in real Codex digests) — match the boilerplate by prefix as well. Harness
	// environment_context blocks are machine-generated state, not user intent.
	return domain.IsAgentContextPackageText(t) || strings.HasPrefix(t, "[cxt seed] Branch-switch context:") ||
		strings.HasPrefix(t, "[cxt] This session was resumed from a branch context seed.") ||
		strings.HasPrefix(t, "<environment_context>")
}

// containsSyntheticSeedText rejects an agent-written compaction summary that
// has recursively swallowed a cxt seed. Treating it as a new authoritative
// generation creates summary-of-summary amplification on every resume. The raw
// recent conversation remains available to the deterministic extractive
// fallback, while older project memory stays in provenance fragments.
func containsSyntheticSeedText(text string) bool {
	if isSyntheticSeedText(text) {
		return true
	}
	return strings.Contains(text, "[cxt] This session was resumed from a branch context seed.") ||
		strings.Contains(text, "[cxt seed] Branch-switch context:") ||
		strings.Contains(text, "[cxt context package v1]\n")
}

func appendRecentDistinct(items []string, text string, limit int) []string {
	text = domain.NormalizeExtractiveConversationItem(text)
	if text == "" || (len(items) > 0 && items[len(items)-1] == text) {
		return items
	}
	items = append(items, text)
	if len(items) > limit {
		items = items[len(items)-limit:]
	}
	return items
}

// extractSummarySections extracts the top-level bullets from the KeyFacts ("Key Technical Concepts") and OpenTasks ("Pending Tasks") sections of a compression summary. It accumulates summaries, so it writes the last occurrence of each section. For unstructured text, it returns an empty result (fallback for the caller). Deterministic.
func extractSummarySections(summary string) (facts, tasks []string) {
	lines := strings.Split(summary, "\n")
	facts = sectionBullets(lines, lastSectionStart(lines, "key technical concepts"))
	tasks = sectionBullets(lines, lastSectionStart(lines, "pending tasks"))
	return facts, tasks
}

// numberedHeader determines if a section header is in the "N. Title:" format (indented by 3 spaces or less — section body bullets are indented deeper).
func numberedHeader(line string) bool {
	t := strings.TrimLeft(line, " ")
	if len(line)-len(t) > 3 || len(t) < 3 || t[0] < '1' || t[0] > '9' {
		return false
	}
	i := 1
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	return i+1 < len(t) && t[i] == '.' && t[i+1] == ' '
}

// lastSectionStart returns the index of the last line containing a numbered header with the titleLower (or -1 if none).
func lastSectionStart(lines []string, titleLower string) int {
	start := -1
	for i, ln := range lines {
		if numberedHeader(ln) && strings.Contains(strings.ToLower(ln), titleLower) {
			start = i
		}
	}
	return start
}

// sectionBullets collects the top-level bullets from the line after the section start to the line before the next numbered header. It takes only the first line of each bullet (ignoring consecutive line breaks for detailed descriptions) and strips markdown emphasis.
func sectionBullets(lines []string, start int) []string {
	if start < 0 {
		return nil
	}
	const (
		maxIndent = 4   // Only top-level bullets (empirically 3 spaces indented; nested ones at 5) — nested details are excluded
		maxItems  = 10  // Seed header length limit
		maxLen    = 300 // max length per item (bullet first line)
	)
	var out []string
	for i := start + 1; i < len(lines); i++ {
		if numberedHeader(lines[i]) {
			break
		}
		t := strings.TrimLeft(lines[i], " \t")
		if len(lines[i])-len(t) > maxIndent || !strings.HasPrefix(t, "- ") {
			continue
		}
		item := strings.TrimSpace(strings.ReplaceAll(t[2:], "**", ""))
		if item == "" {
			continue
		}
		out = append(out, truncate(item, maxLen))
		if len(out) >= maxItems {
			break
		}
	}
	return out
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// Ensure RuleDistiller implements outbound.MemoryDistiller.
var _ outbound.MemoryDistiller = (*RuleDistiller)(nil)
