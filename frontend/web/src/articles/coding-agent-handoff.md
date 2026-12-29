# How to Hand Off an AI Coding Task to Another Developer

Push the branch and leave a note with six parts: the goal, how to reproduce the problem, what you know, what you tried and dropped, what is still open, and the next step. Skip everything the code already says. The next person’s agent can read code. It cannot read your conversation.

*Written by the maker of CXTHub. Tested on 28 December 2026 with Claude Code 2.1.358 and Claude Sonnet.*

## The template

```markdown
Goal: <what must be true at the end, also the part no test checks>
Reproduce: <one command, and what it prints now>
Known: <the cause, and how you verified it>
Tried and dropped: <what, and why>
Open: <the question, and who will answer it>
Next: <one step>
```

Six lines, not six sections. If a line is empty, write “none”, so that the reader knows you thought about it.

## An example

Alex leaves for a week. The task is an importer that was slow and sometimes left a file half loaded.

```text
Goal: a 40,000-row file imports without duplicates, and rows stay in the order of the file we send. The bank names rejected rows by position.
Reproduce: npm run bench (38 ms now; it was 3,803 ms before f504004).
Known: more than 256 KB in one request gets a 413 from the gateway. 200 rows fit, even with the longest references. No test covers the size.
Tried and dropped: sorting the rows to find duplicates. It breaks the positions in the bank's report.
Open: may a row have a negative amount? Mina from finance was asked on Monday. Until then, leave negative amounts alone.
Next: write a test for the size of one batch.
```

## What the next agent cannot find by itself

We took this project and asked new Claude Code sessions eight questions about it. Some had the code and the Git history. Others also had notes from the session that wrote it. Each kind ran four times. The table shows six of the questions. Both kinds answered the other two correctly every time: one is in the code, and one asked about a decision nobody had made.

| Question | Code and Git only | With notes |
| --- | --- | --- |
| Why 200 rows in a batch? | 4 of 4 | 4 of 4 |
| What happened with the larger batch? | 4 of 4 | 4 of 4 |
| Why does the amount not count when rows are compared? | 4 of 4 | 4 of 4 |
| Which other way was turned down, and why? | 0 of 4 | 4 of 4 |
| How long did it take before and after? | 0 of 4 | 4 of 4 |
| What is open, and who has to answer? | 0 of 4 | 4 of 4 |

The first three were in comments and commit messages, because the agent had written the reasons there. Nobody had to repeat them in a note. The other three existed only in the conversation. They are what your note is for: ideas that were dropped, measurements, and open questions.

## Do not leave out the goal

In another test a colleague’s session took over a failing test. The note said what failed and what to do next. Every session made the test pass, and every fix was wrong on a server in another time zone. After we added one line, “`dueDate()` returns the day in Berlin, never the day in UTC”, every fix was right. The numbers are in [How to Preserve AI Coding Agent Context Across Sessions](https://cxthub.io/guide/preserve-agent-context).

## Ten minutes before you leave

1. **Commit what works.** Put the rest in a second commit and say in its subject that it is unfinished. Push the branch.
2. **Let the agent write the note.** The request is below.
3. **Check three things yourself:** the goal, the open question, and whether “known” was tested or only assumed.
4. **Open a draft pull request** with the note as its description. It is where your colleague will look, and it does not end up in the code.

The request for the note:

```markdown
Write a handoff note for a developer who has the repository and not this conversation. Use these six lines: Goal, Reproduce, Known, Tried and dropped, Open, Next. Leave out what the code or the commits already say. Mark everything you did not verify.
```

## If you are the one taking over

1. Run the command under **Reproduce** before you read further. If the result is clearly different, stop and ask.
2. Start a new session with the note and nothing else.
3. Ask your agent to say the goal back in its own words, and what it would do first.
4. Look up the original conversation when the note leads to a question. If the author exported it or linked it to the commit, you do not have to wait for them.

## When a note is not enough

Write notes for the questions you can predict. For the others, keep the conversation within reach:

- **One time:** `/export` the session and attach the file to the pull request, after you have checked it for keys and names.
- **As a habit:** link sessions to commits. With CXTHub your colleague opens the commit and reads the part that led to it. Once they have set up cxt, `cxt fork claude <session id>` continues that conversation, up to the last commit you pushed, in their own Claude Code, or in Codex with `--to codex`. Entire CLI has `entire session resume` for the same purpose.

Please note that a continued session brings the old misunderstandings with it. For a small task, a new session with a good note is often the better start.

**Hand over one real task this week.** Use the six lines, and ask your colleague afterwards which question the note did not answer. Add that kind of line next time.

Next: [How to Share Context Between Claude Code and Codex](https://cxthub.io/guide/claude-code-to-codex)
