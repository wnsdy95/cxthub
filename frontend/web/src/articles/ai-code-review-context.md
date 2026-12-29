# How to Review AI-Generated Code With Its Original Context

Read the diff first and write down your questions. Then look for the answers in the conversation behind the commit. Only what is still open goes to the author. In our test, having the conversation did not make the list of questions much shorter. It removed one that had already been answered and brought up a better one.

*Written by the maker of CXTHub. Tested on 28 December 2026 with Claude Code 2.1.358 and Claude Sonnet.*

## The change

An importer reads a bank file and uploads its rows. It was slow, because it compared every row with every other row to find duplicates. The commit says:

```text
Find duplicate rows in one pass

Rows match on account, reference and date; the last one wins and file
order is kept.
```

This is a good commit message. A comment in the code adds that rows stay in order “because the bank names rejected rows by their position”. The change touches 14 lines of code and adds two tests.

## The test

We gave this change to six new review sessions and asked each one what it had to ask the author before approving it, five questions at most. Three saw the commit message and the diff. Three also saw the conversation that led to the commit, about 4,500 characters.

| Question to the author | Diff only | With the conversation |
| --- | --- | --- |
| Can two real payments share account, reference and date? One would now be dropped. | 3 of 3 | 3 of 3 |
| Does the bank count positions in the original file or in the uploaded one? | 3 of 3 | 0 of 3 |
| Is a later row always a correction? (asked on its own) | 1 of 3 | 0 of 3 |
| Can a reference be blank? (asked on its own) | 1 of 3 | 0 of 3 |
| The old code uploaded both versions of a corrected row. Who cleans up the past imports? | 0 of 3 | 3 of 3 |

**The second question** was answered in the conversation. The agent had asked the same thing, and the author had replied: “By our file they mean the file we send.” Without the conversation, that takes a message to the author and a wait.

**The last question** came up only with the conversation. There the agent had mentioned that a corrected row and its old version had both been uploaded until now. The diff shows new behavior. It does not say that the old one had already done damage.

**The first question** stayed. Nobody had discussed it. That is worth knowing too: it is a real gap, not a gap in the notes.

The third and fourth questions came up once each, which is too little to conclude anything. The conversation does not say whether a reference can be blank.

This is one change and six short reviews. It shows what kind of question moves. It does not measure how much time you save.

## A review in four steps

1. **Read the diff alone.** Write down what you do not understand. If you read the conversation first, you see the code through the author’s eyes and can miss what both the author and the agent missed.
2. **Look for your questions in the conversation.** Search it for the name of the function, or read the last few messages before the commit.
3. **Read what the author told the agent.** Those sentences are the requirements. Compare the code with them, not with the agent’s report about its own work.
4. **Ask what is left,** and put the answer in the pull request. The next reader should not need the conversation.

## What to look for in the conversation

- A requirement that never reached the code or a test.
- “I haven’t run it” or “this rests on your figure” from the agent.
- An approach that was turned down, and why. It saves you from suggesting it.
- A problem the agent mentioned and nobody picked up.
- What was run: did the tests pass before the commit, or after an edit to the tests?

## How to get at the conversation

- **Ask the author.** They type `/export` in the session and send you the part that matters.
- **Continue your own.** If Claude created the pull request, `claude --from-pr <number>` finds the session for it on your computer.
- **Open it from the commit.** On CXTHub, the page of a pushed commit shows the part of the session that led to it. An agent can read the same part over MCP. Entire CLI keeps it in Git and prints it with `entire checkpoint explain <commit>`.

## Is it an audit trail?

Partly. A linked session shows what was asked, which commands ran and what they printed. For a formal audit, know the gaps:

- Code written by hand has no session, and a commit you typed yourself is linked only in some cases.
- Of very long command output, the session holds only a short piece.
- The model’s private reasoning is usually not in a form you can read.
- A session can be removed. With CXTHub its author or a maintainer can do that, and the reviewer then no longer sees it.
- Keys that were recognized are masked, so the record is not a word-for-word copy.

If you need proof for a regulator, keep approvals and test results in the system that is meant for them. Use the conversation to understand the change.

**Try it on one pull request.** Write your questions from the diff, then count how many the conversation had already answered.

Next: [How to Attach Claude Code Sessions to Git Commits](https://cxthub.io/guide/claude-code-git-commits)
