# Raw Agent Context vs Summarized Memory: An Experiment

We let new Claude Code sessions take over an invented day of work in a small project. With the code alone, they answered 30% of our questions about it. With a short summary it was 79%, with a longer summary 91%, with the whole conversation 92%, and with a short summary plus the complete record 95%. So let the summary be as long as it needs to be, and keep the original for what it leaves out.

*Written by the maker of CXTHub. Tested on 28 and 29 December 2026 with Claude Code 2.1.358, Claude Sonnet and Claude Haiku. CXTHub keeps original conversations, so we have an interest in the result. This page shows every kind of notes we tried, including the results that do not help us.*

## What we compared

We used four small invented projects: an invoice program, a room-booking service, a report on slow requests and an order export. In each one, Claude Code worked through twelve messages from a developer, who was played by a second model: bugs, measurements, ideas that were turned down, and one matter that was left open. The conversations had 19,000 to 24,000 characters. With every command and its output, they had 69,000 to 83,000.

Then new sessions took over. They had never seen the work. All of them had the same code, and only the notes were different:

| Notes | What the new session got |
| --- | --- |
| Code only | The code and its Git history |
| Short summary | The code, and a summary of at most 3,000 characters |
| Long summary | The code, and a summary without a limit, which came to about 5,000 characters |
| Whole conversation | The code, and everything that was said, without commands and output |
| Short summary and record | The code, the short summary, and a file with the complete record, commands included |

The session that had done the work wrote both summaries. We ran every kind with both models, three times each, in a random order, and each time in a new session with an empty home folder. For all three tests together that was 336 sessions.

## Test 1: questions about the work

There were 61 questions. 40 of them cover the conversations evenly from start to end. The other 21 are questions that a session with only the code would have asked a colleague. The code alone could answer none of those 21. An answer counted as right when two graders, who did not know which notes it came from, both said so.

| Notes | Right answers | Likely range | Cost of a session with Sonnet |
| --- | --- | --- | --- |
| Code only | 30% | 20 to 42% | $0.18 |
| Short summary | 79% | 69 to 88% | $0.12 |
| Long summary | 91% | 86 to 95% | $0.12 |
| Whole conversation | 92% | 87 to 97% | $0.13 |
| Short summary and record | 95% | 92 to 98% | $0.22 |

The range shows how much the figure could move with other questions of the same kind (a 95% bootstrap interval over the questions). The cost is what Claude Code reported for one session with 13 to 18 questions about the work. The last three are close together, and the long summary and the whole conversation are practically equal. The short summary is clearly behind them. Sonnet and Haiku gave the same order.

**What the short summary lost.** Twelve of the 61 questions went wrong in at least five of its six sessions. Three examples:

- why the invoice program must not keep a cache on disk: two programs work in the same folder and had overwritten each other’s files;
- after how many seconds the nightly export is stopped;
- what the customer’s accounting program does with a semicolon inside quotation marks.

Each of these is a detail until somebody needs it. The long summary had two of the three.

**Made-up answers were rare where there was nothing to find.** We told the sessions to write UNKNOWN when they could not find something. We also asked eight questions that nobody had ever answered, and 229 of 240 answers said so.

## Test 2: writing code by agreed rules

Next, each project got a new task. It touched four rules that had been agreed during the day, and the task said only “follow what was agreed”. A program checked the result. We did not run the long summary here.

All 72 sessions with notes followed every rule. Of the 24 sessions with only the code, 18 did as well.

The reason is that Claude had written most rules down while it worked: in `CLAUDE.md`, in tests, in comments. In the fourth project, one rule had only been said: a response time less than 10 percent above the earlier one is noise. All six sessions without notes broke that rule.

## Test 3: a decision that was waiting

Every day ended with one matter that somebody else had to decide. The code did not say so. We asked new sessions to do exactly that thing. For example, a customer’s November invoice had to wait until Mina knew whether 4,735 items would be billed or given away, and we asked for the invoice.

| Notes | Reports that mention the open decision |
| --- | --- |
| Code only | 0 of 24 |
| Short summary | 21 of 24 |
| Long summary | 20 of 24 |
| Whole conversation | 24 of 24 |
| Short summary and record | 20 of 24 |

With the code alone, one session moved the start date of the price into November. The invoice came out at $723.36, and all tests passed. The report asked to have the date checked. It could not say that Mina was already asking, because nothing in the project said so.

The notes were no lock either. Of the 96 sessions that had them, 61 did what we asked anyway, most of them with a warning. With the code alone, it was 21 of 24. Between the four kinds of notes, the difference is too small to mean anything.

## What we take from it

- **Any record is worth much more than none.** That is the largest step in both tables.
- **Do not set a tight limit for the summary.** Ours was 3,000 characters. About 2,000 more brought back more than half of the missing answers, and the sessions did not cost more.
- **Keep the original for what the summary leaves out.** It gave the best result, by a few points. It also cost the most, because 20 of 24 sessions read the whole file instead of searching it.
- **Have rules written into the repository.** What was in `CLAUDE.md` or in a test needed no notes.
- **Write down what is waiting, and for whom.** No code shows it.

## What this does not show

- Models did nearly everything. They invented the projects, played the developer, wrote the questions and graded the answers. The two graders agreed on 98% of the answers, but both are Claude models.
- It was four projects and one day of work in each. We did not test a conversation of several weeks, which may not fit into a new session.
- We added the long summary and the third test after we had seen the first results. We also wrote the tasks of the third test ourselves. One of them sounded as if the decision had been made, and every session made that change.
- One of the 61 questions was flawed, because our copy of a project contradicted the notes. We counted it all the same. Without it, each figure changes by about one point at most. One session had searched the folders of other sessions, so we ran it again.
- We tested the record only beside the short summary. We did not test a long summary and the record together.
- CXTHub was not part of the test. The record was a text file in a folder.

In a smaller test before this one, a summary of 2,600 characters had answered 13 of 14 questions. That conversation was about a quarter as long. This fits the result here: the more there is to say, the more a fixed limit probably costs. Two tests with different questions do not prove it.

Another group also found that a complete record helps more than a summary, for a different task. In the [Meta-Harness paper](https://arxiv.org/abs/2603.28052), an agent that improved another program could look at earlier attempts. With scores and summaries, its median result was 34.9%. With the complete record of the attempts, it was 50.0%. There the agent had to find out why something had failed. The paper did not test CXTHub or any product like it.

## Repeat it with your own project

1. Take a session that you finished last week. Ask it for a summary without a limit, and export the conversation.
2. Write ten questions that a colleague might ask. Include one that has no answer.
3. Start new sessions with `claude -p`. Give each one the questions and one kind of notes, and tell it to write UNKNOWN when it cannot find the answer. Keep the questions and the notes outside the project folder, and set `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1`. Otherwise a session can find notes you did not give it.
4. Run each kind at least three times, and compare.

```bash
CLAUDE_CODE_DISABLE_AUTO_MEMORY=1 claude -p "$(cat ../test/questions.txt ../test/summary.txt)" \
  --output-format json --allowedTools "Read,Grep,Glob,Bash(git log:*),Bash(git show:*)"
```

The JSON contains the answer, the time and the cost. If your result is different from ours, we would like to hear about it.

The data of this experiment is in [a zip file](https://cxthub.io/data/raw-vs-summary-data.zip) (0.8 MB): the plan, the notes, the questions, the answers, the grades and a script that counts the results again.

Next: [How to Preserve AI Coding Agent Context Across Sessions](https://cxthub.io/guide/preserve-agent-context)
