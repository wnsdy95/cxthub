# Where Does Claude Code Store Session History?

Claude Code keeps each session as one file on the computer where you ran it: `~/.claude/projects/<project>/<session-id>.jsonl`. On Windows the folder is `%USERPROFILE%\.claude`. A session you have not used for 30 days is deleted, unless you change that. To find yesterday’s session, run `claude --resume` in the project folder.

*Written by the maker of CXTHub. Checked on 28 and 29 December 2026 with Claude Code 2.1.358 on Linux. The Windows path comes from the documentation.*

## Find yesterday’s session

**From the project folder.** `claude --resume` opens a list. Type to search it, press `Space` to preview a session and `Enter` to open it. If the session is missing, press `Ctrl+W` for the other worktrees of the repository, or `Ctrl+A` for every project on this computer. To go straight back to the last session, use `claude --continue`.

**By something that was said.** The files are plain text, so `grep` works. Search for a few words without quotation marks, because the file writes `"` as `\"`:

```bash
grep -rl "blocks our key" ~/.claude/projects --include="*.jsonl"
```

The file name is the session ID, so you can open what it finds with `claude --resume <session-id>`. If the file is in a `subagents/` folder, the session ID is the name of the folder above it.

**By folder.** The project part of the path is your working folder with every character except A–Z, a–z and 0–9 turned into a hyphen. Sessions from `/srv/orders` are in `~/.claude/projects/-srv-orders/`. Claude’s notes are the exception: they are in the folder named after the main folder of the Git repository, which its subfolders and worktrees share.

## What is where

| What | Path under `~/.claude/` | Deleted after 30 days without use |
| --- | --- | --- |
| The conversation, with commands and their output | `projects/<project>/<session-id>.jsonl` | Yes |
| Conversations of subagents | `projects/<project>/<session-id>/subagents/` | Yes |
| Very long command output | `projects/<project>/<session-id>/tool-results/` | Yes |
| Notes Claude keeps for itself | `projects/<project>/memory/` | No |
| Every prompt you typed, for the up-arrow key | `history.jsonl` | No |

The [documentation of the `.claude` folder](https://code.claude.com/docs/en/claude-directory) has the complete list.

## What one file holds

We looked at a short session: three requests, two commits, eight commands. The file was 225 KB. The words that we and Claude wrote came to about 2 KB. The rest was command output, file contents, the instructions Claude Code sends to the model, and bookkeeping.

Each line is one JSON object. The format is internal and changes between versions, so do not build anything important on it. To get a readable copy, see [How to Export Claude Code Conversation History](https://cxthub.io/guide/export-claude-code-history).

The files are not encrypted. If a command printed a password, the password is in the file.

## Keep sessions longer

Add this to `~/.claude/settings.json` before you need it. A deleted file does not come back.

```json
{
  "cleanupPeriodDays": 180
}
```

The lowest value is 1. Sessions you started or last continued in the Code tab of Claude Desktop are kept until you set a second limit, `desktopSessionCleanupPeriodDays`; after that, the longer of the two limits counts. Claude Code does not delete closed Cowork sessions.

## Why a session is missing

| What you see | Likely reason | What to do |
| --- | --- | --- |
| The list is empty | You are in another folder | Press `Ctrl+A` |
| A session from last month is gone | Nobody used it for 30 days | Nothing brings it back; raise the limit now |
| A session from a script is not listed | `claude -p` sessions are left out of the list | `claude --resume <session-id>` |
| You worked in the browser | Cloud sessions are stored with your account, not on this computer | Open them on claude.ai/code |
| It was on another computer | Nothing syncs these files | Go to that computer, or copy the file |
| A teammate sent you a session ID | The ID only means something on their computer | Ask for an export |

You can open a copied file by its full path: `claude --resume /path/to/file.jsonl`.

## Delete a project’s history

Look first, then delete:

```bash
claude purge ~/work/orders --dry-run
claude purge ~/work/orders
```

This removes the project’s transcripts, the notes in its `memory/` folder, the prompts you typed in the project and the project’s entry in `~/.claude.json`, with the MCP servers you added only for this project. It does not reach worktrees outside the project folder, so run it once for each of them; that also removes the main folder’s entry in `~/.claude.json`. It changes nothing that Anthropic stores.

## When a folder on one computer is not enough

These files answer “what did I do yesterday?” well. They answer “why did we change this in October?” badly: the file may be deleted, it may be on a colleague’s computer, and nothing in Git points to it. For that question, keep the conversation with the commit. See [How to Attach Claude Code Sessions to Git Commits](https://cxthub.io/guide/claude-code-git-commits).

**Do one thing today:** open `~/.claude/settings.json` and set how long you want to keep your sessions.

Next: [How to Share Claude Code Sessions With Your Teammates](https://cxthub.io/guide/share-claude-code-sessions)
