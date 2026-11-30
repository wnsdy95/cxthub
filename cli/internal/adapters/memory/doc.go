// Package memory writes the summaries cxt gives a session: the agent's own
// compaction summary in the conversation followed by what was said after it,
// else the tool's memory files followed by a digest of the conversation, else
// a digest of the conversation alone.
//
// ClaudeMemorySource reads Claude Code's MEMORY.md and CodexMemorySource reads
// the summaries Codex keeps of its sessions. RuleDistiller turns either, or a
// conversation, into a summary by fixed rules, and SessionSummarizer writes a
// session's summary at each point one is wanted.
package memory
