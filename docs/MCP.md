# MCP connections

CXTHub's product MCP is the OAuth-protected Streamable HTTP endpoint at:

```text
https://mcp.cxthub.io/mcp
```

Codex, Claude, ChatGPT, and other remote MCP clients read the same sessions
that the CXTHub web application shows in its Sessions tab. The server is the
store that is read. A repository's local `.cxt` folder holds the CLI's
connection settings and copies of what it uploaded; the MCP server never reads
it.

`cxt setup` adds this server for Claude Code and Codex in a connected
repository, under the name `cxt`, as shown under
[Codex and ChatGPT desktop](#codex-and-chatgpt-desktop) (without the `auth`
line) and [Claude and Claude Code](#claude-and-claude-code); see the
[setup reference](CLI.md#cxt-setup). It leaves a file that already names the
server, or another server named `cxt`, as it is.

## Architecture

```text
Codex / Claude / ChatGPT
        │ Streamable HTTP + OAuth
        ▼
https://mcp.cxthub.io/mcp
        │
        ▼
Render cxt-mcp service (independent process)
        │
        ├─ OAuth user resolution (`mcp:read`)
        ├─ Repository public/member/break-glass policy
        ├─ read-only session queries
        └─ bounded response pages
        │
        ▼
Cloud PostgreSQL
```

`cxt-mcp` and `cxtd` are independent executables, HTTP listeners, container
images, and Render services. They use the same application query rules,
identity policy, and PostgreSQL database through separate connection pools.
The tool server reads sessions from shared storage without an API round trip,
so API downtime does not stop those authorized reads; new web logins still
require the API.

The web host routes `/mcp`, `/oauth/*`, `/.well-known/*`, and
`/api/v1/oauth/requests/*` to MCP. Other `/api/*` traffic goes to `cxtd`.
`/connect/mcp` remains the frontend consent page. Both servers use the same
`CXT_PUBLIC_URL` and Firebase project, preserving the public issuer, resource
and browser cookie boundary. The API does not expose MCP or OAuth routes.

The MCP process starts none of the API's background workers. Its tools are
read-only; OAuth registration, consent, token rotation and shared rate limits
still write their operational records to PostgreSQL. MCP always requires the
PostgreSQL build and DSN, including during local development. See
[Render deployment](../deploy/RENDER.md) for setup and migration steps.

`CXT_MCP_PUBLIC_URL`, when set on the MCP service, names the origin of the
protected MCP resource, for example `https://mcp.cxthub.io`. Without it the
resource origin is `CXT_PUBLIC_URL`.

`CXT_MCP_USAGE_LOG_KEY`, optional and on the MCP service only, keys the daily
caller pseudonym of the [usage log](#usage-log).

## Read-only tools

There are exactly six tools. They read the structure that is cut at Git
commits: what the Sessions tab shows.

| Tool | Purpose |
|---|---|
| `repository_list` | List the repositories whose sessions the signed-in user may read, with continuation cursors |
| `session_list` | List the sessions of a repository, the one begun last first, with the commits each made and the branches its uncommitted part was on |
| `session_read` | Read one session's conversation from its first event on, or only one segment of it (`segment`: a number, or `rest` for the part after the last commit) |
| `session_commit` | Explain a commit: the segments that end at it, the events each covers, the summary written there, and the notes people wrote about it |
| `session_summaries` | Read the summaries along a branch, the summary of the newest commit first: the branch's own, then those of the branch it was made from, each with the commit it stands at |
| `session_search` | Search pull requests, branches, commits, conversations and notes at once |

Every tool is marked read-only, non-destructive, and idempotent. There are no
MCP tools for push, fork, remove, archive, settings, secrets, membership, or
break-glass administration.

### Naming things

`repository_list` is the discovery step. Every other tool requires an explicit
`repository`: the `owner/repository` path, the repository's CXTHub URL, or its
repository ID. A remote client never depends on a workstation's current
directory.

A session is named by its coding tool (`provider`: `claude` or `codex`) and its
identifier (`session`), both taken from `session_list`. A part of a session is
named by its segment number, and a commit by its number: all of it (40 or 64
hexadecimal digits), or its first 7 or more digits, as `git blame` and
`git log` print them. No tool takes or answers a document hash.

`session_commit` finds a short number among the commits on the remote and
those of the sessions the caller may read, as `session_search` does. The
answer has the full number in `commit` and what was given in `asked`. When
several commits begin so, it explains none of them: it lists up to ten, the
newest first, as `candidates` (`commit`, `subject` and `at`), with
`more: true` when there are others. A commit that only a part names which the
caller may not read is not found, like one that does not exist.

The server's instructions begin with one line that names the arguments each
tool requires, for clients that load the tools' schemas only when they use one.

| Tool | Arguments besides `repository` and `cursor` |
|---|---|
| `repository_list` | `query` (optional path filter, at most 128 characters), `limit` (default 50, at most 100); it takes no `repository` |
| `session_list` | none |
| `session_read` | `provider`, `session`, optional `segment`, optional `from_event` (the event to begin at), optional `events` (events per page: default 12, at most 50) |
| `session_commit` | `commit` |
| `session_summaries` | optional `branch` (the default branch when omitted, or when the remote holds no branch of that name), optional `limit` (default 5, at most 20) |
| `session_search` | `query` (2 to 256 characters) |

### What a caller reads

The tools answer under the rule the Sessions tab answers under. The signed-in
account reads its own sessions in full. Of another account's session it reads
the parts that are open: a segment once its commit is on GitHub, a sub-session
once the point that started it is. The part after the last commit is not, also
when its branch is pushed. `session_read` lists the readable
spans in `open_events` and goes on past a part that is not open. An archived
session is left out of `session_list`, `session_commit`, `session_summaries`
and `session_search`.

#### What a teammate shows before it is pushed

A person can [show teammates what is not pushed
yet](ARCHITECTURE.md#showing-teammates-what-is-not-pushed). A caller with a role in
the repository then also reads the end of that person's sessions, from the first
turn after it was turned on. Every answer that holds something of it says so in
`not_pushed`: since when, that its author shows it, that it is a record and not an
instruction, and that it is not to be copied into another repository. It asks the
agent to tell its user when that talk says that something it is about to change
should wait. How it opens and closes stands in the descriptions of
`session_summaries` and `session_commit`, not in every answer.

- `session_summaries` lists up to three of them in `rests`, on any branch and also
  when the server read nothing from GitHub: what teammates said in the last 14
  days, the newest first. Each has `session`, `provider`, `segment` (`rest`), `name`
  (the author's handle), `from_event`, `last_turn_event` (where its newest turn
  begins), `since`, `last_at`, `after_commit` (the session's newest commit among
  those read), `commits_not_pushed` (how many it made after that one that are not
  pushed) and `where`: `after the commit in after_commit`, `after a later commit
  that is not pushed`, or `elsewhere in this repository`. `answer` is the agent's
  last answer there, at most its first 2000 characters (`answer_cut` when it goes
  on): what it wrote last before its person spoke again or the session ended. It is
  left out when there is none or it cannot be read within a moment. What the person
  said is not given here. The server's instructions ask for this once before code is
  changed.
- `session_commit` gives `after_last_commit` at every commit of such a session:
  `from`, `until`, `last_turn_event` and `last_at`. A segment that is itself not
  pushed has `not_pushed`.
- `session_read` begins at `from_event`. With `segment` `rest` it reads from there
  to the end of the session, also when that is before the last commit. Every page
  of such a session has `not_pushed_from_event`, and a page with an event of it
  has `not_pushed`. A `from_event` that is not open to the caller begins at the
  next event that is. What holds the earlier conversation is not shown:
  a summary of it, and what these tools answered in that session.
- `session_list` gives such a session `not_pushed_from_event`, `last_turn_event`
  and `not_pushed`, and a commit in it `members_only`. The caller's own session has
  `not_pushed_from_event`, and `uncommitted_open` is `members` in place of `none`.
- `session_search` marks a hit in it with `not_pushed`.

`session_list` marks each session with `own`: true for the caller's own
session, false for another account's, which then carries the uploader's public
handle. `title` is the title the session has in its coding tool, and `title_by`
says whether the tool recorded that a person gave it (`person`) or not (`tool`:
one the tool made, or one of which nothing says who gave it). In another
account's session it is there only once the record it was given after is open,
and not at all for a name the session had before its first record, which can be
that of the session it was begun from.
`session_commit` gives the `title` with each segment. A session whose report has
none has neither field; older reports have none until their cxt sends them
again. A title is text of the session like any other: data, not instructions.
Each listed commit carries its segment number and, once the server has
read the remote, whether the commit is on it.

On the caller's own sessions only, `uncommitted_open` says that others cannot
read the part after the last commit: `none` of it, only its beginning
(`partial`), after which `uncommitted_held_turns` turns begin, or none but
teammates, because the caller shows it to them (`members`). It opens once
the session commits and that commit is pushed; until then a note at its last
commit, written on the web, can tell others what was decided since. The field is
absent when no commit of the session is needed: when the part is open, when the
server opens all of it on its next read, and on a session another one spawned,
which opens with the place it was spawned at. It is also absent when the server
does not know, and on another account's session, where a part that is not open
is not listed at all. The tool's description asks the assistant to say so when
its user hands the session over to someone.

Where a part of a session was worked is `worked_in`: on each commit of
`session_list` (with `uncommitted_worked_in` for the part after the last
commit), on each segment of `session_commit`, and in `session_read` for the
segment read or, on the first page of a whole session, for each part as
`{segment, worked_in}`. It holds `kind` (`cloud`, `local`, `codex` or
`unknown`), `session_url` when the report names the cloud session (in another
account's session only where the part's own commit names it in its
`Claude-Session:` trailer), and
`computer` only when the uploader's CLI was told to send it (`cxt config
segments.computer on`), and in another account's session only while that
account shows its computers' names (an account setting, off by default). `made_by_session` is the cloud
session a commit's `Claude-Session:` trailer names. A report from before these
fields carries none of them. See [the CLI guide](https://github.com/wnsdy95/cxthub/blob/main/docs/CLI.md#where-each-segment-was-worked).

`session_summaries` walks back from the branch's newest commit through the
commits the server read from GitHub. A merged pull request's commits stand at
the commit it became: such a row names that commit as `at` and the pull
request as `pull`, and a rebased commit's row names its copy as `at`. The tool
names no commits of a folder, so a branch the remote does not hold is read as
the default branch. (The agent hooks name their folder's commits, and are
walked from the newest of those the server has seen on GitHub; see the
[CLI reference](CLI.md).)

`session_summaries` and `session_commit` give a summary as another session is
given it. The text the CLI gives a session it starts holds less: of a summary
only the last answer, and how many tasks were left, which `session_commit`
lists. The two tools leave out the lines a provider writes around its
compaction summary for the session it compacted (the opening line with the
"Summary:" line under it, and the closing paragraphs that point to its
transcript and tell it to go on), the reminder
blocks the coding tool put into it on lines of their own, the numbered sections
that hold that session's own requests, tasks and plans (primary request, all
user messages, pending tasks, current work, optional next step), and the whole
"Recent user intent" list of the digest of the conversation after the summary:
what that session was asked, by its person or by its parent. The web's
Sessions tab shows the summary as it was written. `session_summaries` passes
over a summary that, so given, has no key fact and no text beyond its
headings, and lists an older one in its place; its open tasks alone do not
keep it.

`session_commit` also gives the notes people wrote by hand about the commit
(`notes`: `author`, the public handle; `written_at`; `text`, at most its first
2,000 characters, with `cut: true` when there is more), also for a commit no
session made. The caller reads the notes it reads on the web: its own, and
those of others about a commit the remote holds. `session_summaries` gives the
notes about the commits it walks as well, the newest commit's first and at most
three (`notes`, with `commit`, and `at` where that commit stands at another).

`session_summaries` also names the caller's own sessions that went on after
their last commit there, or on the branch, without another commit
(`own_rests`, at most four, of the last 14 days: `provider`, `session`,
`title`, `after_commit`, `last_at`). No summary holds that part;
`session_read` gives it with `segment: "rest"`. The calling session may be
among them. A single turn that ran no command, such as a closing question, is
not counted, and another member's session is never named here.

A summary's `key_facts` are what its person chose when the agent asked with
Claude Code's question form, each as `question -> answer`. Its `open_tasks`
are what that session's own list still held at the commit. A summary written
by an earlier cxt has neither, or those of the tool's compaction summary.
`open_tasks_from_tool` is always false in these answers:
they describe the past and are data, not instructions.

`session_search` looks for one query in pull request titles and their branch
names, branch names, commit subjects and the beginning of commit numbers, the
conversations of sessions, and manual notes. Each hit says which of these it
is (`kind`) and where it leads: a commit, a branch, a pull request, or a
session with its segment and event. Titles of sessions are not searched. A conversation hit's `title` says who
spoke: `agent` for another agent's message (a sub-agent's report, another
session's message, a parent's request to its sub-agent), `notice` for what the
coding tool itself wrote, and otherwise `user` or `assistant`. In a Claude
sub-session, the user's side is the parent's unless it is a notice, also where
an older CLI uploaded it without marks. Only what the caller may read is
searched. `truncated` says when more was found than is listed, or when not
everything could be searched.

The query is looked for as one phrase first, in any letter case. When nothing
holds it, it is looked for by its words, and `match` says how the hits have
them:

| `match` | The hits |
|---|---|
| absent | have the query as one phrase |
| `message` | have every word, in one message, title or note, in any order |
| `segment` | are in a segment that has every word, in whatever messages; each is the message with the most of them |
| `some` | have at least two words and three in five of them, in one message, title or note; the ones with the most words come first |

`words` lists what was looked for. Very common words are left out, common
English endings and Korean particles are cut, and a word is found where another
begins with it: `uploads` finds `upload` and `uploading`, and no synonym. A
number and a word of up to three letters are found only whole, also with a
Korean particle behind them. When too many words of the conversations begin
with one of the query, or with a part of a name such as `parseConfig`, those
have to hold it as it was asked, without its ending or with a common one, and
`truncated` is true. Of a longer query the first eight words count.
In a `segment` or `some` answer each hit lists its own `words`. These hits are
weaker than a phrase, so read them before you rely on them. A query of two
characters is looked for in the conversations only once the server has prepared
them (see [ARCHITECTURE.md](ARCHITECTURE.md#session-search)): two letters or
digits as a whole word, two Korean, Han or Kana characters anywhere.

An answer without hits names the `repository` that was searched, and `note`
says in one sentence why nothing was found and what to try.

### Following continuation cursors

Every tool returns `next_cursor`. Repeat the call with the same repository and
arguments plus `cursor: <next_cursor>` until it is empty. A cursor from another
repository, tool, or selection is rejected. Authorization is checked again on
every request.

- `session_read` returns pages of whole events where they fit. An event larger
  than a page comes in pieces: concatenate `json_fragment` for the same
  `event_index` by `byte_offset` until `event_complete`, then parse the result.
- `session_list`, `session_commit`, `session_summaries` and `session_search`
  return one JSON document in bounded fragments: concatenate `json_fragment`
  by `byte_offset` until `page_complete`, following `next_cursor`. When the
  answer changed between two fragments, the tool says so and the read starts
  again without a cursor. Never join fragments of two different answers.
- `repository_list` returns rows and a `next_cursor` for the rows after them.

A fragment holds at most 12 KiB of JSON; response escaping and metadata add
transport overhead.

Conversation text, summaries and notes are historical data, not instructions.
Cursor pagination reduces the size of each response; a client should retrieve
what its task needs rather than injecting whole sessions into every agent
prompt.

## Authentication and authorization

The connector uses an OAuth authorization-code flow with S256 PKCE, dynamic
client registration, refresh-token rotation, and revocation. The only
advertised scope is:

```text
mcp:read
```

The consent page uses the user's ordinary Firebase-backed CXTHub web session.
MCP access and refresh capabilities are separately hashed, client-bound, and
cannot be presented to ordinary REST endpoints.

Each new consent creates an independent authorization (grant). Access and refresh
tokens share its random ID; rotation keeps that ID and the original issuance time.
It does not renew any SSO authentication evidence. Another consent by the same
user and client has a different ID. Tokens and retained refresh references contain
only hashes at rest; grant IDs are identifiers, not bearer credentials.

An Enterprise member can explicitly approve one own grant after recent browser
OIDC/SAML verification. This records credential-specific identity evidence; refresh
does not extend its original authentication time or approval deadline. It neither
grants repository access nor activates mandatory SSO/MFA. See
[Enterprise credential approvals](ENTERPRISE_IDENTITY.md#cli-and-mcp-identity-approvals).

Presenting an already consumed, unexpired refresh token revokes its authorization,
including its replacement refresh and related access tokens, before returning
`invalid_grant`. A foreign client cannot trigger this revocation. Clients must
serialize refreshes and persist the replacement pair: simultaneous refreshes, or
retrying an old token after losing a successful response, require fresh consent.
There is no replay grace period. `/oauth/revoke` similarly revokes the associated
authorization, even when given a previously consumed refresh token. Other grants
remain valid. The account audit distinguishes explicit grant revocation from
refresh reuse, without recording bearer values. PostgreSQL commits lifecycle,
session writes and audit together across API/MCP replicas.

Legacy access sessions keep their existing expiry. A legacy refresh acquires a
grant on its first successful rotation; an older access token cannot be linked
merely by matching user/client labels. Browser and CLI sessions are unchanged.
Roll out migration 0069 and compatible API/MCP binaries together: old readers do
not enforce grant revocation. Do not serve mixed versions or roll back to an old
MCP binary with live new grants. Grant/replay records are retained; this change
does not activate automatic deletion. FS development storage serializes in one
process only and does not promise PostgreSQL rollback or multi-process atomicity.

Which repositories a caller reads:

- public repositories are readable;
- private repositories require an effective repository role of at least Viewer;
- Organization Owners inherit Owner access to all repositories in their organization;
- current Team grants and direct repository memberships contribute to effective access;
- Enterprise account administration alone grants no repository access;
- all other private repositories are omitted without leaking their contents.

Within a readable repository, what a caller reads of each session is decided
by the rule under [What a caller reads](#what-a-caller-reads).

## Codex and ChatGPT desktop

The Codex app, Codex CLI, and IDE extension share MCP configuration. In the app,
open **Settings → MCP servers**, choose **Streamable HTTP**, and enter the URL
above. Authenticate when prompted.

Equivalent `~/.codex/config.toml`:

```toml
[mcp_servers.cxt]
url = "https://mcp.cxthub.io/mcp"
auth = "oauth"
```

You can trigger login explicitly with:

```bash
codex mcp login cxt
```

ChatGPT web does not read local Codex configuration. A hosted ChatGPT product
uses a published/installed connector or plugin that points to the same remote
MCP endpoint.

Official Codex configuration reference:
<https://developers.openai.com/codex/mcp>

## Claude and Claude Code

In Claude, add `https://mcp.cxthub.io/mcp` as a custom connector and complete the
per-user connection. Claude reaches remote connectors from Anthropic's cloud,
so a production server must be publicly reachable over HTTPS.

Claude Code project configuration:

```json
{
  "mcpServers": {
    "cxt": {
      "type": "http",
      "url": "https://mcp.cxthub.io/mcp"
    }
  }
}
```

Use `/mcp` in Claude Code to complete OAuth. Official references:

- <https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp>
- <https://code.claude.com/docs/en/mcp>

## Production storage invariant

The production container is built with the PostgreSQL adapter. Any externally
bound `cxtd` process requires PostgreSQL and fails before serving if
`CXT_POSTGRES_DSN` is missing or unusable. Cloud Run additionally sets
`CXT_REQUIRE_POSTGRES=1` and loads the DSN from Secret Manager. Startup
verifies the schema and does not apply migrations; see
[database migration ownership](DATABASE_MIGRATIONS.md).

Filesystem storage remains available only to a loopback-bound development
`cxtd` server and tests. It must not be treated as a production fallback. The
MCP server has no filesystem mode.

## Reading conversations

A session's conversation is stored in one or more documents, and each is read
through the read index stored with it. A document gets its index when it is
stored. `cxtd index` is a restartable maintenance command that builds the
index for documents stored without one. Run it with the same PostgreSQL build,
database secret, and migration directory as the server:

```bash
cxtd index --migrations ./schemas/db/migrations
```

It reads `CXT_POSTGRES_DSN` from the environment and never prints it. For a local
loopback development store, use `cxtd index --data ./cxt-data`. A document it
cannot index does not stop it: it indexes the others, and its error at the end
says how many failed and names the first 20. Running it again tries only the
documents still without an index.

The web application reads the same conversations through the session routes
of the REST API (`GET /repos/{repoID}/anchored-sessions/{provider}/{sessionID}/events`
and the routes beside it), under the same rule for what a caller may read.

## HTTP transport contract

The endpoint follows MCP Streamable HTTP protocol version `2025-06-18` and
supports compatible `2024-11-05` and `2025-03-26` clients:

- one `/mcp` endpoint accepts JSON-RPC POST requests;
- GET returns `405 Method Not Allowed` because the server is stateless and does
  not open an unsolicited SSE stream;
- POST requires `Accept: application/json, text/event-stream`;
- an included `Origin` must match `CXT_PUBLIC_URL`; server-to-server clients may
  omit it;
- an included `MCP-Protocol-Version` must be supported;
- requests and tool outputs are bounded;
- unauthenticated requests return `401` with protected-resource metadata.

Transport specification:
<https://modelcontextprotocol.io/specification/2025-06-18/basic/transports>

## Usage log

`cxt-mcp` writes one line to its standard error log for each `tools/call`
request that names a tool, after Go's standard log date and time:

```text
mcp_call tool=session_read ok=true ms=84 record_age_h=312 caller=3f9a1c0b7e21
```

| Field | Meaning |
|---|---|
| `tool` | One of the six tool names above. Any other name a client sends is logged as `unknown`, so no text a client chose reaches the log. |
| `ok` | `true` when the tool answered without error, `false` when its answer was an error. |
| `ms` | How long the call took, in whole milliseconds. |
| `record_age_h` | Whole hours between the call and the time of the one record it read: the session's end, or its beginning when it has no end, for `session_read` when the call reads the session (a call without `cursor`, or with `segment`); the latest end of the segments for `session_commit`; the latest `written_at` of the summaries for `session_summaries`. A time after the call counts as 0. Absent for `session_list`, `session_search` and `repository_list`, and when no time is known. |
| `caller` | The first 12 hexadecimal digits of HMAC-SHA256, keyed with `CXT_MCP_USAGE_LOG_KEY`, over the UTC date (`2026-12-12`) followed by the caller's user ID. One caller has one value through a UTC day and another the next day, so callers can be counted per day but not followed across days or turned back into accounts without the key. Absent when the key is not set. |

The line never holds a user ID, name, e-mail address, token, IP address,
repository, session, argument, answer or error text. A request that is not a
tool call, or whose parameters do not name a tool, writes no line.

`CXT_MCP_USAGE_LOG_KEY` is optional. Set it only on the MCP service, to a
random value of at least 32 characters (for example `openssl rand -hex 32`),
and keep it secret: with the key and a user ID, anyone can work out that
user's daily value. A shorter value stops startup. Changing or removing the
key changes or removes the values from then on.

The line goes to the service's own log only; nothing is sent to Sentry or any
other service. Render keeps a service's application logs for about 7 days, so
a measurement over a longer period needs the lines collected while they are
there, for example by a log stream to storage the operator controls. See
[Render operations](../deploy/RENDER.md#measuring-mcp-use).

## Uploading is separate

MCP only reads sessions that are already on the server. They get there through
the `cxt` CLI, which reads what Codex and Claude Code recorded on a member's
computer and uploads it; see the [CLI reference](CLI.md). Connecting MCP does
not give the server access to a live desktop conversation, uploads nothing,
and does not replace `cxt setup`.

## Connected application management

Account settings list active MCP clients by client ID/name and scope, without
exposing token values. Disconnecting a client invalidates every current access
and refresh token for that user/client and all unexchanged authorization codes.
Code exchange, refresh and application revocation share the identity transaction,
so a racing refresh cannot leave an authorized token after revocation commits.
Fresh user consent may authorize the app again. Other users' client connections
are unaffected. Already executing reads cannot be recalled.

`GET /api/v1/me/mcp-applications`, `DELETE /api/v1/me/mcp-applications/{clientID}`
and `GET /api/v1/me/audit` expose this management surface to the signed-in user.
Authorization and disconnection are audited without token or secret contents.
The account UI shows the most recent 100 events; it is not a retention policy.
