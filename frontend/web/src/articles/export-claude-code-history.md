# How to Export Claude Code Conversation History

Type `/export notes.txt` in the session. Claude Code writes the conversation as plain text, with each command reduced to a line such as “Ran 3 shell commands”. Lines that Claude changed in files are in it too, and so is the output of commands you ran yourself with `!`. If you need the commands and their output as well, copy the session’s `.jsonl` file. In both cases, read the result before you send it to anyone.

*Written by the maker of CXTHub. Checked on 28 and 29 December 2026 with Claude Code 2.1.358 on Linux.*

## Which export do you need?

| You want to | Use | What you get |
| --- | --- | --- |
| Send somebody the discussion | `/export notes.txt` | Requests, answers and the lines Claude changed; no output of the commands Claude ran |
| Keep everything, or resume later | A copy of the `.jsonl` file | The conversation with its command output; subagents and very long output are in the folder of the same name beside it |
| Read or search it with the commands | The `jq` line below | Markdown |
| Get a short summary | `claude -p --resume <id>` | A new text, written by the model |
| Never think about it again | A `SessionEnd` hook | A copy of every session |

We exported one session with three requests in the first two ways. The complete file was 225 KB and the text from `/export` was 3 KB.

## Export one conversation as text

Open the session with `claude --resume`, then:

```text
/export upload-decision.txt
```

The file is written to the folder you are in. Without a name, a menu lets you copy the text to the clipboard. A file that already exists is not overwritten. If Claude Code compacted the session, the file holds only what the compaction kept and what came after; the earlier requests and answers are still in the `.jsonl` file. The command works only in an interactive session, not with `claude -p`.

## Send only the part that matters

In our session, a customer needed to know one thing: why uploads stop after a rejected request. That was the second of three requests, so we cut the rest:

```bash
sed -n '/^❯ Next: src/,/^❯ Without/{/^❯ Without/!p;}' upload-decision.txt > for-customer.txt
```

Each request starts with `❯` in the file, and with `>` on a plain Linux console. The two patterns are the first words of the request you want and of the one after it. Any text editor does the same. What matters is the order: export, cut, read, then send.

## Check for things that should not leave

We made a file with made-up secrets and let Claude Code print it in a session. The session’s `.jsonl` file then held every one of them, each one twice. The requests and answers alone held none, because Claude did not repeat them.

This search finds the common shapes:

```bash
grep -nEio "AKIA[0-9A-Z]{16}|(gh[pousr]|github_pat)_[A-Za-z0-9_]{20,}|(sk|xox[a-z])[-_][A-Za-z0-9_-]{16,}|BEGIN [A-Z ]*PRIVATE KEY|://[^/ :]*:[^@ ]+@|bearer [A-Za-z0-9._-]{20,}|(pass|passwd|password|secret|token|key)[\"' ]*[:=]" for-customer.txt
```

It cannot find a customer’s name, a phone number or a password that somebody wrote in a sentence. It can also miss a long address with a password in it, because the export breaks lines at 80 characters. Read for those yourself:

- names, addresses and numbers from test data or logs;
- addresses of internal servers;
- code from another repository;
- remarks about people.

If you find a real key, removing it from the export is not enough. Replace the key.

## Export with the commands, as Markdown

This prints the requests, the answers and the commands of one session. It needs `jq`.

```bash
jq -r 'select(.type=="user" or .type=="assistant") | .type as $who
  | .message.content
  | if type=="string" then "## \($who)\n\n\(.)\n"
    else .[]
      | if .type=="text" then "## \($who)\n\n\(.text)\n"
        elif .type=="tool_use"
        then "    \(.name): \(.input.command // .input.file_path // "")"
        else empty end
    end' <session-id>.jsonl > session.md
```

The file is in `~/.claude/projects/<project>/`. Its format is internal to Claude Code and can change in any version, so check the output after an update. [SpecStory](https://github.com/specstoryai/getspecstory) is a free tool that keeps such Markdown files up to date for you, for several agents.

## Ask for a summary instead

```bash
claude -p --resume <session-id> --output-format json \
  "List what we changed, why, and what is still open. Ten lines." | jq -r '.result'
```

This sends the conversation to the model again, so it costs tokens. A summary is an interpretation. Keep the original if somebody may ask how you know.

## Copy every session automatically

Claude Code deletes a session you have not used for 30 days, except those from the Code tab of the desktop app. A hook can keep a copy. In `~/.claude/settings.json`:

```json
{
  "hooks": {
    "SessionEnd": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "mkdir -p ~/claude-archive && cp \"$(jq -r .transcript_path)\" ~/claude-archive/"
          }
        ]
      }
    ]
  }
}
```

We ran it, and the file was in the folder when the session closed. The copies hold the conversation with its command output, so protect the folder as you would protect the originals. This hook does not copy the folder with the subagents and very long output. If keeping them longer is all you need, raise `cleanupPeriodDays` instead.

## If you export every week

Exporting is a good answer to one request from one person. If teammates ask often, share the part of the session that belongs to each commit and leave the files where they are. See [How to Share Claude Code Sessions With Your Teammates](https://cxthub.io/guide/share-claude-code-sessions).

**Try it on your last session.** Export it, run the search, and count what you would not have wanted to send.

Next: [How to Prevent Sensitive Data Leaks in AI Agent Memory](https://cxthub.io/guide/agent-memory-privacy)
