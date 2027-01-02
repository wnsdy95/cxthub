# How to Attach Claude Code Sessions to Git Commits

A session rarely matches a commit. One conversation can produce three commits, and the last half hour may produce none. So attach the part of the conversation that led to each commit, not the whole session. You can do it by hand with a commit trailer, or let a tool cut the session for you.

*Written by the maker of CXTHub. Checked on 28 December 2026 with Claude Code 2.1.358, cxt 0.6.1 and Entire CLI 0.14.1.*

## One session, two commits

We ran one Claude Code session in a small repository.

1. “`parseAmount('1,250.00')` returns 100 instead of 125000. Find out why, fix it and commit.” This became commit `17358ec`, Read thousands separators in amounts.
2. “Stop trying again after a 4xx answer: the bank blocks our key for an hour after five rejected requests.” This became commit `199b8a8`, Do not retry rejected uploads.
3. “Could `upload()` wait between tries?” Claude answered, and nothing was committed.

Someone who looks at `199b8a8` needs step 2. Steps 1 and 3 are noise to them.

## See the split without uploading anything

`cxt segments` reads the session files on your computer and what Git recorded, and prints which part of which session made which commit. It needs no account and no server. It uploads nothing and changes nothing in your repository. Install cxt first, on macOS or Linux:

```bash
curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh
```

Open a new terminal if the installer asks you to. Then ask for the split:

```bash
cd your-repository
cxt segments
```

For the session above it printed this, shortened here:

```text
claude 7999063f-...  28 records, 8 commands
  segment 1    17 records, 5 commands
    commit 17358ec...  linked by printed-number
  segment 2    9 records, 3 commands
    commit 199b8a8...  linked by printed-number
  uncommitted  2 records, 0 commands
```

“Linked by printed-number” means a command in the session printed the commit’s number while the commit was made. It works on sessions from before you installed the tool too, as long as Claude Code still has them. The default is 30 days.

## Attach by hand

If you make a few commits a week, a trailer is enough. Git 2.32 or later can add one without touching the rest of the message:

```bash
git commit -m "Do not retry rejected uploads" \
  --trailer "Session: 7999063f-d3a4-45a1-a9fb-0c8d325a5d9a"
```

You can go back with `claude --resume <session id>`, on your own computer, while the file exists. A teammate cannot. For them, add the sentence that matters to the message:

```text
Do not retry rejected uploads

The bank blocks our key for an hour after five rejected requests,
so stop after a 4xx answer. A 5xx is still tried again.
```

## Attach automatically

Two tools do this from commit to commit. They store the conversation in different places.

|  | CXTHub | Entire CLI |
| --- | --- | --- |
| How the link is made | By reading the session and Git after the fact; your commit message stays as it is | By a trailer, `Entire-Checkpoint: 01MAZ1KP...`, added to the message |
| Where the conversation goes | A CXTHub server, hosted or your own | Git refs in your own remote |
| Two commits, one session | Two segments, and an uncommitted rest | Two checkpoints |
| Who can read it | You, until the commit is on GitHub, and teammates if you turn that on; then whoever may view the repository on CXTHub | Anyone who can fetch the repository, once pushed |

With CXTHub, create the repository on cxthub.io and connect your clone:

```bash
cxt setup https://cxthub.io/<owner>/<repository>
cxt doctor
```

The first `cxt setup` ends as not complete and names the page where you pair the repository with GitHub. Pair it there, run `cxt setup` again, and work as usual. If something is missing later, `cxt doctor` names the problem and, where something can be done, how to fix it.

## What does not get attached

- **Commits made by hand.** They are listed with no session. But if the commit changes every file that Claude Code edited in a turn, CXTHub links that session and says that the link rests on the files. Edits by Codex do not count for this yet.
- **The rest of the session.** The answer that made the last commit belongs to that commit, to its end. What you ask after it belongs to no commit, and no teammate can read it, unless you show it to them. In a private repository you can turn that on; it is off at first.
- **Squashed and rebased commits.** The original numbers are gone from the branch. CXTHub follows a copy through its author time and subject, or through the pull request.
- **Sessions that were deleted.** Nobody can attach a conversation that no longer exists. Raise `cleanupPeriodDays` if you plan to look back further than a month.

## A habit that helps every tool

Commit when one question is settled, and start the next question after the commit. The conversation then splits where a reader would split it. Ask Claude Code to do it: “Commit only this change, then wait.”

**See which session made your last commit.** Run `cxt segments` in a repository you worked on this week. The [install guide](https://cxthub.io/guide/setup) covers the rest.

Next: [How to Review AI-Generated Code With Its Original Context](https://cxthub.io/guide/ai-code-review-context)
