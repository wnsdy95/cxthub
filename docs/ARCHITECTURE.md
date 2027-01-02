# Architecture and enforced boundaries

CXTHub keeps coding-agent sessions with the Git commits they produced. The
`cxt` CLI reads what the agent tools and Git recorded on a member's computer,
cuts each session at its commits, and uploads the result. The server stores
it, decides who may read which part, and serves the web application and the
remote MCP tools.

The server is the store that Web and MCP read. A repository's `.cxt` folder
holds the CLI's connection settings, the mark that cxt may act there, and
copies of what was uploaded (`.cxt/sessions`). Those copies are a record of
what was sent, not a source: every upload is computed again from the tools'
records and Git.

## What is stored

| Thing | What it is |
|---|---|
| Session report | One per (repository, tool, session identifier). It holds the session's segments, the commits each segment ends at with the rule that linked them, the uncommitted part with the worktrees and branches it passed through, and the title the session has in its tool with the record it was given after. Uploading again replaces the report as a whole. It belongs to the account that first reported the session. |
| Conversation document | One document per session, holding the session's own records after masking. It is stored through the chunked document path and read through the read index stored with it. |
| Summary | What a CLI wrote of a session at one commit a segment of that session ends at. |
| Open ranges | Which parts of a session are readable by others. What was opened stays open, for the records it was opened for. |
| Branch lifetimes | One record per lifetime of a branch name on the remote, with the branch IDs joined to it, so that two uses of one name are told apart. |
| Remote Git cache | What the server read from the Git hosting provider: commits, branch heads and pull requests. Nothing in it comes from a client. |
| Notes and worktree lists | Manual notes about a commit, a branch or a worktree, and each member's list of worktrees by name. |
| Archive marks and removals | An archive mark hides a session from lists, the search and the summaries. A removal deletes a session and keeps its report from being stored again until it is allowed again. |

A session is named by its tool and its identifier, a part of it by its segment
number, and a commit by its number. The hash of a session's conversation
document is shown to nobody but the uploader, and the MCP tools neither take
nor answer one.

## Who reads what

A report is read in full by the account that uploaded it. The server opens it
part by part to whoever may view the repository, from its own read of the
hosting provider and never from what a CLI says:

- a segment, when one of its commits, or a copy with the same author time,
  author and subject, is on the remote;
- a spawned session, when the point of its parent that spawned it is open and
  the same account reported the parent.

The session's title is shown to that reader when the record it was given after
is open to them (`AnchoredSessionTitle.shared`), as a title is made from what was
said until then. One the session had before its first own record can be the name
of the session it was begun from, so it is shown to the uploader only.

An uploader can also show teammates what is said in new talk before any of this
opens it: see [Showing teammates what is not
pushed](#showing-teammates-what-is-not-pushed). Everything above holds for
everybody else, and nothing of it changes when that is on.

The part after a session's last commit does not open by itself: it opens with
the session when the session was spawned at an open point, and otherwise once
its work is committed and that commit is pushed, as a segment. A push of a
branch it passed through opens nothing of it. The name of a branch says nothing
of what the commit it moved to holds, any account's push of that name moves it,
and the time the server sees it move is the time of its read, not of the push.
The server used to open the part that way, up to the turns begun by the time it
saw the branch move; the ranges it stored so are kept as they are but no longer
count (`AnchoredPublishedRange.Honoured`, the one place that decides it). No
reader other than the uploader is given anything of them: not the session, a
list, the conversation, a search hit, a summary, a commit's segments, token
counts or an MCP tool. A spawned range counts only while the parent's spawn
point is open by ranges that count, so a sub-session spawned where only such a
range opened is closed with it, and so is everything it spawned in turn
(`AnchoredSessionBody.CountedRanges`). It counts only in a parent the same
account reported: the CLI takes a sub-session's parent from the tool's records
on the machine where both ran, and a session that another account reports
under that identifier, which any reader of the sub-session learns, opens
nothing of it. The point is the one the range opened at, which the range
records (`AnchoredPublicationReason.AtRecord`, `AtOrdinal`), so a later report
that finds the sub-session spawned elsewhere in its parent, or nowhere because
the parent could not be read, takes nothing back and opens nothing more. A
spawned range stored before the server recorded the point counts at the point
the report names. A report that names another point, or none, stores the
widest such range that counted until then again beside itself with that point
(`KeepSpawnPoints`); from then on the ranges it covers count no more by
themselves, so each is kept once however often the session is cut again. One
that did not count there, as at a point only a branch push opened, is not
kept there: it would count once that point opens, where the report no longer
places the sub-session. A report that names another parent closes its spawned
ranges, and the open flags of the token usage of the session and of what it
spawned are computed again at once, since what counts of them changed while
the rule added nothing. A loop of parents opens nothing in it, a report naming
its own session as its parent is refused, and a range stored already is not
stored again. A parent that is removed opens no spawn point either. Ranges and
spawn points name records by their position in the session, and a report can
put records elsewhere: cxt finds some before the ones it reported, or no longer
has some. The stored ranges, and the points of this session its sub-sessions
name, then move with the records (`AnchoredMove`). The server knows only the
first and the last record of each range of a report, and when the turns after its
last commit began, so it goes by the places both reports name: between two of
them that are as many records apart as before, the records are taken to be the
same. What follows the last of them stays as far from it as it was, as long as
the times of the reports allow it and neither the number of records nor that of
copied ones says that some are gone. A stored range is cut where records now lie
between those it held. What cannot be placed closes, and the rule opens it again
in the same write when the report names a commit for it that is on the remote.
A sub-session's report gives the position of the record that spawned it, and
counts by one report of the parent. When that is the report replaced, the server
moves the point with the record. When it can be another, as a sub-session may be
sent before its parent, the point is kept only where it is the same in both.
Otherwise it is taken out of the sub-session's report, and nothing is open by it.
The answer to each changed report of the parent names its sub-sessions without a
point (`send_again`): cxt then sends their reports once more, in the same run. An
answer can be lost, and a run can end before it did: an automatic run that finds
a report on the server that it did not know was sent sends its sub-sessions once
more too. A cxt before 0.6.1 does neither, and sends one when its report changed.
The token usage stored of a session whose records moved counts for nobody else
until its cxt sends it again, right after the report. These are the only ways a
stored range changes or goes: counting the ranges a branch push opened again is
a change of that one function. `cxt-admin publications --by branch-push` lists
them per repository, as a summary of bounded size unless `--detail` is given
(read only; `--reopen` runs the rule once, `--refresh-usage` computes the usage
open flags again).

The read routes of sessions ask for the viewer role, which a public repository
gives to a visitor who is not signed in. Storing a report, writing a note,
reporting worktrees and asking for a provider read need a member. Archiving
and removing a session are for its uploader and for whoever manages the
repository. REST and MCP answer through the same application rule, so a part
that is not open is not found by either.

An organization's page is answered to people who are not its members too, with
its name, its address and its public repositories. That answer is built from
those fields; the organization's record is not given to it, so a field added to
the record later does not reach them. One query decides whether the page exists
to the viewer, so an organization without a public repository is refused as an
address nobody has.

### Showing teammates what is not pushed

A person can turn on, for one repository, that teammates read what is said in the
person's sessions from that moment on, before it is pushed. It is off at first. A
teammate is a signed-in account with a role in the repository. Turning it off
closes at once all of it that is not pushed; what is pushed is open by the rule
above and stays so. `GET` and `PUT /repos/{repoID}/rest-share` read and set it,
for the person alone and only signed in on the web: `cxt login`, an upload token
and the MCP server's sign-in cannot. In a repository of an organization, each
change a person makes is an entry of the organization's audit log.

**What is shown** is the end of a session: from the first turn that began at or
after the moment it was turned on. That is not a question of what was uploaded
when, so the CLI says it. A report lists where turns begin of which its cxt knows
that all from there on is new (`said`), and `AnchoredSession.PieceSince` picks the
first that is late enough. A report without such marks shows nothing, and neither
does a turn that was already going on. The times are the author's clock. No record
is newer than the report's arrival, so by as much as a report seems to end after
it, that clock runs ahead and the moment is moved. The most any report of the
session showed counts and is kept with it (`clock_ahead_ns`): what the server had
before it was turned on stays closed, however late the session is sent again. A
session another one spawned shows its own end by the same rule, and only when the
place in its parent that spawned it is one the reader reads.

**What is left out of it** are the events that hold what was said before: a
summary the coding tool made of the earlier conversation, and what CXTHub's own
MCP tools answered (`session_read`, `session_search`, `session_summaries`,
`session_commit` and `session_list`, whatever their server is called; the call
stays). An answer whose call is not in what is shown, or does not name its tool,
is left out too, because nothing says which tool gave it. The server looks for
these in the stored conversation itself, whatever the report says
(`domain.RetoldEvents`).

**When it is asked.** Every read works it out again; nothing of it is stored with
the open ranges. `anchoredPieces` in `internal/app/rest_share.go` is the one place
that decides it. All of this has to hold at that moment:

1. the reader is signed in, and has the role viewer or more by
   `repositoryRoleFor`: emergency access and the role a public repository gives
   everybody do not count;
2. the repository is not public, not archived and not deleted; and
3. the author has the role member or more, and has it on.

What of this cannot be read is an error of the read, never an answer. The same
holds when what is left out cannot be looked for: a session, its conversation and
its events are then refused (503). A search takes at most a second for all it has
to look through, searches a session it could not look through as it does for
everybody, and says that it left something out.

**Who is given it.** The session, the lists, the conversation of a session, its
events and tools, the segments of a commit, the search, short commit numbers, the
rests beside the summaries along a branch, and the MCP tools. Each says that it is
for members only (`members_only`, `shown`, in MCP `not_pushed`). The document
`cxt fork` continues from, the summaries at commits, a session's title and its
token counts stay under the rule above.
What only the end of a part shows does not come with what is read from all of it:
no number of commands and no place of work. The author is told from which event on
the session is shown.

**What ends it.** Triggers of the database end the choice in the transaction of
the change: when the repository becomes public, is archived, is deleted or moves
to another space, and when the person leaves the repository, its organization or
one of its teams. It does not come back by itself; turned on again, it begins
anew, and what was said in between stays closed. Deleting an account deletes its
choices. A role that goes in another way, such as a lower base role or a team
GitHub no longer lists, closes it while it is gone, by the third condition; when
that role returns, the old beginning counts again.

**What it cannot know:**

- When a computer's clock runs ahead, a turn from shortly before it was turned on
  that the server did not have yet can count as new, if it began before by less
  than the clock was ahead. What was seen of the clock is gone when the session is
  removed.
- An agent can tell in its own words, in a new turn, what was said before, or read
  it with another tool, as from a file it was saved to.
- What is said about another repository from a folder of this one is this
  repository's. So is a turn that works in a folder outside every Git checkout,
  unless the session stood in another repository's checkout.
- What a teammate's session quotes of it is that session's, and opens when that
  is pushed; in a repository that becomes public, to everybody.

## Server deployment boundary

Production uses Cloudflare Workers for the frontend, independent Render `cxtd` API and
`cxt-mcp` services, and shared PostgreSQL. `internal/serverruntime` initializes
common store, authentication and lifecycle dependencies. `internal/mcpserver`
composes only the remote MCP and OAuth routes and the read side of sessions; it
holds no command service and starts no workers. Tests in
`internal/architecture` keep these executable dependencies apart. Both
services reuse the application rules and the PostgreSQL transaction contracts;
separation does not introduce a second authorization model or copied data.
See [deployment](../deploy/RENDER.md) for routing and rollout order.

With the default `embedded` execution profile the API process starts these
workers:

| Worker | Work |
|---|---|
| Remote Git | Reads commits, branch heads and pull requests from the hosting provider for every repository that has an origin it may read (with a GitHub App, those connected through an installation; without one, public GitHub repositories), and then runs the rule that opens sessions |
| GitHub | GitHub App work, such as applying deliveries; started only where a GitHub App is configured |
| Document finalization | Verifies an uploaded document and publishes it |
| Notifications | Delivers queued webhook notifications |
| Invitation e-mail | Sends queued invitation e-mail |
| Maintenance (two workers) | Runtime and storage housekeeping |

A GitHub push delivery records which branch name is alive or gone in the
branch ledger and asks for a read of the remote. A pull-request delivery asks
for that read, and so do a member's cxt after a push or a fetch and a look at
the Sessions tab whose last read started five minutes ago or more. Applying a
delivery reads nothing from GitHub; the remote Git reader does the reading. A
read that is asked for runs at once: the store tells the reader of every
request that is committed. On PostgreSQL the database does the telling
(`NOTIFY` in the transaction of the request, `LISTEN` on a connection the
reader keeps for it), so the reader hears of a request whichever process
stored it, and no process runs background work that is not its own. A claim
in the store keeps two readers from reading one repository at a time. Two
reads of a repository start at least ten seconds apart. Every thirty seconds
the reader also looks for every repository that is due, which finds what it
did not hear (its listening connection was down), a read to try again, and
the read nobody asked for, every six hours. The listening connection is one
more than the pool holds, for each process that runs the reader. A connection
pooler that hands a connection out for one transaction at a time passes no
notification on: behind one, the reader hears nothing and reads at its look.

An open Sessions tab stays current by following one mark of the repository
(`GET /api/v1/repos/{repoID}/revision`). The mark is another one after
anything the tab shows was stored: a session's report, summary, archive or
removal, a note, a worktree list, a branch registration, a push the Git host
delivered, and the end of a read of the Git host. The tab asks for it every
three seconds while it is in view and in use, every fifteen seconds once nobody
has used it and nothing new has come for five minutes, and once a minute after
half an hour; whoever comes back is answered at once. It reads its lists again
only when the mark is another one; as a fallback it reads them every five
minutes whatever the mark says. The mark is the repository's revision counters, which each of those
writes moves in its own transaction. What a read of the Git host stores on
its way does not move them, so a page never reads half a pass.

## Ownership

- **Domain:** the rules that cut a session at its commits and link it to them,
  the validation of a report's shape, the rule that opens parts of a session,
  branch lifetimes, the diagnosis `cxt doctor` prints, and secrets policy. The
  report builder and the diagnosis are pure functions over the records that
  were read.
- **Application:** command and query orchestration through ports,
  authorization, transaction scopes and publication order.
- **Adapters:** PostgreSQL and file storage, Git and provider file reading,
  HTTP, MCP and hook protocol mapping. Composition roots choose concrete
  adapters. Public adapters consume application contracts rather than
  reconstructing domain decisions.
- **Web:** server query results plus local selection, folding, scroll and
  graph layout. Hiding a row is not deleting anything on the server.

These boundaries are incremental safeguards, not a claim that directory names
alone prove domain correctness.

## CLI: reading, rules, upload

Reading and rules are separate in the CLI. The readers (`sessionrecords` for
the tools' session records, `gitctx` for Git) make tool-neutral records, and
the report is built from those records by one function without side effects.
The read-only command `cxt segments` constructs no store and writes nothing.

- **Claude Code** sessions are read from the session files the tool keeps,
  including the sub-session files of each session.
- **Codex** threads are read from Codex's own databases through the `sqlite3`
  program, opened read-only.
- **Git** is read for every worktree, the HEAD log of each one, and the commit
  objects.

The upload (`cxt push`, and the collector that hooks wake) sends one report
per session, the conversation document, the summaries, the worktree list and
the branch IDs. A hook is never what is read: Git hooks and agent hooks only
wake a detached collector, one per repository, which reads the same records by
the same rules and sends only what changed. A hook cannot stop a Git command
or an agent.

Conversations are masked before they leave the computer: first the values
listed in `.cxtsecrets`, then the local paths (a path in a checkout of the
repository is written relative to it, any other path under the home folder as
`~/...`, unless `segments.hide_paths` is off), then the pattern scrub of the
configured tier, which also masks the value after the name of a secret. Paths are hidden whatever the tier. All three steps run in
`capture.ScrubDoc` for Claude Code and Codex alike. A session's title goes through
the same steps in `capture.TitleMask`, which leaves out one that holds a named
secret or a suspected string. Before all of them, the answers a Claude Code
session got about a cloud session (`get_session`, `set_session_title`) are taken
out of the conversation (`sessionrecords.claudeAsked`): the title is read from
them, and nothing else of them is kept or uploaded.

Where `secrets.suspected` is `ask`, `capture.SuspectedReading` runs in place of
`ScrubDoc` and adds a fourth step before the strict tier's patterns: each part
of a conversation is scrubbed and looked through on its own, and once all of
them are, every string that looks like a secret is masked in all of them. The
questions, with a keyed hash and the place of each string but never the string,
are written to `<git-dir>/cxt/suspected-v1.json` before anything is uploaded.
A sealed part remembers which strings were masked up to it; when a string found
later stands in one as written, the reader asks for the session from its start.
`cxt secrets suspected`, run by a Claude Code session's agent, notes there
which questions it gave to which session, with a keyed hash of each question
and where the session's file ended. Before a run reads conversations or the
masking policy, `app.TakeSuspectedAnswers` has
`sessionrecords.ClaudeAnswers` read those files from there and applies what a
person answered; `domain.SuspectedState.Take` decides what counts. A run that
cannot do so leaves the strings masked. A Codex session's agent is given the
questions too, but nothing is noted and no record of Codex is read for an answer:
the agent records "mask" with `cxt secrets suspected mask`. `cxt secrets add --suspected` reads a
string back by its place and hash and adds it to the encrypted list under the
lock and editing revision of `cxt secrets push`.
`cxt secrets suspected --scan-uploaded` has the sessions uploaded before the
setting was turned on read through the same step, without uploading. The masking
policy's fingerprint changes only when a string found there is answered about.
See [Suspected secrets](SUSPECTED_SECRETS.md).

The CLI and backend are separate Go modules with no shared package. A parity
test (`go test -tags monorepo ./internal/domain` in `cli/`) keeps the files
both modules carry for the conversation manifest byte for byte identical.

## Conversation documents

The conversation of a session is kept in one or more documents, one after
another. The CLI takes the session's own records in order and seals a part
where the bytes of its records, as the tool keeps them, reach 4 MiB. A sealed
part never changes, so a session that goes on gets a further document for what
was added, and only that is converted and sent.

Each document is uploaded the same way. The upload negotiates which chunks the
server lacks (`POST /push/negotiate`), sends only those (`POST /push/chunks`),
and submits the document for finalization (`POST /push/doc-jobs`, with
`GET /push/doc-jobs/{jobID}` for its state). The finalization worker verifies
the whole document before it is published. The process that stored the job
wakes its own worker when the job is committed, and a worker takes the jobs
that wait one after another; a worker in another process finds a job by
looking once a second. `POST /push/objects` takes conversation documents; a
batch that carries a capture is refused.

A report names its documents in order, with the number of events in each
(`content.parts`), and, for every segment and for the uncommitted part, where
the range starts in the conversation and how many events it holds. A report
that names a document the repository does not hold is refused
(`content_not_held`). When a report no longer names a document the report
before it named, that document is deleted when no other report uses it. A
report that names no document is not taken over one that names some
(`conversation_kept`): the run that sent it could not upload the
conversation, and the stored report and its conversation stay until a run
sends both. A report that names a document in the earlier manifest-root
format is refused (`unsupported_document_identity`): the server reads only
the hash of the canonical document, and the documents it held in the earlier
format were converted (`cxt-admin convert-root-docs`, see
[deploy/RENDER.md](../deploy/RENDER.md)).

Two document identities exist: the hash of the canonical document, and the
manifest-root identity described in
[conversation identity](CONVERSATION_IDENTITY.md) and
[conversation storage](CONVERSATION_MEMORY_STORAGE.md).

## Production store requirements

`cxtd` validates the required `ProductionStore` capability set before workers
or HTTP start when PostgreSQL is configured or required. One concrete store
must provide repository and identity transactions, repository access locks,
revisions, durable document jobs, notifications, shared runtime and
authentication state, storage accounting, verified document publication,
indexed document reads, and every store of the session structure: reports,
the branch ledger, notes, reported worktrees, the remote Git cache, open
ranges, summaries and removals. A missing capability is a startup error.
PostgreSQL also has a build-time interface assertion.

The file store remains an explicit development and test adapter and is not
accepted as the cloud transaction boundary. Interface conformance is necessary
but does not prove ACID: real PostgreSQL tests cover rollback, racing commands,
authorization changes, leases and duplicate delivery against shared state. The
[collaboration transaction contract](COLLABORATION_TRANSACTIONS.md) says what
commits together.

PostgreSQL processes verify the schema at startup and never apply migrations;
see [database migration ownership](DATABASE_MIGRATIONS.md).

## Shared admission of heavy work

Heavy reads and uploads share one process-level admission gate with two
classes, interactive and bulk (`app.AcquireResources`). The gate admits a
bounded number of operations and queues a bounded number of callers. A caller
that is not admitted in time gets `resource_overloaded` (HTTP 503 with a
`Retry-After` header) instead of waiting without bound. The read of summaries along a
branch and the read of a session's content enter as bulk reads. One bulk
operation runs at a time; in the API process a second waits for it up to ten
seconds, and those past the first two up to one.

## Session search

A search of the Sessions tab, or of MCP's `session_search`, is an interactive
read, and finds every message that holds the query anywhere in it, also inside
a word. It has to answer on a small database, so what it reads is prepared.

The words of a repository's current conversations are kept in **packs**
(`search_packs`, `search_pack_groups`; `domain.ConversationPack`). A pack is
an inverted index of some documents: its distinct words in order, for each
word the messages that hold it, and for each message who spoke and when. It
also lists where one word ends and the next begins, by the last two or three
characters of the one, what is between them, and the first two or three of the
other. These share 65,536 lists by a hash, named by words no text can have. A
pack never changes once written, and neither does a document, so a pack is never
out of date about the documents it holds. A search

1. looks through the word lists, which the process keeps in memory, for the
   words the query can be part of. A query of several words has a last piece of
   one word, whole words, and the first piece of another;
2. reads the message lists of those words, a few rows. For a query of several
   words it reads the lists of where they meet instead: most messages that have
   two frequent words have them apart;
3. goes through the conversations from the newest until its page of hits is
   full. When the query has more than one word, it asks the database which of
   the messages the lists name hold the query, up to 192 at a time.

When nothing at all has the query as one phrase, it is looked for by its words
(`app.searchAnchoredWords`, `domain.NewSearchWords`): every word in one message
or title, then every word in one segment, then most of them in one message or
title. The first of these that finds something is the answer. The packs give
one set of messages for each word, and all three are counted from these sets,
after what the reader may not read is taken out. This opens no document but
those of the hits: a conversation that is in no pack is looked through only
when its texts are in memory, and the answer says when one was left out. One
search looks for at most 8 words and reads at most 256 groups of message lists:
what the rare words of a query leave of them is for the frequent ones. When too
many words begin with one of the query, or with a part of a name
(`parseConfig`), only the word itself is looked for in the packs, as it was
asked, without its ending and with the common ones, and the answer says that not
everything was. The lists of a pack hold the words of all its texts, also of
those a reader may not read, so each word is counted as up to seven groups more
than it has, another number for each state of the packs. That blurs where a word
becomes too frequent; somebody who adds text and asks again many times can still
estimate it. A word that nothing begins with is looked for inside other words
and by its parts. The first goes through all words of the packs, so it is done
for fewer words when the packs are large: for two of a query at 20 MB. The
search for the phrase and the one for its words end together, 5 seconds after
the first began. A query of two characters is looked for in the packs alone.

The packs a process reads of one repository take at most 32 MiB. Of a
repository with more, the newest conversations are in packs, and older ones
leave them as newer ones come; those are searched as they are stored, which
takes longer and finds the same.

A pack only proposes. Whether a reader may see a message is decided on the
stored report when the search runs (`OpenEvents`), and the text shown is read
from the document, which the repository must still hold. If a text does not
hold the query, or a pack cannot be read, the search starts over without
packs. A wrong or stale pack can therefore cost time and never show anything.

The worker `search-packs` (`app.SearchPacking`) writes them, in the process
that runs the background maintenance. Once a minute it takes the repositories
whose revision moved since it last looked, packs the documents that are in no
pack, puts small packs together so that their number stays small, and drops the
documents that no session has any more. It works in pieces of a bounded
size and rests four times as long as each took. An upload does nothing for the
search. A document that is in no pack yet is searched without one, as below.
Packs of a server that did not list where words meet are searched by their
words, and replaced from the newest conversation on.
The packs of a deleted repository are deleted with it.

In each process, the word lists take at most 48 MB of memory, together with the
sessions named below, and those of one repository at most 32 MB. The worker
packs no more of a repository than 20 MB, about 400,000
messages of current conversations; the rest is searched without packs.

`search_repositories` also holds the session reports of a repository as a
search reads them, with a mark of the row version each was read from. A process
that has just started reads this one row, and only those reports whose mark
changed since.

Beyond the packs, the process keeps five things in memory, each within a fixed
size:

- The sessions of the repositories searched last, as their uploader and as
  everyone else may read them, under the repository's revision. Every write
  that changes a session, or takes something of it back, moves the revision in
  its own transaction, so the next search reads the sessions that changed
  before it answers. The list of the Sessions tab fills this for the first
  search. What an uploader shows before it is pushed is not in it: one small
  query asks at each search who does, and only when somebody shows the reader
  something are the ends of those sessions added to that reader's own copy. What
  the reports say of where turns are new, and which events of the conversations
  looked through can hold what was said before, is kept in memory for the next
  search.
- The messages the last searches found, up to 8 MB, because a question is often
  asked again in other words. Whether the repository still holds the document of
  a message is asked each time.
- The texts of the newest conversations, by the hash of the index block that
  holds them. The first search of a repository has them read in the background
  for the next ones.
- Who spoke and when, for the messages found before.
- The pull requests, branches and commit subjects of the repositories searched
  last, at most 16 MB of all repositories together. The row of
  `remote_git_state` holds a random mark for each of the three lists. Every
  write that changes a list gives it another mark in the same transaction, so a
  search reads this one row and then only the lists whose mark is another. The
  revision of the repository would not do: it moves when a pass over the
  provider ends, and what the pass stores is found before. A list without a
  mark, as a server from before the marks leaves it, is read for each search
  until the next pass begins. Of a repository with more than 20,000 commits the
  database finds the subjects, for each search. After a change that was made to
  the three tables by hand, `UPDATE remote_git_state SET body = body - 'marks'`
  has every process read them again.

Right after a start none of this is in memory, and reading it takes longer than
the search itself. So the list of the Sessions tab, and in the MCP server the
first call that reads a repository or lists only one the caller may read, have
the sessions, the packs, the provider's lists and the newest texts read in the
background, once for each repository; when that fails, the next call does it
again. A search that comes meanwhile waits for the first three instead of
reading them a second time. It waits before it takes its turn and its place, so
that it holds up no other search, and until five seconds after that reading
began: then it reads for itself. Nothing is read without a call, so the server
sleeps as before.

In a document that no pack holds, what is not in memory is asked of the trigram
index of the database. So is a query of nothing but a few symbols with space
between them, about which no word says anything. Only when the page is full are
the hits themselves read, and only those of documents the repository still
holds.

The search needs to read the tables of the packs and of the read index. A
database account that may not (one that was given rights table by table)
searches without the packs, or without both, reading each conversation, and
the server's log says so once. The log also has a line for each search with how
long it took and never what was searched for.

## Web

The repository page opens on the Sessions tab, which is also what an address
without a tab shows. A list named "On Hold" inside that tab shows what of the
reader's own sessions nobody else can read yet and that the reader can still
open: a commit by pushing it, a part after the last commit by committing its
work and pushing that commit, whatever branch it was worked on, or none.
In the reader's own session summaries only, the server marks what of each
session is open to the team (each commit's segment, as a whole or in part, how
far the part after the last commit is, whether a sub-session's spawn point is)
and what its publication rule opens with the facts it read that no stored
publication holds yet (`opens_unstored`, on the part `whole` or `partial`).
The marks are computed when the list is read, from the publications it already
loads; no other reader is sent them. The list leaves out what is open and
counts only what the reader can open: a sub-session's part is shown under the
place in its parent it opens with, whatever branch it passed through, since no
push of a branch opens it; a part whose last record is under an hour old is
shown as still being worked on, and counts once that record is an hour old,
also on a page left open, which classes the list again then, at most once a
minute; what was set aside for 14 days or more is
folded away; and what the server opens as a whole without having stored it is
shown as the server's problem. None of those count. The list never says that
pushing a branch opens a part: a part not committed yet is listed as "not
committed yet: commit and push to open". Without the marks, as from
an older server, every item counts as before, folded by root session.

The page of the reader's own session says the same about its part after the last
commit, from the same marks and classes (`restNotice.ts`). While others cannot
read that part, its row and its divider in the conversation are marked "only
you", and a line under the title says so once the part's last record is an hour
old, if the part has more than one turn or ran a command; its first words lead
to the part. A part open up to a point has that said instead. To a reader who
may write notes the line also names a note at the session's last commit, with a
link to that commit's page. The page says nothing of a session another account
uploaded, of an archived one, without the marks, or in a private repository of
the reader's own that has no other member.

The other tabs are Connections, Members and Settings. An address that still
names the earlier `onhold` tab leads to the On Hold list, and one that names the earlier
`context` tab leads to the Sessions tab.

The tab draws the commit graph as the server read it from the hosting
provider, with the segments that end at each commit, pull requests, branches,
worktrees, notes, a search, a comparison of two commits and the list of
archived sessions. The selection is part of the address. A conversation is
read through the session routes, page by page.

A branch squashed into the default branch meets it at one node with the number
of its commits. The commits a rebase or a force-push left are taken out of the
list and folded under the commit the new version begins with
(`src/branchFolds.ts`), one fold for each branch however often it was moved. Of
which branch an old commit is, the pull request of the commit that took its
place says: pull requests made on one another, or into a branch other than the
default one, keep a fold each. A commit is folded when it was left itself or
only folded commits lead to it, and never while an open pull request or a branch
with work of its own holds it. What was merged into an old version is folded
with it, and a commit picked onto another branch stays with its own. A version
that starts from the commit the new one starts from was left by a force-push,
not a rebase, and is named and counted so. A line of commits without a pull
request can be months of work, so each fold stands where its new version begins;
two are joined when a version of one went on in the other or starts from it.
While the server reads a push, folds stay as they were. A commit in a fold keeps
its address, its page and its sessions, and opening its address opens the fold.

### Language and search

The web app follows the browser's language: it is in Korean when the
browser's first preferred language is Korean, and in English for every other
language. There is no setting and no saved choice. `index.html` declares
`lang="en"` and holds English text for search engines; the app declares the
language it shows once it starts. The account's `locale` stays in the API
(`GET` and `PATCH /me`), but the web app neither sends nor reads it. Only the
legal pages also take a language in their address (`?lang=ko`, `?lang=en`),
since the Korean version governs and everyone must be able to open it; the
canonical address stays the plain one. An earlier version of the privacy policy
has an address of its own (`/legal/privacy/2027-01-01`,
`src/privacyEditions.ts`). Its text is never changed, only its own page reads
it, and it is `noindex`.

`index.html` in the source carries the site's title, description, Open Graph
and Twitter card text and the picture a link shows (`public/link-preview.png`,
drawn by `scripts/link-preview.mjs`), but no canonical link or `og:url`. The
build makes two kinds of files of it (`scripts/page-files.mjs`), because what
shows a preview of a link, and some search engines, read a page without running
it:

- **`_app.html`** is `index.html` as it is. Every address without a file of its
  own gets it: a profile, a repository, the settings, an invitation, and an
  address nobody has. So it names no address, and holds the site's title and
  description and a few lines for readers without JavaScript instead of the
  landing page. It is not marked `noindex`, since
  a public profile gets it too: the app decides that per page. No account can
  have a name with an underscore, so the file is in nobody's way.
- **A file for each public page with a fixed address**, with that page's title,
  description and canonical address: `index.html` for `/`, and `pricing.html`,
  `guide.html`, `guide/<slug>.html` and `legal/<name>.html` for the others.

The landing page is the one in `index.html` because every host serves that file
for `/` by itself. Were it the page of all other addresses too, as it was, a
canonical address in it would name the landing page for every profile, and the
settings would hold the landing page's text. The last two rules of `vercel.mjs`
say which file goes where, `cloudflare/site.mjs` reads the same two, and
`check:vercel` and `check:cloudflare` fail when an address other than `/` gets
`index.html`. `/index.html` itself leads to `/` on Cloudflare. Vercel does not
serve a file at its address without the ending, so there the public pages but
`/` are answered with `_app.html`.

An address that no page of the app can have (more parts than any route, a first
part with a dot, an unknown page under `/guide/` or `/legal/`) is answered with
the status 404 on Cloudflare: the Worker answers these addresses anyway, and asks
the app's own `parseRoute`. Vercel's rules cannot set a status, so it is 200
there. An unknown name (`/no-such-page`) is 200 on both: only the servers know
which names are taken, and asking them would cost a request for every page that
is opened. The app asks them anyway, and when the API itself answers 404 or 410
for a user, an organization, an enterprise or a repository, it marks the page
`noindex` and takes the canonical address away (`useNothingHere` in
`src/store.ts`). It does not when the server fails, or when a 404 comes from
something before the server and so names no error code: that says nothing of the
address, and the page of a user, an organization or a repository then offers to
ask again.

A search engine that draws a page asks `public/robots.txt` about the page's own
requests too, so that file allows two parts of the API it otherwise keeps
crawlers out of: `/api/v1/public/`, which says what stands at an address, and
`/api/v1/health`. The app asks the second whenever a request got no answer, as a
blocked one does, and without it takes the server for down: every page would say
so, and a profile would show nothing else. The sessions of a public repository
(`/api/v1/repos`) are not allowed: a crawler sees such a page with its name, and
with an error in the place of its sessions.

The files of the landing page, of the prices, of the guide and of the articles
hold their whole text; those of the legal pages hold only their heads.
The landing page and the prices are drawn into theirs in English, for a visitor
who is not signed in, with the prices built into the app
(`src/components/StaticPages.tsx`) and without the launch offer, which only the
server can say is on. The app draws these two in the reader's language, so
their text stays hidden until then, as described below, and stands in the HTML
only: no script holds it twice. The legal lines of the footer are in the files
only when the build has the addresses of `VITE_BILLING_*_URL`, as on the page.

The pages of the guide (`/guide/<slug>`, listed in
`src/guidePages.ts`), the page that lists them (`/guide`) and the articles
beside them (`/guide/<slug>`, listed in `src/articles.ts`) are shown from their
files at once. The guide is written in both languages of
the app (`src/i18n/locales/guide.*.ts`); an article is a Markdown file in
`src/articles/`, in English only. `src/components/GuidePages.tsx` and
`ArticleText.tsx` draw them twice: in Node while the web is built
(`scripts/static-pages.mjs`), and in the app. The first is what a reader sees
until the app is there, so the app waits for the text before it draws anything
and does not wait for `/me`, and nothing moves when it takes over, except the
bar of a signed-in reader on a phone, which has a row less.
`public/before-text.js` sets the theme the reader holds and hides the
browser's scrollbar before that. The files of the guide hold the English text,
so a reader of Korean is not shown it for the first four seconds: by then the
app has drawn the Korean. If the app or the text it draws cannot be read, it
does not begin: the text of the file stays, and `public/start-watch.js` loads
the page again where the reader was, or says so at the edge of the window. The
file also says in the words of schema.org where the page stands
(`BreadcrumbList`), and that an article is one (`Article`). That of `/` says
whose site it is and its name (`Organization`, `WebSite`).

A link to an article shows its title: `public/guide/<slug>.png`. The build of
the host has no browser, so the pictures are drawn on a computer and committed:

```sh
cd frontend/web && node scripts/link-preview.mjs articles
```

It draws the pictures of new articles and of those whose title changed, removes
those of deleted ones, and keeps the titles it drew in
`scripts/article-pictures.json`. `tests/page-meta.test.ts` fails when that list
differs from the articles, or a picture is missing.

The screens of the app in the guide are no pictures. `src/components/GuideFigures.tsx`
draws them as text, in the words and the styles of the app, so that a search
engine reads them, one drawing serves both languages, both themes and every
width, and a renamed button is renamed there too. Nothing in them can be
pressed. This replaces what section 53 of the design system says of `.doc-shot`,
that it holds a picture taken by a script.

`_app.html` also holds a short page for readers without JavaScript inside
`#root`. That page is hidden by a style unless scripts are off, so it never
shows while the app loads, and React replaces it when it mounts. The files of
`/` and `/pricing` hold the whole page there instead, hidden by the same rule:
without scripts it stands as the app draws it, without its buttons, under a line
that says what is missing. On each
navigation `src/pageMeta.ts` sets the title, description and canonical address
of the public pages (landing, pricing, the guide with its pages and articles,
the legal pages, profiles and the sessions tab of a repository), in English,
and marks every other screen, and the sign-in card drawn over a page,
`noindex`. `public/robots.txt` keeps crawlers out of settings, invitations,
sign-in and consent screens and, but for the two parts above, the API. It names
`public/sitemap.xml`, which lists the static public pages; public repository
pages are not listed yet. Analytics and error tracking drop the document title,
so a repository name in it reaches neither.

### How the web app starts

`src/start.ts` is the first script. It reads the app and the texts of the
reader's language side by side; `index.html` names the app's file, so the
browser does not wait for the script to ask for it. The app's file holds what
a visitor meets: the landing page, prices, the legal pages, signing in and
the maintenance page. The other pages are files of their own (`src/parts.ts`):
read at once when the address names such a page, ahead when a link to it is
pointed at or focused, and, for the workspace (repositories, profiles,
settings and organizations), when the browser is idle after the first page,
unless the reader saves data.

A deployment takes the files of the build before it away, and for some seconds
one server of the web host has the new page and another not yet its files. When a
file cannot be read, `src/reload.ts` asks the web host which build it serves. If
it is another one, the page is loaded again by itself. If it is the same, the
page asks for its files, each second for five, and is loaded again when all are
there. This happens twice for each build at most, and never over unsaved changes.
Otherwise, or while the network fails, the page says so, with a button. When the
app itself cannot begin, `public/start-watch.js` does the same: it has no build
in its name, and its words are in both languages. A page that lacks only its
stylesheet has an app that works, perhaps in the middle of a confirmation, and is
not loaded again: `start-watch.js` puts the stylesheet in when it is there, or
the one of the build that is served now.

## Continuous checks

- Backend `internal/architecture` parses non-test Go imports in both modules:
  domain cannot import ports/application/adapters, ports cannot import application
  or adapters, application cannot import adapters, and internal packages cannot
  cross the backend/CLI module boundary. Integration tests may assemble adapters.
- Web `npm run check:architecture` uses the TypeScript parser and module resolver,
  including aliases and barrel exports, to reject runtime dependency cycles.
  Explicit type-only edges are exempt; mixed and side-effect imports are checked.
- Web `npm run check:hooks` applies the two rules of React hooks (ESLint, no other
  rules): the same hooks in every render, and an effect names what it reads. An
  effect that leaves something out says why where it disables the rule.
- Web `npm run check:first-load` keeps the compressed JavaScript of the landing
  page, in either language, under the ceiling in `scripts/first-load.json`. It
  reads what the last `vite build` wrote down, and names the modules that came in.
- Web `npm run check:styles` rejects a raw color, size, duration or weight, a
  breakpoint of its own and a design-system primitive in `src/ui/*.css` and in the
  components' inline styles; every value is a token of `design-system/tokens.css`.
- `scripts/e2e.sh` and `scripts/e2e-sync.sh` run the real `cxt` and `cxtd`
  binaries; the second runs the chain a Git hook starts, on the file store or,
  with `CXT_E2E_DSN`, on PostgreSQL.
- API contracts and real browser E2E remain required. Dependency checks
  complement those regressions rather than replacing behavior verification.
