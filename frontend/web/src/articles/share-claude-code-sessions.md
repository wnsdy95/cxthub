# How to Share Claude Code Sessions With Your Teammates

To hand over one local session, type `/export notes.txt` and send the file. To share a cloud session, use its **Share** button. If your team shares sessions every week, link them to Git commits instead, so nobody has to remember to send anything.

*Written by the maker of CXTHub. Checked on 28 and 29 December 2026 with Claude Code 2.1.358, Entire CLI 0.14.1, SpecStory CLI 2.17.1 and cxt 0.6.1.*

## Pick a way to share

| Way | Works for | What your teammate gets | Watch out for |
| --- | --- | --- | --- |
| `/export` | Any session in the terminal | A plain text file | You choose the file, the moment and the channel each time |
| **Share** button | Cloud and Remote Control sessions | A link to the conversation, including later messages | Who can open it depends on your plan |
| Markdown files in the repository (SpecStory) | Local sessions of many agents | One readable file per session | Many keys are masked, but not all; names stay as they were |
| Git refs beside your code (Entire CLI) | Local sessions of many agents | The transcript behind each commit, through Git | Anyone who can fetch the repository can read it |
| A page beside each commit (CXTHub) | Claude Code and Codex | The part of the session that led to the commit | GitHub.com repositories only |

## Share one session now

**From the terminal.** `/export` opens a menu to copy the conversation or save it. With a file name it writes the file at once. Read the file before you send it.

**From the cloud.** Open the session, select **Share**, choose **Team** or **Public**, and copy the link. On Team and Enterprise plans the link works inside your organization. On Pro, Max and Ultra plans, anyone signed in to claude.ai who has the link may be able to open it. The [sharing guide for Claude Code](https://code.claude.com/docs/en/share-sessions) lists what recipients can see: file contents, command output, and any key that appeared in either.

There is no point in sending a teammate the session ID of a local session. `claude --resume` reads transcripts from your own computer, so the ID means nothing on theirs.

## Share every session, by commit

A link in a chat gets lost. A commit does not, and it is where a reviewer already is. With CXTHub, one person goes first: create the repository on cxthub.io and run the commands below. The first `cxt setup` ends as not complete and names the page where you pair the repository with GitHub. Pair it there, run `cxt setup` again, and invite the others. Each of them then runs the same commands once.

Install cxt, on macOS or Linux:

```bash
curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh
```

Open a new terminal if the installer asks you to. Then connect your clone:

```bash
cd your-repository
cxt setup https://cxthub.io/<owner>/<repository>
```

After that you work, commit and push as before. The push is what opens a session to other people. In a private repository you can let teammates read what is said from then on before it is pushed; it is off at first, and was off in the test below.

| Who looks | Before the push | After the push |
| --- | --- | --- |
| Alex, who ran the session | The whole session | The whole session |
| Mina, a member of the repository | Nothing | The parts that led to the pushed commits |
| Someone without access to a private repository | Nothing | Nothing |
| A visitor to a public repository | Nothing | The same parts Mina sees |

“Private” and “public” mean the setting of the repository on CXTHub, not on GitHub. A new one normally starts as private, even when the code on GitHub is public.

We checked every row except the last with accounts on a test server. Before the push, Alex’s list held three sessions and Mina’s list was empty. Whoever runs the server can read everything, before and after.

Two details matter in daily use:

- **The end of a session stays closed.** The answer that made your last commit opens to its end, and a sub-agent’s session opens as a whole with the point that started it. What you ask after that commit is yours alone until you commit and push again, unless you show it to teammates.
- **A push cannot be taken back quietly.** What was opened stays open, even after a force-push. `cxt remove claude <session id> --yes` takes the whole session away from every reader. The stored pieces stay on the server, where no reader can open them, until whoever runs it clears them away.

## Before you share anything

Read for these four things, in the conversation and in the command output:

1. **Keys and passwords.** An agent that prints a settings file puts its contents in the transcript.
2. **Customer data.** Test files and logs often hold real names and addresses.
3. **Other repositories.** A search across your account can quote private code.
4. **Remarks about people.** You wrote to a machine. Your teammate will read it as a message.

Masking helps with the first item and little with the others. We tested three tools with the same made-up secrets in [How to Prevent Sensitive Data Leaks in AI Agent Memory](https://cxthub.io/guide/agent-memory-privacy).

## Which way fits your team

- One session, once: `/export`.
- Your team already works in cloud sessions: the **Share** button.
- You want everything to stay inside your Git remote: Entire CLI, with a private repository for the transcripts if your code is public.
- Reviewers ask “why is this here?” more than once a week: sessions linked to commits.

**Share your first session.** Follow the [install guide](https://cxthub.io/guide/setup), make one commit, push it, and send your teammate the commit instead of a summary.

Next: [How to Attach Claude Code Sessions to Git Commits](https://cxthub.io/guide/claude-code-git-commits)
