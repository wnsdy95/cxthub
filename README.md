<h1>
  <img src="frontend/web/src/assets/cxt-logo-light-theme.png" alt="" width="38" align="absmiddle">
  CXTHub
</h1>

Your coding-agent sessions, kept with the Git commits they produced.

[![CI](https://github.com/wnsdy95/cxthub/actions/workflows/ci.yml/badge.svg)](https://github.com/wnsdy95/cxthub/actions/workflows/ci.yml) [![Release](https://img.shields.io/github/v/release/wnsdy95/cxthub?display_name=tag&sort=semver)](https://github.com/wnsdy95/cxthub/releases) [![CLI license: Apache-2.0](https://img.shields.io/badge/CLI-Apache--2.0-blue)](LICENSES/Apache-2.0.txt) [![Server license: source-available](https://img.shields.io/badge/server-source--available-orange)](LICENSING.md)

> [!WARNING]
> CXTHub is alpha software. Back up important data, know who can read a
> repository before you connect it, and never rely on automatic secret
> scrubbing as your only security control.

## The repository remembers the change. It should remember the reason.

Git keeps commits, diffs, branches, authors and dates. Why a change was made
stays in the coding agent's conversation, on the computer where it ran.

CXTHub keeps each coding-agent session with the commits it produced. The `cxt`
CLI reads what Claude Code and Codex recorded on your computer, and what Git
recorded, and cuts each session at the commits it made. It uploads the
session's conversation, after masking, with a report that links each part to
its commit. The server is the hosted service at [cxthub.io](https://cxthub.io),
or one you run yourself.

Until a commit is pushed, you are the only user of the server who can read the
part of the session that explains it; the server's operator can read
everything that is uploaded. Once the server sees the commit on GitHub, that
part can be read by whoever may view the repository: a teammate, or another
agent that continues the work. In a repository with teammates you can turn on that
they read what you say from then on before it is pushed. It is off at first.

## No new workflow

You keep using Git and your agent as before. `cxt setup` installs Git hooks
and agent hooks once. A Git hook only wakes the reading of the tools' own
records and of Git; it decides nothing and cannot stop a Git command. An agent
hook wakes the same reading at the end of a turn, and at the start of a
session or at a prompt it gives the session the latest summary along its
branch. A hook that did not run is made up for by the next one that does.

| You do | What follows |
|---|---|
| `git commit` | The session that made the commit is cut at it. That part is a segment linked to the commit, and a summary of the session is written at that commit |
| `git push` | Once the server has read the commit from GitHub, the segments that explain it open to whoever may view the repository, with the sub-agent sessions started in them. The work after a session's last commit does not open with a push of its branch: it opens once it is committed and that commit is pushed |
| `git switch` / `git checkout` | Nothing is restored or replaced. At its start or next prompt, a session on the branch is told what the newest commits of that branch did, and what the sessions that made them answered last |
| `git rebase` / `git cherry-pick` | The server recognizes the copy of a commit by its author time, author and subject, so the segment still opens when the copy is pushed |

## What CXTHub carries forward

- **Sessions** — read from the records Claude Code and Codex keep on your
  computer, including the sessions of the sub-agents they start. No hook has
  to run at the right moment for a session to be kept.
- **Segments** — a session is cut at every commit it made. Each part is linked
  to its commit, and every link names the rule that made it.
- **Summaries** — at each commit a session made: what was done in the part of
  the session that ends at that commit. `cxt` writes them on your computer by
  fixed rules, without calling a model, from that part's conversation and,
  when it can read it, the tool's own memory. A summary the coding tool wrote
  when it compacted the conversation is never taken for a commit's summary.
- **Branch handoff** — a new session is told what the newest commits of the
  branch its folder is on did, read from your Git, and the last answer of the
  sessions that made them. What those sessions were asked and planned is left
  out.
- **Team reading** — among the server's users, a part of a session is read by
  you alone until what it explains is pushed, or also by your teammates when you
  show it to them. After the push it is read by whoever may view the repository
  on the server. The limits are under
  [What is uploaded and who can read it](#what-is-uploaded-and-who-can-read-it).
- **Fork from a commit** — `cxt fork` makes a Git branch at a commit, or
  continues a session's conversation up to that commit as a new session, in
  the same tool or the other one.
- **Retrieval** — Codex, Claude, and other agents that speak MCP (Model
  Context Protocol, the way agents call outside tools) read sessions on the
  server through CXTHub's remote MCP server. You sign in to it through OAuth,
  the usual sign-in flow for such clients, and its tools only read. The
  hosted server is `https://mcp.cxthub.io/mcp`;
  [MCP connections](docs/MCP.md) says how to connect a client.
- **Review** — the web Sessions tab shows the commit graph with the segments
  and the summary at each commit, pull requests, branches, worktrees, notes, a
  search, and a comparison of two commits. Its On Hold list shows you alone
  your work that is not pushed yet.
- **Archive and remove** — archiving moves a session to the archived list and
  leaves it out of the commits, the search and the summaries; it can be undone,
  and it does not change who can read the session. `cxt remove` makes it
  unreadable on the server for every reader; its stored data stays until the
  operator's cleanup removes it, and notes and the copies on your computer
  stay.
  Both are open to its uploader and to whoever manages the repository.

The underlying model follows Git:

```text
agent session + Git commit → segment → CXTHub server → person or agent
```

## Install

Release binaries support macOS and Linux on arm64 and amd64:

```bash
curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh
```

It installs the latest release into `/usr/local/bin` when that is writable,
otherwise into `~/.local/bin`; set `CXT_INSTALL_DIR` for the installer shell,
as with `CXT_VERSION` below, to choose another directory. When that directory
is not on your `PATH`, the installer adds it in your shell's startup file
(`~/.zshrc`, `~/.bashrc`, `~/.bash_profile` or `~/.profile`).
`cxt --version` prints the installed version.

From cxt 0.4.0, release binaries also support Windows 10 and 11 on x64 and
Arm. In PowerShell, not as administrator:

```powershell
irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex
```

It installs `%LOCALAPPDATA%\Programs\cxt\cxt.exe` and adds that folder to
your user `PATH`. On Windows, cxt updates when you run `cxt update`, not by
itself yet ([Install on Windows](docs/INSTALLATION.md#install-on-windows)).

Pin a version by passing the variable to the installer shell. A CLI older than
v0.2.0 does not work with today's server.

```bash
curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install |
  CXT_VERSION=v0.3.0 sh
```

To run `cxt` you need Git 2.28 or newer, and Claude Code or Codex. For Codex
you also need the `sqlite3` program: `cxt` reads Codex's thread databases
through it. Without it `cxt` cannot read Codex sessions, so none of them is
uploaded, and `cxt doctor` lists them as unread (`unread-records`).

To build from source, install Go 1.26.12+ and Git 2.28+:

```bash
git clone https://github.com/wnsdy95/cxthub.git
cd cxthub
make build
```

The binaries are written to `bin/cxt`, `bin/cxtd` and `bin/cxt-mcp`.

See the [installation guide](docs/INSTALLATION.md) for manual archive
verification, custom install directories, upgrades, removal, source builds,
and the separate `cxtd` server.

## Quick start

First, sign up at [cxthub.io](https://cxthub.io) and create the repository
there, or have its owner add you as a member. The repository is then
connected to its GitHub repository through the CXTHub GitHub App, installed on
the GitHub account or organization that holds the code. The person who
connects them must be a maintainer of the repository on CXTHub and must own
that GitHub account or administer that GitHub organization. Only GitHub.com is
supported. Until the repository is connected, no push opens your sessions to
teammates.

Then run these commands in the top folder of your clone of the code:

```bash
cxt setup https://cxthub.io/<owner>/<repository>
cxt doctor
```

Use the address shown on the repository's CXTHub page, not the GitHub address,
and add `--git-remote <name>` if the clone's GitHub remote is not `origin`.

`cxt setup` makes the repository's `.cxt` folder, logs in, verifies and
registers the repository connection, installs the Git hooks, merges the Claude
Code and Codex hooks into their settings, adds the CXTHub MCP server beside
them, and checks the GitHub connection.
When the repository has team settings, setup then replaces this clone's
`.claude/`, `.agents/` and `.codex/` folders with them; the folders as they
were are kept (`cxt settings list`, `cxt settings restore`). Team settings can
carry agent hooks and other agent configuration, which then apply in every
member's clone; cxt's own hooks are put back in the team's
`.claude/settings.json` when it has none. It is safe to rerun: completed steps
are reported and left as they are. A step that fails is marked ✗ and setup
exits with status 1 after the remaining steps. If the repository is not
connected to GitHub yet, setup prints the page where a maintainer connects it
and exits with status 1.
Commit the `.claude/settings.json` and `.mcp.json` it writes so that teammates
get the Claude Code hooks and the MCP server, and keep those hooks in the team
settings when the repository has them, since team settings replace
`.claude/settings.json`. Each teammate still runs `cxt setup` in their own
clone.

Setup uploads nothing itself. From then on the hooks wake a collector that
uploads the sessions recorded in this repository since it first ran: automatic
upload is on by default, and setup says so. `cxt doctor` says whether the
collector runs and what, if anything, does not fit. See the
[setup reference](docs/CLI.md#cxt-setup) for each step.

Useful commands:

```bash
cxt segments   # show this repository's sessions cut at their commits; reads only
cxt push       # upload the sessions now, including those recorded before setup
cxt log        # show what .cxt/sessions keeps about the uploads from this clone
cxt refresh    # ask the server to read the repository from GitHub again
cxt doctor     # say what does not fit, with the command that puts it right
cxt --help
```

`cxt segments` needs no setup, server or login: it reads this computer alone.
Use `cxt config segments.auto off` to leave uploads to `cxt push`, or
`cxt hooks uninstall` to remove the Git hooks; the agent hooks and the MCP
server stay.

The complete command and option reference is in
[docs/CLI.md](docs/CLI.md).

## Provider integrations

- `integrations/claude-code/` contains an optional Claude Code plugin: slash
  commands, an MCP entry, and the same hook commands `cxt setup` writes.
- `integrations/codex/` contains the Codex MCP, prompt, and hook
  configuration.

`cxt setup` registers the agent hooks once: in `.claude/settings.json` under
the folder it runs in (so run it in the top folder of the clone) and in
`~/.claude/settings.json` for Claude Code, and in `~/.codex/hooks.json` for
Codex. A session started in a folder above the clone uploads too; `cxt hooks
uninstall --user` removes what setup added to the files in your home folder and
keeps it off until `cxt hooks install --user`
(see [Agent hooks outside the repository](docs/CLI.md#agent-hooks-outside-the-repository)). The same hooks cover sessions in
the Codex app and in Codex's code-editor extension, and Claude Desktop's
**Code** tab; no process wrapper is needed, and you start Claude Code and Codex
the way you normally do. The hooks run `cxt` by name, so it must be on the
agent's `PATH`. Setup skips Codex while `~/.codex` does not exist, and Codex
asks once to approve the new hooks under `/hooks`. Linked worktrees share the
primary repository's `.cxt` folder.

Beside the hooks, setup adds the CXTHub MCP server under the name `cxt`: to
the repository's `.mcp.json` for Claude Code, where `/mcp` signs in, and as a
`[mcp_servers.cxt]` table at the end of `~/.codex/config.toml` for Codex,
where `codex mcp login cxt` signs in. A file that already names that server,
or another server named `cxt`, is left as it is; see
[MCP connections](docs/MCP.md).

An agent hook does one of two things. At the end of a turn and of a session it
wakes the collector, which then reads the rest of a turn that committed or
pushed in its middle. At session start and at a prompt it tells the session
what the newest commits of the branch its folder is on did, once for each
branch the session comes to: eight commits from this folder's own Git, the
newest three with their message and files, and at those three the last answer
of the session that made the commit, from the server. That text is at most
8,000 characters and leaves out what those sessions were asked and planned. At
session start it also gives a short note on when to use the MCP tools:
`session_commit` for the commit that last changed the lines about to change,
`session_search` for earlier decisions. A hook carries no conversation to the
server, and it never writes to the tool's own files.

Claude Desktop's general **Chat** tab is not a Claude Code session and does not
run these hooks. It is outside this integration.

## What is uploaded and who can read it

CXTHub processes coding-agent conversations, which may contain source code,
credentials, customer data, or internal decisions.

Know what leaves your computer. In a connected repository the collector
uploads:

- each session's conversation, after masking;
- each session's report: the commits it made, with each commit's subject,
  author email and times; the branches and worktree folder names it passed
  through; the title it has in its tool, if any; this computer's host name; and
  the calls between agents it recorded;
- the summary at each commit;
- the list of the repository's worktrees on this computer, with the branch
  checked out in each; and
- a report on the collector itself: the newest 200 pushes this clone made,
  this computer's host name, the cxt version, and the error of a failed run.

Masking applies to the conversation, the summaries, the commit subjects and the
session's title, not to the other Git details. When an agent hook asks for a summary, it sends the folder's branch
and newest commit numbers; it carries no conversation.

Among the server's users, a session is read by the account that uploaded it.
Once the server reads on GitHub that what a part explains was pushed, that
part is read by whoever may view the repository; in a public repository that
includes visitors who are not signed in. The work after a session's last
commit does not open when a branch it passed through is pushed: it opens once
that work is committed and the commit is pushed. A session's title is shown to
others once the point it was given at is open; a name carried over from the
session it was begun from is not. A sub-agent's session opens
whole once the point of its parent that started it is open. What was opened
stays open, even after a forced push.

A person can turn on, for one repository that is not public, that teammates read
what is said in the person's sessions from that moment on before it is pushed.
It is off at first. What was said before stays closed, except that a turn from
shortly before can count as new when the computer's clock runs ahead. Turning it
off closes at once what is not pushed. See [Showing teammates what is not
pushed](docs/ARCHITECTURE.md#showing-teammates-what-is-not-pushed).

Commit author emails, worktree names and the calls between agents are shown
to the uploader alone. The collector's own report is not: whoever is signed in
and may view the repository sees each collector's owner and cxt version next
to the pushes it made; what went wrong in a run is shown only to its owner.

A computer's host name often holds its owner's real name ("Alex-Kims-MacBook-
Pro"). By default the server shows it to its uploader alone, on sessions,
worktrees and collectors. Every other reader sees "alex's computer" instead,
with the name the uploader's profile shows, and "alex's computer 2" and so on
for the uploader's later computers. A computer keeps its number, and its name
cannot be worked out from what readers are told. Turn on **Show my computer's
name on my sessions** in your account settings to show the names, including
the computer recorded for each part of a session, to everyone who may read
those sessions and collectors. The setting applies when the data is read, to everything you
uploaded, before and after you change it. A name you give a collector is
always shown. The server's operator can read
everything that is uploaded, and the server does not stop a repository member
who learned the identifier of a conversation document some other way from
reading it (see the [CLI reference](docs/CLI.md#cxt-segments-push)).

`cxt remove claude|codex <session id> --yes` makes a session, and the sessions
it spawned, unreadable on the server for every reader, and it is not uploaded
again until `cxt allow` takes the removal back. Its stored
data stays in the server's storage until the operator removes data that
nothing uses: with PostgreSQL a background cleanup does it, only where the
operator has set `CXT_CHUNK_CLEANUP=delete`. Manual notes and everything on
your computer stay.

Place exact secret values, one per line, in `.cxtsecrets` in the top folder of
the clone. `cxt setup` does not create that file: create it yourself, or run
`cxt init` once in that folder, which, when the file does not exist yet, fills
it with the values of 4 or more characters from the folder's `.env`. The CLI
masks those values, and then applies the pattern scrub of the configured tier
(known formats of keys and tokens, and the value after the name of a secret, as in
`DB_PASSWORD=…`), before a conversation is uploaded. With `cxt config secrets.suspected ask` it
also masks text that only looks like a secret, until you say what it is, when your
agent asks you or in a terminal (`cxt secrets suspected`); there you can also add
it to the team's keys. Save the file as UTF-8 (a byte order mark
is fine) or as UTF-16 with a byte order mark, which Windows PowerShell 5.1
writes with `>`. When the file exists but cannot be read, because another
program holds it, it is a link or a folder, or it is in another encoding such
as CP949, no conversation is uploaded until it can be: the session's report
goes up without it and `cxt push` and `cxt doctor` say why. The file is ignored by Git and is not
uploaded in plaintext. Shared secret-mask lists are end-to-end encrypted;
conversations are not, so you trust the server's operator with them.

Pattern-based scrubbing and `.cxtsecrets` are defense in depth. If a credential
may have entered an agent session or Git history, revoke it immediately. See
[SECURITY.md](SECURITY.md) for the disclosure process and security boundaries.

## Components

| Path | Purpose |
|---|---|
| `cli/` | Go `cxt` CLI: readers of the agent tools' session records and of Git, the session report, masking, codecs, and the upload |
| `backend/` | Go servers: `cxtd` (REST API and background jobs), `cxt-mcp` (remote MCP server), `cxt-admin` (migrations and operator tasks) and an optional `cxt-worker`; shared PostgreSQL in production |
| `frontend/web/` | The web application (React, TypeScript, Vite), its tests, and its Vercel and Cloudflare configuration |
| `schemas/` | OpenAPI, JSON Schema, and ordered PostgreSQL migrations |
| `integrations/` | Claude Code and Codex integration assets |
| `deploy/` | Container images, deployment guides, Render Blueprints for one-off jobs, and older Terraform files for Google Cloud Run; the Render Blueprint of the services is `render.yaml` at the repository root |
| `distrib/` | The `cxt` installer and the generated component repositories' templates |

## Self-hosting

For local development, after `make build`:

```bash
(cd frontend/web && npm ci)
CXT_PUBLIC_URL=http://localhost:5173 bin/cxtd serve --addr 127.0.0.1:8907 --data ./cxt-data
```

In a second terminal, `make dev-web` starts the web application beside it on
port 5173. Create a repository there before you run `cxt setup`; see
[running `cxtd` locally](docs/INSTALLATION.md#run-cxtd-locally). The filesystem
store and development authentication mode are for trusted local use; MCP needs
PostgreSQL even locally.

Internet-facing installations need servers built with `-tags postgres`, as
the images in `deploy/` are (the `cxtd` that `make build` makes is not);
PostgreSQL with the schema applied by `cxt-admin migrate --apply`, which needs
`CXT_POSTGRES_DSN` and comes from the image in `deploy/Dockerfile.migrate` or
from `cd backend && go build -tags postgres -o ../bin/cxt-admin ./cmd/cxt-admin`;
Firebase sign-in (`CXT_AUTH=firebase`); an HTTPS `CXT_PUBLIC_URL`, with HTTPS
handled in front of `cxtd`; the web application hosted on its own; backups;
rate limits; and secret management. [SECURITY.md](SECURITY.md) lists what the
operator is responsible for. Without a GitHub App the server reads only public
GitHub.com repositories. See [deploying CXTHub](deploy/README.md).

Running the server is free for noncommercial use and for small businesses.
Larger companies need a commercial license, which comes with sponsoring the
project. See [LICENSING.md](LICENSING.md).

The REST API contract is [schemas/openapi.yaml](schemas/openapi.yaml).

## Development

Development needs Go 1.26.12+, Node.js 22+, Git 2.28+, `python3`, `curl` and
ripgrep. Install the web dependencies before the first test run:

```bash
(cd frontend/web && npm ci)
make build
make test
make typecheck
make lint
make e2e
make e2e-sync
make public-check
```

`make` alone lists every target. `make e2e` and `make e2e-sync` run the real
`cxt` and `cxtd` binaries. `make e2e-sync` runs the chain a Git hook starts:
setup, a real commit hook, the collector and the server. Both use the file
store; set `CXT_E2E_DSN` to a disposable PostgreSQL 16 database to run
`make e2e-sync` against PostgreSQL instead.

PostgreSQL changes should also run `make test-postgres` with `CXT_TEST_DSN`
set to a disposable PostgreSQL 16 database; without it the test is skipped.
See [CONTRIBUTING.md](CONTRIBUTING.md) before opening an issue or pull request.

The public [cxthub-cli](https://github.com/wnsdy95/cxthub-cli) repository is a
generated copy of `cli/` that builds on its own; all development happens here.
See [repository distribution](docs/REPOSITORY_DISTRIBUTION.md).

## Documentation

- [Installation](docs/INSTALLATION.md)
- [CLI reference](docs/CLI.md)
- [MCP connections](docs/MCP.md)
- [Cloud and CI](docs/CLOUD_AND_CI.md)
- [GitHub connections](docs/GITHUB_CONNECTIONS.md)
- [Architecture](docs/ARCHITECTURE.md)
- [Telemetry](docs/TELEMETRY.md)
- [Deploying CXTHub](deploy/README.md)
- [Changelog](CHANGELOG.md)

## Project policy

- [Contributing](CONTRIBUTING.md)
- [Governance](GOVERNANCE.md)
- [Security](SECURITY.md)
- [Support](SUPPORT.md)
- [Code of Conduct](CODE_OF_CONDUCT.md)
- [Branching](docs/BRANCHING.md)
- [Releasing](docs/RELEASING.md)

## License

CXTHub has two licenses, by directory:

- The `cxt` CLI, the agent integrations, the schemas and the documentation are
  open source under the [Apache License 2.0](LICENSES/Apache-2.0.txt).
- The server, the web application and the deployment files (`backend/`,
  `frontend/`, `deploy/`) are source-available. They are free for
  noncommercial use and for small businesses. Larger companies need a
  commercial license, which comes with
  [sponsoring the project](https://github.com/sponsors/wnsdy95).

[LICENSING.md](LICENSING.md) has the details, including the attribution every
copy must carry. See also [NOTICE](NOTICE),
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md), and
[TRADEMARKS.md](TRADEMARKS.md).
