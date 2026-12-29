# Why Claude Code Keeps Forgetting Your Project

Most of the time nothing was forgotten: the information was never loaded. Check four things in this order. Did you start in the right folder? Was the instruction file loaded? Is this a new session or a resumed one? Is auto memory on? `/context all` answers the second question in a few seconds.

*Written by the maker of CXTHub. Checked on 28 and 29 December 2026 with Claude Code 2.1.358.*

## 1. The folder you started in

Claude Code reads `CLAUDE.md` from the folder you start in and from the folders above it. Files in folders below are read later, when Claude opens something there.

We put a different code word in each instruction file of a small repository and asked new sessions which words they knew.

| Where the session started | Root `CLAUDE.md` | `CLAUDE.md` in `api/` |
| --- | --- | --- |
| The root of the repository | Known | Unknown |
| The root, after Claude read a file in `api/` | Known | Known |
| `api/` | Known | Known |
| `web/`, a folder beside `api/` | Known | Unknown |
| The folder above the repository | Unknown | Unknown |
| The folder above, after Claude read a file in `api/` | Known | Known |

The folder above is the usual surprise. If you start Claude in a folder that holds several repositories, it begins without any of their instructions. It gets those of one repository when it opens a file there, and by then it may have planned the work.

**Fix:** start in the repository. Put rules that everyone needs in the root file.

## 2. The file that was not loaded

Run `/context all` and look under **Memory files**. If your file is not listed, look for one of these causes:

- **It has another name.** By default, `AGENTS.md` is read only when there is no `CLAUDE.md` or `CLAUDE.local.md` in the folder or above it, and only since Claude Code 2.1.277. In our test a repository with both `CLAUDE.md` and `AGENTS.md` loaded only `CLAUDE.md`. To read both, write `@AGENTS.md` in the `CLAUDE.md`.
- **It is a personal file.** `CLAUDE.local.md` is meant to stay out of Git, so a second clone or a colleague does not have it.
- **It waits for its files.** A rule in `.claude/rules/` with `paths:` at the top loads when Claude works with a matching file, and a `CLAUDE.md` in a subfolder when Claude works there.
- **It is somewhere else.** Imports with `@path` go four levels deep and no further.

If the file is listed and Claude still does something else, loading is not the problem. The instruction may be vague, or another line may contradict it. “Run `npm test` before every commit” works better than “test your changes”. A rule that must never be broken belongs in a hook.

## 3. A new session, or a compacted one

A new session starts with an empty conversation. What you explained yesterday is not in it. `claude --continue` opens the last session of the folder again. If it was compacted, you get its summary and the latest messages instead of the whole text.

Long sessions lose detail too. When the conversation gets close to its limit, Claude Code replaces it with a summary. This is what remains:

| Comes back in full | Comes back as part of a summary |
| --- | --- |
| The root `CLAUDE.md` | What you said during the session |
| Rules without `paths:` | Command output and file contents |
| What auto memory loads at the start | `CLAUDE.md` files in subfolders and rules with `paths:`, until Claude works in that subfolder or with a matching file again |

**Fix:** write a decision down when you make it. If you see the limit coming, run `/compact` yourself and say what to keep: `/compact keep the test results and the reason we dropped the queue`.

## 4. Auto memory

Claude keeps notes about a repository in `~/.claude/projects/<project>/memory/`. Run `/memory` to see whether it is on and what is in it.

- **Nothing is there.** Claude saves what it judges useful later. Say “remember that...” to be sure.
- **It is there, but too far down.** The first 200 lines or 25 KB of `MEMORY.md` load at the start, whichever comes first. The rest waits until Claude opens it.
- **It is there, but not in this clone.** The notes belong to one repository folder and its worktrees. A second clone starts without them.
- **It is off.** Look for `autoMemoryEnabled` in your settings or `CLAUDE_CODE_DISABLE_AUTO_MEMORY` in your environment.
- **It is wrong.** An old note can be repeated for months. Delete it.

## A two-minute check

Copy this into a new session in the project folder:

```text
Without opening any file: which instructions and notes about this project
do you already have? List each with the file it came from.
```

Then compare the answer with `/context all`. What is missing from both is not written down in a place that loads at the start.

## When it is not Claude that forgot

There is one kind of forgetting that no setting can undo. A colleague’s session learned something, and yours never had it. Or you learned it yourself, did not use the session for 30 days, and Claude Code has deleted its file. To keep files longer from now on, raise `cleanupPeriodDays`.

For these, first try the cheap way: one sentence in the commit message. If people still ask, keep the conversation with the commit. See [How to Attach Claude Code Sessions to Git Commits](https://cxthub.io/guide/claude-code-git-commits).

**Find out what your project loads.** Run `/context all` now, before you add another line to `CLAUDE.md`.

Next: [Claude Code Persistent Memory: A Complete Guide](https://cxthub.io/guide/claude-code-persistent-memory)
