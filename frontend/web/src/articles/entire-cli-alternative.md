# Entire CLI Alternative: Git-Native Context Sharing

Entire CLI and CXTHub both keep a coding agent’s conversation with the commit it produced. The main difference is where the conversation goes. Entire writes it into Git refs in your own remote. CXTHub sends it to a server that decides, per reader and per commit, what may be opened. Choose Entire if you want Git alone to hold everything. Choose CXTHub if pushing a commit should open only the part of the conversation that led to it.

*Written by the maker of CXTHub. Tested on 28 and 29 December 2026 with Entire CLI 0.14.1 and cxt 0.6.1, and the masking again with cxt 0.7.0. We make one of the two tools, so try the points that matter to you yourself.*

## How we compared them

We installed both in one small repository and ran one Claude Code session that made two commits. Both sets of hooks ran side by side without a conflict. Then a second person’s clone tried to read the reason for the second commit. We ran Entire’s command-line tool only. What we say about its hosted service, entire.com, comes from its documentation.

|  | Entire CLI 0.14.1 | CXTHub, cxt 0.6.1 |
| --- | --- | --- |
| Setup in a repository | `entire enable` | `cxt setup https://cxthub.io/<owner>/<repository>`; the first person also creates the repository there and pairs it with GitHub |
| Account needed | No, to capture and share through Git | Yes, except to read a public repository |
| Link from commit to conversation | An `Entire-Checkpoint` trailer in the commit message | None in the message; matched from the session and Git |
| Where the conversation is stored | `refs/entire/checkpoints/...` in your Git remote | A CXTHub server, hosted or your own |
| When it leaves your computer | With `git push`; one line about the goal can go earlier (see below) | As you work |
| When teammates can read it | After the refs are pushed, which `git push` does for you | After the commit is on GitHub, or earlier if the author turns that on |
| Who can read it | Anyone who can fetch the repository | Anyone who may view the repository on CXTHub |
| Reading in a browser | On entire.com, once the repository is there | On the commit’s page on CXTHub |
| Search | `entire search` and MCP, both with an account | On the website and over MCP |
| Agents | Claude Code, Codex, Cursor, Copilot CLI and more | Claude Code and Codex |
| Git host | Checkpoints went to a plain Git remote in our test | GitHub.com only |
| License | MIT | Client Apache-2.0; server source-available |

## What the second person has to do

**With Entire,** Mina clones the repository, runs `entire enable`, and then:

```bash
entire checkpoint list
entire checkpoint explain 01MAZ1KPNAGYF1HXVGKV0JMTSE
entire session resume main
```

`explain` printed the request, the tool calls and the answer behind that one commit. `resume` fetched the whole session, wrote it into Mina’s Claude Code folder and printed the command to continue it. That is a strong feature: no server was involved.

**With CXTHub,** Mina opens the commit in the browser and reads the part of the conversation that ends there. Nothing has to be installed to read. To continue the work, Mina sets up `cxt` and runs `cxt fork claude <session id>`. It writes the conversation, up to the last commit that was pushed, as a new session in Claude Code, or in Codex with `--to codex`.

## What one push shares

We tried a case that comes up often. In one session the agent committed on a branch named `try`, went back to `main` and committed there. One more question followed. Then we pushed only `main`. This is what the second person could read:

| Part of the session | Entire | CXTHub |
| --- | --- | --- |
| The work behind the commit on `main` | Yes | Yes |
| The work on `try`, which was not pushed | Yes | No |
| The question after the last commit | No | No |

Entire keeps the session so far with each checkpoint, and by default `git push` uploads the checkpoints of other branches too. CXTHub opens one part of the session per pushed commit.

The reverse matters as well. With Entire, the transcript stays on your computer until you push. One line with the session’s goal goes to Entire earlier if you are logged in and the repository is there; `entire configure --session-intent=false` turns that off. `cxt` uploads the conversation while you work, and until the push only you and whoever runs the server can read it. In a private repository you can show teammates what is not pushed yet; it is off at first, and was off in this test.

## Secrets in the transcript

We printed files of random made-up secrets in Claude Code sessions and looked at what each tool stored.

| Value in the conversation | Entire, default | CXTHub, default |
| --- | --- | --- |
| AWS access key ID, GitHub token, password in a database URL | Masked | Masked |
| AWS secret access key after its name, `DB_PASSWORD=...`, `api_key: "..."` | Masked | Masked since cxt 0.7.0 |
| A random string of 40 characters without a name | Masked | Kept, unless you turn on questions or the strict level |
| A passphrase in plain words | Kept | Kept, unless you list it |
| A customer’s name, e-mail and phone number | Kept; a setting masks e-mail and phone | Kept, unless you list them |

Both mask known kinds of keys and values that follow a name such as `DB_PASSWORD`. Entire’s default also masks long strings that look random. CXTHub asks you about such strings when you turn that on with `cxt config secrets.suspected ask`, and masks them without asking with `cxt config secrets.scrub strict`. Neither knows what a customer’s name is. The details are in [How to Prevent Sensitive Data Leaks in AI Agent Memory](https://cxthub.io/guide/agent-memory-privacy).

## Public repositories

Entire pushes full transcripts to the same remote as your code, and says so each time you enable it: if the repository is public, anyone can read them. You can send them to a separate private repository or turn the upload off.

On CXTHub a public repository’s conversations are open to everyone too, but only the parts whose commit has been pushed. Public is a setting of its own there: a new repository normally starts as private, even when its code is public on GitHub.

## Taking something back

- **Entire:** `entire checkpoint delete <id>` deletes a checkpoint in your repository and on its remotes. We tried it, and the remote no longer had it. Later checkpoints of the same session hold the earlier conversation too, so delete those as well. Clones that fetched them before still have them. Entire describes deletion in [its security documentation](https://docs.entire.com/security).
- **CXTHub:** `cxt remove claude <session id> --yes` takes the session away from every reader and blocks a new upload. The stored pieces stay on the server, where no reader can open them, until whoever runs it clears them away.

## Cost

Entire CLI is free software. Its [hosted service](https://entire.com/pricing) has a free plan with repository hosting, session storage and search. Agents that review code are billed by use; according to its README, the preset ones run on free credit. On CXTHub, public repositories are free, a private repository has 1 GiB free, and [paid plans](https://cxthub.io/pricing) start at $6 per seat a month.

## Choose Entire if

- your team uses agents other than Claude Code and Codex;
- your code is not on GitHub.com;
- transcripts must stay on your computer until you push;
- you want long random strings masked without changing a setting;
- you want one tool that also hosts repositories and reviews changes.

## Choose CXTHub if

- work on a branch should stay with its author until that branch is pushed;
- who may read the conversations should be a setting of its own, without a second Git repository to hold them;
- your commit messages should not carry a tool’s trailer;
- a conversation from Claude Code should continue as a session in Codex, or the other way round.

**Try both in one private test repository.** They run side by side, so you can compare them on your own commits for a week. Start with the [install guide](https://cxthub.io/guide/setup).

Next: [How to Self-Host a Claude Code Memory System](https://cxthub.io/guide/self-hosted-claude-code-memory)
