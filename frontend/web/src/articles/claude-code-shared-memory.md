# How to Share Claude Code Memory Across Your Engineering Team

Commit your `CLAUDE.md` to Git and every teammate’s Claude Code reads the same rules. Auto memory and conversations do not travel that way: they stay on the computer where they were made. A decision made in a session needs its own route to the next person, either a short note or a link from the commit to the conversation.

*Written by the maker of CXTHub. Checked on 28 December 2026 with Claude Code 2.1.358 and cxt 0.6.1.*

## What each kind of memory shares

We put three facts into one project: a rule in `CLAUDE.md`, a fact in auto memory, and a fact said in passing during a session. Then we asked for all three from five places. Each row was run twice, and both runs agreed.

| Where we asked | Rule in `CLAUDE.md` | Fact in auto memory | Fact said in a session |
| --- | --- | --- | --- |
| The same session, resumed | Known | Known | Known |
| A new session in the same folder | Known | Known | Unknown |
| A new session in a Git worktree | Known | Known | Unknown |
| A second clone on the same computer | Known | Unknown | Unknown |
| A clone with another home folder, as a teammate has | Known | Unknown | Unknown |

The last row is what your teammate has on day one. Claude Code’s documentation says the same: [CLAUDE.md is shared through source control, and auto memory is kept per repository on your machine](https://code.claude.com/docs/en/memory).

## Where the gap hurts: one line in a review

Alex asks Claude Code why some customers were charged twice. The payment provider accepts no idempotency keys, and a charge’s status can arrive ten minutes late, so a second attempt cannot tell whether the first one worked. Alex lowers the attempts from three to one and commits it as “Try a charge once”.

Mina reviews the pull request and sees a 3 turn into a 1. The diff does not say why, and no rule in `CLAUDE.md` would. The reason exists in one place: Alex’s conversation.

## Four ways to pass the reason on

| Way | Setup | What the teammate gets | Who can read it | Where it falls short |
| --- | --- | --- | --- | --- |
| A rule in `CLAUDE.md` or `.claude/rules/` | Commit one file | A standing rule in every session | Anyone who can read the repository | The reason belongs to one change, and the file should stay under about 200 lines |
| A note in the commit or pull request | None | What the author thought to write down | Anyone who can read the pull request | The author cannot guess every question |
| A memory server over MCP | Each person adds the server and signs in | Saved notes that match a search | Depends on the server | The note must have been saved, and the agent must think to look |
| A session linked to the commit | Each person installs a tool, and one person connects the repository | The conversation behind the change | Depends on the tool; for CXTHub, see below | Longer to read, and it can hold things you did not mean to share |

## Start with a note

For a small team, three lines in the commit message solve most of this. Ask Claude Code to write them before it commits:

```text
Why: the provider takes no idempotency keys, and a charge's status can
     arrive ten minutes late. A retry cannot tell if the first try worked.
Tried: checking the status before trying again. It arrives too late.
Check: run the payment tests; the client must send exactly one request.
```

Move a sentence to `CLAUDE.md` only when it should steer every future session, such as “Never retry a charge”.

## Link the session when the note is not enough

CXTHub cuts each Claude Code or Codex session at the commits it made and shows the conversation beside the commit. One person goes first: create the repository on cxthub.io and run the commands below. The first `cxt setup` ends as not complete and names the page where you pair the repository with GitHub. Pair it there, run `cxt setup` again, and invite the others. Each of them then runs the same commands once.

Install cxt, on macOS or Linux:

```bash
curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh
```

Open a new terminal if the installer asks you to. Then connect your clone:

```bash
cd your-repository
cxt setup https://cxthub.io/<owner>/<repository>
cxt doctor
```

Then work, commit and push as you do now. Mina opens the commit and reads the part of Alex’s session that led to it, or lets a coding agent read it over MCP.

We tried this with two accounts and the double charge above. Mina’s agent was asked five times, each time in a new session, why the attempts went down. Four answers quoted Alex’s reason and one missed it. For a decision that matters, open the passage and read it yourself.

Know these limits before you connect a repository:

- Until you push, a session can be read by you and by whoever runs the server. In a private repository you can let teammates read what is said from then on before it is pushed; it is off at first. After a push, anyone who may view the repository on CXTHub can read the part that led to the pushed commits. A sub-agent’s session opens as a whole, together with the point that started it.
- A new repository on CXTHub normally starts as private, even when its code is public on GitHub. If you make it public there, or let the setting follow GitHub, visitors who are not signed in can read those parts too.
- The answer that made your last commit opens to its end. What you ask after it stays closed until you commit and push again, unless you show it to teammates.
- The repository must be on GitHub.com.

## Which one to choose

- Everyone should follow it, always: put it in `CLAUDE.md`.
- It explains one change and fits in three lines: put it in the commit message.
- People keep asking questions the note did not answer: link the sessions.
- Only you need it tomorrow: resume the session or let auto memory keep it.

**Try the handoff with a teammate.** Connect one repository, make one commit with Claude Code, push it, and ask your teammate to explain the change without asking you.

Next: [How to Share Claude Code Sessions With Your Teammates](https://cxthub.io/guide/share-claude-code-sessions)
