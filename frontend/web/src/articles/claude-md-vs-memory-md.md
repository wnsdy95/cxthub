# CLAUDE.md vs MEMORY.md vs Session History

`CLAUDE.md` holds rules you write for everyone. `MEMORY.md` is the index of notes Claude writes for itself, on your computer. Session history is the record of what was said and done. Put a rule in the first, leave small facts to the second, and go to the third when you need to know why.

*Written by the maker of CXTHub. Checked on 28 and 29 December 2026 with Claude Code 2.1.358.*

## Side by side

|  | `CLAUDE.md` | `MEMORY.md` | Session history |
| --- | --- | --- | --- |
| Who writes it | You | Claude | You and Claude, by working |
| Where it is | In the repository | `~/.claude/projects/<project>/memory/` | `~/.claude/projects/<project>/` |
| Read by a new session | Yes, the whole file | Yes, the first 200 lines or 25 KB | No, only when you resume |
| Reaches your teammates | Yes, once you commit it | No | No |
| Deleted | When you delete it | When you or Claude delete it | After 30 days without use, unless you change that |
| Good for | “Always do this” | “By the way, this is how it is here” | “Why did we do that?” |

The facts are from the Claude Code pages on [memory](https://code.claude.com/docs/en/memory) and [sessions](https://code.claude.com/docs/en/sessions).

## Three examples

**A coding rule.** “Amounts are integers in cents.” Everyone needs it, in every session. It belongs in `CLAUDE.md`.

**A personal preference.** “Explain the plan before you edit.” It is yours, not the team’s. Write it in `~/.claude/CLAUDE.md`, which applies to all your projects, or tell Claude to remember it, which works only in this repository.

**An investigation.** “Uploads stop after a 4xx answer because the bank blocks our key for an hour after five rejected requests. We found it in the bank’s log on Tuesday.” The rule in it, never retry a rejected upload, can go in `CLAUDE.md`. How you found out, what you tried first and what you ruled out stay in the session.

If you put the whole third example in `CLAUDE.md`, every session pays for reading it. If you put it nowhere, the next person removes the check.

## What MEMORY.md looks like

We told Claude to remember one fact. It made two files. `MEMORY.md` got one line:

```markdown
- [Staging DB weekly reset](staging-db-weekly-reset.md) — reset every Monday 06:00 UTC
```

The fact itself went into `staging-db-weekly-reset.md` beside it. A new session loads the index and opens the other file when it needs it. Run `/memory` to see and edit both.

## The limits of auto memory

- **It stays on one computer.** All worktrees of a repository share it. A second clone does not: in our test a session in another clone knew the rule from `CLAUDE.md` and nothing from memory.
- **Claude chooses.** It leaves out what it can read from the code or from Git, and it may leave out what you thought was important. Say “remember that...” when it matters.
- **Only the top is loaded.** After 200 lines or 25 KB of `MEMORY.md`, whichever comes first, the rest waits until Claude opens it.
- **It can be wrong for a long time.** Nobody reviews it in a pull request.
- **It holds conclusions.** The evidence is in the session, and the session is deleted first.

## The limits of CLAUDE.md

- **It is advice, not a lock.** Claude can still do something else. To block a command, use a hook.
- **Length costs attention.** Anthropic suggests fewer than 200 lines. Move the details to `.claude/rules/` and give each rule a `paths` field, so that it loads only when Claude works with matching files, or to a second `CLAUDE.md` in a subfolder, which is read when Claude works there.
- **It needs an owner.** Rules nobody deletes start to contradict the code.

## Decide in three questions

1. Should every future session follow it? Write it in `CLAUDE.md` and commit it.
2. Is it useful to you, in this repository and on this computer? Tell Claude to remember it.
3. Will somebody ask why? Put one sentence in the commit message and keep the session.

The third one is the weak spot of the built-in tools: a teammate cannot open a session that is only on your computer, and once you have not used it for 30 days, neither can you. You can raise the limit, export the session, or link sessions to commits with a tool such as CXTHub.

**Sort one file today.** Open your `CLAUDE.md`, and move every line that explains a single change to that change’s commit or pull request.

Next: [How to Share Claude Code Memory Across Your Engineering Team](https://cxthub.io/guide/claude-code-shared-memory)
