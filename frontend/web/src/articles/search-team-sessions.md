# How to Search Your Team’s Claude Code Conversations

Start from the code. Find the commit that changed the line, then read the conversation behind that commit. Search by words only when you do not know the commit. Your own sessions can be searched with `grep`. A colleague’s sessions are on their computer, so your team needs a place that collects them.

*Written by the maker of CXTHub. Checked on 28 and 29 December 2026 with Claude Code 2.1.358, cxt 0.6.1 and Entire CLI 0.14.1.*

## Way 1: from the line to the commit to the conversation

You remember that uploads used to be tried again after an error. Now they stop at a 4xx answer, and you want to know why. Git finds the commit:

```bash
git log --oneline -S"4xx" -- src/upload.js
```

```text
199b8a8 Do not retry rejected uploads
```

`-S` lists the commits that added or removed the text. To follow one line instead, use `git blame`.

Then open the conversation:

- **CXTHub:** open the commit on the repository’s page. The part of the session that led to it is beside it.
- **Entire CLI:** `entire checkpoint explain 199b8a8` prints what was recorded for that commit.
- **Neither:** read the commit message, then ask the author while the session still exists.

This works well because you search for something exact. You do not have to guess which words were used in a chat two months ago.

## Way 2: by words, on the web

On CXTHub, the search box of a repository looks through branches, pull requests, commit subjects, conversations and notes. In a conversation it looks at what people and the agent wrote, not at the commands the agent ran or their output. It needs two characters or more; in a conversation, two letters are found only as a word of their own. We searched for these in our test repository:

| Search | Result |
| --- | --- |
| `blocks our key` | The sentence where the reason was given |
| `BANK BLOCKS` | The same sentence; capitals make no difference |
| `199b8a8` | The commit, and the message in which the agent reported it |
| `hour rejected` | The same sentence; the two words are in it, though not next to each other |
| `retries` | The commit “Do not retry rejected uploads”, but not the sentence: there people had said “stop trying again” |

The search looks for what you typed as one phrase. When nothing has it, it looks for the words one by one, in any order and with common endings such as “-s” and “-ing” left out, and says so above the results. It compares text: it does not know that two words mean the same. Take one or two words that somebody is likely to have typed: an error code, a file name, the name of a customer’s system.

Entire CLI has `entire search`, which its documentation describes as a search by meaning and by words. It uses Entire’s own service and needs an account there, so we did not test it.

## Way 3: let your agent search

Your agent can try several phrases and read what it finds. Connect it once, in the folder of the repository:

```bash
claude mcp add --transport http cxthub https://mcp.cxthub.io/mcp
```

Sign in with `/mcp`. If you ran `cxt setup` in the repository, the server is already there under the name `cxt`. Then ask:

```text
Search our CXTHub sessions for the reason uploads stop after a 4xx answer.
Quote the sentence, and name the session and the commit it is from.
If you do not find it, say so.
```

Ask for the quote. In an earlier test an agent was asked five times why a number had changed. Four answers quoted the reason and one missed it.

## Way 4: your own sessions

```bash
grep -rl "blocks our key" ~/.claude/projects --include="*.jsonl"
claude --resume <session-id>
```

The file name is the session ID. If the file is in a `subagents/` folder, the ID is the name of the folder above it. This covers one computer and, by default, the sessions you used in the last 30 days. [Where Does Claude Code Store Session History?](https://cxthub.io/guide/claude-code-session-history) has more ways.

## Who finds what

A search that shows too much is worse than none. We searched the same private repository as four people, before and after the commit was on the Git remote:

| Who searched | Before the push | After the push |
| --- | --- | --- |
| Alex, who ran the session | Everything | Everything |
| Mina, a member | Nothing | The parts that led to the pushed commits |
| Sam, signed in, not a member | Refused | Refused |
| A visitor | Refused | Refused |

Alex had also asked a question after the last commit: “Could `upload()` wait between tries?” Mina could not find it, before or after. In a private repository, the author can let teammates read what is said from then on before it is pushed, and their search then finds that too. This was off in our test.

For this test our own server read a local stand-in for GitHub. In a public repository, visitors can search the pushed parts as well.

## When you find nothing

- **The commit is not pushed.** Ask the author.
- **The change was made by hand.** There is no conversation.
- **The session was removed or archived.** Archived sessions are left out of the search.
- **You use your words, not theirs.** Try the error message or the name of the function.
- **It was decided somewhere else.** Many reasons were given in a meeting. The conversation shows only what somebody told the agent.

## Make next month’s search easy

One habit helps with every tool: tell the agent the reason, in a full sentence, when you ask for the change. “Stop after a 4xx answer, because the bank blocks our key for an hour after five rejected requests.” The agent does better work, and the sentence can be found later.

**Try it with an old change.** Pick a line that surprised you, find its commit with `git log -S`, and see how far you get.

Next: [How to Review AI-Generated Code With Its Original Context](https://cxthub.io/guide/ai-code-review-context)
