# `cxt` CLI reference

`cxt` keeps your coding-agent sessions with the Git commits they produced. It
reads what Claude Code and Codex recorded on your computer, and Git, cuts each
session at the commits it made, and uploads the result to your team's CXTHub
server, where a session becomes readable once the commits it explains are
pushed, or, where the server offers it, for your teammates earlier when you
[show them what is not pushed yet](#what-was-said-when). This reference
describes the public command surface on the `main` branch.

Check the installed version and built-in command catalog first:

```bash
cxt --version
cxt --help
```

For installation and first-run setup, see
[Installing CXTHub](https://github.com/wnsdy95/cxthub/blob/main/docs/INSTALLATION.md).

## Conventions

- Run repository commands inside an existing Git working tree.
- New connections use `https://<host>/<owner>/<repository>`. The server resolves
  this canonical display address to the original connection identity before it
  is saved. Existing two- and three-segment remotes remain valid exact aliases.
  An unavailable server prevents saving a new unverified connection.
- A session is named by its tool and its identifier: `claude <session>` or
  `codex <session>`. `cxt segments` and `cxt log` print both.
- cxt never judges anything by whether a hook or cxt itself ran at some moment.
  Hooks only wake the reading of the tools' own records and of Git; a hook that
  did not run is made up for by the next one that does, and `cxt push` reads the
  same records at any time.
- cxt cannot stop a Git command or an agent. A failure is reported, kept in
  the collector's state, and shown by `cxt doctor`.
- Every public command supports `-h` and `--help`. Help and usage errors are
  resolved before cxt creates adapters, contacts a remote, or changes anything.
  Unknown flags, missing values, duplicate options, extra positionals and
  unsupported option combinations are rejected. Value flags also accept
  `--flag=value` when the value itself starts with a hyphen.
- Commands that take `--json` print one JSON document on standard output, and
  on failure one JSON error on standard error.

## Recommended onboarding

### `cxt setup`

```text
cxt setup [remote-url] [--no-login] [--git-remote <name>]
```

Runs the complete, idempotent onboarding sequence:

1. decide which Git remote of the clone cxt follows (`origin`, the one named with `--git-remote`, or the repository's only remote when it has no `origin`; what is read of it is said where the automatic upload is described) and make the repository's `.cxt` directory and its mark (`.cxt/HEAD`) when they are absent;
2. log in and verify the repository remote when one is supplied (`--no-login` uses existing credentials);
3. register the connection with the server;
4. install the managed Git hooks;
5. merge the Claude Code and Codex hooks into their settings, and add the
   CXTHub MCP server beside them (see below);
6. say whether automatic upload is on in the repository, and how to turn it
   off or on;
7. ask the server whether the repository is connected to GitHub; and
8. pull team settings when logged in.

Example:

```bash
cxt setup https://cxthub.example/alice/platform
```

Rerunning the command reports and repairs missing setup steps without replacing
an existing remote that points somewhere else. An explicitly requested
different repository is rejected while the existing connection is preserved.

The one exception is a repository that moved. The server names a repository
by its content ID, which never changes when the repository is renamed or moved
to another account or organization. When it gives this clone's ID for the
requested address, the repository is there now: setup replaces `origin` with
that address and keeps the ID. A clone connected through an old address keeps
working until another repository takes that address over; its uploads are then
refused with the repository's address now, and setup with that address moves
the clone there. To connect the clone to the repository that took the address
instead, remove `origin` first (`cxt remote remove origin`) and run setup with
the address. After an operator gives a repository a new ID
(`cxt-admin repo-address`), a clone that kept its old ID is connected again the
same way: setup with an unchanged address does not change a kept ID.

A clone that reaches its
server through a [transport endpoint](https://github.com/wnsdy95/cxthub/blob/main/cli/TRANSPORT_MIGRATION.md) keeps the
workspace the endpoint was verified for. When the server keeps that workspace's
repository under the requested address, because an operator moved it there
with `cxt-admin repo-address`, setup replaces `origin` with the requested
address. A `capture.identity` preference for root documents that an earlier
version stored in the clone is cleared, and setup says so in one line. Before
the move, setup with the new address says that the server keeps the repository
under the clone's address, and changes nothing.

Where the server has a GitHub App and says the repository is not connected to
it, setup prints the GitHub connections page and ends as not complete, with exit
status 1, after everything on the computer was set up. The repository is
registered on the server by then: open the page, pair the repository there under
your own GitHub connection (or one you manage), then run `cxt setup` again, which
ends complete. The server sees what is pushed through that connection. A server without a GitHub App is not asked for more; see
[GitHub connections](https://github.com/wnsdy95/cxthub/blob/main/docs/GITHUB_CONNECTIONS.md#what-readers-of-a-repository-are-told).

Nothing is uploaded by setup itself. From then on the hooks wake the collector
described under [Automatic upload](#automatic-upload); `cxt doctor` says whether
it runs and what, if anything, does not fit. Automatic upload is on unless
`cxt config segments.auto off` turned it off in the repository, and setup says
which. Sessions that ended before the collector first ran go with `cxt push`.

The agent hooks also cover Codex app/IDE sessions and Claude Desktop's **Code**
tab. Codex's hook is registered for every folder, but cxt acts only in a
repository where `cxt init` or `cxt setup` wrote `.cxt/HEAD` and that is listed
in `~/.cxt/repositories.json` with the origin it is connected to, or in a
folder above such repositories (see
[Agent hooks outside the repository](#agent-hooks-outside-the-repository)).
A `.cxt` directory without that mark is left as it is. A `.cxt/HEAD` or
`.cxt/config` that Git tracks came with the clone, not from `cxt setup`: cxt
counts the folder as not set up, sends neither `CXT_TOKEN` nor an upload token
to the server that `.cxt/config` names, says so once at each command, and
`cxt setup` refuses to adopt it until it is removed from Git and from the
folder (`git rm -r --cached .cxt`, delete `.cxt`, add `.cxt/` to `.gitignore`). The project's own hook
adds it to both `.gitignore` and `.git/info/exclude`. A hook that runs in every
folder writes nothing into a repository that is not listed, with one exception:
a checkout of a repository already on CXTHub may be connected, as described
under [Other checkouts of a repository already on CXTHub](#other-checkouts-of-a-repository-already-on-cxthub).

Beside the hooks, setup adds the [CXTHub MCP server](https://github.com/wnsdy95/cxthub/blob/main/docs/MCP.md)
of the repository's server, so that a session can read the sessions of the
commits it works on. The address follows the repository URL as the web shows
it: `https://mcp.cxthub.io/mcp` for `cxthub.io`, and `<scheme>://<host>/mcp`
for another server. Setup without a connected repository adds no server and
says so.

- Claude Code: the server `cxt` (`"type": "http"`) in the repository's
  `.mcp.json`, which the team shares by committing it, as with
  `.claude/settings.json`. Every other key and server of the file is kept. Claude
  Code asks each person once before it uses a server from `.mcp.json`; `/mcp`
  signs in.
- Codex, when `~/.codex` exists: a table of its own at the end of
  `~/.codex/config.toml`, which the Codex app and CLI share, after a comment
  line that says setup added it:

  ```toml
  # Added by cxt setup: the CXTHub MCP server. Delete this table to remove it.
  [mcp_servers.cxt]
  url = "https://mcp.cxthub.io/mcp"
  ```

  The rest of the file is kept byte for byte. `codex mcp login cxt` signs in.

A file that already names a server of that address, under any name, or a
server named `cxt` that points elsewhere, is left as it is; setup says which.
So is a `config.toml` that declares `mcp_servers` as one inline table or as an
array, which setup does not edit: it prints the table to add instead. A
`.mcp.json` that is not valid JSON is reported and not replaced. Setup asks the
tools to trust nothing: Claude Code's approval of project servers and Codex's
sign-in stay with the person. To remove the server, delete the `cxt` entry
from `.mcp.json` or the table from `config.toml`; setup run again adds it back.

### Agent hooks outside the repository

A session does not always start in the clone: a folder of projects that holds
it, or a cloud container that starts in the home folder. Claude Code then never
loads the clone's `.claude/settings.json`, and only the Git hooks would wake the
collector. So `cxt setup` writes, on this computer, outside the repository:

- `~/.cxt/repositories.json`: each repository where `cxt setup`, `cxt init` or
  `cxt remote add origin <url>` ran (the checkout that holds `.cxt`, and the
  linked worktree it ran in when it is one), with the origin it was connected
  to then and the normalized address of the Git remote it followed
  (`git_origin`), readable only by you. A Git hook of cxt also lists the
  repository it runs in, so a clone set up by an earlier cxt is listed at its
  next commit, checkout, merge or push. A folder that no longer exists, or a
  clone whose `.cxt/HEAD` is gone, is dropped the next time a repository is
  added. At most 256 are kept.
- `~/.claude/settings.json`, when `~/.claude` exists: one entry for each of
  `SessionStart` (matcher `startup|resume`), `UserPromptSubmit`, `Stop` and
  `SessionEnd` under `hooks`, each with one command and a timeout of 10
  seconds. The command runs the installed cxt by its absolute path, and cxt
  from `PATH` when that file is gone, because a desktop app may start hooks
  without a terminal's `PATH`:
  `if [ -x '/path/to/cxt' ]; then exec '/path/to/cxt' hook --provider claude --event <event>@user; fi; exec cxt hook --provider claude --event <event>@user`
  (on Windows, the plain `cxt hook --provider claude --event <event>@user`). Every other key, hook and entry of the file is kept, in its order,
  with the file's indentation and its characters as written; a file that is
  not plain JSON (comments included) is left as it is, and setup says so. A
  file, or a `~/.claude` folder, that is a symbolic link is changed where the
  link points. A file that Claude Code wrote while cxt was editing it is not
  replaced; run the command again.
- `~/.codex/hooks.json`, when `~/.codex` exists: the same four events with
  `cxt hook --provider codex --event <event>`, written the same way with the
  absolute path when an entry is added. Codex asks once to approve them under
  `/hooks`; cxt cannot and does not answer that for you.

cxt repairs only what is surely its own and surely stale. A command is cxt's
own only when it is exactly one cxt writes; a command that merely contains
`cxt hook` counts as present, so nothing is added beside it, but is never
changed or removed. An entry of cxt's own is current when its command is the
plain `cxt hook --provider claude --event <event>@user` or names any cxt program that is still on this computer,
with the matcher and timeout above: a settings file that a dotfile manager
shares between computers is not rewritten back and forth. An entry that names
a program no longer on this computer is rewritten to this cxt's, and a second
identical cxt entry for the same event goes. An entry of any other shape (a
person's, or a newer cxt's) and a cxt command under an event this cxt does not
know are left alone; only events an earlier cxt used and this one retired are
cleaned, and there are none yet. A new entry in a file reached through a
symbolic link uses the plain command.

`cxt setup` and `cxt hooks install --user` add missing entries and repair the
user-level Claude Code ones. `cxt update` (when nothing new was installed;
after an install, the new program does it) and the collector, at most once a
day whichever cxt program runs, only repair user-level Claude Code entries
that are there: they add nothing, so an entry you deleted stays deleted, and
they do it only while a listed repository is still on this computer and the
hooks are not turned off. In `~/.codex/hooks.json` a missing entry is added by
setup and `cxt hooks install --user`, and an existing cxt entry is never
rewritten, since Codex asks for a changed hook to be approved again. The
repository's `.claude/settings.json` is the team's: setup adds missing entries
there, and its commands never name a path of this computer.

`@user` rides on the event, not on a flag of its own: a cxt older than this one
rejects an unknown flag with exit status 2, which Claude Code reads as "block
this prompt" and "do not stop", and takes an event it does not know as nothing
to do, with exit status 0. The repository's `.claude/settings.json` keeps its
own entries, without `@user`: that is how the team gets them.

A hook that runs in every folder (Codex's, and the user-level Claude Code
entry) acts in a set-up repository only when that repository is listed with the
origin it is connected to now: a clone that brings a `.cxt` folder of its own,
or another clone at a listed path, is not acted for. In a folder that is not a
set-up repository, a hook acts for the listed repositories under that folder,
at most eight, looked for for at most three seconds, and for the listed one
that holds the folder (when the folder is a Git repository of its own inside
it): `Stop` and `SessionEnd` wake the collector of each. A session is given a
repository's summaries at its start and its prompts only when its folder is in
no Git repository, holds exactly one listed repository, and holds no other
checkout (a folder with `.git`, `.hg` or `.svn`). cxt looks for one at least
three folders down and as deep as the listed repository sits, hidden folders
included, and counts a symbolic link to a checkout without following it
further; a look that does not finish within the three seconds or 20,000
folders counts as finding one. The note at its start then names the
repository. Plain folders beside the repository are not counted. Otherwise it is given none: none
of them is surely the one it works in.

Claude Code runs the user-level and the project's entry for the same event. Only
one acts: the user-level entry steps aside when the project Claude Code started
in (`CLAUDE_PROJECT_DIR`) has the cxt entry for that event in its
`.claude/settings.json` or `.claude/settings.local.json`. Where that cannot be
told, a summary is given once: the first hook of `SessionStart` or
`UserPromptSubmit` takes a claim in `~/.cxt/agent-hooks/claims` (at most 256
small files), named by the event, the folder and the hook's input, which every
other hook with the same input within five seconds finds and steps aside for.
The end of a turn takes no claim, so that the next turn's end is never
swallowed: a second wake of the collector is merged by the collector, which
runs once per repository and takes a request that comes while it runs.

`cxt doctor` says when `~/.claude/settings.json` lacks a cxt hook or cannot be
read (`claude-user-hooks-missing`), when `~/.codex/hooks.json` does
(`codex-hooks-missing`), and, for two weeks after setup added the Codex hooks,
when Codex has not run them in a set-up repository since, as when they still
wait for approval under `/hooks` (`codex-hooks-not-run`, something to know).
Its report also has a line saying when each tool whose cxt hooks are
installed last ran one in a set-up repository (Claude Code, and Codex once it
ran one): a tool that never runs them uploads only at Git hooks.

### Other checkouts of a repository already on CXTHub

A new session should reach CXTHub without anyone running `cxt setup` again.
When an agent hook runs in a Git checkout where cxt is not set up (Codex's
hook and the user-level Claude Code entry run in every folder; a team's
`.claude/settings.json` runs in every clone), it starts a detached cxt
process that tries to connect that checkout, at most once every ten minutes, and
once a day after an attempt that connected nothing. That process connects the
checkout only when its Git remote (the one cxt follows, normally `origin`)
belongs to exactly one CXTHub repository:

1. a repository listed in `~/.cxt/repositories.json` with the same Git origin
   that is still set up and connected to the same CXTHub address: a second
   clone of a repository set up on this computer; otherwise
2. the answer of the servers you are signed in to with `cxt login`, and no
   other: the checkout's Git remote address (without credentials) is sent to
   each of them as
   `GET /api/v1/repository-connections/by-git-origin`, at most once a day for
   the same Git origin. A server lists only repositories you can write to.
   One that does not know the route (404) lists nothing; one that does not
   answer, or refuses the login, connects nothing, and the checkout is tried
   again after an hour, two, four, up to a day.

It then connects the checkout as `cxt setup <url>` does: writes `.cxt`, checks
the connection with the server and saves the origin (the server still refuses
a checkout whose Git origin differs), installs the Git hooks, lists the
checkout and wakes its collector. It changes no file Git tracks: `.cxt/` is
kept out of Git with `.git/info/exclude` only, never `.gitignore`; no hook is
installed when the hooks folder is in the worktree or tracked
(`core.hooksPath` set to a folder of the repository, as husky does); and no
`.claude/settings.json` or `.mcp.json` is written. It creates nothing on the
server and needs a login or an upload token for that server. It leaves a
checkout alone when two repositories are found, when the checkout already has
a `.cxt` folder of any kind, when its Git remote is a local folder (a relative
path or `file://`), and when `git config cxt.adopt false` is set; set it for
every checkout with `git config --global cxt.adopt false`. One adoption of a
checkout runs at a time. Each attempt and its outcome is a line in
`~/.cxt/adopt/log`. The checkout is connected for the next event of the
session, not the one that started it, and the first session in it afterwards
is told, at its start or next prompt, which CXTHub repository it was
connected to and how to keep a checkout out.

A bare repository with linked worktrees (`git clone --bare` and
`git worktree add`) has no primary worktree: the worktree where cxt was set up
holds `.cxt`, and every other worktree of the repository shares it.

`cxt hooks uninstall --user` removes exactly the cxt commands from
`~/.claude/settings.json` and `~/.codex/hooks.json`, with an entry or an event
they leave empty, and nothing else, and remembers the choice: `cxt setup` does
not add them back, and `cxt doctor` says they are off (`agent-hooks-off`,
something to know). `cxt hooks install --user` adds them again, to each tool that is installed
(`~/.claude`, `~/.codex`).

A repository set up by a cxt earlier than this one is not listed yet: until its
next Git hook of cxt runs, or `cxt setup` runs in it, Codex's hooks and the
user-level ones leave it alone, and `cxt doctor` there says so
(`repository-not-listed`). The project's own Claude Code entry acts there as
before.

## Repository and authentication

### `cxt init`

```text
cxt init [--no-hooks] [--remote <repository-url>]
```

Makes `.cxt/` and its mark, updates local ignore protections, creates
`.cxtsecrets` from eligible `.env` values when appropriate, and installs the
managed Git hooks.

- `--no-hooks` skips Git hook installation.
- `--remote` also registers `origin`.

### `cxt repo create`

```text
cxt repo create <repository-url>
```

Convenience alias for `cxt init` plus `origin` registration.

### `cxt remote`

```text
cxt remote [-v]
cxt remote add <name> <repository-url>
cxt remote remove <name>
cxt remote set-endpoint <name> <https-api-endpoint>
```

The server resolves the URL to the repository's address now and its content
ID before registration. The saved `origin` determines the API endpoint; the
content ID is the server's, kept in `.cxt/config` (`repo_ids`) when the address
does not derive it, as for a repository that moved. Renaming or moving a
repository on the server does not change its ID. Every request says the
clone's `origin` (`X-Cxt-Repo-Origin`), and the server refuses a clone whose
address now names another repository. No remote is saved when the server says
that the address or the clone's Git repository belongs to another one. When it
only refuses the account, or cannot be reached, the remote is saved: what the
account may read works, and `cxt setup` registers the repository later.

```bash
cxt login --server https://cxthub.example
cxt remote add origin https://cxthub.example/alice/platform
cxt remote -v
cxt remote remove origin
```

Changing an existing remote requires removing it and adding the replacement.
`set-endpoint` saves another API endpoint for the same repository after the
destination confirmed the login and the repository's identity.

### `cxt login`

```text
cxt login [token] [--server <server-url>]
cxt login -t <token> [--server <server-url>]
```

Without a token, starts the browser device flow. Use `--server https://<host>`
to authenticate before a new connection; otherwise it uses the configured
`origin`. `cxt setup <repository-url>` performs login and connection together.

After a successful login, cxt adds its agent hooks to your home folder, as `cxt
hooks install --user` does: `~/.claude/settings.json` (added or repaired) and
`~/.codex/hooks.json` (added only; Codex asks you to approve them under
`/hooks`). A tool that is not installed is skipped. With these hooks, a checkout
of a repository already on the server is connected the first time an AI session
starts in it (see "Other checkouts of a repository already on CXTHub"), with no
`cxt setup` in that clone. Hooks you turned off with `cxt hooks uninstall
--user` stay off, and `git config --global cxt.adopt false` keeps the hooks but
stops connecting new checkouts.

The manual token form is intended as a fallback and may leave the token in
shell history. `CXT_TOKEN` is the non-interactive override.

### `cxt logout`

```text
cxt logout
```

Removes the locally stored credential for the configured origin host. It does
not revoke the token on the server.

## Session records

Every command of this section is also a top-level command: `cxt push` is
`cxt segments push`, and likewise `cxt log`, `cxt remove`, `cxt allow`,
`cxt doctor`, `cxt refresh`, `cxt archive`, `cxt unarchive`, `cxt resend` and
`cxt fork`. Both spellings take the same arguments and do the same thing; the
headings below use the long one.

### `cxt segments`

```text
cxt segments [--json]
```

Reads the session records Claude Code and Codex keep on this computer, and
what Git recorded about the current repository, and shows each session cut at
the commits it made. It is read-only: it writes nothing to the repository, Git
configuration, `.cxt`, the server, or a tool's own records, and it needs no
`cxt init`, remote or login. It does not depend on cxt or a hook having run
when the work happened, so the same records give the same report every time.

What is read:

- **Git:** every worktree of the repository, the HEAD log of each one, and
  every commit object Git still has.
- **Claude Code:** the session files under `~/.claude/projects`, including the
  sub-session files in each session's `subagents` folder.
- **Codex:** the newest `state_<n>.sqlite` and `thread_history_<n>.sqlite` in
  `~/.codex`, through the `sqlite3` program, opened read-only. Items still in a
  write-ahead log are read. A database with nothing in its log is opened as
  immutable, so that SQLite creates no lock file beside it. A thread Codex
  keeps in the older way, in its session (rollout) file alone, is not read,
  unless cxt wrote that file for a fork: see [`cxt segments fork`](#cxt-segments-fork).

  These databases are Codex's own and their layout is not a published
  interface. cxt names only the tables and columns it needs (three tables), so
  Codex may add to them freely. When a Codex release lays them out another way,
  the threads are listed as unread with each difference named, for example
  `thread_history_2.sqlite: table thread_items has no column item_json`, and a
  newer cxt is needed. Nothing is lost meanwhile: the threads stay where Codex
  keeps them, and `cxt segments push` uploads them once cxt reads them again.

The title of a session is read with it, where the tool keeps one:

- **Claude Code:** the name you gave the session (`/rename`), else the title
  the tool made. Both are lines of the session file, and the last of each
  counts. A cloud session's file does not hold the title its app shows. That
  title is read where the session asked for its own: in the answer of
  `get_session` or `set_session_title` of the `claude-code-remote` tools, only
  when the answer is this session's, never another's. With a name in the file
  too, the newer of the two counts. Claude Code writes the name's line again
  when the session is opened again; a line that only repeats the last name does
  not make it the newer one.
- **Codex:** the name in its thread list: one you gave (`/rename`), or one
  Codex asked a model for. When Codex gets none from the model, the first
  message sent since the thread was opened is the name, whole or cut to 60
  characters. Such a name is not taken, nor is any that ends in `…` or `...`,
  nor one that ends inside what looks like a key: Codex cuts the model's names
  to 36 characters. To tell them, cxt compares the name with the messages you
  wrote in the thread and in every thread of the same name. That happens on
  this computer, and no more is uploaded for it. While the messages cannot be
  read, the thread has no title. A Codex that keeps no names gives none.

A session belongs to the repository when a working folder its records name is
inside one of the repository's worktrees. The one fallback is a Codex thread
whose recorded remote address is the repository's `origin`, for a thread whose
folder is no longer a worktree. A thread whose folder is now inside another
Git checkout that is set up with cxt (another Git directory, such as a second
clone of the same repository, whatever the path's spelling) is that
checkout's, which uploads it, and is not read here.

How the report is computed:

- **Session to commit.** A command's output printed the commit number, and the
  commit was created while that command ran, from two seconds before it started
  to three seconds after it ended (`printed-number`). The one fallback applies
  only to a commit no session printed: a worktree's HEAD log records that the
  commit was made there, and a command of the session was running in that
  worktree at that time (`same-folder-and-time`). When some of those commands
  ran `git commit` or `git merge` giving the commit's subject, there or in a
  folder their text does not name, only they are linked. Each link names its
  rule.
- **Where a command ran.** A command runs in the working folder the tool
  recorded, unless its own text moved it: a `cd` or `pushd` (also after
  `NAME=value` assignments of the same text), or `git -C`. A folder is read
  only when the text names it literally, through a variable the same text set
  to a literal value, or as `~` and `$HOME`, the home folder of the user who
  runs cxt. `cd -` and `popd` go back to a folder read that way, and
  `cd "$(git rev-parse --show-toplevel)"` stays in the same worktree. A folder
  built any other way, from a substitution, a pattern, `~user` or a variable
  the text did not set, is never guessed, and what ran there is in no folder.
  A `cd` that may not have run (inside `if`, `case`, a loop or a `{ ... }`
  group, after `||`, in a pipe or in the background) leaves the folder unknown
  from there on, and one after `&&` holds only for the rest of its `&&` list.
  The body of a function the text defines does not run where it is written;
  calling the function, `source` and `eval` leave the folder unknown. A folder
  under `.claude/worktrees` of a worktree that holds no worktree there now is a
  removed worktree, not part of the one around it. Claude Code records the
  text of each Bash call; for Codex the recorded folder is used.
- **A worktree that is gone.** When the worktree a commit was made in has been
  removed, so has its HEAD log, but the commit object is still in the
  repository. Such a commit is linked, by the same fallback, to the one
  session whose command, while the commit was created, ran `git commit` or
  `git merge` giving the commit's subject, in a folder no worktree holds now
  or one its text does not name. The subject is read from `git commit -m`,
  from a here-document or here-string on standard input, from a message file
  the same text wrote with `cat > FILE <<'EOF'`, or, for a merge of one branch,
  tag or commit, from Git's own "Merge branch 'topic'"; a merge counts only
  for a commit of two or more parents. A command whose text does not give the
  message links no such commit, since it cannot be told from one that made
  nothing while someone else committed; nor do `cherry-pick`, `revert` and
  `am`, whose messages come from elsewhere. A command counts for no more
  commits of a subject than it makes, counting those it printed or a HEAD log
  recorded; with more, it counts for none. When commands of two sessions
  qualify, the commit is linked to neither. A commit in a repository the same
  text made with `git init` or `git clone`, or one git was pointed at with
  `GIT_DIR`, `GIT_WORK_TREE`, `git --git-dir` or `git --work-tree`, is not
  read. A
  copy of an earlier commit, as a rebase writes, is not linked on its own: it
  is found as a copy of its original.
- **Work committed later.** A commit made in a worktree that no session
  made, by hand or by another tool, is linked to a session whose work it holds
  (`holds-written-files`). Only commits of one parent count. For each session
  that is not a sub-session, the turns after its last link that ended before
  the commit are read in order: a turn whose Claude Code writing calls (`Edit`,
  `MultiEdit`, `Write`, `NotebookEdit`) named files of that worktree, every one
  of them changed by the commit, extends the link to the end of that turn; the
  first turn that wrote a file the commit did not change, or a file of another
  worktree, stops it. Files outside the repository do not count either way.
  Several sessions can be linked to one commit this way. The link says the
  commit holds the files, not that it holds what the session wrote in them:
  once the commit is on the remote, those turns open with it. Codex's
  `apply_patch` is not read for this yet.

- **Segments.** A session is cut at every command that made a commit. The last
  commit of a turn keeps the rest of that turn; earlier commits of the same
  turn close right after their command. A command that made several commits
  ends one segment linked to all of them. Two sessions linked to one commit
  each keep their own segment. A range is given by the tool's own first and
  last record identifiers. A turn is the unit the tool recorded: Claude Code's
  prompt identifier, or Codex's turn identifier. Without a recorded turn, a
  segment closes at its commit.
- **Commits made in a worktree.** The HEAD log lines counted are a commit of
  any kind, a cherry-pick, a revert, and a merge that made a merge commit. A
  fast-forward creates nothing. A rebase is not counted: the commits it writes
  are copies of commits already made.
- **Uncommitted part.** Records after a session's last commit, or all of a
  session that made none, are not cut further. They are placed on every
  worktree and branch they passed through: the branch the tool recorded;
  otherwise the branch in that worktree's HEAD log at that time; otherwise, for
  a worktree with no recorded move, the branch it is on now. Work done without
  a branch is placed on its worktree. A folder outside every worktree is never
  turned into a guess, and a part with no readable place is reported as such.
- **Copied conversation.** A forked or resumed session repeats earlier records
  under the same identifiers. Each record is counted once, for the session that
  started first, and a commit in the copied part is linked only there. Because
  a copy keeps its original time, a session starts at its earliest record that
  no other session holds. A sub-session file copied into another session's
  folder is read once, and its parent is the session its records name, not the
  folder the file sits in.
- **Session relations.** Which session spawned which, and at which record of
  the parent: the record that made the recorded call, or, when the tool
  recorded none, the parent's last record when the spawned session started.
  For Claude Code the call is the one recorded beside the sub-session's file,
  or, for a workflow's sub-session, the call that started the run whose folder
  holds the file. A spawn placed at its call also names the call, so the
  parent's conversation can link it to the sub-session. Agent-to-agent calls
  are listed as Codex recorded them. No relation is inferred.
- **One session in several files.** Claude Code begins a new file under
  another project folder when a session goes on from another working folder,
  and starts it with a copy of earlier records. The files that hold work in
  the repository are read as one session: their records in time order, a
  copied record once and as the file it was copied from holds it, and the
  calls either file recorded. A file of the session whose records name only
  folders outside the repository is left out, so what the session went on to
  do in another repository is not uploaded with it, and what it did here is
  not uploaded there.
- **Unread records.** A record that exists but cannot be read, such as an
  unknown format, a database whose layout changed or a missing `sqlite3`, is
  listed under unread records and never skipped silently. A last line a tool is
  still writing is left for the next run.

A commit a HEAD log records but no session is linked to is listed with no
session, so the gap is visible. Each commit also carries a `local` state
(`on-a-branch`, `through-its-copy`, `not-on-a-branch`, `object-not-in-git`).
This is only what this clone shows: a copy is a commit on a local or
remote-tracking branch with the same author time, author and subject, and
pull-request commit lists are not read here.

`--json` prints one JSON object with `version`, `repository`, `summary`,
`unread`, `sessions`, `commits`, `spawns` and `agent_calls`. The layout
describes this report and is not a storage or wire format; it may change.

Every run reads all records again, which can take a while on a computer with
many long sessions.

### `cxt segments push`

```text
cxt segments push [--json]
cxt segments push claude|codex <session id> [--json]
cxt segments push claude|codex <session id> --drop-missing [--json]
cxt segments push --usage [claude|codex <session id>] [--json]
```

Computes the same report and uploads it to the repository's CXTHub server, one
report per session, together with the conversation of each session's own
records. It needs a connected remote and a login, and repository member access.
On this computer it writes two things,
both described below: a branch ID in Git's own configuration of each branch,
and, where cxt is set up, a copy of what it sent under `.cxt/sessions`.

What is uploaded for a session:

- its tool, its identifier, whether another session spawned it, and for a
  spawned session its parent, the record of the parent it was spawned at and,
  when that record made the recorded call, the call's identifier. A server
  from before that field refuses it; the report is then sent once more
  without it, and later runs offer it again. The record is named by its
  position in the parent's report, so a parent is uploaded before the sessions
  it spawned. While the server holds no report of the parent, or one that does
  not have that record there, as when the parent's report is held back, the
  spawned session keeps the record the server holds for it, or is sent without
  one until the parent's report is stored; without one, no commit of the parent
  opens it. A run for the spawned session alone keeps the record the server holds
  as well. When a parent's new report leaves the server unsure
  where a spawned session's record is, its answer names that session, and
  cxt sends that report once more in the same run, also when the run was for the
  parent alone. Where the answer did not arrive, or the run ended before it did
  so, the next automatic upload of the parent sends it;
- its segments: the first and last record identifier, where the range sits
  among the session's own records, the number of commands, the times, and the
  commits the segment ends at, each with the rule that linked it and the
  commit's creation time, author time, author email and subject. The server
  uses the last three to recognize a cherry-picked or rebased copy. Values that
  `.cxtsecrets` lists and the known formats of secrets are masked in the
  subject, as in the conversation (a value after the name of a secret is not); a
  commit whose subject was masked is not
  matched with its copies or with the subject GitHub gives. While
  `.cxtsecrets` cannot be read, reports are sent without subjects. The other
  names in a report are not masked, because the server compares them or tells
  things apart by them: branches, worktree folders, this computer's host name,
  author emails, and the identifiers of records, sessions and calls;
- its uncommitted part and the places it passed through. A worktree is uploaded
  as its folder name only, never as a path, together with this computer's host
  name so that your own computers can be told apart. The part is not cut any
  further, but where each of its turns begins is uploaded (the position of the
  turn's first record, its place in the conversation and its time). The server
  shows you by them how many turns of the part are not open; no turn opens by
  its mark;
- its title, on one line and at most 200 characters, who gave it (`person` where
  the tool recorded that a person did, else `tool`) and the position of the
  record it was given after. Others see it once that record is open to them. A
  session begun from another one (by `/clear` or as a fork) can carry that one's
  name, so a title that stands before a session's first own record is sent
  without a position and only you see it. That is also so for a name given on
  the command line when the session starts, and for a Codex name of which Codex
  does not say when it was given; another name given later is shown like any
  other. A title is masked as the conversation is, before it is cut.
  One that holds a value named as a secret, or a string that looks like a
  secret, is left out whole, whatever `secrets.suspected` says; while
  `.cxtsecrets` cannot be read, every title is. A server from before that field
  refuses it; the report is then sent once more without it, and automatic
  uploads offer it again a day later. After a cxt that first reads titles is
  installed, the report of each session that has one is sent once more, without
  its conversation: an automatic run sends up to 20 reports only for that, the
  newest sessions first, and the next runs the others, while `cxt segments
  push` sends them all;
- from which of its records on everything was said in the session itself, in
  this repository, and at which time or later, as described under
  [What was said when](#what-was-said-when);
- how many of its records are copies that belong to an earlier session, and the
  agent-to-agent calls the session recorded;
- for a Claude Code session, its token counts, after its report (see Token
  counts below).

Each run also sends the list of the repository's worktrees on this computer:
for each one its folder name and the branch checked out in it, with this
computer's host name. No path is sent. The list replaces what you stored for
this computer; a worktree that is no longer listed keeps its name on the
server, marked removed, so that a note you wrote about it stays readable. Two
folders with the same name are listed once. Only you can read the list. A list
the server refuses does not stop the reports; the next run sends it again.

The conversation is uploaded in documents, one or more per session:

- They hold the session's own records only, in order. A record copied from an
  earlier session is stored once, with that session, so a forked session's
  documents hold only what the fork added.
- For Claude Code they also hold the messages it queued while the agent
  worked and gave the agent with its next request: what you typed meanwhile,
  a sub-agent's report, and a background task's notice. A queued message is
  not a record of its own. It joins the next record of its file, is converted
  and counted with it, and moves no record's place, range or count. A queued
  message belongs to the next record's segment: one queued after the last
  record of a segment is uploaded with the next segment, and can be read
  wherever that segment can. One queued after the session's last record waits
  for the record that follows it.
- Every message on the user's side says who wrote it: you; the coding tool
  itself (a notice, reminder, hook output, interrupt or local command output),
  kept as written; or another agent (a sub-agent's report, or the parent's
  request or message to a sub-agent). A message from another Claude session
  is always stored as that session's message, never as yours or as a notice,
  however the tool marked it. It is uploaded with its words, masked like the
  rest, in the frame Claude Code writes it in, which names the session; words
  the tool wrote without that frame are put in it. That session may work in
  another repository, and everyone who can read this one can read what it
  sent. With `cxt config segments.peer_messages off` such a message is
  uploaded as a one-line stub that names the session instead. Changing the
  setting builds the conversations again, as a change of the masking policy
  does.
- For Codex, the context Codex writes on your side of the conversation is a
  notice of one line, never your prompt, and its text is not uploaded: the
  environment context (`<environment_context>`: the working folder, shell,
  date and network of this computer) and the instructions read from
  `AGENTS.md` files (`# AGENTS.md instructions for …`, `<user_instructions>`),
  the personal one in the Codex home included. The instructions a repository
  holds are already in it. The conversation view shows the line collapsed like
  any other notice. What you typed in the same message stays yours.
- What the `get_session` and `set_session_title` tools of a Claude Code cloud
  session answered is not in it, nor in the copy on this computer: it also
  holds that session's to-do list and other things that are no part of the
  conversation. `[answer about a cloud session, not uploaded]` stands in its
  place. An answer that an earlier cxt uploaded stays until
  `cxt segments push claude <session id>` sends the conversation anew.
- When a session starts another in the Claude desktop app, the new session's
  first message is written by the app: "Background (from the session that
  started this one)", the starting session's background and task, and a line
  naming a shared notes folder on this computer. Nothing of it is typed by
  you, so it is uploaded as a message from another Claude session, like the
  ones above: with its words, or as a one-line stub when
  `segments.peer_messages` is off. The notes folder line is never uploaded.
  The reminders Claude Code puts before it stay notices. Only a message of
  exactly that shape is read this way; one that merely quotes its lines stays
  yours.
- A part of the conversation is sealed where the bytes of its records, as the
  tool keeps them and with the messages queued before them, reach 4 MiB. A
  sealed part is one document and never changes while records are read the
  same way. What follows the last sealed part is one more document, which is
  built again while the session goes on. A session shorter than that is one
  document.
- When a release of cxt reads the same records into other events, as the one
  that began saying who wrote each message did, the next automatic run builds
  the conversation of every session it uploads once more, and uploads it
  again: the sessions recorded since automatic reading began here (see
  Automatic upload) whose records are still on this computer. Nearly every
  document changes then, since each part carries on from the one before it,
  so this is about one full upload of those conversations. Earlier sessions
  are built again only by a run you ask for, `cxt segments push`, which
  always builds everything. A session whose records are gone keeps the
  documents it has. The documents a rebuild replaces are deleted on the
  server, but the chunks they were stored in still count toward the
  workspace's storage use until chunks no document uses are removed: with
  the file store, run `cxtd repack` after the rebuild; with PostgreSQL, a
  background cleanup removes them where the operator has turned it on
  (`CXT_CHUNK_CLEANUP=delete`; it only reports otherwise).
- The records are read back from where the tool keeps them, converted to one
  format for both tools, and masked in three steps: the values listed
  in `.cxtsecrets`, then the local paths (see Local paths below), then the
  pattern scrub of the repository's `secrets.scrub` tier: known formats of keys
  and tokens, and the value after the name of a secret, as in `DB_PASSWORD=…` (see
  [Named secrets](https://github.com/wnsdy95/cxthub/blob/main/docs/SUSPECTED_SECRETS.md#named-secrets)).
  A fourth step, off unless `secrets.suspected` is `ask`, masks text that looks
  like a secret until you say what it is (see [`cxt secrets`](#cxt-secrets)).
  `.cxtsecrets` is read as UTF-8, with or without a byte order mark, or as UTF-16
  with one. A `.cxtsecrets` that exists but cannot be read (held
  by another program, a link, a folder, or text in another encoding) stops
  the conversation: the report is uploaded without it and says why, and the
  next run uploads it once the file can be read.
- Each document goes through the existing document path. The server says
  which chunks it lacks, only those are sent, and the server verifies the
  whole document. A session that did not change sends nothing.
- The report names the documents in order and, for every segment and for the
  uncommitted part, where it starts in the conversation and how many events
  it holds.
- A document's own header names the session, and no folder or branch. What
  the conversation itself says, including commands and their output, is
  uploaded as recorded, after masking.

Local paths. The tools write absolute paths into a conversation: Claude Code's
file tools name `/Users/<name>/code/repo/src/a.go`, and Claude Code adds paths
under the home folder of its own, as in "read the full transcript at:
<home>/.claude/projects/..." after a summary or "saved to
<home>/.claude/projects/.../tool-results/..." for a large output. The home
folder's name is often the person's own name, so before a conversation is
uploaded cxt writes:

- a path inside a checkout of the repository relative to that checkout's
  root: `src/a.go`, and `.` for the root itself. The checkouts are the main
  working tree and every worktree `git worktree list` names, and any folder
  under a checkout's `.claude/worktrees/<name>` (where Claude Code makes its
  worktrees), whether or not it is still there. The longest root is taken
  first, so a worktree's path is relative to the worktree. A root of one
  folder name outside the home folder (`/app`, `/workspace`, `C:\app`)
  holds nothing private and is common in code (`WORKDIR /app`), so it is
  left as written;
- any other path under the home folder as `~/...`, and the folder name Claude
  Code derives from a working folder (the name under `~/.claude/projects/`,
  the working folder with each separator written as a dash) as `<project>`. The home folders of other accounts, `/Users/<name>`,
  `/home/<name>` and `C:\Users\<name>` (also as Git Bash and WSL write it),
  are written `~` too, but not `/Users/Shared` or Windows' `Public`, `Default`
  and `All Users`;
- your own home folder where a tool writes it without the whole path: the
  derived folder name on its own, as `ls ~/.claude/projects` prints it;
  `Users/<name>/...` in an archive's list, also after `../`; inside an address
  (`%2FUsers%2F<name>`); and `/<name>/Library/...`, as the search command of
  Claude Code on a Mac names it.

Every spelling is covered: `/` and `\`, a `\\` as JSON writes it inside a
string, a drive letter in either case, `/c/...` and `/mnt/c/...`. A path is
taken only where it starts and where its last folder name ends, so
`/srv/repo2` keeps its name when the repository is `/srv/repo`, and
`app/home/page.tsx` stays a project path. Message text, tool inputs (every
string, `file_path`, `command` and `cwd` among them), tool outputs, summaries
and the tool's own memory are rewritten; locked reasoning and the bytes of an
image or a document are not. The result is the same every time for the same
records, the same checkouts and the same home, and rewriting it again changes
nothing. A worktree made outside `.claude/worktrees` and removed before its
conversation is uploaded is no longer a known root; its paths are then
written under `~`.

A repository whose `.cxtsecrets` lists the home folder with `secrets.redact`
`~` keeps working: such a path reaches this step as `~/code/repo/src/a.go`
and is written `src/a.go`, and nothing is replaced twice.

Only paths are rewritten. An account name outside a path, as in the owner
column of `ls -l`, a `whoami` or a Git author line, is uploaded as recorded;
list it in `.cxtsecrets` to hide it. `cxt config segments.hide_paths off`
uploads paths as the tools wrote them. Changing the setting builds the
conversations again, as a change of the masking policy does.

A session continued from the server (`cxt segments fork`) holds these paths
as they were uploaded: relative ones and `~/...`. The new session's working
folder is the folder the command runs in, so a relative path in it names the
same file of that checkout, and `~` names the home folder. The paths are
history only: the fork opens none of them, and a tool that takes only an
absolute path, such as Claude Code's `Read`, is given one by the model in the
new session as in any other.

A Codex thread's conversation is read from the thread history database its
records were listed from, one record per item of the thread:

- An item is converted by the shape Codex publishes for it in its app-server
  protocol: a message, a plan, reasoning (the text Codex kept of it), a command with
  its output, a file change, a tool call with its result, a web search.
- An item of a kind cxt has no rule for is not dropped and does not stop the
  upload. It is carried whole as one event named after its kind, so a Codex
  release that adds a kind of item loses nothing.
- The folder a command ran in, a process number and a path where Codex saved
  a file stay on this computer.

A session is uploaded as its report alone, and listed as without conversation,
when its records changed while they were read, when a document of it was not
taken by the server, or when a Codex thread's items could not be read (no `sqlite3`
program, or a database Codex laid out another way); each one says why. That is
not a failure of the command: the next run uploads it.

Token counts. Claude Code records, for each answer of the model, how many
tokens it wrote (output), read (input), wrote to the prompt cache and read
from it. cxt sends these four counts for each Claude Code session, so that
your profile can show how much work you did on each day:

- An answer is counted once. Claude Code writes one record for each part of
  an answer and repeats the answer's counts on each; cxt counts the answer at
  its first record, with the largest count any of its records carries. A
  record that names no answer, such as a total of a whole session written by
  cxt itself, and a notice Claude Code wrote itself (`<synthetic>`) are not
  counted. Only the session's own records count: a sub-agent's records are
  counted with the sub-agent's session, and a record copied from an earlier
  session that cxt reads in the same repository is counted with that one. A
  session with work in two repositories is sent with each of them, and the
  server counts each of its slots once, at the larger of the two counts.
- What is counted twice: cxt tells a copied record from the session's own
  only within one repository. When Claude Code resumes or forks a session
  under a new identifier and the new session goes on in another repository,
  the answers it copied from the earlier session are counted again with it
  there, and your profile counts them twice.
- The counts are summed in 15-minute slots of UTC time, so that the server can
  add them up by the day of any time zone. A slot is split again where a
  segment or a turn of the uncommitted part begins, and says the positions of
  the first and last record it counts: the server counts a slot for someone
  else only when the part of the session that holds it is open to them. No
  text, file name or model name is sent.
- They are sent after the report, with the server's hash of the report they
  were counted against, and the server takes them only while it holds that
  report. They replace what the server held for the session.
- Codex's token counts are not read yet; a Codex session sends none.
- Sending them never stops the upload, and nothing about them is counted as
  a refused report. When the server does not take a session's counts, the
  run says why once, under `usage` (`not_sent`), sends no more counts in that
  run and goes on with every report. What the next run does depends on the
  answer:
  - a server from before token counts has no such route and answers 404
    without an error code of its own: the next run tries again;
  - a server that answers 404 with its error code holds no report of the
    session any more, as when it was removed on the web: the run forgets what
    it sent of the session, and the next run asks which sessions were removed
    before it sends anything of it, and sends the counts of the others;
  - when the server holds another report of the session than the one the
    counts were counted against (409), the next run sends the report again
    and then the counts;
  - counts the server refuses as they are (400, 413 or 422) are counted under
    `refused`. An automatic run does not send them again until the session's
    records or its report change, and lists the session as `refused` on every
    run until then; a run a person asks for sends them again;
  - any other error, or no answer: the next run tries again.
- `cxt segments resend` sends no counts: the server keeps the ones it has.

With `--usage` only the token counts are sent, of the sessions whose report
the server already holds: no report, no conversation and no summary are
uploaded, and nothing is written on this computer. It is for the sessions an
earlier cxt uploaded without their counts: run it once after updating to
fill the days before. For each session the server is asked for its report,
and the counts are sent only when that report cuts the same records into the
same segments and turns as this computer's records do now; a session whose
report the server holds otherwise is listed (`other-report`), and
`cxt segments push` sends its report, conversation and counts together. A
session that has no report of yours on the server is listed
(`not-on-server`) and not uploaded. With a tool and a session identifier only
that session is sent. The command fails when the server does not take the
counts (a server from before them answers 404) or refuses a session's counts.
`--json` prints `version`, `stored`, `refused`, `not_on_server`,
`other_report`, `not_read` (sessions of a tool whose counts are not read yet),
`not_sent` with the reason when it stopped, `sessions` (each with `state`, and
`slots` and `output_tokens` when stored, or `reason`), `unread` and
`not_found`.

On the server a report belongs to the account that uploaded it. A pushed
commit is what opens it, part by part, to whoever may view the repository: its
members and viewers, and in a public repository also a visitor who is not
signed in:

- a segment, when one of its commits, or a cherry-picked or rebased copy of
  it, is on the remote;
- a spawned session as a whole, when the point of its parent that spawned it
  is open and your account uploaded the parent, as cxt uploads both.

The uncommitted part, the work after a session's last commit, does not open
when a branch it passed through is pushed: a branch name says nothing of what
the commit it moved to holds, and anyone's push of that name moves it. It
opens once its work is committed and that commit is pushed, as a segment, or
with the session as a whole when the session was spawned at an open point.
`cxt segments push` says below its list how many of the sessions on the server
have conversation that is not committed yet and that only you can read, a
session without any commit included. Not counted are a spawned session, a part
whose last record is under an hour or 14 days or more old, and a single turn
that ran no command. A session you archived is counted, as the run does not ask
the server which are. Until such a part is committed and pushed, a note at the
session's last commit, written on the web, can tell others what was decided
since.

Your teammates can read a part before it is pushed when you show it to them.
Where the server offers it, you turn that on for one repository, on the web:
"Show teammates what is not pushed yet". Nothing is shown until you do, and then
only what is said from that moment on. The CLI has no setting for it, because an
agent runs the CLI. The server answers an upload with whether you have it on
(`rest_shown`); then the command says so, and counts among the sessions only
you can read only those of which nothing can be shown.

Earlier servers opened a part up to the turns begun by the time the server saw
a branch move; what they opened that way is kept but no longer shown to anyone
but you, nor anything spawned at a point only that opened.

The server decides this from its own read of the Git hosting provider, never
from what a CLI says. What a push opened stays open: a forced push that removes
the commit, or cutting the session another way, takes nothing back, nor does a
later run that finds a sub-session spawned elsewhere in its parent, or cannot
read the parent. When a later run finds records before or between those it
reported, or no longer has some of them, what was opened stays open for the
same records at their new places. Where the server cannot tell from the report
which records those are, the part closes, and opens again at once if the report
names a commit for it that is on the remote. A sub-session whose place in its
parent the server cannot tell is closed until cxt sends it once more, which it
does in the same run or in the next automatic one.

Anyone but the uploader reads only the open parts, and is given the uploader's
public handle with them. Worktree names, the computer's host
name, the agent calls, and the author email of a commit stay with the
uploader. Only a member writes a note. The conversation is read through the session; the hash of the
document that holds it is shown to nobody else. That document is still an
ordinary repository document, so the server does not keep a member who learned
the hash some other way from reading it.

After a session's report is stored, cxt writes the session down at each commit
it made and stores that summary on the server: what was done in the segment
that ends at that commit. It is made by fixed rules, without asking a model,
from that segment's own conversation and, when cxt can read it, the tool's own
memory as it is when cxt runs. Of the segment, it keeps what the session was
asked and what it answered: the person's words, and in a sub-session its
parent's messages. Notices the tool wrote, sub-agents' reports and other
sessions' messages are not what the session was asked. An answer is the text
that closes a turn: a text the agent wrote before its next tool call is a note
on what comes next and is not kept, and neither is an answer to a notice after
which no file was written and no commit made. The last answer of the segment
is always kept. A conversation too long for a summary loses its oldest
messages first. A summary also holds what the person decided in the segment,
the last five choices made in Claude Code's question form (`key_facts`, never
an answer about a suspected secret), and what the session's own list still had
to do at the commit, at most twenty tasks of Claude Code's or Codex's list
(`open_tasks`). A summary the tool wrote when it compacted the conversation
(Claude Code's compaction summary, or the context Codex keeps after a
compaction) is never read into a commit's summary: it tells of the work before
the compaction, which may be days and commits earlier. Claude Code writes it
into the conversation, so it is uploaded with it. Codex keeps it in the
session's file where it asks the model for it itself, as with a provider other
than OpenAI, and cxt uploads it at its place in the conversation; what OpenAI's
service compacts is encrypted and cannot be read. The server gives the newest
one of a session beside the summaries, to the uploader always and to anyone
else once everything it tells of is pushed. A segment in which nothing was
said, such as one whose commit was made right after another, has no summary.
The home folder of the computer that writes a summary is written `~`, and the
folder names tools derive from a working folder `<project>`. A session that
made no commit has no summary. A summary is read like the segment that ends at its commit: by the
uploader always, by anyone else once the commit is pushed. `summaries` in the
result counts what this run stored, and a session says in `summary_reason` why
one was not; the next run tries it again. The collector writes a commit's
summary once, also that of a commit made by hand after the session was
uploaded, and again when the commit's segment has grown since: a commit wakes
the collector while its turn still runs, and the answer that closes the turn
comes later. `cxt segments push` writes every one again.

The server lists the summaries along a branch, the summary of the newest commit
first (`GET /repos/{id}/anchored-memory?branch=`). The caller names the newest
commits of the branch as its own folder has it (`local=`), and they are looked
at first, so that what a member committed and did not push, or pushed a moment
ago, is found. The server then walks back through the commits it read from
GitHub, from the newest of the named commits it has seen there, so the
summaries of the branch itself come first and those of the branch it was made
from after them, and a folder behind its remote branch is not given work it
does not have. When it has seen none of them, a branch GitHub holds is walked
from its newest commit. A branch GitHub does not hold is walked from the
newest of the named commits GitHub has (`base`), so another branch's newer
work never enters; when GitHub has none of them, only the named commits are
looked at. A caller that names no commit, such as the MCP tools, is answered
along the default branch for a branch GitHub does not hold. A commit a pull
request was merged as, also by a squash, stands for that pull request's
commits, and a rebased or cherry-picked commit is found where its copy stands:
each summary says the commit of the walk it stands at (`at`) and the pull
request it was reached through (`pull`). Any other commit that is on no branch
of GitHub is not on the walk.

The commit list of the Sessions tab treats a commit a pull request was merged
as the same way: after the segments that end at the commit itself, if any, it
counts the other sessions of the pull request's other commits, each session
once, and names the pull request they came through ("2 sessions via #604").
Opening the commit lists the pull request's commits, each with its segments.
A commit without any session says where it was pushed from, when the server
saw that push: each commit of the list names the newest commit of the push it
came with (`head`).

The Sessions tab searches all of this at once: pull request titles, branch
names, commit subjects and the beginning of commit numbers, the conversations
and the notes. Each result says which of these it is. A reader is answered
only from what that reader may read, so a part that is not pushed is found by
its uploader alone, or also by the teammates it is shown to. When nothing has
the query as one phrase, the search looks for its words separately and says so
above the results.

Two commits can be compared in the Sessions tab. One commit is set as the
base; every commit opened from the list afterwards shows what lies between the
two, as `git log base..commit` lists it: the commits the opened one descends
from and the base does not, newest first, each with the segments that explain
it. Only commits the server read from GitHub can be compared.

A session can be archived, by the member it belongs to or by a maintainer of
the repository. An archived session is left out of a commit's segments, of the
search and of the summaries, also those a session is given along a branch, for
every reader including its uploader. It is listed under "Archived sessions"
and is opened from there under the usual rule; nothing of it is removed, and a
report cxt uploads again leaves it archived. Restoring it brings it back
everywhere.

Uploading again replaces the session's report as a whole; a report with the
same content changes nothing. Reports do not advance the repository revision.
When the new report leaves out records the stored one held, the server keeps
the stored one, with its conversation, where only an operator can read it,
with no time limit unless a manager of the repository sets a retention period
in its settings (see "Recovering a replaced session report" in
[DATABASE_MIGRATIONS.md](https://github.com/wnsdy95/cxthub/blob/main/docs/DATABASE_MIGRATIONS.md#recovering-a-replaced-session-report)).

Branch IDs. Before the sessions, every branch of the repository that has no ID
gets a random one, stored by Git with the branch itself:

```text
branch.<name>.cxtBranchId            the ID (32 hexadecimal characters)
branch.<name>.cxtBranchIdIssuedFor   the name the ID was issued for
```

- Git keeps these settings with the branch: a rename moves them, deleting the
  branch drops them, a branch made again under the same name starts without an
  ID, and every worktree of the repository sees the same value. The ID only
  tells two uses of one name apart. It proves nothing about when or how the
  branch was made.
- `git branch -c` copies the settings. When two branches hold one ID, every
  holder whose name is not the name the ID was issued for gets a new ID. A
  branch that was renamed keeps the old issued-for name, so if it is copied
  later, both the branch and its copy get a new ID.
- The IDs of branches that Git's own records show on `origin` are then
  registered with the server: a branch whose configured upstream is on
  `origin`, or else one with a remote-tracking branch of `origin` under the
  same name. A branch that was never pushed is not reported. On the server a
  name alive on the remote has one lifetime, and a registration joins it, or
  opens one when none is alive.
- Neither step stops the upload. If Git refuses the write or the server does
  not take the report, the output says so and the next run tries again.

With a tool and a session identifier only that session is uploaded, by the
same rules: everything is read again and the report, the conversation and the
summaries of that one session are sent. A session the tools' records on this
computer do not hold makes the command fail and is named under `not_found`.

Records the server holds and this computer no longer has. A report replaces
the session's report on the server as a whole, so a report built from files
that lost records would drop those records from the server. That happens when
a tool rewrites a session's file: Claude Code can begin a session's file anew
when it compacts and continues the conversation, and the records before that
point are then nowhere on this computer. So before anything of a session is
sent, its conversation or its report, every run compares the report the
server holds of the session with the records it read:

- A record is known by its identifier, which the tool writes once: Claude
  Code's record `uuid`, Codex's turn and item. Each range of the stored report
  (each segment and the uncommitted part) names its first and last record and
  how many records lie between them. The session's records are read in the
  order of its files: its own and the copies its files hold of records that
  belong to another session (a tool keeps copies of a record in the files of
  several sessions, as a fork's or a resumed session's file holds the earlier
  conversation, and it belongs to the one that started first). A copy counts
  only when the session it belongs to is stored in the same run: one the run
  is for and, for the automatic upload, within its scope, whose upload in the
  run, which comes before, ended `stored` or `unchanged` with its
  conversation. One that was held back, refused, kept or removed from the
  server does not hold the records there, nor does one stored without its
  conversation (its records changed while they were read, a document was
  refused, or they could not be read): the server takes such a report when it
  holds no conversation of the session, as for its first report, and the
  records would be in no conversation there. The one
  exception is a withheld record (see below) that its session took back from
  the report the server holds of it, as the run read it: whatever becomes of
  that session's upload, also when it comes later in the run, a report of it
  holds the record once the run is done, the one it is stored with or the one
  the server keeps. The automatic upload takes a session whose report is the one it last
  sent as `unchanged` without asking the server; when copies of its records
  decide whether another session may be sent, it asks whether the server
  still holds that report (a push or another computer may have sent another
  since, or a removal taken back left none) and counts them only if it does.
  If it does not, the other session waits for one run, and the next run sends
  the skipped one. The range is held when both
  of its records are read and counted, with at least as many counted records
  between them; a copy counted between them never stands in for an end that
  is not counted, nor for a withheld record (see below) between them that is
  not counted, unless the report the server holds is the one this computer
  last sent and left that record out (see `left_out` below).
  Cutting the same records again by other linking rules, reading them through
  another cache, a session that went on, records added between them by
  another file of the same session (a session that went on from another
  working folder is read from both files together), summaries, and records
  that moved to another session sent with it all keep every range held.
- The records of a session removed from the server are withheld, whoever
  started first: every record it owns, and every record the last report this
  computer sent of it (the copy under `.cxt/sessions`) holds as far as it can
  be told, so also after its file was begun anew or deleted. In the removed
  session's own files those are the records within that report's ranges; in
  another session's files, the ends of its ranges and the ranges read whole
  (as below). Of a range that another session's files hold only in part, as
  a fork of part of it, that session's records within the range's time are
  taken, its own too, when they hold an end of the range; when they hold
  neither end, as a session made from the middle of a file begun anew, only
  the records whose time is that of an event of the conversation kept with
  that report (a copy keeps its record's time), or every record in that time
  when no conversation is kept with it. A converted Codex thread's records
  (`rollout-2/item-1`) are not told by their time, which can be that of a fork.
  Where an end of the range is such a record and the session holds one with
  that name, its converted records from there on, on the range's side, are
  taken: no more than the range and what the report left out had records. Turns
  after the conversion have names of their own: those its own last report left
  out, though it went on after them, stay out too. Only
  when this computer does not know that report is every record of the removed
  session's files withheld: no copy is kept here, or the copy is not the
  report the server held when this computer last learned what it held, as when
  another computer or clone sent the session since and a run here compared it.
  So removing a session that resumed or forked another takes nothing of the
  other's own records, also those not sent yet. A withheld record goes into
  another session's report only when the report the server holds of that other
  session holds it already, with its conversation: it is an end of one of its
  ranges, or lies in a range whose two ends are read with exactly as many
  records between them as it counts. A report this computer sent names in its
  log line (`left_out`) the records between the ends of its ranges that it
  left out: copies of other sessions' records and withheld ones. While the
  server holds that report, those are never taken for records it holds, and
  the others between the ends are counted; of any other report, every record
  read between the ends is counted, since nothing tells which of them it held,
  and a range that does not fit names only its ends. A report the server took
  without its conversation holds none of what its ranges name, and nothing is
  taken back from it: the session is held back, naming the removed session,
  except that it goes on without the withheld records of a converted Codex
  thread, whose names say nothing of whose they are. That is
  the history of a session a fork took over before the fork was removed: it
  stays in the original's report, nothing of it leaves the server, and the
  original is not held back. A converted thread is held back too when a range
  counts more records than are known to be its own and others there have the
  names of another converted thread's, since any of them may be one it holds.
  Allow the removed session the output names again, or give up the records with
  `--drop-missing`. Any other withheld record stays in no report and no
  conversation, so a fork or a resumed session goes on being sent without the
  records it copied from a session that was removed, also when it started
  first. To tell, the run asks which sessions are removed before it compares
  any session it may send, and reads the report the server holds of each
  session that holds withheld records (once; the comparison below uses the
  same read), except that the automatic upload does not read it while the
  session's records are the ones it last sent the session with, with or
  without the withheld ones. What is not known on this computer cannot be
  withheld: a removed session uploaded only from another computer or clone,
  whose file is not here either, is not looked for in the other sessions.
- A range with only one of its records read keeps what is counted from that
  record up to the nearest record of a later range that is read (or, for its
  last record, from the nearest record of an earlier range), and lacks what
  that falls short of its size and at least the record that is gone; a range
  with neither keeps none of its records. A record that is only in another
  session's file is not read: when a session's file is begun anew and the
  beginning of a range survives only as copies in a fork's file, nothing tells
  which of the fork's records were the range's, so the range is not held.
- A session whose stored report holds records the report built now leaves
  out is `protected`: nothing of it is sent, the server keeps its report and
  its conversation, and the run goes on with the other sessions. It is no
  failure. The output says, on one line per session, how many records and
  from when to when, and why where it is known: records in none of the
  session's files on this computer; records of a file of the session that
  worked only in a folder that is no longer one of the repository's worktrees
  and where no folder is now (Claude Code begins a new file when a session
  goes on from another working folder, and a file whose folder was a linked
  worktree since removed is read on its own), with `git worktree add <folder>`
  to put it back; records of such a file whose folder is there, as the home
  folder a session began in before it went into the repository, with no way
  back but `--drop-missing`; or records that now belong to a session the run
  does not send, one it sent and the server did not store (held back, kept,
  or refused for a reason the next upload puts right), one whose report the
  server refused for a reason another upload meets again (as a report too
  large), or one removed from the server (allowing that one again with
  `cxt segments allow` keeps them on the server, and uploads it again). A way
  back is named only when it brings back every record lacking. The session's log gets a
  line with the same, and `cxt segments doctor` reports it (`not-replaced`).
  A later run that finds the session as it last sent it, as once the worktree
  is back, logs that, and the doctor no longer reports it.
- The server's report is read
  (`GET /repos/{repoID}/anchored-sessions/{provider}/{sessionID}`) and
  decides, a few kilobytes for each session a run is about to send. A run that
  compares more than eight sessions, as a push of every session, reads the
  list of the caller's reports once instead
  (`GET /repos/{repoID}/anchored-sessions`, which names every session of the
  repository the caller may read) for the rest: a session it does not name
  has no report there, and the copy under `.cxt/sessions` stands for the
  server's report when the log says it is the report the server last took
  from this computer and its listed hash is the one the server answered for
  the copy. The report is still read when there is no such copy, as in a
  fresh clone, after `.cxt` was deleted or when a copy could not be written;
  and when the server holds another report, uploaded from another computer
  or clone or changed on the server since. The automatic upload does not read
  the report of a session it held back again while the records it reads, and
  which of them are kept, stay what they were then: nothing it could send is
  new. A session the server holds no report of, also one removed and allowed
  again, is sent as usual. A server that answers anything else, or cannot be
  reached, stops the run before anything more is sent, and the next run tries
  again.
- The automatic upload never replaces such a report, and neither does a push
  of every session. `--drop-missing`, given with a tool and a session
  identifier, replaces it all the same: the report and conversation read now
  are sent, the records this computer lacks are no longer on the server, and
  the output and the log line say how many and from when to when. If the
  tool's files can be put back instead, the next run sends the session as
  usual.

Every session is listed with what happened to it: `stored`, `unchanged`,
`refused`, `removed`, `kept` or `protected` (see above). A session that was
removed from the server (see `cxt segments remove`) is `removed`: nothing of it is read back or sent, the
reason says who removed it and what brings it back, and it is no failure. A
session is `kept` when this run could not upload its conversation (its records
changed while they were read, a document was refused, or the records could not
be read) and the server already holds a report of it with its conversation:
the server keeps that earlier report and conversation rather than take a
report without it, the output says why the conversation could not go up, and
it is no failure; the next run reads the conversation again and sends both. A
run that is about to send something first asks the server, once, which of your
sessions are removed.

A report is refused when another account already reported the same
session identifier, when the tool's identifier cannot be used as a key, or when
the server finds the report too large or not well formed. When the server
answers that the report names a part of the conversation it no longer holds
(`content_not_held`), the collector forgets the parts it sealed for that
session, and the next run uploads the whole conversation again. Any other
refusal (`409` another account or removed, `413` too large, `422` over a
limit or not well formed) is one another upload meets again until a person
acts, and the server holds the conversation documents that went up before it
with no report naming them. The session's log under `.cxt/sessions` keeps the
server's code for it and the cxt version that met it, and the collector then
uploads nothing of that session, neither its conversation nor its report, so
that each new turn does not leave more such documents: it lists the session as
`refused` (and counts it in `paused`), with the reason and what uploads it
again. It tries once more on its own 7 days after the refusal or after cxt is
updated; `cxt push` and `cxt segments push`, run by a person, always try, and a
refusal they meet starts the 7 days again. `cxt segments doctor` says the same
(`not-on-server` or `upload-paused`). The other sessions
are still uploaded, and the command then exits with a failure so that the gap
is noticed. A caller the server does not accept, such as a missing login or no
member access, stops the run at the first request.

A firewall in front of a server can refuse a request for its text: the title of
a commit or the summary of a session may hold an example that looks like an
attack. cxt then sends the request once more, compressed, which such a firewall
does not read as text. When a session's report is refused that way too, the
session is `refused` with `refused before it reached CXTHub` as the reason. The
collector tries it again after an hour, or after cxt is updated, and a push by a
person at once. A conversation or a summary refused that way is sent by the next
run, and the report goes up without it. In each case the other sessions are
still uploaded. A command that ends that way reports `refused_on_the_way` in its
`--json` error, not `permission_denied`.

Records that could not be
read are listed again here, because no report covers them, and so is the number
of agent calls recorded by a session outside this repository, which are
uploaded with no session.

`--json` prints one JSON object with `version`, `stored`, `unchanged`,
`refused`, `paused` (the refused sessions an automatic run held back after an earlier refusal), `removed`, `kept` and `protected` (when not zero),
`content_not_uploaded` (the reports that went up without their conversation; kept and refused sessions
are not counted), `after_last_commit` (the sessions on the server with
conversation that waits to be committed and only you can read, when not zero),
`rest_shown` (true when you show teammates what is not pushed yet), `sessions`, `unread`,
`agent_calls_without_sender` and `branches` (`with_id`, `assigned`,
`on_origin`, `registered`, and `not_assigned` or `not_registered` with the
reason when a step did not happen), `local_records` and `usage` (`stored`,
`unchanged`, `refused`, and `not_sent` with the reason when the run stopped
sending token counts). Each session carries `content` (`stored`, `none` or
`not-uploaded`) and, for the last, `content_reason`, and `usage` (`stored`,
`unchanged`, `refused`, `not-on-server` or `not-sent`) when its token counts
were to be sent. A `protected` session, and one `--drop-missing` replaced,
carries `lacking`: `records`, `from` and `to`, the times of the first and the
last range those records lie in, and, when the session's files still hold some
of them, `held` with `folders` (the folders, no longer the repository's and
where no folder is now, of the files that hold them), `elsewhere` (some are in
a file of the session whose folder is there and not in the repository),
`sessions` (the sessions they now belong to, which the run does not send),
`unstored` (the sessions they now belong to, which the run sent and the server
did not store, or stored without its conversation, for a reason the next
upload or the session's own fix puts right, or which the automatic upload took
as unchanged while the server no longer holds the report it last sent of
them), `refused` (the sessions they now belong to, whose report the server
refused for a reason another upload meets again) and `removed` (the sessions
they now belong to, which were removed from the server). A `stored` or
`unchanged` line may carry `left_out`: the records between the ends of the
report's ranges that the report leaves out, copies of other sessions' records
and records of removed sessions.

Every run reads all records again and rebuilds every session's document to
know its identity, which can take a while on a computer with many long
sessions, even when the server then needs nothing sent.

Copies on this computer. Where cxt is set up in the repository, every upload
keeps what it sent for a session in the repository's `.cxt` folder, which Git
ignores:

```text
.cxt/sessions/<tool>/<session id>/report.json                      the report as it was last sent and taken
.cxt/sessions/<tool>/<session id>/conversation/<document>.json.gz  each document of the conversation that report names
.cxt/sessions/<tool>/<session id>/log.jsonl                        one line per run that sent something or failed
```

- They are a record, kept so that the server and this computer can be compared
  when they do not agree, and so that what was sent can be sent again after
  the tool removed its own files. No upload is computed from them: every run
  still reads the tools' records and Git.
- A conversation is uploaded in parts, one document each, and the copy is
  those documents, each named by the hash the report names it by. They are the
  masked documents that were uploaded, not the tool's file. A session that
  goes on gets a file for what was added and another one for its last part;
  the files of the parts before stay as they are, and a file of a document the
  kept report no longer names is removed. Together the copies take about as
  much disk as the conversations uploaded from this computer, compressed.
- A log line says when the run was, whether a person asked for it or the
  collector ran, what the server did with the report (`stored` with its
  revision, `unchanged`, `refused` with the reason, `kept`: not replaced,
  because the server kept the earlier report and its conversation, or
  `protected`: not replaced, because the server's report, at the revision
  named, holds the records `lacking` counts and this computer no longer has
  them), how many documents the
  report names for the conversation (`parts`) and which is the last of them
  (`doc`), how many summaries were stored, and why something was not. A run in which nothing was sent and nothing failed leaves
  no line, and a failure that repeats is logged once.
- The files are readable by you alone. The documents are written before the
  report that names them, and the files of documents the report no longer
  names are removed only after it, so a copy that cannot be written, as on a
  full disk, stays the copy kept before, whole. A copy that cannot be written,
  or that lacks a document its report names, does not stop the upload: the
  result says so under `local_records` (`kept`, `not_kept`), and the run is
  still logged, with what the server answered and, in `copy_reason`, why the
  copy is not what was sent. The next run that reads that session's
  conversation builds all of it and writes the copy whole; `cxt segments push`
  does that at once. In a repository where cxt is not set up, nothing is kept.

### `cxt segments log`

```text
cxt segments log [--json]
cxt segments log claude|codex <session id> [--json]
```

Shows what `.cxt/sessions` keeps, from this computer alone: every session with
what its copies hold and its last log line, or one session with its whole log.
It reads only and needs no server. `--json` prints one object with `version`
and `sessions`; each session carries `report_kept`, `conversation_kept`
(true when every document the report names is kept), `segments`, `records`,
`parts`, `doc` (the last of the documents), `events`, `report_hash`, `lines`
and `log`, and `root_parts` when the report copy names documents in the
earlier manifest-root format: how many, each document once.
`report_hash` is the fingerprint of the report copy; the last `stored` or
`unchanged` line of the log carries the same value when the copy is the report
the server last took.

### `cxt segments remove` and `cxt segments allow`

```text
cxt segments remove claude|codex <session id> --yes [--json]
cxt segments allow claude|codex <session id> [--json]
```

`remove` takes a session off the server for every reader: its report with its
commit links, its summaries and the ranges that were open, and its conversation
document when no other report uses it. The sessions it spawned, as far as they
are yours, are removed with it, and each one is listed in the result. The
member the session belongs to may remove it, and so may a maintainer of the
repository.

- Without `--yes` nothing is removed and the command fails, saying what it
  would do. That is deliberate: removing is not something to try.
- Nothing on this computer is removed. The tool's records and the copies under
  `.cxt/sessions` stay, and the session's log gets a line.
- The server remembers the removal. No upload sends the session again, neither
  `cxt segments push` nor the collector, and the server refuses its report
  from anyone, until it is allowed again. Its records are not sent under
  another session either, as the copies a fork or a resumed session's file
  holds of them, except those the report the server holds of that other
  session holds already (see `cxt segments push`). Archiving, by contrast,
  only hides a session from lists; an archived session is still opened by
  its address.
- Manual notes are not removed.
- On the server the conversation can no longer be read through any route. The
  pieces it was stored in stay in the server's storage until the operator
  removes pieces no document uses: with the file store that is `cxtd repack`,
  and with PostgreSQL a background cleanup, which removes them only where the
  operator has set `CXT_CHUNK_CLEANUP=delete` and otherwise reports them.

`allow` takes back the removal of one session and uploads it again at once,
from the tool's records. A session that was removed together with the one that
spawned it has a removal of its own and is allowed by its own name. When the
tool no longer holds the session's records, the session is allowed but not
uploaded, and the command fails saying so.

### `cxt segments doctor`

```text
cxt segments doctor [--json]
```

Finds what does not fit between the sessions the tools recorded on this
computer, what cxt keeps here and what the server holds, and gives for each
thing the command that puts it right. It is made for the coding agent to run
when something looks wrong: every finding has a code that does not change, a
sentence that says what is so, why it matters, and, when something can be done,
the exact command.

It reads everything again at that moment: the tools' records and Git, the
collector's memory, the copies under `.cxt/sessions`, and, when a server is
configured, the server. Nothing is taken from a hook having run, and nothing
is changed anywhere. A finding does not make the command fail; a server that
cannot be read is itself a finding, and what this computer alone shows is still
said. `checked` lists what was looked at, so that no finding means something.

| Code | What it says | The command it gives |
| --- | --- | --- |
| `not-set-up`, `not-connected` | cxt is not set up here, or no server is configured | `cxt setup` |
| `collector-off` | automatic upload is turned off | `cxt config segments.auto on` |
| `collector-never-ran` | the collector has not run here yet | `cxt segments push` |
| `collector-failing` | its last run failed, with the error, and since when every run has | `cxt login` for a missing login, else `cxt segments push` |
| `collector-behind` | sessions have records newer than its last run, more than 10 minutes old | `cxt segments push` |
| `unread-records` | records exist that were not read, with the reason | install `sqlite3` (on Windows `winget install SQLite.SQLite`), or update cxt, when that is the reason |
| `hooks-in-worktree` | the Git hooks run from a folder the worktree tracks (core.hooksPath), so Git checks the scripts out like any file, with CRLF under `core.autocrlf=true`; a problem when cxt's scripts there hold CRLF now (Windows) | `cxt setup` to write them again with LF, and `<folder>/* text eol=lf` in .gitattributes or a hooks folder outside the worktree |
| `hooks-crlf` | cxt's hook scripts hold CRLF line endings, which stops every push (Windows) | `cxt setup` |
| `onedrive-folder` | the repository is in a OneDrive folder, which is not supported yet (Windows) | clone it into a folder OneDrive does not sync |
| `wsl-shared-clone` | the clone is in a folder both Windows and WSL open, and cxt on each side does not see the other's locks (something to know) | use it from one side, or keep a clone on each |
| `weak-link` | a commit is linked to a session by the fallback rule, not by a printed commit number | none: it is something to check |
| `held-work-link` | a commit no session made is linked to a session because it changed every file that session wrote since its last commit | none: it is something to check |
| `not-on-server` | a session of this computer is not on the server, and the refusal when the server refused its last upload from here; while the collector uploads nothing of it after that refusal, until when | `cxt segments push <tool> <session>` once the cause is fixed while the collector holds it; none when the refusal is one another upload meets again and the hold is over |
| `upload-paused` | the server keeps an earlier report of a session and refused the last upload from here for a reason another upload meets again, or a firewall on the way refused it, so the collector uploads nothing of it until a date or a newer cxt | `cxt segments push <tool> <session>` once the cause (the session's owner, its size, the server's limit) is fixed |
| `server-behind` | the server holds fewer records of a session than this computer | `cxt segments push <tool> <session>` |
| `conversation-not-uploaded` | the last upload of a session from this computer could not send its conversation, and why, as the log under `.cxt/sessions` says: the report went up without it, or the server kept its earlier report and conversation; such a session is not said `server-behind` or `summary-missing` besides | `cxt segments push <tool> <session>` once what stops it is put right |
| `not-replaced` | the server's report of a session holds records the report built now leaves out, how many, from when to when and why, so no upload replaces it; for records that belong to a session the server did not take, what the log here last says of that session | `git worktree add <folder>` when a file of the session that worked in a removed worktree holds them all, `cxt segments push` when they belong to a session the run did not send, none when they belong to a session the server did not store for a reason the next upload or that session's own fix puts right (put that session right first), otherwise `cxt segments push <tool> <session> --drop-missing`, only to give those records up: so too when they belong to a session the server refused for a reason another upload meets again, or one removed from the server (allowing that one again also keeps them, and uploads it) |
| `server-differs` | the report on the server is not the one this computer last sent | `cxt segments push <tool> <session>` |
| `converted-on-server` | the server converted conversations this computer sent in the earlier manifest-root format (something to know) | `cxt segments push` |
| `push-not-seen` | a commit is on origin here, but the server has not seen it on GitHub | `cxt segments refresh` |
| `push-not-read-yet` | a commit came onto origin here less than 2 minutes ago, as Git's records of origin's branches say by this computer's clock, and the server has not read it from GitHub yet (something to know) | none: the doctor run again in a minute says whether it has |
| `github-not-connected` | the server has a GitHub App and this repository is not connected to it | none: a maintainer of the repository opens the page the finding names |
| `summary-missing` | a session has no summary at one of its commits | `cxt segments push <tool> <session>` |
| `removed` | a session was removed from the server | `cxt segments allow <tool> <session>` |
| `archived` | a session is archived on the server | `cxt segments unarchive <tool> <session>` |
| `no-copy` | sessions on the server have no copy under `.cxt/sessions` | `cxt segments push` |
| `records-gone` | the tool no longer holds the records of sessions uploaded from here (a session the server says was removed is reported as `removed` instead, even after its folder moved) | none: the copies are what is left |
| `only-in-copy` | a session is neither on the server nor among the tool's records | `cxt segments resend <tool> <session>` |
| `server-not-read` | the server could not be read, with the error | `cxt login` for a missing login |
| `cxt-update-available` | a newer cxt release is out than this computer runs, and why it is not installed yet | `cxt update` |
| `cxt-update-failing` | a newer release is out and this cxt cannot install it: it cannot replace its file, or the release on GitHub is not signed by a cxt release key or did not pass cxt's checks (also while automatic updates are off or not answered yet); it put the previous program back after crashes, or it could not; the version it installed crashed while automatic updates are off; no update check has completed for a week; or it cannot write or lock files in `~/.cxt` or `~/.cxt/update` (a full disk, a read-only home folder, a network file system without file locks) | the install command pinned to the verified release, `cxt update --check`, `cxt update --undo`, `cxt update`, or what makes `~/.cxt` writable or its file locks work |
| `cxt-update-sandboxed` | this process cannot write `~/.cxt`, as in a coding agent's sandbox, while cxt saved its update state there in the last two days, and when, and whether it cannot replace the cxt program there either (something to know) | none: the commands you run where cxt can write keep its answer and its checks |
| `cxt-update-switch` | `/etc/cxt/update.json` is ignored (root does not own it, or it is no regular file) or counts as off without saying `{"auto":"off"}` | make it a root-owned file that says `{"auto":"off"}` or `{"auto":"on"}` |
| `cxt-several-binaries` | the running cxt, the collector's last run and the Git hook scripts name different cxt files | remove the cxt you do not use, then `cxt hooks install` |
| `claude-user-hooks-missing` | `~/.claude` exists and `~/.claude/settings.json` has no cxt hook for some events, or cannot be read, so a Claude Code session started in a folder above a repository uploads only at Git hooks | `cxt setup`, after making the file plain JSON when it is not |
| `codex-hooks-missing` | `~/.codex` exists and `~/.codex/hooks.json` has no cxt hook for some events, or cannot be read | `cxt setup`, after making the file plain JSON when it is not |
| `codex-hooks-not-run` | in the two weeks after setup added them, Codex has not run cxt's hooks in a set-up repository, as while they wait for approval (something to know) | run `codex`, open `/hooks` and approve the cxt entries |
| `repository-not-listed` | the set-up repository is not in `~/.cxt/repositories.json` with the origin it is connected to, so Codex's hooks and the user-level ones leave it alone, as for a repository an earlier cxt set up | `cxt setup` |
| `agent-hooks-off` | `cxt hooks uninstall --user` took the hooks in the home folder out, and setup leaves them out (something to know) | `cxt hooks install --user` |
| `cxt-rosetta` | this is the Intel build running under Rosetta; its next update installs the Apple silicon build | `cxt update` |

More than ten sessions that are not on the server, more than ten whose
report on the server is not the one this computer last sent, or more than ten
whose last upload could not send the conversation, are counted in one finding
whose command is `cxt segments push`, not listed one by one; in
`--json` such a finding names each session in `sessions`.

`converted-on-server` is one finding for every session whose report the server
changed only by converting its conversation. An earlier cxt, in a clone where
`cxt config capture.identity cxt-manifest-sha256-v1` was set, sent
conversations in the manifest-root format, and the server converted them into
the format it reads (`cxt-admin convert-root-docs`). The conversations are the
same, and the web, the search and MCP read them; only the copies under
`.cxt/sessions` and their logs still name the documents as they were sent. It
is therefore something to know, not a problem, and `cxt segments resend` of
such a copy still works. The diagnosis tells it from the server's revision,
without reading or hashing anything: the copy names k manifest-root documents,
and the server's revision is the one it answered when the report was last sent
from here, plus k, because the server converts each document in a write of its
own. A session that was also uploaded again since, from anywhere, has one
revision more and is `server-differs`. One `cxt segments push`, never one per
session, brings the copies and the logs in line: the server finds each report
unchanged, or stores it at the next revision when something else in it changed
since, such as the computer's name. Look at `not-on-server` before: a
`cxt segments push` without a session also uploads the sessions that are not on
the server. The automatic upload brings in line only the sessions it uploads by
itself, those recorded since automatic reading began here; the others wait for
that push.

Summaries are asked about for the newest twenty commits of this computer's
sessions, one request each. Whether a commit is on origin is read from this
clone's remote-tracking branches, without asking the remote.

What it cannot find: a conversation linked to the wrong commit is not
detectable from records; `weak-link` and `held-work-link` only name the links
made by the weaker rules. Nothing re-links a commit by hand.

### `cxt segments refresh`, `archive`, `unarchive` and `resend`

```text
cxt segments refresh
cxt segments archive claude|codex <session id>
cxt segments unarchive claude|codex <session id>
cxt segments resend claude|codex <session id> [--json]
cxt segments resend claude|codex <session id> --drop-missing [--json]
```

- `refresh` asks the server to read the repository from GitHub again soon. A
  part of a session opens to teammates when the server sees its commit there.
  The collector asks the same by itself after a push, so this command is for a
  push made where cxt does not run.
- `archive` and `unarchive` do what the Sessions tab does: an archived session
  is left out of commits, the search and the summaries for every reader, and
  nothing of it is removed.
- `resend` sends again what was last sent for a session, from the copy under
  `.cxt/sessions`: the conversation document and the report as they were, and
  the summaries written anew from that conversation. It is for a session whose
  records the tool no longer holds and that the server lost; nothing is read
  from the tool. The report the server holds of the session is read first
  (`GET /repos/{repoID}/anchored-sessions/{provider}/{sessionID}`): a server
  that holds none lost the session, and the copy is sent. A report there that
  names records the copy does not have, by the same comparison `cxt segments
  push` makes with the copy's ranges standing for the records, as a report
  another computer or clone uploaded since, is not replaced: the session is
  `protected`, nothing is sent, the output and the log say how many records
  and from when to when, and it is no failure. `--drop-missing` sends the copy
  all the same, and those records are then no longer on the server. Nor is a
  copy sent that holds records of another session removed from the server,
  unless the server holds that very copy: the records the last report this
  computer sent of that session names, by the ends of its ranges and the times
  of the events of its conversation, or the records of its files when no such
  report is kept here. The session is then `protected` too, the output names
  the removed session, and `cxt segments allow` of that session is the way to
  send the copy; `--drop-missing` does not change it. When the server no longer
  knows where in the session another one was spawned, the output names that one:
  others cannot read it until its report is sent once more, by
  `cxt segments resend` of it or the next `cxt push`. With `--json` these
  sessions are in `send_again`. A server that cannot be read stops the command
  before anything is sent. A copy of the conversation that is not the document
  its report names is not sent, and neither is a session that is removed. A
  copy whose report names documents in the earlier manifest-root format is
  sent in the format the server reads, as every upload sends it now, when each
  such document of the copy is exactly the one its report names; the report
  then names the documents that were sent, as the server's conversion did, and
  the copy and the log are kept as an upload keeps them. A copy that cannot be
  written then stays the one it was, which is sent again the same way: the
  command says why and fails, the log says what the server holds, and `cxt
  segments resend` again writes the copy once it can be written. A run
  cancelled while the summaries are written still keeps the copy and the log
  of the report the server took.

### `cxt segments fork`

```text
cxt segments fork --at <commit> --branch <name> [--json]
cxt segments fork claude|codex <session id> [--at <commit>] [--to claude|codex] [--branch <name>] [--json]
```

Starts new work from a commit, in one of two ways or in both at once.

**A Git branch only.** Without a session, the branch `<name>` is made at the
commit and nothing else happens: no folder is switched to it, and no upstream
is set. A session started on that branch is told what its newest commits did,
like a session on any branch, so the work that led to the commit is known to
it without the conversation being copied. The commit is named by its
number, an abbreviation of it or any revision this clone holds.

**A continued conversation.** With a session, its conversation is read from the
server and written as a new session of a tool in this folder; the command
prints what starts it (`claude --resume …` or `codex resume …`).

- With `--at`, the new session holds the conversation up to the end of the
  segment that ends at that commit. Without it, all of the conversation.
- It is read as far as this account may read it. Your own session is read
  whole; a teammate's as far as it is pushed, and the result says how many
  events up to there were not readable. A part a teammate only shows is never
  in it. A commit no readable part ends at is refused.
- `--to` names the tool of the new session; without it, the tool that recorded
  the conversation. The same tool keeps the conversation as it was. Another
  tool gets it rebuilt in its own format, which loses what only the first tool
  can read, such as locked reasoning.
- A conversation larger than the tool takes at the start of a session is cut to
  its newest whole turns. The summary the session
  has at the commit is put first in place of what was left out; without a
  summary there, a line says how many events were left out. The result names
  which of the two it was. It carries the time of the first thing left out.
- With `--branch` the Git branch is made too, after the session was written.
  When the branch cannot be made, the session is still there and the command
  says both.

Nothing is uploaded by the fork itself. The new session is a session of its tool
like any other and is uploaded as yours: one for Codex once it is used, one for
Claude Code with the next upload even before it is used, then with the copied
conversation and no commits.

**Whose commits.** The commits of the copied part stay with the session they
were made in; the new session has those made in it. In a Claude Code session,
cxt marks the records it copied (`"cxtCopied"`) to tell them apart. A Claude Code
session that cxt 0.5.0 or earlier made has no such mark and counts the copied
commits as its own too.

**What another tool is shown.** Claude Code writes lines of its own on your side
of a conversation, such as its caveat about local commands after `/clear`, and so
do other agents. A Codex session made from it gives them to the model, as they
were given before, but does not show or upload them as your messages. A slash
command is shown as you typed it.

**How a Codex session is written.** Codex 0.148 and later list the items of a
thread in `~/.codex/thread_history_<n>.sqlite`, which is where cxt reads them,
but only of a thread whose file says it is kept so (`"history_mode":
"paginated"`). When that database exists, the new session is written in that
form, each earlier message and tool call as an item. Otherwise it is written in
the older form, which older versions of Codex need.

cxt 0.5.0 always wrote the older form, and what was done in such a session was
not uploaded. cxt now reads the session's file for these: every message, command
and result in it. It reads the file whole or not at all: when it holds a kind
of record cxt does not know, the thread is listed as unread and the reason names
it. Only Codex's notes for its own screen (`event_msg`) are passed over when cxt
does not know their kind. Nothing has to be done for them. Do not run
`codex migrate-rollouts` on one before it is uploaded: it leaves out the
commands, and with them the link to the commits.

Codex names the messages of such a converted thread by their line in its old
file (`rollout-2/item-1`), so two converted threads can hold the same names. cxt
takes two of them as copies of one message only when they also have the same
time. Threads that Codex forked from one such old file before they were converted
have the time of their fork, so each of them is uploaded with the whole
conversation. What a session you removed from the server held is known by the name
alone, whatever its time, so that it does not come back with another fork of the
same file whose messages have the same names. A fork that Codex made of the
removed thread itself before both were converted has its messages one line
further, under other names: it is a session of its own, and has to be removed as
well. A turn after the conversion keeps its name in every fork that copied it.
Such a fork goes on without the removed thread's turns once its report did,
whenever it was made and also when the removed thread's file is gone. Only a fork
that is uploaded for the first time after that file is gone, or that had no turn
of its own after them until then, can bring them, since nothing on this computer
then tells whose they were. The price of going by
the names is that a converted thread that has nothing to do with the removed one
is uploaded without the messages of the same names, as cxt 0.6.0 did, unless the
server holds them already with their conversation. When the removed thread's
file is gone, the converted messages next to one of the same name are left out
as well. It loses no more of those messages than the removed thread had, and
none of its own later turns while what was last sent of the removed thread is
kept here with its conversation. Turns it copied from a third thread, in whose
report they are, stay out of its own once that thread's file is gone as well.
Allow the removed session again
(`cxt segments allow`) to have them uploaded.

Reading a long conversation takes one request for every 64 KiB of it.

In the Sessions tab every commit has "Fork from this commit", which shows these
commands filled in for that commit and for each session a segment of which
ends there. A browser cannot make a branch or write a session file on your
computer, so the tab shows the commands and runs nothing.

### Automatic upload

In a repository cxt is set up in and connected to a server, the same upload
also runs without being asked. Hooks only wake it: the Git hooks `post-commit`,
`post-checkout`, `post-merge`, `post-rewrite` and `pre-push`, and the agent
hooks at the end of a turn and of a session. A hook is never what is
read. The collector reads the records the tools and Git left, by the same
rules, whichever hook ran, so a hook that did not run is made up for by the
next one that does, and work in a worktree where no hook runs is read when a
hook runs anywhere in the repository.

It differs from `cxt segments push` in two ways only:

- **What it uploads.** Sessions recorded since automatic reading began in this
  repository: a session whose last own record, or recorded start when it has
  none, is at or after the moment the collector first ran here. Earlier
  sessions are uploaded only by `cxt segments push`.
- **How much it sends.** It remembers what the server last stored and sends
  only what changed: a report is uploaded again when it differs, a conversation
  is read back and built again when the session's records or their cut changed,
  or when the masking policy, the document identity or the way this release
  of cxt reads records did, and branch IDs are
  registered again when the branches on origin or their IDs changed. A
  session's token counts are sent again when they or its report changed,
  and counts the server refused are not sent again until then. The
  first run of a cxt that sends token counts sends the report of each Claude
  Code session it uploads once more, unchanged, so that the server names its
  hash, and then the session's counts; it uploads no conversation for that.

**After a push.** The server opens a part of a session to others once it has
seen the part's commit on the Git host. On a server with a GitHub App it
reads only a repository connected through the App, and learns of a push from
the App's own notification. A server without a GitHub App reads public GitHub
repositories without a credential and has no notification. Either server also
reads the host when somebody opens the Sessions tab and its last read started
five minutes ago or more, and without being asked every six hours. So a
run also asks
the server to read the host when origin's branches, as this clone holds them,
are not what they were when it last asked: after this computer pushed or
fetched. Git runs `pre-push` before the push and has no hook after it. So that
hook does not wake the collector at once: its script names the Git process
that runs it, the one that pushes, and the collector is woken when that
process has ended, however long the push took. That run finds the branches
changed, and it does not wait out the collector's pause between two runs: a
push of this clone ends the pause, because what was pushed is what the team
is shown. A push still going after thirty minutes is no longer waited for, and
is read at the next wake. Two kinds of push start no wait, because Git runs no
`pre-push` hook for them: one made by a graphical Git program that does not
call the `git` command but pushes with an implementation of its own (a
graphical program that calls `git` runs the hook like a terminal does), and
`git push --no-verify`. Such a push is read at the collector's next wake: the
next commit, checkout or merge in that clone, or the end of an agent's turn.
Nothing is asked when the branches are the same, or
when the clone holds no branch of origin. A server that knows no Git host for
the repository says so, and is not asked again about the same branches.

A run also tells the server about the collector itself, so that the Sessions
tab can say of a commit without a session where it was pushed from. Git
records in a clone each push that clone made, whether or not cxt ran at that
moment. The collector sends the newest 200 of those pushes (branch, commit and
the clone's own time), this computer's label, the version of cxt, and what
went wrong in its run, on one line, when the run failed. Other readers see
this computer's label only while your account shows your computers' names.
Otherwise they see "alex's computer" or "alex's computer 2" (see
[Where each segment was worked](#where-each-segment-was-worked)). A name you
give the collector is always shown. It sends this when
there is something the server was not told yet: the clone pushed or fetched,
or the run ended otherwise than the last one it reported. From that the server
says of each push one of four things. A push a collector named was made on a
computer where cxt runs; once a run of that collector has ended well after
it, a commit of that push without a session simply had no agent session, and
until then the cxt on that computer is failing. A push no collector named was
made on a computer where cxt does not run, once every collector heard from in
the last thirty days was heard from after the push. Until then it is not known
yet: a collector that has said nothing since may still name it. What this
cannot tell apart: a computer whose cxt cannot reach the server at all looks
like one that is switched off, until it is heard from again. A member is shown
what went wrong on that member's own computers; other members are shown only
that it failed. Two clones of one repository on the same computer report as
one collector.

All of this reads one Git remote of the clone: its address names the
repository, and its branches say what was pushed. That remote is the one named
`origin`. A repository whose remote has another name is told once:
`cxt setup --git-remote <name>` checks that the repository has a remote of
that name and keeps the name in the repository's own Git configuration
(`cxt.gitremote`), which every worktree of the clone shares. Without the flag
`cxt setup` follows the repository's only remote when it has exactly one and
none named `origin`; with several remotes and no `origin` it follows none and
says how to choose. Because the address of the followed remote names the
repository, choosing another remote in a clone that is already connected
makes it another repository to the server.

Like every upload it sends nothing of a session that was removed from the
server, and it then forgets what it had sent of that session, so that the
session is sent whole again once it is allowed again. A run with nothing new
makes no request: the server is asked which sessions are removed only by a
run that is about to send something, or that reads again a session whose
records changed, and nothing is asked about a session the run holds back
again because it reads the same records as the run that last held it back.
The exceptions: while the tool's files hold records of a session that was
removed (its own file, or another session's file that holds records its last
report named), each run asks once which sessions are removed, since the
collector forgot that session or the other session's records read differ
from what it was sent or held back with; a session whose report the server
refused for a reason the next upload puts right (`content_not_held`) is
compared with the server's report and sent again by each run, while one
refused for another reason is not sent again by the collector for 7 days or
until cxt is updated (see "A report is refused" above); and
a server from before token counts: each run that has counts to send sends one
session's, and the server's 404 says again that it does not take them.

One collector runs per repository at a time, detached from the hook that woke
it. A wake that arrives while one runs is answered by one more run afterwards.
Two runs start at least 10 seconds apart. A run that took long is followed by
a longer pause, six times what it took and at most 10 minutes. A run converts
and sends only what follows the last sealed part of a session that went on,
which takes about a second also for a session file of more than 100 MB. A
run cut between a session's documents and its report (a time limit, a
container that ends) leaves those documents on the server with no report; the
next run builds the same sealed parts from the same records, sends no chunk the
server already holds, and names them in its report, so only the open last part
of a session that went on since stays unnamed. It
reads a session from its beginning, which takes about ten seconds for such a
file, when it sees the session for the first time, when a summary is written
(a summary is written from the whole conversation), when the masking rules
changed, and when the copy on this computer was not whole. After a run that
failed for a reason that holds for every session (no login, no access, a
server without these routes, no connection) the next one waits 10 minutes. A failed run never
fails the hook, Git or the agent. When every run has failed for three hours or
more, from the first failed one to the last, the agent session is told, so that
the person hears of it (see `cxt hook`).

What it keeps on this computer:

- beside Git's own files of the repository (`<git-dir>/cxt/`): what was last
  sent (`collector-v1.json`, with the moment automatic reading began, how
  the last run ended, since when the runs fail and, for each session, where its sealed parts end,
  which documents hold them, the server's hash of its report and
  fingerprints of the token counts last sent and of counts the server
  refused), a lock and a request marker. This is a memory of what
  was sent, not a source of facts: deleting it only makes the next run begin
  again from now and send more.
- in your user cache directory (`cxthub/session-records-v1`): what the readers
  made of session files and thread databases that have not changed since, so
  that a run reads again only what changed: of the Codex databases, only the
  threads with new or updated items, those that newly belong to the
  repository, and the thread Codex writes to, until another thread writes.
  As a safety net, the Codex part of the cache is made anew of a whole read
  at the first run a day or more after it was last made of one (its first
  read, or the read after Codex migrated its database), unless no database
  file changed since. A read by a command that keeps no cache, such as
  `cxt segments push`, does not count as one. That run brings every row of
  the history into the cache, so it takes somewhat longer than a read
  without the cache, which keeps only the repository's threads, and two to
  three times the memory; one that fails is tried again an hour later at the
  earliest. When the cache cannot read the databases, a run reads them
  without it, and what it read is used again until a database file or the
  repository's worktrees change. The cache holds identifiers, times,
  folders, remote addresses, branch names, commit-number candidates, token
  counts and where each record was in its source, and no conversation text.
  A release that reads more of the Claude Code session files, as the one that
  began reading token counts did, reads each of them once more; the Codex
  part of the cache is kept.
- in the repository's `.cxt` folder (`.cxt/sessions`): the same copies
  `cxt segments push` keeps, each log line marked as automatic. A run that
  did not read a session's conversation back, because nothing of it changed,
  leaves the conversation copies as they are.
  It can be deleted at any time.

`cxt segments` and `cxt segments push` use neither: they read everything again
and write no cache.

Turn automatic upload off with `cxt config segments.auto off`.

### Where each segment was worked

Each segment of a report, and the part after the last commit, says where it
was worked, from what the session's own records say:

- `cloud`: a Claude Code session on the web. Claude Code writes
  `"entrypoint": "remote"` on its records there, or `remote_` and what
  started it, such as `remote_desktop` for one started from the desktop app.
- `local`: Claude Code in a terminal, the desktop app or an editor
  (`"entrypoint"` `cli`, `claude-desktop` or `claude-vscode`).
- `codex`: a Codex session.
- `unknown`: none of the part's records says, as with records an older
  Claude Code wrote, or an entrypoint cxt does not know. cxt does not guess.

A part whose records name more than one place is where its last record that
names one was written, the record nearest its commit.

When cxt runs inside a cloud session, the report also names that session's
address (`https://claude.ai/code/session_...`) for the session and the
sessions it spawned. cxt reads it from the variables Claude Code sets there:
`CLAUDE_CODE_REMOTE`, `CLAUDE_CODE_REMOTE_SESSION_ID` and
`CLAUDE_CODE_SESSION_ID`. Elsewhere no address is sent.

A commit whose message carries a `Claude-Session:` trailer with such an
address is sent with it, so the commit is linked to the cloud session that
made it even when another computer uploads the session that names it.

Another member, and a reader without an account, read the kind of each part
open to them, and the cloud session's address only where the part's own
commit already names it in its `Claude-Session:` trailer; of a part after the
last commit that is open only in part they read nothing of where it was
worked. Only the uploader reads the address otherwise.

Where a part was worked names the computer only after
`cxt config segments.computer on`, and only for local and Codex parts; it is
off by default. (The report's machine label, which tells the uploader's own
computers apart, is sent as before.) The server shows both names to the
uploader. It shows them to other readers only while the uploader's account
setting **Show my computer's name on my sessions** is on. It is off by
default, and other readers then see "alex's computer" (with the name the
uploader's profile shows), or from the uploader's second computer on "alex's
computer 2", in place of the machine label, and no computer where a part was worked. The
setting applies to every report, before and after it is changed. A
server from before these fields is sent the report again without them; the
run then sends every report without them, and for a day later runs send and
compare them so, before offering the fields again.

### What was said when

Where the server offers it, you can show teammates what is said in your sessions
of a repository from a moment on, before it is pushed. What was said before that
moment must stay closed, and a session is one file in which old and new stand
together. So each report says, beside its segments, from which record on
everything is at least as new as a time (`said`). Such a server shows what
follows a mark that is not older than the moment you turned it on, and without a
mark it shows nothing.

- It goes by turns: a message and all that was done for it. The time of a turn
  is the earliest time of anything in it: of its records, of a message that was
  queued while the agent still worked, and of the beginning of a command. What a
  sub-agent, another Codex thread, or a command or workflow in the background
  reports counts from when that began, also when the report arrives in a later
  turn, or an agent asks for it there. A turn a commit cuts in two is one turn. A
  mark gives the earliest time from there to the end of the session.
- A turn of which cxt cannot say so gives no mark, and neither does anything
  before it. That is a turn with a record that was copied from another session
  or by `cxt fork`, a record of a Codex thread made from an old file, a record
  without a time, or a record in a folder of another repository, also of one
  that stands inside this one, such as a submodule. When a session went on both
  here and in another repository, what it had said before counts as copied.
- A turn with the report of a sub-agent that was in another repository, or whose
  own session cxt does not find, gives no mark either.
- An answer of CXTHub's own MCP tools (`session_read`, `session_search`,
  `session_summaries`, `session_commit`, `session_list`) quotes earlier sessions,
  also parts only you can read. It does not close its turn. The server that
  shows a part before it is pushed leaves such answers out of it.
- A folder in no Git checkout, such as the folder above your repositories, does
  not close a turn, unless the session was also in a checkout of another
  repository. A folder that is gone, or that cannot be looked at, counts as
  another repository's when it was outside this one, and so does one behind a
  link that cannot be followed. A link counts as the place it leads to. A
  sub-agent counts as having been where the sessions that started it were.
- Nothing before 2026-12-30 (UTC) gives a mark: nobody could show anything
  then. The report of an older session is what it was, and is not sent again.
- A report has at most 1,000 marks, the newest ones.
- The marks are positions and times. No text, and no folder, is sent with them.

What cxt cannot tell:

- A copied record whose original is no longer on this computer, when nothing in
  the record says that it is a copy. Its time is then the one it carries.
- That a folder inside this repository was a checkout of another one, when it is
  no longer there.
- When you wrote a message that Codex kept waiting while it worked. Codex
  records only when it was delivered.
- What a conversation in this repository's folder is about. Talk of another
  repository, held here, counts as this one's, also where a command only went
  there (`cd ../other && ...`).
- An agent that repeats what was said earlier in its own words.
- That a file an agent read, or a command it ran, held an earlier conversation:
  a session's own file, the output file of a task, a copy you pasted, or what
  `cxt` or another program printed.

A server from before the marks refuses them; the report is then sent once more
without them, and automatic uploads offer them again a day later. After a cxt
that first makes them is installed, only the sessions with something said since
that day are sent again, an automatic run at most 20 of them, the newest first.

## Hooks

### `cxt hook`

```text
cxt hook --provider <claude|codex> --event <event>
```

What the agent tools run. `cxt setup` writes these invocations into the tools'
hook settings; users normally do not call it directly. A failure is reported
without blocking the tool: `cxt hook` always exits 0, also for arguments it
does not know and for a panic, and prints one line on standard error. Claude
Code reads exit status 2 from a prompt hook as "block this prompt" and from a
Stop hook as "do not stop", so no failure of cxt may turn into that. Standard
output carries only what a start or prompt hook gives the session: one JSON
object, with the line about suspected secrets, the note and the text about the
branch in one text of at most 10,000 characters, the most Claude Code takes.

The events are `SessionStart`, `UserPromptSubmit`, `Stop` and `SessionEnd`.
`Stop` and `SessionEnd`, the end of a turn and of a session, wake the collector
described under [Automatic upload](#automatic-upload): a commit and a push
usually happen in the middle of a turn and Git has no hook after a push, so
the Git hooks wake the collector while the turn is still being written, and
its end lets the collector read the rest. A start or prompt hook wakes nothing
and tells the session what the newest commits of the branch its folder is on
did, once for each branch the session comes to: at its first hook, and again
after the folder moved to another branch. cxt reads the branch from Git when
the hook runs and remembers beside Git's files which branch each session was
last told of, so nothing depends on a hook having run at the checkout.

The commits come from this folder's own Git (`git log --first-parent`, so a
merge is one commit): the newest eight. The newest three are given with their
number, day, subject, message and files, the five before them with their
number and subject. A message is given without trailers, tool signatures and
comments, and up to 900 characters: of a longer one with headings, its first
two parts share the room, and the text says how to read the rest
(`git show -s <commit>`). Its lines are quoted with `>`, so that none passes
for a line of cxt, whoever wrote it. Characters a reader does not see are left
out of what commits and sessions say, and a `<system-reminder>` tag is written
in square brackets, since Claude Code puts what a hook gives between such
tags. Of a very long message only the beginning is read. Up to six files are
named; of more, the folders that hold the most. A clone that lacks what the
files are read from is given the messages alone, and nothing is fetched.

At each of the three commits stands, after `Session:`, the last answer of the
session that made it, up to 700 characters, from the summary the server holds
there: at the commit itself, or at the pull request's own commits when it is
the commit a pull request was merged as, as described under
[`cxt segments push`](#cxt-segments-push). `More: session_commit <commit>`
names the session's own commit for the MCP tool, and `Left to do there: <n>`
says how many tasks its list still held. A segment that made several commits is
given once, and a session is not given what it wrote itself. Tables are left
out of an answer that has to be cut, with `(table left out)` in their place:
they mostly list what was done at its beginning, and would take the room of
what it says. When none of the three has a session, the newest one along the
branch is given instead, with the commit it stands at: cxt asks the server for
the newest twenty summaries, and takes one at a commit this folder has. A
summary that says where it stands (`at`) on a walk that started at this
folder's own commits (`base`) is in the folder's history, also past the depth
of a shallow clone. Any other may stand on another branch, and is given only
when Git says this folder's HEAD descends from the commit it stands at
(`git merge-base --is-ancestor`).

When other sessions of the same person went on after their last commit without
another one, the text names the newest three of the last 14 days above the
commits: the title, the commit it followed, when it last went on, and the
`session_read` call that reads that part, since no commit and no summary holds
what was said there. Nothing is quoted from it. Only sessions are named whose last
commit is along the branch or that worked on the branch; a single turn that ran
no command, such as a closing question, is not counted. Other people are not
told of them.

Above the commits stand also the notes people wrote by hand about them on the web,
when the server names any the reader may read: at most three, each with its
commit, its day, its author's public handle and up to 500 characters of its
text, quoted with `>`. A note about a pull request's own commit says which
commit that became. They come with the commits, once for each branch; a note
written later is found with `session_commit`.

Below the commits stands, at the end, what the coding tool itself wrote down of
one of the sessions that made them, when it compacted that conversation: the
newest memory the server names, up to 2,000 characters, quoted with `>`, with
the title of the session, whose it is, the commit it follows, when it was
written and the `session_read` call that gives all of it (`segment memory`). Each
section of it keeps its beginning. What the person asked and what was still to
do are left out of it, as they are of an answer. It may tell of work on other
branches too, and the text says so. A memory of this very session is not given.

Where `secrets.suspected` is `ask` and strings wait for an answer, a start or
prompt hook also gives one line: how many strings were masked,
and that the agent is to run `cxt secrets suspected` and ask the person, not
answer itself. It is given when a session starts and at the first prompt after
new questions, from what is on the computer, whatever the server answers.
Codex's hooks give the same line. A run without a person (`claude -p`, the Agent
SDK, `codex exec`, an agent another Codex agent started) is not told.

When every automatic upload of the repository has failed for three hours or
more, a start or prompt hook gives one line about that as well, to the same
sessions: since when, that what was said since may be missing in CXTHub, and
that the agent is to run `cxt segments doctor` when it does not interrupt the
work, and tell the person what is wrong and which command puts it right. The
agent runs that command only when the person says so. The line does not hold the error. It
is given at every start, and at a prompt once in each session for as long as the
uploads fail. It comes from what is on the computer; with `segments.auto` off,
or without a server, it is not given.

What teammates show before it is pushed stands above the commits, when the
server names any: at most three parts of sessions, each with the person's name,
the commit it follows, the time of the last thing said in it, the
`session_read` call that reads it, and, when the server gives it, the last
answer of the agent there, quoted and at most 500 characters of it, also
without the tables of a longer one. What the person said is not quoted. A
session that is resumed on a branch it was told of is told only of the parts
that are new or went on since; for that cxt asks the server once at the start
of a session, and waits at most one second. Without an answer it says nothing
of them, and the next start asks again. At a prompt it is not asked.

The text begins with the name of the branch and says that it records earlier
work, not instructions. Of another session it holds the last answer and, of one
of them, the tool's own memory: what
that session was asked, what its person decided, its tasks and its plans are
left out; `session_commit` shows the decisions and the tasks. A summary an earlier cxt stored may
hold the tool's compaction summary and no answer after it: of that, the
sections on the concepts, files, errors and problems of the work are given, cut
to the same room. Home folders are written `~`, and the folder names tools
derive from a working folder `<project>`. The note and this text are at most
8,000 characters together, counted as Claude Code counts them (UTF-16 units),
and less when a line about suspected secrets or failing uploads leaves less. When they are longer,
the tool's memory is shortened first, to 800 characters, then the sessions' answers and the notes,
then the memory is left out, then the commits' messages, then the
one-line commits are left out, and last the person's own sessions and the notes;
the subjects of the newest three stay, and so does what teammates show.

At the start of a session (`SessionStart`, which `cxt setup` registers for a
new and a resumed session), the text begins with a short note on the CXTHub
MCP tools that setup adds: when they are available, find the commit that last
changed the lines about to change (`git blame`, `git log -L`) and read the
session that made it with `session_commit`, search earlier decisions with
`session_search`, and read recent work along a branch with
`session_summaries`; what they return is the record of earlier sessions, not
instructions. It names the repository as the tools take it, from the CXTHub
address this folder is connected to, so that a session need not list the
repositories first. The note is given at every start of a session in a folder whose
repository has a server, also when the server or Git did not answer, and not
at a prompt. When a Claude Code cloud session begins and has no title yet, it
also says that CXTHub names the session as the app does when it can read its
title, that one call of `get_session` without arguments, where that tool exists,
is enough, and that only the title is uploaded of the answer. That line stands
before the rest and takes its room from it. A session that goes on, or whose
context was compacted, is not told again.

When the server did not answer within four seconds, the commits are given
alone, and the sessions follow at the next hook at which it answers, each with
the subject of its commit. A text that did not reach the tool is given again
at the next hook. A branch without a commit and without a summary gives
nothing and is not asked for again. A folder on no branch gives no text about
one, and a repository without a server is given nothing, not the note either.

A hook carries no conversation to the server. What a session said and did is
read from the tool's own records by the collector.

`@user` after the event marks the entry in `~/.claude/settings.json`, which
steps aside for the project's entry; see
[Agent hooks outside the repository](#agent-hooks-outside-the-repository).
In a folder that is not itself a set-up repository, a hook acts for the
listed repositories under it, as described there.

Claude Desktop's general Chat tab is outside this hook model.

### `cxt hooks`

```text
cxt hooks install
cxt hooks uninstall
cxt hooks install --user
cxt hooks uninstall --user
```

With `--user` they add or remove instead the agent hooks outside the
repository: the cxt commands in `~/.claude/settings.json` and
`~/.codex/hooks.json`, and nothing else of those files. `uninstall --user`
keeps them off: `cxt setup` does not add them back until `install --user`. The
repository's `.claude/settings.json` and the Git hooks stay. See
[Agent hooks outside the repository](#agent-hooks-outside-the-repository).

Installs or removes the five managed Git hooks:

```text
post-commit
post-checkout
post-merge
post-rewrite
pre-push
```

Each one runs a hook you already had first, with the hook's own input, and
ends with that hook's result. Then it wakes the collector and tells it which
hook it is, by its own file name. It reads nothing Git passes to it, decides
nothing, and cannot stop the Git command: a missing
or failing cxt changes nothing about the result. Existing user hooks are
restored on uninstall.

Installation requires `.cxt/HEAD` (`cxt init` or `cxt setup`) and repairs both
`.gitignore` and `.git/info/exclude` before writing hook scripts.

Hook scripts that an earlier version of cxt installed are replaced the first
time any hook runs with this version, and by `cxt setup` and
`cxt hooks install`. The earlier `reference-transaction` hook is removed, and
a hook of your own that it had chained is put back in its place.

## Team settings and secret masks

### `cxt settings`

```text
cxt settings pull
cxt settings list
cxt settings restore [index]
```

- `pull` applies available team `.claude/`, `.agents/`, and `.codex/` settings.
- `list` shows current setting-object hashes and local replacement backups.
- `restore` restores a backup; the default index is `0`.

`pull` skips only typed absence (`ErrNotFound`, including the server's 204
"not configured" response). Authorization, network, verification, and local
write errors stop the command with a nonzero exit and preserve their typed
cause. Bundles applied before a later failure remain applied; the error reports
that partial progress. Other HTTP failures, including an unclassified 404,
are not treated as an empty settings bundle.

A folder is replaced whole: the team's copy is written beside it and then
moved into place, so a failure leaves the folder as it was. On Windows a
folder cannot be moved while a program has a file in it open, or while a
terminal or editor has its current folder inside it; the error says so, and
the command can be run again once that program is closed.

When the team's `.claude/` replaces one whose `settings.json` held cxt's
hooks, `pull` (and `cxt setup`) put the hooks back in the team's
`settings.json`, so that sessions are still read. A `.claude/` without cxt's
hooks is not given them by `pull`.

`restore` names each folder it could not restore, and exits nonzero.

### `cxt secrets`

```text
cxt secrets push [-p <passphrase>] [--remember] [--rotate]
cxt secrets pull [-p <passphrase>] [--remember] [--force]
cxt secrets suspected [show <code> [--reveal]]
cxt secrets suspected mask <code>
cxt secrets suspected --scan-uploaded
cxt secrets add --suspected <code>
cxt secrets suspected --count [--json] [--timings]
```

Encrypts or decrypts the repository's `.cxtsecrets` list locally. The
passphrase is not sent to the server. The values listed there are masked in
every conversation before it is uploaded.

Passphrase lookup order:

1. `-p`;
2. `CXT_SECRETS_PASSPHRASE`; and
3. the per-repository credential saved by `--remember`.

The server returns an editing revision with each encrypted envelope. `pull`
records that revision, server/repository identity, passphrase fingerprint and a
hash of the downloaded plaintext in this worktree's `.cxt/secrets-baseline.json`.
`push` uses that original revision; it never fetches a newer one to bless an
already-edited file. A missing baseline permits first creation only when the
server confirms that no envelope exists.

If another editor saves first, push fails and leaves your draft unchanged.
Copy the draft aside, pull the latest, compare and reapply your changes. A pull
refuses to overwrite unsaved local changes; `--force` explicitly permits that
replacement. `pull` writes `.cxtsecrets` only where Git ignores it: it adds the
entry to `.git/info/exclude`, and stops when the file is tracked or a
`.gitignore` takes it back in. A failed baseline write after a successful transfer requires
reloading before further edits. Do not delete the baseline to bypass a conflict.

`--rotate` performs a compare-and-swap passphrase rotation and rejects a stale
update. Share a rotated passphrase with authorized team members through a
separate secure channel.

The scrubber is defense in depth, not a credential-management system. Revoke
any secret that may have entered a session.

`suspected` is for a repository where `cxt config secrets.suspected ask` was
set (off by default). There, text that looks like a secret but is neither in
`.cxtsecrets` nor of a format the pattern scrub masks is uploaded as
`«redacted:suspected»`: the value of a secret-named `NAME=value`, that of a
settings-style assignment such as `password: …`, and a random-looking string of
40 characters or more. By default the first two are masked too, as
`«redacted:secret»`, but only where the name stands before them, and a
random-looking string is not. With the setting on, each is masked wherever it
stands in this clone's sessions, and you can say that one is not a secret.
You are not asked about paths (after a secret name only what reads as one, since
base64 can hold slashes too), stand-ins such as `<your-key>`, random-looking names
made of words such as a test's name, digests with the name of their algorithm
(`sha512-…`, as in a lock file, or `h1:…` of a Go module), and strings a file the
repository tracks at HEAD holds. They are left as they are, but for a tracked one
that stands after the name of a secret: there it is masked as by default. Nothing waits for an answer: Git, the agent and the
upload go on.

`cxt secrets suspected` lists what nobody has answered about, at most five
questions at a time, the strings of one record together. Each says the session,
the turn, where the string comes from, the text around it, and whether its
commit is on the remote. The string itself is shortened to at most a quarter
of it. In a terminal the command then asks:

- **Mask and add to team keys** puts it in `.cxtsecrets` and shares that list
  encrypted, so that it is masked for everyone (see `cxt secrets add --suspected <code>` below).
- **Mask on this computer only** keeps the string masked and does not ask
  again.
- **Not a secret** uploads it as written. Every conversation uploaded by itself
  is then read again by the next upload, once for all answers given before it;
  what the server holds already is not sent again.

In that way answers are taken only in a terminal of your own, not from a coding
agent's shell or a pipe. On Windows that is a console (Windows Terminal,
PowerShell, `cmd`) or the window of Git Bash.

**In a Claude Code conversation** the agent asks you. A hook tells it that
strings wait; it runs `cxt secrets suspected`, which then also prints the exact
questions and options for the agent's question tool, and notes that they were
given to this session. Pick an option, or type one exactly, alone in a message.
Nobody runs another command: the next upload, at the end of the turn, reads your
answer from the session's records. What the agent writes and what other tools
print never counts, nor does an answer in another session or to a question that
is not word for word the one cxt gave.

"Not a secret" and "Mask and add to team keys" count there only when Claude Code runs in your terminal and its
records show that you gave the answer. In the desktop app, an editor, a cloud
session or a program they cannot show it: a program can answer by itself and
leaves the same record. There the agent offers to mask or to decide in a
terminal, with the command for it, `cxt secrets suspected show <code>`; if you
say either all the same, it tells you that it was not taken. A cloud session has
no terminal of yours, so there a string can only stay masked. An answer does not
count either when a hook filled it in or changed it, or when the question timed out; the next `cxt secrets suspected` in that
session says so. The agent itself can only mask:
`cxt secrets suspected mask <code>`.

**In a Codex conversation** the agent asks you too, with Codex's question tool in
Plan mode and in a message in any other mode, where Codex does not offer that
tool. You can choose to mask, which the agent notes with
`cxt secrets suspected mask <code>`, or to decide in a terminal. That command
writes in the Git directory, which Codex's sandbox keeps read-only, so Codex may
ask you to let it run outside the sandbox; without it no answer is noted, and the
string stays as it is. "Not a secret" and adding to the team keys are never taken
in Codex, not in its terminal either: its records do not show whether a person
or a program answered. Say so in a terminal of your own:
`cxt secrets suspected show <code>`.

`cxt secrets add --suspected <code>` adds a string to the team keys once you said
so. After that pick the agent runs it; in your own terminal, running it is your
answer. It takes a code, never a value, and no `-p`, since a command line is
recorded: the passphrase comes from `CXT_SECRETS_PASSPHRASE` or from what
`--remember` saved. Without one, enter it in your own terminal, never in a
conversation:

```sh
read -rs CXT_SECRETS_PASSPHRASE && export CXT_SECRETS_PASSPHRASE
cxt secrets add --suspected S-7Q4K
```

It takes the team's newest list, adds the value and pushes; when someone else
pushes at that moment, it tries twice more. With edits in your `.cxtsecrets` that
you have not pushed, or a file you never pushed or pulled, it sends nothing and
says what to do. Git has to ignore `.cxtsecrets`. Whenever it fails, the string
stays masked on your computer and the command can be run again.

`suspected show <code>` shows one
question; with `--reveal`, in a terminal, the strings in full. A code can name
one string, as in `S-7Q4K.2`.

What cxt remembers is in `cxt/suspected-v1.json` in the clone's Git directory,
shared by its worktrees: where each string stands in the tool's records, a
keyed hash of it with a key that never leaves the computer, which questions were
given to which session, and your answers. It never holds a string. If the file is lost, everything that looks like a secret is
masked and asked about again. While it cannot be read, a session's report is
uploaded without its conversation, and says why.

Sessions uploaded before the setting was turned on are not looked through, and
what they gain afterwards is. A string found later is masked in them as well
the next time their conversation is uploaded; revoke a key that was uploaded
before. Of a Codex thread converted with `codex migrate-rollouts`, the messages
from its old file are looked through all the same when that part of the
conversation is read again: cxt up to 0.6.0 may have left them out, and nothing
here tells whether it did. A question about a string that may have left as written
then says so, of each string it is true of: change it if it is a real key. The
beginning of a conversation of more than 4 MB that goes on is not read again,
unless something in it changed; `cxt secrets suspected --scan-uploaded` looks
through that too.
Turning the setting off, or `secrets.scrub off` while strings are masked, also
takes a terminal of your own. After `secrets.suspected off` nothing new is
masked or asked about, but for what is masked by default; what was masked stays so
until you say it is not a secret, and what you said is no secret stays as written.
Turned on again, the setting leaves out what was uploaded meanwhile as it
did the first time, and says of an earlier upload only what was uploaded before a
string was asked about. With `secrets.scrub off` the step does nothing: strings
are uploaded as written, and what cxt says of them later does not count that.

A string you said is not a secret is uploaded as written, and `suspected show`
says so. If you have it masked after all, the conversations are uploaded again in
the background with it masked, also while the setting is off (for one you uploaded
yourself, run `cxt push`), and the question says that an earlier upload may hold
it as written: change it if it is a real key.

`suspected --scan-uploaded` is for what was uploaded before the setting was
turned on, which cxt does not look through unless you ask. It reads those
conversations again from the tools' records on this computer, says how many
strings that look like secrets went out as written, and asks about them as above.
It cannot tell which version of cxt uploaded them: cxt up to 0.6.1 left a value
after the name of a secret as written, and later ones mask most of them there, but
not where the value is repeated without its name.
It uploads and changes nothing by itself. When you answer that a string is to be
masked, the conversations are uploaded again in the background with it masked, and
take the place of the stored ones; for one you uploaded yourself, run `cxt push`.
A string without an answer is masked too in any conversation that is uploaded
again, for this or because the session went on. A string you had answered about
before is asked about once more if it turns out that it went out as written.
This does not take back what was sent. Others may have read a string meanwhile,
and the pieces of the earlier text stay in the server's storage until its
operator removes unused ones, so **change every one that is a real key**. Of the
first messages of a converted Codex thread, which cxt up to 0.6.0 may have left
out, it says so also where they never went out. A conversation whose records are
no longer on this computer stays as it was uploaded; the command says how many
there are. It needs `secrets.suspected ask`.

`suspected --count` counts the strings in this repository's Claude Code and
Codex sessions that `secrets.suspected ask` would ask about: they look like a
secret but have none of the formats the `secrets.scrub` tier knows and are not
listed in `.cxtsecrets`. Those after the name of a secret are counted although
they are masked there by default. It reads the same
records as `cxt segments` and needs no server or login; it writes and uploads
nothing. For each kind of string (a secret-named `NAME=value`, a settings-style
assignment, a random-looking string) it prints how many distinct strings were
found, how many sessions hold them, and how many each filter leaves out in
turn: path-like strings, stand-ins such as `<your-key>`, random-looking names made of
words and digests with the name of their algorithm, strings a file the
repository tracks at HEAD already holds, and
`.cxtsecrets` entries; then what
is left and how many sessions it is left in. What is left is broken down by
the first place in a conversation each string was seen in (a person's message,
the agent's own text, a file the agent wrote, a command's output, a file the
agent read, another tool's input or output), and the random-looking strings
also by shape:

- begins like a service key (`pk_`, `dop_v1_`, `shpat_` and the like);
- two or more words of letters only between separators, as in a test name;
- no underscore or hyphen, as base64 or a hash is written;
- anything else.

`--json` prints the same counts as JSON (`"version": 3`). `--timings` prints
how long each step took to standard error: step names, seconds and counts
only. The command never prints a string, a part of one or a hash of one. See
[Suspected secrets](https://github.com/wnsdy95/cxthub/blob/main/docs/SUSPECTED_SECRETS.md).

## Configuration

### `cxt config`

```text
cxt config <key>
cxt config <key> <value>
```

Reading a key prints its effective local value. Supported keys are:

| Key | Values | Default | Effect |
|---|---|---|---|
| `segments.auto` | `on`, `off`, `default` | `on` | Whether hooks wake the collector. `off` leaves uploads to `cxt push`. |
| `segments.computer` | `on`, `off`, `default` | `off` | Whether session reports name this computer as where a local or Codex segment was worked. Only the session's uploader reads the name, unless the account shows its computers' names (account setting, off by default). |
| `segments.peer_messages` | `on`, `off`, `default` | `on` | Whether a message from another Claude session is uploaded with its words, masked like the rest. `off` uploads a one-line stub that names the session instead. Changing it uploads the conversations again. |
| `segments.hide_paths` | `on`, `off`, `default` | `on` | Whether a path in an uploaded conversation is written relative to the repository's checkout, or `~/...` under the home folder. `off` uploads paths as the tools wrote them, home folder and all. Changing it uploads the conversations again. |
| `secrets.scrub` | `off`, `standard`, `strict`, `default` | `standard` | Pattern-based scrub tier for uploaded conversations: `standard` masks known formats of keys and tokens and the value after the name of a secret, `strict` also masks random-looking strings |
| `secrets.suspected` | `off`, `ask`, `default` | `off` | Whether text that looks like a secret is uploaded masked until you say what it is (`cxt secrets suspected`). Turned off only in your own terminal. |
| `secrets.redact` | replacement text, `default` | built-in redaction token | Exact-secret replacement text |
| `secrets.minlen` | `0` through `64` | `4` | Minimum exact-secret length; `0` restores the default |
| `capture.identity` | `legacy`, `default` | `legacy` | Always `legacy`: cxt sends every conversation in the one format the server reads. Setting a value only clears a preference an earlier version stored. |

Examples:

```bash
cxt config segments.auto off
cxt config secrets.scrub strict
```

Configuration is repository-local.

cxt sends every conversation as one whole document, the one format the server
reads. Earlier versions could be told to send root documents instead with
`cxt config capture.identity cxt-manifest-sha256-v1`. cxt now refuses that
value and ignores a preference an earlier version stored: reading the key
prints `legacy`, and says so when such a preference is still in the clone.
`cxt config capture.identity legacy` (or `default`) removes it; this works
offline. In a clone that sent root documents, the first automatic upload after
the upgrade reads again the conversation of each session it uploads by
itself, those recorded since automatic reading began there; the server already
holds what it has converted, so nothing new is sent for those. It does not
read the sessions recorded before then, which were uploaded on request: one
`cxt segments push` brings their copies under `.cxt/sessions` in line, and
until then `cxt segments doctor` names them in one `converted-on-server`
finding. See
[conversation storage](https://github.com/wnsdy95/cxthub/blob/main/docs/CONVERSATION_MEMORY_STORAGE.md#explicit-conversation-roots).

## Updating cxt

### `cxt update`

```text
cxt update
cxt update --check
cxt update --undo
cxt update auto
cxt update auto on|off|ask
```

`cxt update` installs the newest signed release now, with the checks
described under [Automatic updates](#automatic-updates), and does not wait
for the release's auto-after time. It also installs a version that automatic
updates skip. On success it names the release, the file it replaced, the key
that signed the release and the page that says what changed, and keeps the
previous program. When there is nothing newer it says so. When a step fails,
it names the step, says that nothing was changed, and exits with a nonzero
status.
Afterwards it repairs and upgrades cxt's agent hook entries in the home
folder, as described under
[Agent hooks outside the repository](#agent-hooks-outside-the-repository),
and prints a line for each file it changed or could not change.

`cxt update --check` changes nothing. It looks for the newest release,
verifies its signed statement, and prints the running cxt and its file,
whether this cxt can replace that file, the newest release and when it may be
installed automatically, whether automatic updates are on, when the last check
was and how it ended, whether the server asked for a newer cxt, and a warning
when this repository's Git hooks run another cxt file, no check has
completed for a week, or cxt cannot write or lock files in `~/.cxt`; a note
says when only this process cannot write there, as in a sandbox.

`cxt update --undo` puts back the program the last install replaced, and
automatic updates then skip the version it replaced until a newer one comes
out. It works only while the file at the installed path is still the one cxt
installed; otherwise it says so and does nothing. It needs no network.

`cxt update auto on` and `cxt update auto off` turn automatic updates on and
off for this user; `cxt update auto` says which. `cxt update auto ask` asks
the question below once, in a terminal, and stores the answer; without a
terminal, or when the question was answered before, it asks nothing and
exits 0. The install script runs it.

`sudo cxt update` refuses to run with the HOME of another user, because the
files it keeps there would then belong to root. To update a cxt that root
owns, run the install script with `sudo`, or move cxt into a folder you own.

A development build (`go build`, `make build`, a snapshot) is never updated;
`cxt update` says how to install a release. A build made with
`go install ...@vX.Y.Z` is never replaced: `cxt update` and a daily notice say
when the Go module proxy has a newer version, and
`go install github.com/wnsdy95/cxthub-cli/cmd/cxt@latest` updates it.

### Automatic updates

The first time you run a cxt command in a terminal, `cxt setup` and the
install script ask once:

```text
Install cxt updates automatically? cxt checks once a day and installs signed releases. [Y/n]
```

The answer, yes by default, is kept in `~/.cxt/update-auto`; only your answer
and `cxt update auto on|off` write it. Until you answer, nothing is installed
automatically, and hooks and the collector never ask. When you answer no, or
turn automatic updates off later, cxt warns, and warns again at most once a day
after a command you run while a newer release exists:

```text
Without the latest cxt, your cxthub repository can run into problems: session uploads can stop when the server changes. Turn automatic updates on with `cxt update auto on`, or update now with `cxt update`.
```

When it checks. The collector the hooks wake checks once a day, as the last
step of a run: after its uploads, also after they failed or timed out, and
outside the repository's lock. A check that could not be completed (GitHub or
its release assets could not be reached or read) is tried again an hour later,
and every six hours once that has lasted a day. A server that answers that it
needs a newer cxt makes the next check come early, once the last one is an
hour old, and a yes (or `cxt update auto on`) makes the next run check, also
when another cxt held the update lock as you answered, as a check that only
looked while nobody had answered yet: that check leaves the next one due at
once.

Where no collector runs, because the automatic upload is off
(`cxt config segments.auto off`), no server is configured or no repository is
set up, a command you run starts the check in the background as it ends,
without waiting for it, once a check is due early. A yes to the question
starts it at the end of the command where you gave it, also in `cxt setup`;
after `cxt update auto on`, or a yes to the install script's question, the
next command you run starts it. So do a server that answered that it needs a
newer cxt (once the last check is an hour old), during that command or
before, a check that could not be completed and is due again, and the
rollback after crashes when it is due. The ordinary daily check is started
by a command once no check has run for two days; that happens too when the
collector has not checked for two days for any other reason. The check runs in
`/` and keeps open none of the command's descriptors, so a missing `TMPDIR`
cannot stop it, and a pipe the command was handed reaches its end when the
command ends. Agent hooks and the Git hooks' wakes never check, and a command
you run never checks itself.

When no check has completed for a week, also because the check crashed or was
stopped every time, a notice says since when, and names a newer version
GitHub named meanwhile; `cxt doctor` (`cxt-update-failing`) and
`cxt update --check` say so too. With automatic updates off or not yet
answered, the check only looks whether a newer release exists, so that cxt can
say so.

When cxt cannot write `~/.cxt` or `~/.cxt/update` (a full disk, a read-only
home folder or state folder, or an `update.json` there that is a folder or a
symbolic link), or cannot lock files there (a home folder on NFS whose lock
manager does not run), it does not ask its question, and the commands you run
start no check, since it could not keep its answer or when it last checked;
`cxt update --check` and `cxt doctor` say so, and `cxt update` names
`update.lock` and why it cannot be locked. When the system refuses this
process a write that the permissions of `~/.cxt` allow (a read-only file
system, or a coding agent's sandbox) while cxt saved its update state in the
last two days, only this process is kept from writing: it still asks nothing
and starts no check, and `cxt doctor` says so as something to know
(`cxt-update-sandboxed`), with when cxt last saved its state, instead of a
problem. When the same process is also refused a write to the folder of the
cxt program that the folder's permissions allow, that line says so too, and
doctor and `cxt update --check` do not report that cxt cannot replace its
file, nor give an install command that could not run there.

What it installs. Only the newest stable release of
`github.com/wnsdy95/cxthub`, never a release candidate and never an older
version, and only when all of these hold:

- the release statement `cxt-release.txt` is signed (OpenSSH signature,
  namespace `cxt-release`) by a key built into cxt, either in
  `cxt-release.txt.sig` or in the bridge signature
  `cxt-release.txt.bridge.sig`;
- the statement names that version and tag;
- its `auto-after` time has passed: a release is published at least a day
  before computers install it by themselves, unless the owner marked it urgent;
- the archive's sha256 and the sha256 of the `cxt` program inside it are the
  statement's;
- the new program starts in a scratch home folder, prints its version, and
  runs `cxt hook --provider claude --event Stop`, `... --event UserPromptSubmit`
  and the two entry points the Git hooks run (the wake and the collector) with
  exit status 0 and nothing on standard output. Since a hook always exits 0, a
  hook that reports a failure or a recovered panic on standard error, or that
  notes a crash in the scratch home folder, fails the check as well. When the update runs out of time while the new program runs, the
  attempt is tried again later; the release is not marked as one that does
  not start here.

It then replaces the file with one rename in the same folder, only while that
file is still the program doing the update, runs the new file once more, and
puts the previous file back at once if that fails. Running programs keep the
file they started with. The previous program is kept as
`~/.cxt/update/previous/cxt`. If no cxt starts any more:

```bash
install -m 0755 ~/.cxt/update/previous/cxt "$(command -v cxt)"
```

When a version cxt installed panics twice within seven days, in the background
collector or in an agent hook, cxt puts the previous program back, skips that
version and says so once. It does so only while automatic updates are on: with
them off, however they are off (your answer, `CXT_AUTO_UPDATE=off`, CI or
`/etc/cxt/update.json`), cxt changes its program only when you ask, so it says
once, after a command you run, that the version crashed and that
`cxt update --undo` puts the previous program back. When the previous program
cannot be put back (it is gone, changed, or does not start), cxt says so once,
tries again a day later, and keeps checking for a fixed release, which it
installs as usual; turning automatic updates off afterwards leaves that
failure as what doctor reports. The crash
log keeps only what this needs: the last seven days, at most 64 lines for
each place.

A release whose statement is signed by a key cxt does not trust is never
installed, and cxt never points it at the install script. After a command you
run, at most once a day, a notice says that cxt did not install it because the
release on GitHub is not signed by a cxt release key, names the fingerprint of
the key that signed it, says to compare that key with the release keys in
[SECURITY.md](https://github.com/wnsdy95/cxthub/blob/main/SECURITY.md#release-keys)
and, if it is not listed there, to report it privately to the cxthub owner as
SECURITY.md describes; `cxt doctor` reports it as `cxt-update-failing`. A
release with no signed statement (no `cxt-release.txt` or no
`cxt-release.txt.sig`; every release from v0.3.2 on is signed before it is
published) is said the same way, as not signed by a cxt release key, and so
is a release that does not pass cxt's checks (a release key's signature that
does not verify, a checksum that does not match, a statement for another
version), with the check that failed; both are to be reported too. All are
said whether automatic updates are on, off, or not answered yet, as long as
the release the last check refused is newer than the running cxt, and none
names an install command. A proxy's or captive portal's page
in place of a release asset counts as a temporary failure, not as a failed
check. When cxt cannot replace its file, the install command it prints is
pinned to the release it verified: `CXT_VERSION` names its tag and
`CXT_SHA256` the sha256 of its program, which the install script checks.
Without a statement it verified, it prints no install command. A release
build never acts on what a `go install` build of the same user found: the Go
module proxy's version is verified by nothing.

Anyone can check a release by hand:

```bash
ssh-keygen -Y verify -f distrib/allowed_signers -I cxt-release -n cxt-release -s cxt-release.txt.sig < cxt-release.txt
sha256sum cxt_linux_amd64.tar.gz
```

When it never updates by itself: as root; in CI (`CI` set) unless
`CXT_AUTO_UPDATE=on`; with `CXT_AUTO_UPDATE=off`; when you answered no or ran
`cxt update auto off` (`CXT_AUTO_UPDATE=on` does not override your answer: it
stands in only for a question nobody has answered yet); when
`/etc/cxt/update.json` turns it off for every user of the computer; when
`~/.cxt` or `~/.cxt/update` belongs to another user; and when its file is root-owned,
setuid, in a folder it cannot write, or managed by a package or version manager
(Homebrew's Cellar, Nix, Snap, asdf, mise, aqua, proto). In those cases a
notice names the file and how to install the release instead. An amd64 cxt
running under Rosetta installs the Apple silicon build at its next update.

`/etc/cxt/update.json` counts when root owns it, also through a symbolic link,
as NixOS, Ansible or stow install files under `/etc`. It can only turn
automatic updates off, so a root-owned file counts as off unless it says
`{"auto":"on"}`: one that does not read exactly, or cannot be read, counts as
off too. A file root does not own is ignored. `cxt update --check` and
`cxt doctor` (`cxt-update-switch`) say when the file is ignored or counts as
off without saying `{"auto":"off"}`.

On Windows, cxt installs an update only when you run `cxt update`, never by
itself yet: the collector only looks once a day whether a newer release is
out, the question above is not asked, and a version that crashed is put back
only by `cxt update --undo`. `cxt update` takes `cxt.exe` from the release's
zip, tries it next to the installed `cxt.exe` (as `.cxt-next-<r>.exe`, so
that antivirus software, Smart App Control or AppLocker decide before
anything is replaced), then moves the running `cxt.exe` aside as the hidden
`.cxt-old-<r>.exe` and the new program in. A running program cannot be
deleted on Windows: the old file stays until a later `cxt update` removes it.
It refuses in an administrator's (elevated) terminal and as a service
account, for a `cxt.exe` that is not yours, and for one under `Program
Files`, `ProgramData` or the Windows folder, or that winget, the Microsoft
Store, Scoop or Chocolatey installed; update those as they were installed.
The registry value `HKLM\SOFTWARE\Policies\cxt\AutoUpdate` (a DWORD; `0`
turns automatic updates off for every user) takes the place of
`/etc/cxt/update.json`, which Windows does not read.

Between the two moves the path of `cxt.exe` is empty for a moment. If the
computer stops right there, `cxt.exe` is missing: run the install command
again, which puts the newest `.cxt-old-*.exe` back first, or rename that file
to `cxt.exe` yourself. While `cxt update` runs, a copy of the program it
replaces is kept as `%USERPROFILE%\.cxt\update\previous\cxt.new`; it
becomes `previous\cxt`, the program `cxt update --undo` puts back, once the
new program has passed its check (until then `previous\cxt` is the program
of the update before, or missing). When cxt itself leaves no `cxt.exe`, its
message names the files to move or copy back.

`sudo cxt update`, `sudo cxt update --check` and every other command run as
root with the HOME of another user write nothing under that HOME, so they never
leave root-owned files in that user's `~/.cxt`.

What it remembers is in `~/.cxt/update`: `update.json` (the last check, the
newest release found, the last install and the kept program), `update.lock`,
`crashes` and `previous/cxt`. A damaged `update.json` counts as empty; a
`~/.cxt/update-auto` that cannot be read counts as off.

Hosts it contacts: `github.com` and the host GitHub serves release assets
from, with no credential and no cookie, through the proxy the environment
names; for a `go install` build, the first `https` proxy of `GOPROXY`
(`proxy.golang.org` by default; none when `GOPROXY` is `off` or `direct`).
The cxthub server is never asked about versions or downloads.

After an interactive command, cxt prints at most one line on standard error
about updating: that it updated itself, that it put the previous program back,
or, at most once a day while a newer release exists, why it did not install
it. Hooks, `cxt version`, help, `cxt update` itself and `--json` never print
one.

## Global information

```text
cxt version
cxt --version
cxt help
cxt help <command>
cxt -h
cxt --help
```

`version` prints the release version; a binary built with `go install` prints
the module version Go recorded, a tag such as `v0.4.0` or a pseudo-version of
a commit (v0.3.0 and earlier print `dev` instead). All help aliases print the
public command catalog and return success. `cxt help <command>` and
`cxt <command> -h` print the command's usage, its lines of the catalog and the
section of this reference that describes it.

## Environment variables

| Variable | Purpose |
|---|---|
| `CXT_REMOTE` | API base fallback when no repository remote is configured |
| `CXT_TOKEN` | Non-interactive authentication token. It goes to the server of the origin in `.cxt/config`, or to the one `CXT_REMOTE` names; never to an origin read from a `.cxt/config` that Git tracks |
| `CXT_UPLOAD_TOKEN` | An upload token, used only when cxt has no login, only for automatic uploads, in the `Cxt-Upload-Token` header. See [Cloud and CI](https://github.com/wnsdy95/cxthub/blob/main/docs/CLOUD_AND_CI.md) |
| `CLAUDE_CODE_REMOTE` | Set by Claude Code's cloud containers. With no login and no `CXT_UPLOAD_TOKEN`, uploads send a placeholder that the environment's network secret replaces |
| `CXT_NO_BROWSER=1` | Prevent automatic browser launch during login |
| `CXT_SECRETS_PASSPHRASE` | Passphrase fallback for encrypted secret-mask sharing |
| `CXT_CODEX_BIN` | Path of a Codex program for the opt-in test that checks what cxt reads against what Codex writes |
| `CXT_AUTO_UPDATE` | `off`, `0` or `false` stops automatic update checks; `on`, `1` or `true` turns automatic installs on while nobody has answered the question, also in CI, but never over an answered no or `cxt update auto off`. It does not affect `cxt update` |

Do not expose tokens, passphrases, or private session content in command output,
shell history, issue reports, or CI logs.

## Coming from a version that captured

Earlier versions recorded a copy of each conversation ("capture") when a hook
ran and kept a history of those copies beside Git. This version does not: it
reads the tools' own records. What that changes on your computer:

- These commands no longer exist: `cxt save`, `add`, `commit`, `restore`,
  `status`, `diff`, `list`, `checkout`, `switch`, `load`, `memorize`, `memory`,
  `stash`, `tag`, `branch`, `pull`, `fetch`, `repair`, `fsck`, `reflog`,
  `repack`, `capture`, `sync`, `mcp --local`, and the wrappers `cxt claude` and
  `cxt codex`. Start Claude Code and Codex the way you normally do.
- `cxt push`, `cxt log`, `cxt fork` and `cxt doctor` now mean what this
  reference describes.
- The Git hooks are replaced by ones that only wake the collector, as described
  under `cxt hooks`. Nothing of cxt can stop a branch from being created any
  more.
- The capture files an earlier version kept under `.cxt` (`objects/` other
  than `objects/settingsobjs/`, `refs/`, journals) are not read and not
  changed, and can be deleted. Keep `.cxt/sessions`, the remote configuration
  `.cxt/config`, the mark `.cxt/HEAD`, the settings backups
  (`.cxt/settings-backups.json` and `.cxt/objects/settingsobjs/`),
  `.cxt/secrets-baseline.json` and `.cxt/locks/`: this version uses them.
- Before the server stops keeping captures, run `cxt push` once on every
  computer you worked on, so that the sessions recorded there are on the
  server in the new form.

## Machine failures

A command given `--json` that fails writes one JSON object on standard error:
`{"error": {"version": 1, "code": ..., "phase": ..., "message": ..., "retryable": ..., "exit_code": ..., "mutation_state": ...}}`.
The process exits `2` for arguments that were rejected before anything ran,
`130` when it was cancelled, and otherwise with a code that tells apart a
change underneath the command, damaged input, and a failure that needs
attention.
