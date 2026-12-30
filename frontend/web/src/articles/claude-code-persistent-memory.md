# Claude Code Persistent Memory: A Complete Guide

Claude Code starts each new session with an empty conversation, but two things carry over without any plugin: the instructions you write in `CLAUDE.md` and the notes Claude keeps in auto memory. The conversation itself comes back only when you resume it. For one person on one computer, that is often enough.

*Written by the maker of CXTHub. Checked on 28 and 29 December 2026 with Claude Code 2.1.358.*

## The three places Claude Code remembers

|  | Instructions | Auto memory | Session |
| --- | --- | --- | --- |
| Who writes it | You | Claude | Both of you, by working |
| Where it is | `./CLAUDE.md`, `.claude/rules/`, `~/.claude/CLAUDE.md` | `~/.claude/projects/<project>/memory/` | `~/.claude/projects/<project>/<session>.jsonl` |
| When it loads | Every session; a rule with a path only when Claude works with a matching file | The index, every session | Only when you resume |
| How much loads | The whole file; aim for under 200 lines | The first 200 lines or 25 KB of `MEMORY.md`, whichever comes first | The conversation so far |
| How long it lasts | Until you change it | Until you or Claude delete it | 30 days after the last use by default; without a limit in the Code tab of the desktop app |
| Who else gets it | Everyone, if you commit the files in the project | Nobody | Nobody |

Two more files count as instructions. `CLAUDE.local.md` holds your own notes for one project; add it to `.gitignore` so that it stays out of Git. `AGENTS.md` is read when there is no `CLAUDE.md` or `CLAUDE.local.md` in the folder or above it; `~/.claude/CLAUDE.md` does not count. A `CLAUDE.md` in a subfolder loads when Claude works with a file there.

The paths and limits come from the Claude Code documentation on [memory](https://code.claude.com/docs/en/memory) and [sessions](https://code.claude.com/docs/en/sessions).

## One fact in each place: what a new session knows

We gave a small project three facts.

- In `CLAUDE.md`: release branches are named `release/YYYY-MM`.
- In auto memory: the staging database is reset every Monday at 06:00 UTC.
- Said during a session: the bank blocks our key for an hour after five rejected requests.

A new session in the same folder knew the first two and answered UNKNOWN to the third. The resumed session knew all three. A new session in a second clone knew only the first. Two runs of each gave the same answers.

The third fact is the one that hurts. Somebody said it once, it shaped the code, and no new session knows it.

## Set up built-in memory in ten minutes

**1. Write a short `CLAUDE.md`.** Run `/init` for a first version, then cut it. Keep what Claude cannot work out from the code: commands, conventions, and traps.

```markdown
# Orders

- Run `npm test` before every commit.
- Amounts are integers in cents.
- Release branches are named release/YYYY-MM.
- Never retry a request the bank rejected. Five rejections block our key for an hour.
```

**2. Check that it loads.** Run `/context all` and look under **Memory files**. If a file that should load at the start is missing there, Claude cannot see it.

**3. Tell Claude what to keep.** Say “Remember that the staging database is reset every Monday.” Claude writes a small Markdown file and adds one line to `MEMORY.md`. Run `/memory` to read, change or delete what it saved.

**4. Keep transcripts longer if you use them.** Session files are deleted after 30 days without use, except those from the Code tab of the desktop app. In `~/.claude/settings.json`:

```json
{
  "cleanupPeriodDays": 90
}
```

**5. Name the sessions you will come back to.** Use `/rename`, then `claude --resume <name>`.

## What memory will not do

- **It does not enforce anything.** Instructions are context that Claude tries to follow. To block an action, write a hook.
- **It does not save everything.** Claude decides what is worth a note. It skips what it can read from the code or Git.
- **It does not travel.** Auto memory belongs to one repository on one computer. Worktrees share it. In our test a second clone did not.
- **It goes stale.** A wrong note is repeated with confidence. Once a month, open the notes with `/memory` and delete the ones that are no longer true.

## When you need more than this

Built-in memory is the right choice if you work alone, on one computer, and your questions are about rules. Look further when one of these happens:

- **A teammate needs what your agent knows.** Start with what can be committed. See [How to Share Claude Code Memory Across Your Engineering Team](https://cxthub.io/guide/claude-code-shared-memory).
- **You ask why an old change was made.** The answer is in a conversation, and it should be reachable from the commit. See [How to Attach Claude Code Sessions to Git Commits](https://cxthub.io/guide/claude-code-git-commits).
- **You switch between Claude Code and Codex.** Each keeps its own memory. See [How to Share Context Between Claude Code and Codex](https://cxthub.io/guide/claude-code-to-codex).
- **You want notes written for you from every session.** That is what memory plugins do. See [Best Claude Code Memory Tools for Engineering Teams](https://cxthub.io/guide/claude-code-memory-tools).

A useful order: write the rule down, let Claude keep the small facts, and link the conversation for the reasons.

Next: [How to Share Claude Code Memory Across Your Engineering Team](https://cxthub.io/guide/claude-code-shared-memory)
