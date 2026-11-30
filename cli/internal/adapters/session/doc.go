// Package session writes a conversation as a new Claude Code or Codex session
// file, so that `cxt fork` can continue it in that tool.
//
// A Claude Code session goes under ~/.claude/projects and is resumed with
// "claude --resume <id>"; a Codex session goes under ~/.codex/sessions and is
// resumed with "codex resume <id>".
package session
