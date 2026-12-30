# CXTHub vs claude-mem: Which Memory Approach Fits Your Team?

claude-mem helps you continue your own work: it writes short notes about each session and gives them to the next one. CXTHub helps somebody else understand your work: it keeps the conversation with the commit it led to. If you work alone, start with claude-mem or with Claude Code’s own memory. If reviewers keep asking why, look at CXTHub. You can use both.

*Written by the maker of CXTHub. Checked on 28 and 29 December 2026 with claude-mem 18.1.1 (18.0.1 on the first day), and cxt 0.6.1 and 0.7.0. We installed both, but we did not run claude-mem’s automatic note-taking. We only recorded one made-up session without a model, to see what its database keeps. What we say about it comes from [its README](https://github.com/thedotmack/claude-mem) and its documentation.*

## The difference in one table

|  | claude-mem | CXTHub |
| --- | --- | --- |
| Keeps | Short notes and summaries, written by a second agent, and a copy of the conversation on your computer | The conversation itself, cut at each commit |
| Made for | Your next session | The person who reads your commit |
| Stored | A database in `~/.claude-mem` on your computer | A server, hosted or your own |
| Gets into a new session | By itself, as a short list of notes | By itself, as up to three summaries of earlier work on the branch; the conversation when somebody opens the commit or an agent asks over MCP |
| Linked to Git commits | Automatic notes record their branch and commit; we found no way to look up notes by commit | Yes, each part belongs to a commit |
| Agents | Claude Code, Codex and others | Claude Code and Codex |
| Account | No | Yes |
| Uses model tokens to write notes or summaries | Yes | No |
| Price | Free; sync across devices $12 a month; the shared workspace has a paid plan of its own | Free for public repositories; private from $6 per seat a month after 1 GiB |

## Case 1: you continue your own work tomorrow

**With claude-mem** you do nothing. The next session in the project starts with a list of notes from earlier ones, and the agent opens the details it needs. According to its README, this begins with the second session.

We saved one note by hand, “No retry after 4xx”, and then asked for it with a question:

```bash
npx claude-mem search "why no retry after a rejected upload"
```

It found the note, with a number to fetch the full text. This was a search by words. claude-mem can also search by meaning, but our test computer could not download the model for that.

**With CXTHub** you can go back too, but it is not the quickest way. A new session is given up to three summaries of earlier work on the branch. `claude --continue` opens yesterday’s session on the same computer without any tool. `cxt fork` is useful when you want to start again from an earlier commit, on another computer, or in Codex.

**Better fit: claude-mem.** If you forget to write things down, notes that appear by themselves are worth a lot.

## Case 2: a colleague reviews your commit

Mina sees that a retry was removed and wants to know why.

**With claude-mem** the note is in a database on Alex’s computer. Mina asks Alex. There is an optional shared workspace, TeamBrain, in which each person chooses which folders to share. We did not test it.

**With CXTHub** Mina opens the commit and reads: “the bank blocks our key for an hour after five rejected requests”. That is Alex’s own sentence, with the commands that followed. We tested this with two accounts. Before the push Mina found nothing. After the push the sentence was there, and what Alex discussed after the last commit was not. In a private repository, the author can show teammates what is not pushed yet; it was off in this test.

**Better fit: CXTHub.** The reader starts from the commit, not from a search.

## Note or original?

A note is short, and you can read ten of them in a minute. It is also the model’s version. If a note says “retries removed because of rate limits”, the note alone does not tell you whether somebody said that or the model concluded it.

The original is long, and it holds the exact words, the output of the tests and the ideas that were dropped. We compared both in [Raw Agent Context vs Summarized Memory: An Experiment](https://cxthub.io/guide/raw-context-vs-summary). A short summary answered 79% of the questions about a day of work, and a longer one 91%. With the original beside the short summary, it was 95%.

By default claude-mem also keeps a copy of the original in its database, and the agent on that computer can search it. The other copy is Claude Code’s own session file. That file is deleted once you have not used the session for 30 days, unless you change that. A colleague has neither.

## Effort

|  | claude-mem | CXTHub |
| --- | --- | --- |
| Install | `npx claude-mem install`; needs Node.js, and it installs Bun if that is missing | One command for the client, then `cxt setup` in each repository |
| Each teammate | Nothing, unless you share | Installs the client to add sessions; a browser and an account are enough to read them |
| Runs in the background | A local service, port 37700 in our test | Git and agent hooks that start when needed |
| Repository host | Any | GitHub.com |

## Secrets

Both mask some secrets and miss others. In a note that we saved in claude-mem, a GitHub token and an AWS key were masked, and `DB_PASSWORD=...` was kept as we wrote it; a setting that is off by default masks that too. Text inside `<private>` tags is left out of automatic notes, but not of a note that you save yourself. cxt 0.7.0 masked all three kinds before upload. It let a long random string without a name through at the default setting, and a passphrase in a normal sentence.

What claude-mem misses stays in its database on your computer, unless you turn on its sync or share a folder with a team. What CXTHub misses reaches a server and, after a push, your teammates, or earlier if you show them what is not pushed yet. That is the price of sharing. Read [How to Prevent Sensitive Data Leaks in AI Agent Memory](https://cxthub.io/guide/agent-memory-privacy) before you connect a repository.

## Which one fits

**claude-mem** if you work alone, use many different agents, do not want a memory server, or do not use Git for everything you do.

**CXTHub** if reviewers ask for reasons, people join or leave the project, or you need the exact words behind somebody else’s change.

**Both** if you want notes for yourself and originals for the team. They keep separate data and use different commands. We did not run them together for a longer time.

**Try case 2 with a colleague.** Connect one repository, push one commit, and ask them why you made it. The [install guide](https://cxthub.io/guide/setup) has the steps.

Next: [How to Share Claude Code Memory Across Your Engineering Team](https://cxthub.io/guide/claude-code-shared-memory)
