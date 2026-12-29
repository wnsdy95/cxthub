# How to Preserve AI Coding Agent Context Across Sessions

Write three lines before you close a session: the goal in one sentence, the last result you verified, and the next step. Keep the full conversation as well, but do not load it. The three lines let a new session start. The conversation answers the questions you did not expect.

*Written by the maker of CXTHub. Checked on 28 and 29 December 2026 with Claude Code 2.1.358 and Claude Sonnet, the second test also with Claude Haiku.*

## The test: how short can the note be?

A function returned a due date one day too early. One session found the cause and stopped. Twelve new sessions then finished the job, three with each kind of note. The task was the same: one test fails, finish the work. We made the small project and wrote the notes for this test.

| What the new session got | Tests passed | Right on a server in another time zone | Average time |
| --- | --- | --- | --- |
| No note | 3 of 3 | 0 of 3 | 15 s |
| Last result and next step | 3 of 3 | 0 of 3 | 12 s |
| The goal, last result and next step | 3 of 3 | 3 of 3 | 11 s |
| Five lines, with the cause and what was tried | 3 of 3 | 3 of 3 | 9 s |

The goal was one sentence: “`dueDate()` returns the day in Berlin, never the day in UTC.” It had been said in the first session and was written nowhere in the repository.

Without it, every session made the test pass with a fix that depends on where the server runs. To its credit, Claude pointed that out in all six answers. It could not know which time zone was meant. With the sentence, it did not have to guess.

This is one small task, so do not read much into the seconds. The second result is the one to remember: a passing test did not show that the goal was missing.

## The note

```markdown
Goal: <what must be true when this is done, including the part
      that no test checks>
Last result: <the command you ran, and what it printed>
Next: <one step>
```

Filled in:

```text
Goal: dueDate() returns the day in Berlin, never the day in UTC.
Last result: npm test, 1 failure in test/due.test.js ("is right when the
      clocks change"): got 2026-10-27, expected 2026-10-28.
Next: fix dueDate() in src/due.js, then run npm test.
```

Let the agent write it, then check the goal yourself. A useful request is: “Write a note for a session that knows nothing. Goal, last result you verified, next step. Mark anything you did not verify.”

Two lines are worth adding when they exist: what you tried and dropped, and what you are waiting for. [How to Hand Off an AI Coding Task to Another Developer](https://cxthub.io/guide/coding-agent-handoff) has the longer form.

## Where to keep it

- **You continue tomorrow, on the same computer:** you may not need a note. In the same folder, `claude --continue` brings the last conversation back. If it was compacted, you get its summary and the latest messages instead of the whole text.
- **A new session continues:** a `HANDOFF.md` file in the repository, deleted when the work is merged.
- **Somebody else continues:** the description of a draft pull request.
- **It should hold for every session from now on:** `CLAUDE.md`, not the note.

## What we still had to look up

A note is a guess about future questions. In a second test, we let models play out a day of work in each of four small projects made for it. New sessions then answered 61 questions about those days.

With the code and a summary of at most 3,000 characters, they got 79% right. With a summary as long as it needed to be, about 5,000 characters, it was 91%. With the short summary and the complete record beside it, it was 95%. The short summary had left out, for example, after how many seconds a nightly job is stopped.

So use the three lines to start, let a longer summary be as long as it needs to be, and keep the original for the rest. Nobody would think of putting every such number in a note. The whole test is in [Raw Agent Context vs Summarized Memory: An Experiment](https://cxthub.io/guide/raw-context-vs-summary).

## Keep the original where you can find it

1. **Stop it from being deleted.** Claude Code removes a session you have not used for 30 days, except those from the Code tab of the desktop app. Set `cleanupPeriodDays` higher.
2. **Give it a name.** Use `/rename due-date-berlin`.
3. **Connect it to the change.** Put the session ID in the commit message, or use a tool that links sessions to commits. With CXTHub, the conversation up to each commit is shown beside it once you push, and an agent can read it over MCP.

## What not to preserve

- **The whole conversation in every new session.** It costs tokens and brings back ideas you had dropped.
- **What the code says.** A new session reads the code faster than your description of it.
- **Old results.** “Tests pass” is true for one commit. Write the command, so the next session can run it again.

**Try it on what is open now.** Write the three lines, start a new session with nothing else, and see what it asks.

Next: [How to Share Context Between Claude Code and Codex](https://cxthub.io/guide/claude-code-to-codex)
