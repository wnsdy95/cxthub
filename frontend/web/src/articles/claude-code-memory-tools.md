# Best Claude Code Memory Tools for Engineering Teams

There is no single best tool, because “memory” means different things. For rules, use the built-in `CLAUDE.md`. For notes that carry over between your own sessions, look at claude-mem. For the reason behind a commit that a teammate made, look at Entire CLI or CXTHub. For plain files of every conversation, look at SpecStory.

*Written by the maker of CXTHub. Tested on 28 and 29 December 2026 with claude-mem 18.1.1 (18.0.1 on the first day), SpecStory CLI 2.17.1, Entire CLI 0.14.1, and cxt 0.6.1 and 0.7.0. CXTHub is one of the tools compared here, and we say below what we did not test.*

## The tools we installed

|  | Built-in memory | claude-mem 18.1.1 | SpecStory CLI 2.17.1 | Entire CLI 0.14.1 | CXTHub, cxt 0.7.0 |
| --- | --- | --- | --- | --- | --- |
| What it keeps | Rules and short notes | Notes and summaries written by a second agent, and a local copy of the conversation | Each conversation as a Markdown file | The transcript behind each commit | The conversation, uploaded while you work and cut at each commit |
| Setup | None | `npx claude-mem install` | `specstory run claude` to save as you work; `specstory sync` for past sessions | `entire enable` | `cxt setup <address>`, with an account; the first person also creates the repository there and pairs it with GitHub |
| Where it is stored | Your repository and your computer | A database on your computer; cloud sync is optional | `.specstory/history/` in the project; cloud is optional | Git refs in your remote | A server, hosted or your own |
| How a teammate reads it | `CLAUDE.md` through Git; the notes not at all | Not by default; an optional shared workspace | Through Git, if you commit the files; with an account also through its cloud | After you push, with the CLI; with an account and the repository on entire.com also in the browser or over MCP | After you push, or earlier if you turn that on, in the browser or over MCP |
| Taking something back | Edit the file | Delete it on your computer; check what you synced or shared | Delete the file; Git keeps old versions, and its cloud a copy if you signed in | Delete each checkpoint of the session; clones that fetched them keep them | `cxt remove`; the stored pieces stay on the server until its operator clears them away |
| Agents | Claude Code | Claude Code, Codex and others | Claude Code, Codex and others | Claude Code, Codex and others | Claude Code and Codex |
| Price of the tool | Included | Free; sync $12 a month; the shared workspace has a paid plan of its own | Free; cloud separate | Free, with a free plan of the hosted service; its preset review agents run on free credit, others are billed by use | Free for public repositories; private from $6 per seat a month after 1 GiB |
| License | Not applicable | Apache-2.0 | Apache-2.0 | MIT | Client Apache-2.0; server source-available |

**What we did not test.** We did not run claude-mem’s automatic note-taking. It calls a model by itself, by default on your Claude plan. We saved a note by hand, searched for it, and recorded one made-up session without a model to see what the database keeps. We did not use the hosted services of claude-mem, SpecStory or Entire. What we say about those comes from their own pages. What we say about sub-agents, parallel sessions, squashed pull requests and rebased branches in CXTHub comes from its documentation.

## What each one is good at

**Built-in memory** is where everyone should start. In our test, a teammate’s clone knew the rule in `CLAUDE.md` and nothing from anybody’s notes. If your questions are about conventions, you are done.

**claude-mem** fits people who work alone on many things and do not want to write notes. It adds an index of past observations to each new session. The notes are the model’s version of what happened. By default it also keeps a copy of the conversation in its database on your computer, and the agent can search that for the exact words.

**SpecStory** is simple to understand: one readable file per session, in your project. You can search it with `grep` and commit it. In our test it masked a GitHub token and passwords in settings, and left an AWS secret access key as it was. So check before you commit. It can also search past sessions (`specstory search`) and continue one, in another agent too (`specstory resume`). We did not try these two.

**Entire CLI** keeps everything in Git. A second person cloned the repository, read the transcript behind a commit and resumed the session, without a server. Its hosted service, entire.com, shows the sessions in the browser and has an MCP server. It supports many agents, and by default it also masks long random strings, which CXTHub does only when you turn that on. If your repository is public, so are the transcripts, unless you send them elsewhere.

**CXTHub** is for reviews and handoffs. The conversation is shown beside the commit in the browser, split so that you see only the part that led to it. Handoffs are where it is strongest: a colleague opens the commit, reads the reasons and continues the session with `cxt fork`, in Claude Code or in Codex.

It also follows complex work without extra steps. What sub-agents and parallel sessions did stays with the commits it led to, also after a pull request is squashed or its branch is rebased. So a team gets one source of truth for the context of its pushed work. CXTHub supports two agents and GitHub.com only, and conversations are kept on a server. Work that is not pushed is there too, but only its author and whoever runs the server can read it. In a private repository, the author can show it to teammates; this is off at first.

## Four questions to ask before you choose

1. **Who will read it?** If the answer is “only me”, you do not need a team tool.
2. **Rule or reason?** “We use integers for money” belongs in `CLAUDE.md`. “We stopped retrying because the bank blocks our key” belongs with the commit.
3. **Where may conversations be stored?** On laptops only, in your Git remote, or on a server. This often decides it.
4. **What happens when somebody pastes a password?** Try it with a made-up one, on the day you install the tool.

## A test you can do in fifteen minutes

Do not trust a table, including this one. Take a test repository and two accounts.

1. The first person asks Claude Code for a small change, gives a reason that is not in the code, and commits.
2. The second person asks their own agent: “Why was this changed?”
3. Print a made-up secret in the session and look for it in what the tool stored.
4. Take the session back, and check what the second person can still see.

## Tools we read about and did not install

- **[Supermemory](https://github.com/supermemoryai/claude-supermemory)** has a Claude Code plugin that saves conversations to its hosted service and searches them before each prompt. It needs an account.
- **[Mem0](https://github.com/mem0ai/mem0)** is a memory layer for applications you build, as a library, a server or a cloud service. If you want memory inside your own product, compare that. It also has a plugin for Claude Code, which saves facts from your sessions to its cloud and shares those about the project with everyone who works on the repository. The plugin needs an account and an API key.
- **[SageOx](https://github.com/sageox/ox)** records sessions and loads team decisions into new ones. It needs an account.
- **[Git AI](https://github.com/git-ai-project/git-ai)** marks which lines an agent wrote and links them to the prompt.

We leave them out of the table because we could only repeat what they say about themselves.

## Our suggestion

Start with `CLAUDE.md` and good commit messages for two weeks. Write down each time somebody asks “why is this here?” If it happens once, answer it. If it happens every week, install one of the commit-linked tools in one repository. Entire and CXTHub can run side by side, so you can compare them on your own commits.

Next: [CXTHub vs claude-mem: Which Memory Approach Fits Your Team?](https://cxthub.io/guide/claude-mem-alternative)
