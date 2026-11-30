// Package codec converts Claude Code and Codex session files to and from CIR,
// cxt's tool-neutral conversation format (schemas/cir.schema.json).
//
// ClaudeCodec reads and writes Claude Code's JSONL files and CodexCodec reads
// and writes Codex rollout files. Tool names are mapped between the two tools,
// so that a conversation recorded by one can be continued in the other.
package codec
