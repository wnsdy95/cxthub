package codec

import (
	"regexp"
	"strings"
)

// claude_started.go reads the first message of a Claude Code session that
// another session started in the Claude desktop app. The app writes it as a
// plain user record, with no mark that sets it apart:
//
//	[<system-reminder>…</system-reminder>, 0 to 2 of them, then blank lines]
//	[Task (from the session that started this one):]   (older versions only)
//	Background (from the session that started this one):
//	<the starting session's background, any number of lines>
//
//	Task:
//	<the starting session's task, any number of lines>
//
//	Shared notes folder for this group of sessions (outside the repo; …): <absolute folder>
//
// Every word after the reminders is the starting session's, and the folder
// is a path of this computer. Nothing in it is typed by the person. Only the
// whole shape is read, never a phrase within a line, so a prompt that quotes
// these lines stays the person's.

const (
	claudeStartedTaskHeading       = "Task (from the session that started this one):\n"
	claudeStartedBackgroundHeading = "Background (from the session that started this one):\n"
	claudeStartedTaskLine          = "\n\nTask:\n"
	claudeStartedNotesSeparator    = "\n\nShared notes folder for this group of sessions (outside the repo; "
	claudeReminderOpen             = "<system-reminder>\n"
	claudeReminderClose            = "\n</system-reminder>"
)

// claudeStartedNotesLine is the last line, the shared notes folder. The
// folder holds spaces ("Application Support"), so it runs to the end.
var claudeStartedNotesLine = regexp.MustCompile(`\AShared notes folder for this group of sessions \(outside the repo; [^\n]*\): /[^\n]*/side-session-notes/local_[0-9a-f-]{36}\s*\z`)

// claudeStartedMessage splits the first message of a session another session
// started into the reminders Claude Code put before it, kept as they are,
// and the starting session's words: its background and its task, without the
// notes folder line. ok is false for any text of another shape.
func claudeStartedMessage(text string) (reminders, words string, ok bool) {
	rest := text
	for strings.HasPrefix(rest, claudeReminderOpen) {
		end := strings.Index(rest, claudeReminderClose)
		if end < 0 {
			return "", "", false
		}
		end += len(claudeReminderClose)
		if end < len(rest) && rest[end] != '\n' {
			return "", "", false
		}
		reminders += rest[:end] + "\n"
		rest = strings.TrimLeft(rest[end:], "\n")
	}
	body := strings.TrimPrefix(rest, claudeStartedTaskHeading)
	if !strings.HasPrefix(body, claudeStartedBackgroundHeading) {
		return "", "", false
	}
	notes := strings.LastIndex(rest, claudeStartedNotesSeparator)
	if notes < 0 || !claudeStartedNotesLine.MatchString(rest[notes+2:]) {
		return "", "", false
	}
	words = rest[:notes]
	if !strings.Contains(words[len(claudeStartedBackgroundHeading):], claudeStartedTaskLine) {
		return "", "", false
	}
	return strings.TrimSuffix(reminders, "\n"), words, true
}

// claudeStartedSpeakers gives who wrote each part of such a message: the
// reminders are Claude Code's notice, the words the starting session's
// message, kept as #743 keeps another session's message (in the frame that
// names it, or as one stub line with peerStubs). That session is not named on
// the record, so it is sent by the bare bridge sender.
func claudeStartedSpeakers(text string, peerStubs bool) ([]claudeSpeaker, bool) {
	reminders, words, ok := claudeStartedMessage(text)
	if !ok {
		return nil, false
	}
	var speakers []claudeSpeaker
	if reminders != "" {
		speakers = append(speakers, claudeUserWriter(claudeMarks{IsMeta: true}, "", reminders))
	}
	started := claudeSpeaker{role: "user", agent: true, author: claudeBridgePrefix, text: claudeCrossSessionWords(words, claudeBridgePrefix, "")}
	if peerStubs {
		started.text, started.stub = claudeCrossSessionStubFor("", ""), true
	}
	return append(speakers, started), true
}
