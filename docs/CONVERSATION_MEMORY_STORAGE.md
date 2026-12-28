# Conversation storage

The conversation of a session is stored on the server as one or more
documents, one after another. This page describes how a document is stored and
identified. What a session is,
and who may read which part of it, is described in the
[architecture overview](ARCHITECTURE.md) and the [CLI reference](CLI.md).

## Conversation

- A document is stored as immutable content-addressed chunks and their ordered
  manifest.
- An upload transfers only chunks the destination repository does not own.
- A conversation is cut into documents where the bytes of its records, as the
  tool keeps them, reach 4 MiB. A document that is full never changes, so a
  session that goes on sends only the documents after its last full one.
- Byte-chunk identity is distinct from event identity: one event of a
  conversation can cross a chunk boundary.
- A session's report names its documents in order, with the number of events
  in each, and, for every segment and for the uncommitted part, where the
  range starts in the conversation and how many events it holds. The report
  is stored separately from the documents.
- When a report no longer names a document the report before it named,
  because the session went on, was masked another way or was built again by
  a release of cxt that reads the records into other events, that document is
  deleted when no other report uses it. The chunks it was stored in stay in
  the server's storage, and still count toward the workspace's storage use,
  until chunks no document uses are removed: with the file store by
  `cxtd repack`, with PostgreSQL by the background cleanup once it is set to
  delete (see [Turning it on](#turning-it-on)).
- A report that names no document is not taken over a stored report that
  names some: the run that sent it could not upload the conversation (its
  records changed while they were read, a document was refused, or the
  records could not be read), and taking it would delete the conversation.
  The server answers `conversation_kept`; the stored report and its
  conversation stay, and the next run sends both. A report that names a
  document the repository does not hold is answered `content_not_held`, and
  cxt then uploads the whole conversation again instead of the parts it
  sealed earlier.
- A report that names a document in the manifest-root format is refused
  (`unsupported_document_identity`), whatever the repository requires; the
  same report sent again unchanged is answered as stored. The server reads
  conversations only as the hash of the canonical document. The root
  documents it held were converted into that format from the chunks it held
  already, and each report that named one names the converted document
  (`cxt-admin convert-root-docs`, see [deploy/RENDER.md](../deploy/RENDER.md)).
  The text search keeps of an event leaves out the NUL character, which a
  database text column cannot hold, and is at most the first 256 KiB of the
  event's text: the database takes many times a text's size in memory to
  store and index it. The whole event is still stored and read.

## Compatibility and implementation boundaries

The default document ID is the SHA-256 of the entire canonical CIR document.
V1 and V2 chunk manifests are physical representations of that same identity.

Verification and publication can work chunk by chunk and avoid cumulative byte
buffers, but they still have to hash the canonical byte stream and check
current chunk integrity. This is **not** a claim of fully incremental
computation or constant-time upload.

Server verification and repository ownership checks are mandatory. Corruption,
cancellation, malformed negotiation, and partial upload failures are errors,
not signals to fall back to another path.

### Explicit conversation roots

The `cxt-manifest-sha256-v1` identity hashes a canonical ordered conversation
manifest instead of the whole document. It is a separate identity scheme,
carried in the `identity` field of a document reference. An absent identity
retains the default meaning. Neither a root hash nor its current conversation
may be relabeled as a default-identity object. The format of the manifest is
specified in [conversation identity](CONVERSATION_IDENTITY.md).

Publication follows this sequence:

1. Confirm the destination repository and its supported identity schemes.
2. Upload missing repository-owned chunks in bounded batches.
3. Submit an identity-bound document finalization job containing the canonical
   manifest. This also applies to a conversation with no events.
4. The worker verifies current owned bytes, ordered occurrences and CIR
   semantics before the document is accepted.
5. Store the session's report, which names the documents, only after every
   one of them is on the server. A report that names a document the repository
   does not hold is refused.

Full current-byte checks remain mandatory. A root makes identity hashing
proportional to the manifest and allows stored chunks to be reused; it does not
make verification or initial indexing constant-time.

Compatible peers declare `X-Cxt-Doc-Identities: cxt-manifest-sha256-v1`. This
declaration does not authenticate the caller, grant access, prove bytes or
enable publication.

A repository takes root documents only when its `required_doc_identity` names
the root identity. That requirement is monotonic: once a repository requires
roots, the requirement cannot be cleared. Read support and permission to
create new roots are separate capabilities. `CXT_CONVERSATION_ROOT_PUBLICATION`
on the server admits new root documents; turning it off stops new root
admission, while compatible binaries keep reading existing roots.

The CLI sends every conversation as one whole document (the `legacy`
identity), whatever the clone's configuration says, and never sends a root
document. Earlier versions stored a preference for root documents with
`cxt config capture.identity cxt-manifest-sha256-v1`; cxt now refuses that
value, ignores a stored preference, and clears it with
`cxt config capture.identity legacy`, which works offline. In a clone that sent
root documents, the first automatic upload after the upgrade reads again, as a
whole document, the conversation of each session it uploads by itself: those
recorded since automatic reading began in the clone. Where the server has
converted the clone's root documents, it already holds those whole documents
and the reports that name them, so nothing new is sent. Sessions recorded
before then, which were uploaded on request, are not read again: their copies
under `.cxt/sessions` still name the root documents until one
`cxt segments push`, and `cxt segments doctor` names them in one
`converted-on-server` finding.

Before a repository is opted in, replace all API and MCP instances, workers and
maintenance binaries with compatible versions and drain older instances.
PostgreSQL migrations alone cannot make an older binary safe.

## Orphan chunk cleanup on PostgreSQL

Deleting a document removes its manifest, not its chunks. A chunk nothing names
any more is an orphan: usually the partial tail chunk of an earlier capture of
a conversation that has since grown, or the chunks of an upload that was never
finished. The file store removes them with `cxtd repack`. PostgreSQL removes
them with a background worker; `cxtd repack` does not touch PostgreSQL.

### What is kept

A repository's chunk is live while either of these names it:

- the stored manifest of a document the repository owns,
- a finalization job that is waiting, running or retrying.

An orphan is deleted only after the same ownership row has been seen
unreferenced for a whole grace period of one hour. An upload stores its chunks
before the manifest that names them exists, and the grace period is what keeps
those chunks. It starts when the worker first sees the chunk, which is after
the upload's transaction committed.

The cleanup deletes the repository's ownership row and then the chunk body, and
the body only if no repository owns it any more. Chunk bodies are shared, so a
body another repository still owns stays.

### Turning it on

`CXT_CHUNK_CLEANUP` decides what the worker does. Set it on every process that
runs the worker: `cxtd serve` when the API runs its own workers, and
`cxt-worker` in the bounded workers profile.

| Value | What the worker does |
|---|---|
| `report` (the default, also when unset or empty) | Everything below up to the delete statements: the pass, the grace period, the locks and the second check under them. It then counts what it would delete, rolls the transaction back and logs it. Nothing is deleted, and storage usage and its ledger do not change. |
| `delete` | Deletes the orphans as described below. The process logs once at start that it deletes. |
| `off` | Does not start. The process logs once that the cleanup is off. |

Any other value, including `Delete` or `true`, stops `cxtd serve`, and
`cxt-worker` in the bounded workers profile, at startup with
`CXT_CHUNK_CLEANUP must be off, report or delete`. There is no command to run
and no migration.

Roll it out in this order:

1. Deploy with the variable unset (or `report`). Each process logs at start
   `chunk cleanup reports only (CXT_CHUNK_CLEANUP=report): ...`.
2. Leave it running for at least two hours: an orphan is reported only once a
   pass has seen it and its grace period has ended. Read the
   `chunk cleanup report:` lines and check that the repositories and the
   numbers are the ones you expect: tail chunks of grown conversations and
   abandoned uploads, not chunks of documents people read.
3. Set `CXT_CHUNK_CLEANUP=delete` and restart. Each process then logs at
   start `chunk cleanup deletes (CXT_CHUNK_CLEANUP=delete): ...`. The grace
   period starts again after a restart, so the first deletions come an hour
   later.

To stop deleting, set `off` (or `report`) and restart the process. That is an
environment change, not a code deploy. A deletion transaction running when the
process stops commits or rolls back as a whole.

### How it runs

The `chunk-maintenance` worker runs wherever the other maintenance workers run:
in `cxtd` when the API runs its own workers, otherwise in the worker process.

- Once a minute it visits at most 16 repositories and stops after 45 seconds.
  One repository gets at most 20 seconds.
- A pass over all repositories that own chunks starts at most once an hour. A
  repository with orphans is visited again when their grace period ends. Due
  repositories and the pass take turns.
- To learn which chunks are live, a visit lists every document the repository
  owns, 1,024 per statement, and reads the stored objects it has not read
  before or not in their current version, until ten seconds before its
  deadline (about ten seconds of a 20-second visit), and at least one. What it
  read is kept in memory for later visits, so those read only documents added
  or rewritten since; up to about 64 MiB is kept for repositories other than
  the one being visited, the least recently visited dropped first. A
  repository with more documents than one visit reads is read over several,
  one a minute, and each such visit logs
  `chunk cleanup: repository <id>: read N stored document(s), M left to read;
  ...`. A listing that is not done when the reading budget is spent pauses
  after its current page, and the next visit goes on from the last document
  it listed, logging `chunk cleanup: repository <id>: listed N stored
  document(s) so far and read M; the listing goes on in the next visit ...`,
  so the visit's 20 seconds never cut a large repository's listing short. Its
  orphans are listed only after a listing that left no document unread,
  against the documents the repository owns then. A restart forgets what was
  read, so the first visits after it read everything again.
- The repository's chunk ownership rows are then listed 16,384 per statement.
  Once less than seven seconds of the visit are left the listing starts no
  further statement and the visit uses the orphans found so far; a report
  goes on after them next time.
- One transaction deletes at most 256 chunks. It starts with 16 and is resized
  from the measured cost so that the delete statements take about a second; no
  statement in it may run longer than five seconds. A report is sized the same
  way from the statement that counts what the deletes would remove, so it
  takes the repository lock no more often than a deletion would.
- The worker tracks at most 16,384 orphans per repository and 65,536 per
  process; a larger backlog is worked off over later visits. In `delete` mode
  the deleted orphans make room for the next ones. In `report` mode the
  orphans stay, so the next listing starts after the last one reported, and
  every orphan is reported in turn before the first ones are reported again.

While a deletion transaction runs, pushes to that repository and metered
writes of its namespace wait for it. A report takes the same locks for the
same checks, in batches of the same size, and holds them for less time, since
it runs no delete statements. It waits at most 500 ms for a lock itself and
gives the visit up if the namespace is busy, so keep PostgreSQL's
`deadlock_timeout` above 500 ms (the default is one second).

The first sighting of each orphan is kept in memory. After a restart the grace
period starts again, so a process has to stay up for more than an hour before
it deletes anything. Expect an orphan to be gone about two hours after it
became one. A restart delays the cleanup; it never makes it less safe.

### Why it is safe beside a live server

The deletion transaction takes the repository lock that job enqueue and job
completion take, then the namespace's storage account row, and then the
per-chunk locks that `PutDoc` and the chunk upload take, in the order those
writers take them. A writer that relies on an ownership row without holding
the per-chunk lock share-locks that row instead. The cleanup does not wait for
a chunk lock or a row lock: a chunk another transaction is using is left for a
later visit. With the locks held it reads the pending jobs again and the
documents written since the listing began, a page per statement, reading every
one whose object is not in the exact version (incarnation and source version)
the orphans were listed against, so a manifest or job committed in the
meantime keeps its chunks, and so does a document rewritten, or deleted and
stored again, since. "Written since" is exact, not a guess from the clock:
before its first page the listing takes a PostgreSQL snapshot, every write of
a document's ownership row or object stamps the writing transaction
(migration 0202), and the check reads the documents whose stamp that snapshot
does not see, including a transaction that was already running when the
listing began and committed later. A writer that names a chunk while it is being deleted waits for
the transaction and then stores the chunk again.

The grace period belongs to the ownership row, not to an upload. An upload
that relies on a row which already existed does not restart it. Two cases
therefore end in a failed upload that the client repeats, never in a damaged
document:

- An upload that takes more than an hour between its first chunk and its
  finalization can lose the early chunks.
- A client that was told the server already has a chunk, or that sent a chunk
  the server already had, can find it gone if that chunk was an orphan near
  the end of its grace period.

In both, the upload is refused, for example with `upload repository-owned
chunks before finalization`, and the next sync uploads the missing chunks.

### Repository size

The check under the locks reads only the documents written since the listing
began (0202), through an index on the repository and the writing transaction,
so the time it holds the repository lock follows the writes to the repository
in that time, not its size. It still stops once it has held the lock for two
seconds, rolls back, and fails the visit with `chunk cleanup failed:
repository <id>: the check under the repository lock ran out of time listing
the repository's documents again (limit 2s): ...`; nothing is removed or
reported, the orphans stay tracked and the repository is tried again on a
later pass. Before 0202 the check listed every document again (about 2.5 s for
300,000 on PostgreSQL 16), so a repository of more than roughly 250,000
documents was never cleaned or reported.

The visit's own listing, outside the locks, still goes through every document
(about 2.5 s for 300,000, 9 to 11 s for 800,000), but it is spread over as
many visits as it needs, one a minute, and holds no lock. A repository whose
listing takes several visits is checked and cleaned once per listing. The
listing of the chunk ownership rows that follows stops when seven seconds of
the visit are left, and the visit works with the orphans it found by then.

### Repositories that are skipped

A repository is left untouched, for the whole visit, when one of its document
objects cannot be accounted for completely: an unknown representation, a
corrupt object, a pending job that cannot be read, or a legacy whole-body
document larger than 16 MiB. An object the cleanup does not understand might
name chunks in a way it cannot see. The worker logs the repository and the
reason on each pass, forgets what it was tracking and what it read there, and
continues with the next repository.

### Storage accounting

Chunk bytes are counted twice over, by owning namespace and by repository
(0179). A namespace has one `blob:<hash>` entry for each distinct stored body
its repositories own, for Pro's shared limit; a repository has one for each
body it owns, a body shared with another repository of the namespace included,
for Free's and Basic's limits of one repository. The cleanup deletes ownership rows through ordinary statements, so the
metering trigger adjusts the account in the same transaction and appends a
ledger entry with reason `payload.delete`. A body another repository of the same
namespace still owns stays charged to the namespace (and to that repository). Reconciliation has nothing to correct
afterwards.

### What an operator sees

In `delete` mode, a visit that deletes something, or finds orphans in use, logs
one line:

```text
chunk cleanup: repository sha256:…: removed 3 orphan chunk(s), freed 412345 stored byte(s) in 3 chunk bodies; 0 left for a later visit, 12 waiting for the grace period, 0 not tracked yet
```

In `report` mode the same visit logs what it would have removed instead:

```text
chunk cleanup report: repository sha256:…: would remove 3 orphan chunk(s), freeing 412345 stored byte(s) in 3 chunk bodies; 0 left for a later visit, 12 waiting for the grace period, 0 not tracked yet; nothing was deleted
```

The first number counts the repository's ownership rows; the bodies and bytes
count only the bodies no other repository owns, which a deletion would free.
The `not tracked yet` number counts orphans beyond the tracking limits: their
grace period has not started, and the worker takes them up on a later visit.
A reported orphan is not reported again on the next tick: the worker forgets
it as if it had been deleted, sees it again on the next pass, and reports it
once more an hour after that. In a repository with more orphans than the
worker tracks, the next report moves on to the orphans after the last one
reported. Expect about one line per repository with orphans per hour or two.

A repository that could not be swept logs `chunk cleanup failed: repository
sha256:…: …` with the document or job that stopped it. Visits that change
nothing are silent.

Bytes reclaimed in `delete` mode are also in the storage ledger, which survives
restarts:

```sql
SELECT namespace_id, count(*) AS bodies, -sum(delta_bytes) AS freed_bytes
FROM storage_usage_ledger
WHERE reason = 'payload.delete' AND object_key LIKE 'blob:%'
  AND occurred_at > now() - interval '1 day'
GROUP BY namespace_id ORDER BY freed_bytes DESC;
```

The ledger also records deleted documents under the same reason, and it has no
entry for a repository outside any namespace. Storage usage in the product
shows the lower total.

### Not covered

- Memory chunks (`memory_chunk`) are a separate kind and are not swept.
- A body that no ownership row references at the time the cleanup is deployed
  is never visited, because the cleanup starts from ownership rows.

## Required validation

1. Appending to a conversation changes only the new and tail chunks; chunks
   already stored keep their identities.
2. Changed, missing, unowned, reordered or malformed chunks cannot produce a
   valid publication. Cancellation and expired job leases publish nothing.
3. Measure newly transferred bytes, bytes read and hashed, parsing,
   allocations, indexing and completion wait separately. Reduced allocation is
   not proof of reduced cold indexing time or end-to-end transfer latency.
