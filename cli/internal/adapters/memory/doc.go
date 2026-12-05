// Package memory writes the summaries cxt keeps of a session at its commits:
// a digest of what was said in the segment that ends at the commit, after the
// tool's memory files when they can be read. A summary the tool wrote when it
// compacted the conversation is never part of one.
//
// ClaudeMemorySource reads Claude Code's MEMORY.md and CodexMemorySource reads
// the summaries Codex keeps of its sessions. RuleDistiller turns either, or a
// conversation, into a summary by fixed rules, and SessionSummarizer writes a
// session's summary for each segment that ends at a commit.
package memory
