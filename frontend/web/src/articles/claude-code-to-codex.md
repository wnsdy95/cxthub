# How to Share Context Between Claude Code and Codex

Share the rules with one `AGENTS.md` file that both tools read. Share a task in progress with a short handoff note, or by rebuilding the Claude Code conversation as a Codex session. Memory notes, permissions and the model’s private reasoning do not move between the two.

*Written by the maker of CXTHub. Checked on 28 December 2026 with Claude Code 2.1.358, Codex CLI 0.180.0 and cxt 0.6.1.*

## Share the rules: one file for both

Codex reads `AGENTS.md`. Claude Code reads it too, from version 2.1.277, but by default only when there is no `CLAUDE.md` in the folder or above it. We checked that: with only `AGENTS.md` a new session knew its content, and with a `CLAUDE.md` beside it the session did not.

If you have both files, import one from the other. This is the whole `CLAUDE.md`:

```markdown
@AGENTS.md
```

Then write shared rules in `AGENTS.md` only. The [Claude Code memory page](https://code.claude.com/docs/en/memory) lists the cases where the file is not read.

## Share a task: a failing test as the example

Alex asks Claude Code about a failing test. A due date comes out a day early in the week the clocks change. Claude finds the cause: the code counts days in local time and then prints the date in UTC. It proposes a fix but changes nothing, because a colleague will continue in Codex.

What does Codex need? Not the whole conversation. Five lines do most of the work:

```text
Goal: dueDate() returns the day in Berlin, never the day in UTC.
Reproduce: npm test, one failure in test/due.test.js.
Cause: src/due.js counts in local time, then toISOString() prints UTC.
Tried: a version that takes the Berlin calendar day first. It passed in
       four time zones as a copy; it is not in the repository yet.
Next: apply it, add the case 2026-10-22T22:30:00Z -> 2026-10-28, run npm test.
```

Ask Claude Code for exactly these five lines before you close the session, save them as `HANDOFF.md`, and start Codex with “Read HANDOFF.md and continue”. Delete the file when the task is done.

## Rebuild the conversation as a Codex session

When the note is too thin, `cxt`, the command-line tool of CXTHub, can write the conversation as a new Codex session on your computer. It reads the conversation from the server, so [install cxt and connect the repository](https://cxthub.io/guide#setup) first. A session that ended before you did that is not on the server yet: upload it with `cxt push claude <session id>`. With the session on the server, run:

```bash
cxt fork claude <session id> --to codex
codex resume <new session id>
```

The first command prints the second with its ID filled in. Add `--at <commit>` to stop the conversation at a commit. A teammate can do the same with your session, but only up to the last commit you pushed. The session in this example made no commit, so only Alex can rebuild it.

We did this with the session above and counted what arrived in the Codex file:

| In the Claude Code session | In the Codex session |
| --- | --- |
| 1 message from the person | 1 |
| 1 answer from Claude | 1 |
| 5 tool calls, such as running the tests | 5, four of them as shell commands |
| 5 tool results | 5 |
| 3 blocks of private reasoning | 0 |

We checked the file, not the next turn: our test computer had no Codex account. Expect the first reply to depend on the model you pick there.

## What does not carry over

- **Private reasoning.** Only the tool that made it can read it. If the session file also holds a readable summary of the reasoning, that summary arrives as a normal message. Ours held none. If a conclusion matters, get it into an answer before you hand over.
- **Auto memory.** Claude’s notes stay in `~/.claude`. Copy the lines you need into the note.
- **Permissions and hooks.** Each tool keeps its own settings. Codex will ask again.
- **MCP servers.** Add them to each tool. `cxt setup` writes the CXTHub server into both, and you sign in once per tool.
- **Tool names.** A call to a tool that Codex does not have stays in the history under its old name. Codex cannot run it again.
- **Very long conversations.** The oldest turns are left out when they do not fit, and a line says how many events are missing. If you stopped the conversation at a commit and the session has a summary there, the summary takes their place.

## Going the other way

The same command takes a Codex session: `cxt fork codex <session id> --to claude`. Since both tools can read a repository, the note works in both directions without any tool.

## Which one to use

- **The next step is clear:** the five-line note. It is faster to read, for a person and for a model.
- **The next person will ask “did you try...?”:** rebuild the session, so the attempts and their output are there.
- **You switch tools every day:** keep the rules in `AGENTS.md` and commit often. Each commit is a clean point to continue from.

**Hand over one task.** Pick a failing test, write the five lines, and let the other tool finish it.

Next: [How to Share Claude Code Memory Across Your Engineering Team](https://cxthub.io/guide/claude-code-shared-memory)
