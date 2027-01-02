# Installing CXTHub

This guide covers the `cxt` client, source builds, upgrades, removal, and the
separate `cxtd` server.

> [!WARNING]
> CXTHub is alpha software. Back up important data, and know who can read a
> repository before you connect it: a connected repository uploads the
> conversations of your coding-agent sessions.

## Choose what to install

| Goal | Recommended path |
|---|---|
| Use CXTHub in a Git repository | Install the published `cxt` CLI |
| Contribute to CXTHub | Build the repository from source |
| Run a local development server | Build `cxtd` from source |
| Operate an internet-facing server | Review the source deployment templates and the operator requirements in [SECURITY.md](../SECURITY.md) |

The published release installer installs **only the `cxt` client**. It does not
install `cxtd`, the web application, PostgreSQL, or cloud infrastructure.

## Requirements

Published `cxt` binaries support:

- macOS on arm64 or amd64;
- Linux on arm64 or amd64;
- Windows 10 or 11 on x64 or Arm, from cxt 0.4.0
  ([Install on Windows](#install-on-windows));
- Git 2.28 or newer (on Windows, Git for Windows);
- at least one supported coding agent, Claude Code or Codex, whose session
  records `cxt` reads; and
- the `sqlite3` program, when Codex is used: `cxt` reads Codex's thread
  databases through it. Without it, Codex threads are listed as unread.

The installer also requires `curl`, `tar`, and either `sha256sum` or `shasum`;
the Windows installer PowerShell and the `ssh-keygen` of OpenSSH 8.1 or later,
which Git for Windows has ([Install on Windows](#install-on-windows)).

Source builds additionally require:

- Go 1.26.12 or newer for `cxt` and `cxtd`;
- Node.js 22 and npm for the web application; and
- PostgreSQL 16 for PostgreSQL adapter and migration testing.

PostgreSQL API, MCP, and worker processes verify the schema at startup; they do
not create or upgrade it. Prepare it with the separate operator command before
serving, and keep migration credentials out of runtime services. Follow
[database migration ownership](DATABASE_MIGRATIONS.md) for the coordinated
procedure. Filesystem-only local development does not need a SQL migration.

## Install the latest release

The installer detects the operating system and architecture, downloads the
matching GitHub Release archive, verifies it against `checksums.txt`, and
installs `cxt`:

```bash
curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh
```

`https://cxthub.io/install` and `https://cxthub.io/install.ps1` lead to the
same two scripts: each answers with a temporary redirect (307) to the file in
`distrib/` on the main branch, which `curl -L` and PowerShell's `irm` follow.

The destination is selected in this order:

1. `CXT_INSTALL_DIR`, when set;
2. `/usr/local/bin`, when writable; or
3. `$HOME/.local/bin`.

A selected directory that does not exist yet is created, `CXT_INSTALL_DIR`
included.

When the selected directory is not already in `PATH`, the installer adds a
marked entry to the appropriate shell startup file. It warns when another
`cxt` comes first on `PATH`, because `cxt` would then run that file instead.

When it runs in a terminal and not as root, and the installed cxt is 0.3.2 or
later, the installer then asks once whether cxt may install updates by itself
(`cxt update auto ask`). The answer can be changed at any time with
`cxt update auto on` or `cxt update auto off`.

Verify the installation:

```bash
cxt --version
cxt --help
```

The version should match a published
[CXTHub release](https://github.com/wnsdy95/cxthub/releases).

## Install on Windows

cxt runs on Windows from cxt 0.4.0 on, from the release's
`cxt_windows_amd64.zip` or `cxt_windows_arm64.zip`. Install it with
`distrib/install.ps1`, in PowerShell (Windows PowerShell 5.1 or PowerShell 7),
**not** as administrator:

```powershell
irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex
```

It:

1. finds the latest release as cxt does (or takes `CXT_VERSION`);
2. verifies the signature of the release's statement `cxt-release-2.txt`
   against the cxt release keys the script holds, the keys of
   [`distrib/allowed_signers`](../distrib/allowed_signers), and takes from
   the statement the zip for this computer and the sha256 of it and of its
   `cxt.exe`: `cxt_windows_arm64.zip` on Windows on Arm, or, when a release
   has no Arm program, the x64 one, which Windows 11 on Arm also runs
   (Windows 10 on Arm does not, and needs the Arm zip);
3. refuses unless the zip and `cxt.exe` have those sha256s and the zip holds
   exactly `cxt.exe`, `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES.md`, and,
   with `CXT_SHA256`, unless `cxt.exe` has that sha256 too;
4. starts the new `cxt.exe` (`cxt version`) before it replaces anything, so
   that Microsoft Defender or Smart App Control stop it there if they do. A
   download through PowerShell carries no "downloaded from the internet"
   mark, so SmartScreen does not check it;
5. installs it as `%LOCALAPPDATA%\Programs\cxt\cxt.exe`, or into
   `CXT_INSTALL_DIR`. A `cxt.exe` that is running, for example the collector,
   is moved aside rather than overwritten, and removed by a later install
   once it has ended; an install that stopped halfway is repaired by the
   next one;
6. adds the folder to your user `PATH`. Open a new terminal, and restart
   Claude Code and your editor, so that they find `cxt`.

It verifies with `ssh-keygen` from OpenSSH 8.1 or later: the one on `PATH`
(Windows' OpenSSH Client, under Settings, System, Optional features), and
otherwise Git for Windows' own (`C:\Program Files\Git\usr\bin\ssh-keygen.exe`),
which is recent. `ssh -V` names the version of the one on `PATH`; the 7.7 of
early Windows 10 versions cannot verify. Without an
`ssh-keygen` that can, it refuses unless `CXT_SHA256` is set, and then
installs only the `cxt.exe` with that sha256, checking the zip against
`checksums.txt`.

In an administrator's PowerShell it refuses unless `CXT_INSTALL_DIR` names
the folder: files an administrator writes belong to the Administrators group,
which would keep your own `cxt` from replacing them. It asks nothing about
automatic updates: cxt does not install updates by itself on Windows yet.

To update, run `cxt update`. Once a day the collector looks whether a newer
release is out and says so; it installs nothing by itself. `cxt update`
refuses in an administrator's terminal and as a service account, for a
`cxt.exe` that is not yours, and for one under `Program Files`,
`ProgramData` or the Windows folder, or that winget, the Microsoft Store,
Scoop or Chocolatey installed: update those as they were installed. The
registry value `HKLM\SOFTWARE\Policies\cxt\AutoUpdate` takes the place of
`/etc/cxt/update.json` ([Automatic updates](CLI.md#automatic-updates)).
Running the install command again also updates cxt, and puts back a
`cxt.exe` that an update stopped halfway left missing.

Set the variables in the same PowerShell first, for example to pin a release
and its program. Take the sha256 of `cxt.exe` only from a `cxt-release-2.txt`
whose signature you checked
([SECURITY.md](../SECURITY.md#checking-a-release-by-hand)); a value from
anywhere else checks nothing:

```powershell
$env:CXT_VERSION = 'v0.4.0'; $env:CXT_SHA256 = '<sha256 of cxt.exe>'
irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex
```

`CXT_VERSION`, `CXT_SHA256`, `CXT_INSTALL_DIR` and `CXT_REPO` mean what they
mean for the macOS and Linux installer ([below](#install-a-specific-version)).
A relative `CXT_INSTALL_DIR` is taken in the current folder. In Git Bash, the
macOS and Linux installer prints the PowerShell command instead of
installing.

On Windows, Claude Code runs `cxt`'s hooks through Git Bash or PowerShell,
which both find `cxt.exe` on `PATH`. To record Codex sessions, cxt needs the
`sqlite3` program: `winget install SQLite.SQLite`. WSL runs the Linux build:
install it inside WSL with the command above for Linux, and use a clone from
one side only, since cxt on Windows and in WSL do not see each other's locks.
Repositories in folders OneDrive syncs are not supported yet. `cxt doctor`
says when either applies.

## Install a specific version

Pass `CXT_VERSION` to the shell that executes the downloaded installer:

```bash
curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install |
  CXT_VERSION=v0.1.0 sh
```

To install into a specific directory:

```bash
curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install |
  CXT_VERSION=v0.1.0 CXT_INSTALL_DIR="$HOME/.local/bin" sh
```

`CXT_VERSION` must include the leading `v`. `CXT_REPO=<owner>/<repository>` may
be used when testing a compatible fork with the same release asset layout.

`CXT_SHA256=<64 hex digits>` pins the program itself: the installer installs
nothing unless the `cxt` in the archive has that sha256. `checksums.txt` comes
from the same release as the archive, so it shows only that the download is
complete. When cxt cannot replace its own file, it prints the install command
with `CXT_VERSION` and `CXT_SHA256` taken from the release statement whose
signature it verified:

```bash
curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install |
  CXT_VERSION=v0.3.3 CXT_SHA256=<sha256 of the program> sh
```

## Manual archive installation

If running a remote script is not acceptable, download the archive and
checksum file from the GitHub Release page. Choose one of:

```text
cxt_darwin_arm64.tar.gz
cxt_darwin_amd64.tar.gz
cxt_linux_arm64.tar.gz
cxt_linux_amd64.tar.gz
```

For example:

```bash
CXT_VERSION=v0.1.0
CXT_ASSET=cxt_darwin_arm64.tar.gz
CXT_RELEASE_URL="https://github.com/wnsdy95/cxthub/releases/download/$CXT_VERSION"
CXT_TEMP_DIR="$(mktemp -d)"

curl -fsSL -o "$CXT_TEMP_DIR/$CXT_ASSET" "$CXT_RELEASE_URL/$CXT_ASSET"
curl -fsSL -o "$CXT_TEMP_DIR/checksums.txt" "$CXT_RELEASE_URL/checksums.txt"
```

Verify the archive on macOS:

```bash
cd "$CXT_TEMP_DIR"
grep " $CXT_ASSET\$" checksums.txt | shasum -a 256 -c -
```

Or on Linux:

```bash
cd "$CXT_TEMP_DIR"
grep " $CXT_ASSET\$" checksums.txt | sha256sum -c -
```

Only continue after verification succeeds:

```bash
tar -xzf "$CXT_ASSET"
mkdir -p "$HOME/.local/bin"
install -m 0755 cxt "$HOME/.local/bin/cxt"
"$HOME/.local/bin/cxt" --version
```

On Windows, download `cxt_windows_amd64.zip` or `cxt_windows_arm64.zip`,
check it and the `cxt.exe` inside it against the signed `cxt-release-2.txt`
as [SECURITY.md](../SECURITY.md#checking-a-release-by-hand) shows, and only
then put that `cxt.exe` into a folder on your `PATH`.

Add `$HOME/.local/bin` to `PATH` if needed. The checksum protects against
corruption or an unexpected archive; it is distributed from the same GitHub
Release as the archive and is not a separate publisher signature. From v0.3.2,
each release also carries `cxt-release.txt`, signed by the owner's release key.
Releases signed since Windows support was added also carry `cxt-release-2.txt`,
which lists the Windows programs too from cxt 0.4.0 on;
[SECURITY.md](../SECURITY.md#checking-a-release-by-hand) shows how to check
them and the program inside the archive.

## Set up a repository

Run `cxt` inside an existing Git repository. A User or Organization directly owns each
Repository. Use the canonical address shown in the web UI:

```bash
cd /path/to/code-repository
cxt setup https://<host>/<owner>/<repository>
```

`cxt setup` is idempotent and performs:

1. making the repository's `.cxt` folder and its mark (`.cxt/HEAD`) when they
   are absent;
2. browser-based login and verification of the repository address;
3. registration of the connection with the server;
4. managed Git hook installation;
5. Claude Code and Codex hook registration when available, with the CXTHub
   MCP server beside the hooks; and
6. team settings pull when authenticated.

It preserves existing provider hooks while adding the CXTHub entries. Claude
Code settings are written under the repository's `.claude/` directory. Codex
hooks are merged into `~/.codex/hooks.json`; Codex may require a one-time `/hooks`
approval.

The CXTHub MCP server of the repository's server (`https://mcp.cxthub.io/mcp`
for `cxthub.io`, `<origin>/mcp` for a self-hosted one) is added under the
name `cxt` to the repository's `.mcp.json` for Claude Code and as an
`[mcp_servers.cxt]` table at the end of `~/.codex/config.toml` for Codex, when
`~/.codex` exists. A file that already names a server of that address, or a
server named `cxt`, is left as it is, and so is every other entry. Claude
Code asks once before it uses a server from `.mcp.json`, and `/mcp` signs in;
Codex signs in with `codex mcp login cxt`. To remove the server, delete the
`cxt` entry from `.mcp.json` or the table from `config.toml`.

Setup uploads nothing itself, and it neither starts an agent nor adds anything
to a conversation. An existing `origin` that points to another repository is
kept, and setup stops instead of replacing it. See the
[setup reference](CLI.md#cxt-setup) for each step.

### What happens after setup

`cxt` reads the session records Claude Code and Codex keep on your computer,
and Git. It cuts each session at the commits it made and uploads one report
per session, with the session's conversation after masking. Hooks only wake
that reading:

- the five managed Git hooks (`post-commit`, `post-checkout`, `post-merge`,
  `post-rewrite`, `pre-push`); and
- the agent hooks at the end of a turn and of a session.

A hook is never what is read, so a hook that did not run is made up for by the
next one that does. The automatic upload covers sessions recorded since it
first ran in the repository. Run `cxt push` once to upload earlier sessions,
and `cxt doctor` at any time to see what does not fit. Turn the automatic
upload off with `cxt config segments.auto off`; see
[automatic upload](CLI.md#automatic-upload).

On the server a session is read by the account that uploaded it. A part of it
opens to whoever may view the repository once the commit it explains is pushed.
You can [show it to your teammates
earlier](ARCHITECTURE.md#showing-teammates-what-is-not-pushed). The repository
page in the web opens on the **Sessions** tab.

The Codex hook registration is global, but `cxt` acts only where `cxt init` or
`cxt setup` wrote the `.cxt/HEAD` mark. In any other Git repository the hook
does nothing and does not create `.cxt`. If a `.cxt` directory exists without
that mark, the next hook leaves its contents as they are and adds `.cxt/` and
`.cxtsecrets` to `.gitignore` and `.git/info/exclude`.

The agent hooks apply to both provider CLIs and supported app surfaces:

- Codex app and Codex IDE sessions that run Codex lifecycle hooks;
- Claude Desktop's **Code** tab, which runs the Claude Code engine; and
- ordinary Claude Code and Codex terminal sessions.

Start Claude Code and Codex the way you normally do; nothing has to be launched
through `cxt`. Linked worktrees use the one `.cxt` folder of the primary
repository, while each worktree keeps its own Git branch.

At session start and at a prompt, a hook tells the session what the newest
commits of the branch its folder is on did, once for each branch the session
comes to. It reads the newest eight commits from the folder's own Git: three
with their message and the files they changed, five in one line. At those
three it adds the last answer of the session that made the commit, which it
asks the server for. The text is at most 8,000 characters and leaves out what
those sessions were asked and planned. No conversation is copied into the
session. When the server does not answer, the commits are given at once and
the sessions at a later prompt. At session start the hook also gives a short
note: when the CXTHub MCP tools are available, read the session of the commit
that last changed the lines about to change with `session_commit`, search
earlier decisions with `session_search`, and read recent work along a branch
with `session_summaries`. It names the repository as those tools take it.

Claude Desktop's general **Chat** tab does not run Claude Code lifecycle hooks
and is outside this integration.

To let the Codex app or the Claude app read sessions that are on the server,
use the default product connector at `https://mcp.cxthub.io/mcp` (or the
corresponding self-hosted origin); `cxt setup` adds it for Claude Code and
Codex as described above. This is an OAuth-protected Streamable HTTP
service; it is separate from the hooks and from the `cxt` CLI. See
[MCP connections](MCP.md) for setup, permissions, and deployment boundaries.

To set up a repository without a server:

```bash
cxt init
```

Nothing is uploaded without a server. `cxt segments` still shows the sessions
of the folder cut at their commits, from this computer alone.

To skip browser login during setup (requires an existing credential or
`CXT_TOKEN` for private repositories):

```bash
cxt setup https://<host>/<owner>/<repository> --no-login
```

See the [CLI reference](CLI.md) for manual setup and all commands.

## Update or downgrade

Rerun the installer without `CXT_VERSION` to install the latest stable release:

```bash
curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh
```

Rerun it with an explicit `CXT_VERSION` to upgrade, reinstall, or downgrade to
a published version. The installer replaces only the `cxt` executable at the
selected destination. It does not delete repository data, authentication
files, or provider configuration.

With automatic updates on, a downgrade does not stay: the next daily check
finds the newer release and installs it again. To go back to the version cxt
replaced when it last updated itself, run `cxt update --undo` instead, which
also makes automatic updates skip the version it replaced until a newer one
is out. To downgrade with the installer, turn automatic updates off first, and
on again once a fixed release is out:

```bash
cxt update auto off
curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | CXT_VERSION=vX.Y.Z sh
```

After an update:

```bash
cxt --version
cxt --help
```

Review the release notes before moving between versions, especially while the
project is pre-1.0.

## Remove the client

First locate the executable:

```bash
command -v cxt
```

Remove that exact file after inspecting the path. Common installer destinations
are:

```text
/usr/local/bin/cxt
$HOME/.local/bin/cxt
```

On Windows, `(Get-Command cxt).Source` names it; the installer puts it in
`%LOCALAPPDATA%\Programs\cxt`. Delete that folder, and take it out of your
user `PATH` (Settings, System, About, Advanced system settings, Environment
Variables).

If the installer added a shell startup entry, remove the line ending with:

```text
# added by cxt install
```

Client removal does not remove:

- `.cxt/` folders inside repositories, including the copies of what was
  uploaded under `.cxt/sessions`;
- what the automatic upload keeps beside Git's own files (`<git-dir>/cxt/`)
  and in your user cache directory (`cxthub/session-records-v1`);
- `.cxtsecrets`;
- `~/.cxt/` credentials;
- managed Git hooks;
- the `cxt hook` entries in `.claude/settings.json` and `~/.codex/hooks.json`; or
- sessions already uploaded to a server.

Before uninstalling, run `cxt hooks uninstall` inside each repository where the
managed Git hooks should be removed, and remove the `cxt hook` entries from the
agent settings by hand. To take a session off the server, run
`cxt remove <tool> <session> --yes` before uninstalling. Delete local data only
after reviewing it.

## Build from source

Clone the public repository:

```bash
git clone https://github.com/wnsdy95/cxthub.git
cd cxthub
make build
```

This creates:

```text
bin/cxt
bin/cxtd
```

Verify the binaries:

```bash
./bin/cxt --version
./bin/cxt --help
```

Development builds report `cxt dev` unless a version is injected at link time.

To install both Go binaries into `$(go env GOPATH)/bin`:

```bash
make install
```

To build the web application:

```bash
cd frontend/web
npm ci
npm run build
```

Contributor verification commands are documented in
[CONTRIBUTING.md](../CONTRIBUTING.md).

## Run `cxtd` locally

The release installer does not publish or install `cxtd`. Build it from source
with `make build`, then start it with development authentication, on loopback
only, and with the address the web application will have:

```bash
CXT_PUBLIC_URL=http://localhost:5173 ./bin/cxtd serve --addr 127.0.0.1:8907 --data ./cxt-data
```

In a second terminal, start the web application. It sends `/api` to `cxtd`:

```bash
(cd frontend/web && npm ci)
make dev-web
```

`cxtd` has no pages of its own, and `CXT_PUBLIC_URL` is where it sends people:
without it, the sign-in link `cxt` prints leads to `cxtd` itself, which answers
404.

Open `http://localhost:5173`, sign in with any email address and a name, and
create a repository. `cxt setup` connects to a repository that exists; for one
that does not, it stops with `not_found (404)`. Then, in the clone of a test Git
repository:

```bash
cxt setup http://localhost:5173/<owner>/<repository>
```

It prints a sign-in link and a code. Approve the code in the browser you signed
in with. The remote MCP server needs PostgreSQL, also locally; see
[local verification](../deploy/RENDER.md#local-verification).

Development authentication and the filesystem store are for trusted local
testing. `cxtd` refuses an externally bound development-auth server unless the
operator explicitly opts in. Internet-facing installations require production
authentication, TLS, PostgreSQL, backups, rate limits, monitoring, and managed
secrets. See [SECURITY.md](../SECURITY.md).

## Non-interactive environments

The CLI recognizes these environment variables:

| Variable | Purpose |
|---|---|
| `CXT_REMOTE` | API base fallback when no repository `origin` is configured |
| `CXT_TOKEN` | Non-interactive authentication token; takes precedence over stored credentials |
| `CXT_NO_BROWSER=1` | Do not attempt to open a browser during device login |
| `CXT_SECRETS_PASSPHRASE` | Passphrase fallback for `cxt secrets push|pull` |

Do not print tokens or passphrases in CI logs. Prefer a secret manager and the
smallest repository-scoped permissions available.

## Troubleshooting

### `cxt: command not found`

Open a new shell after installation, source the startup file named by the
installer, or add the installation directory to `PATH`. On Windows, open a new
terminal, and restart Claude Code and your editor: programs started before the
install keep the `PATH` they started with.

### Repository URL rejected

Use an HTTP or HTTPS URL with owner and repository segments:

```text
https://<host>/<owner>/<repository>
```

The server resolves this display address before the CLI stores its connection.
Existing two- and three-segment connections keep their original repository IDs.
Three-segment addresses only resolve when registered as exact migration aliases;
arbitrary extra path segments are rejected. Credentials, query strings,
fragments, and one-segment paths are rejected. New connections require a
reachable server and sufficient access; existing remotes are not rewritten.

### Sessions do not appear on the server

Run `cxt doctor` inside the repository. It reads this computer and the server,
changes nothing, and gives for each finding the command that puts it right:
for example `cxt setup` when the repository is not connected, `cxt login` when
the login is missing, or `cxt push` when the automatic upload has not run yet.
A session belongs to the repository when a working folder its records name is
inside one of the repository's worktrees.

### Login cannot open a browser

Run with `CXT_NO_BROWSER=1` to print the approval URL, or use the manual token
fallback:

```bash
cxt login <token>
```

Prefer the browser device flow because a token supplied as a command argument
may remain in shell history.

### `cxtd` refuses to bind

Development authentication is intentionally restricted to loopback. Use
`127.0.0.1` for local testing or configure production authentication before
binding to an external interface.

## Upgrading the ownership model

Existing installations must follow the coordinated backup and migration steps in
[Repository ownership upgrade](REPOSITORY_ORGANIZATIONS.md#upgrade-and-recovery).
The migration preserves content repository IDs and existing CLI remotes while
flattening old containers into independently owned repositories.

## Invitation email with Resend

The backend reads `.env` from its working directory on `cxtd serve` startup.
For the repository's local daemon, this is the repository root:

```sh
cp .env.example .env
chmod 600 .env
```

Set `RESEND_API_KEY` in that file, then restart `cxtd` (for local dogfooding,
`bash scripts/dogfood-daemon.sh restart`). With no key, inbox and link invitations
continue to work. The key belongs only to the backend: never use `VITE_` or put
it in a frontend environment file.

The default sender is a `noreply` address at `notification.cxthub.io`. Its domain must first be
[verified in Resend](https://resend.com/docs/dashboard/domains/introduction).
If your account uses another verified domain, set `RESEND_FROM`. `CXT_WEB_URL`
can override the invitation link origin: its default is `http://localhost:5173`
for a loopback backend and `CXT_PUBLIC_URL` for a hosted backend. A custom
frontend port or domain needs that override. Hosted links require HTTPS.

The e-mails are the templates of the design system, in
`backend/internal/app/emailtemplate/templates`. Every address in them, also the
one of the logo (`/email-logo.png`, which the web app serves), is at that
origin, so deploy the web app first. `CXT_CONTACT_EMAIL` is the address they name
for answers; without it they name the contact address of cxthub.io's terms, so
set your own on another installation.

An explicit `CXT_ENV_FILE` selects another file; a missing explicit file is an
error. A missing default `.env` is allowed. Existing process variables take
precedence, including an empty key used to disable delivery. The parser supports
literal `KEY=value`, optional `export`, comments, and single/double quotes;
it does not execute shell commands or expand variables. Configuration changes
require a restart. Real `.env` files are ignored by Git.

Only newly created or explicitly renewed Organization/Enterprise invitations
queue mail. Enabling a key never mails the historical inbox. Repository share
links remain share links. Check status in the space's invitation list, using
Refresh when needed. `Resend accepted` means the provider acknowledged the
request, not that the recipient received or opened it. Wrong credentials or an
unverified sender require fixing configuration and renewing the invitation.

One account causes at most 20 invitation e-mails in 24 hours. Beyond that the
invitation is made as usual, no e-mail is queued (`not_sent`), and the inviter
copies its link.

Resend's Free plan sends 100 e-mails a day, until midnight UTC, and 3,000 a
month. When a quota is used up, e-mails wait until midnight UTC and are tried
again, once a day while the month's quota is used up. From 80 of a day's
e-mails on, requests to change a setting wait too, so that invitations still
go. From 90 on invitations also wait: the last ten are for what cannot wait and
for the e-mails that others send with the same Resend account, such as
Firebase's to verify an address at sign-up or to reset a password. Those count
toward the same 100, and this server sees them only in the number Resend tells
it with its own next e-mail. The server logs once a day `e-mail: ERROR: Resend refuses
e-mail until ...: daily_quota_exceeded` (or `monthly_quota_exceeded`).

### What became of an e-mail

Resend tells later whether an e-mail arrived, by a webhook. It needs a server
that Resend can reach and PostgreSQL. Without it everything works, and
`accepted` is all that is known: an invitation that bounced looks sent, and the
year of a deletion counts from a notice that nobody got.

1. In Resend, add a webhook to `https://<the API's own domain>/api/v1/email/resend/webhook`.
2. Choose these five events and no other: `email.delivered`, `email.bounced`,
   `email.complained`, `email.suppressed` and `email.failed`. Do not choose
   opens and clicks: the server does not use them, and they would be data
   about readers.
3. Put the webhook's signing secret, which begins with `whsec_`, into
   `RESEND_WEBHOOK_SECRET` of the API, and restart it. Without a secret the
   address answers 404. A secret that cannot be right stops the start.
4. Send an invitation to `bounced@resend.dev`, Resend's own test address. The
   invitation shows `attention` with the reason `bounced` after a moment.

Look at the webhook's state in Resend once a month: after deliveries that failed
for long, Resend can switch it off, and nothing here notices. Then switch it on
again and let it deliver the failed events again.

The server keeps, for each e-mail, Resend's ID, the newest event and its time:
no address and no text of the provider. It forgets them after 90 days, except
for what is deleted and can still be restored.

## Opening free trials

Where billing is on, the [free trials of the paid plans](PRICING.md#trials) open
by themselves on 2027-01-07 at 00:00 in Seoul (2027-01-06T15:00:00Z), when the
terms that name them take effect. `BILLING_TRIALS_FROM` in the API's environment
changes that:

- an RFC 3339 time, such as `2027-02-01T00:00:00Z`: trials can be started from
  that moment on;
- `off`: trials are closed and nothing about them shows. No new ones start, and
  the ones that run go on to their end;
- anything else: trials are closed, and the log says so. Billing stays on.

The reminder before a trial ends needs [e-mail](#invitation-email-with-resend).
Trials must not be open while a server of a release that cannot start them still runs,
and do not go back to such a release afterwards.

## Deleting an account on request

There is no button for it. A person asks by e-mail, and the operator does it
with `cxt-admin account`. The person must be told what became of the request
**within 10 days**, and when it is refused also why and how to object.

### What it does

| Data | What becomes of it |
|---|---|
| Sign-ins, approved apps, tokens, device sign-ins, the account's own log | deleted at once |
| E-mail address, name, nickname, picture, language, settings, computers | deleted at once |
| Links to GitHub and to a company's sign-in, refused requests with their IP addresses | deleted at once |
| Invitations and e-mails to the address, requests to change a setting | deleted at once |
| Roles in organizations, enterprises, teams and repositories, also in deleted ones that wait | deleted at once |
| Personal repositories | deleted for good; the API's worker deletes the content within minutes |
| Deleted repositories, organizations and enterprises nobody else owns | deleted for good, without the wait |
| Plans the person pays for | cancelled at PayPal; another space keeps its plan until the period that was paid ends. One that was paused with a deleted space charges nothing, and the API's worker cancels it at the latest when that period ends |
| Handle | free again; the account is shown as "Deleted account", `deleted-` and eight characters |
| Sessions and notes in other people's repositories | stay there, under "Deleted account", without the names of the person's computers |
| Commits in other people's repositories | stay, with the name and address Git wrote into them |
| Answers given when starting a [free trial](PRICING.md#trials), and every consent to advertising by e-mail | deleted at once |
| Free trials | one of the person's own space ends; one started for an organization, or a repository of it, runs on to its end, with the bare account ID |
| Subscriptions and invoices | stay, with the bare account ID: the law asks for records of payments for five years |
| Audit logs of organizations and enterprises, "who did it" fields | stay, with the bare account ID; the audit log of an organization or enterprise deleted for good goes one year after that |
| E-mails at Resend (address, subject and text) | not deleted by the command; gone when Resend's own period for sent e-mails ends |
| Error reports at Sentry | nothing to delete: they carry no account ID, name, address or IP address ([Telemetry](TELEMETRY.md)) |
| Analytics at PostHog | nothing to find the person by: only a random ID of the browser, never linked to the account; they can clear it under **Analytics choice** |
| The request and the answers in the mailbox | kept for three years after the last answer, then deleted by the operator (step 8) |

The row in `users` stays, emptied. Its ID is Firebase's and leads to nobody
once the account is deleted there.

It is refused while the person is the only owner of an organization or
enterprise, or the owner of an organization's repository (they hand it over or
delete it first), while an operator contract pays for their own space, and
while a legal hold keeps something only they could restore.

### Who asks

The person proves that the account is theirs by answering a message sent to
the account's own e-mail address. That is enough for the account and its
personal repositories, which are deleted for good at once. An online meeting
takes its place only when the answer is not enough: there is none, the address
is no longer the person's, or something in it raises a doubt. Nobody is refused
only because they cannot sign in any more.

An organization or enterprise that was deleted before, less than three months
ago, or a repository in one, ends with the account only after an online
meeting. The report then says `meeting_needed`. Without the meeting the account
is deleted once those three months are over. A personal repository that was
deleted before needs none.

### Steps

Days count from the request.

The database of the hosted service is closed to the outside. For every run,
also one that only looks, open it for the operator's own IP address as
[RENDER.md](../deploy/RENDER.md#upgrading-a-0170-database-to-0171) says for
the backup, and close it again right after.

1. **Day 1.** Look at what it does. It changes nothing.

   ```sh
   cxt-admin account --username NAME
   ```

   The report counts rows and names spaces, never an address. `other_people`
   says how many others use a personal repository: they lose it too, and the
   command sends them no e-mail.
2. **Day 1.** Answer the person: what will be deleted, what stays, and what
   `refused_by` lists, with how to solve it. Say that commits in other
   people's repositories keep the name and address Git wrote into them. When
   others use a personal repository, ask the person to tell them. Send this
   **to the account's own address**, whatever address the request came from,
   with a random code of at least eight characters, and ask for an answer that
   repeats the code. Never send the code to another address. Agree on an online
   meeting when the report says `meeting_needed`.
3. **Until day 7.** Compare the code in the answer: the sender's address alone
   proves nothing. Hold the meeting when one is needed. Then cancel each plan
   the report lists in PayPal's dashboard, and wait until the webhook has set it
   to `CANCELLED` here, which the report shows. Check everything:

   ```sh
   cxt-admin account --id ID
   ```

   Go on only when the last lines say `ready` and `refused_by` is empty. After
   `not ready: ...` solve what it names first: once step 4 is done the person
   can no longer sign in to do it.
4. **The same day.** Delete the account in Firebase and note the time. Wait two
   hours: a sign-in token stays valid for up to an hour, and a sign-in would
   fill the account again.
5. Run it, as the migration principal. After a failure the same command goes
   on. It needs no PayPal credentials when step 3 cancelled the plans; the
   second way is to give it the API's `PAYPAL_` variables, also in step 3, and
   it cancels them itself.

   ```sh
   cxt-admin account --id ID --confirm NAME --answered 2026-12-31 --sign-in-deleted 2026-12-31T09:00:00Z --apply
   ```

   With a meeting, add `--meeting 2026-12-31`, or give it in place of
   `--answered`.
6. Write the line it prints (the account ID, the date, and the date of the
   answer or the meeting) in the list of finished deletions, which is kept
   **outside the database**. Nothing else belongs in that list. Audit logs of
   organizations say only "account deleted on request".
7. **By day 10.** Tell the person that it is done. Say what still runs after
   that: backups hold the data for 30 more days, and erasing it there can take
   days or weeks more; a plan of another space ends with the period that was
   paid.
8. **Three years after the last answer**, delete the request and the answers
   from the mailbox. Until then they stay there, as the privacy policy says.

The person hears the result within 10 days of the request. When the account is
not deleted by then, because an organization has not been handed over for
example, tell them the reason and how to object.

### After a backup was restored

A backup from before a deletion brings the account back. Before the API is
opened again, repeat every deletion of the list that is newer than the backup.
The report shows the handle. `--done-on` asks for no proof, so it is only for
this case; it refuses an account that is not older than the day it names:

```sh
cxt-admin account --id ID
cxt-admin account --id ID --confirm NAME --done-on 2026-12-31 --apply
```

### New tables

A test fails for every new column that names an account, an address or a
computer until `accountDeletedRows`
(`backend/internal/adapters/store/postgres_account_removal.go`) or the test's
list of what stays decides it.
