// Package capture masks secrets in session content before cxt uploads it.
//
// It applies the .cxtsecrets values, pattern scrubbing and the repository's
// masking settings. It also finds Codex rollout files for the memory readers
// and reads and writes the team's settings folders (.claude, .agents, .codex).
package capture
