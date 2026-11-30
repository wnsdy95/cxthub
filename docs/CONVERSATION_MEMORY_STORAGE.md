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
  until chunks no document uses are removed; with the file store that is
  `cxtd repack`, and the PostgreSQL store has no such step yet.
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

## Required validation

1. Appending to a conversation changes only the new and tail chunks; chunks
   already stored keep their identities.
2. Changed, missing, unowned, reordered or malformed chunks cannot produce a
   valid publication. Cancellation and expired job leases publish nothing.
3. Measure newly transferred bytes, bytes read and hashed, parsing,
   allocations, indexing and completion wait separately. Reduced allocation is
   not proof of reduced cold indexing time or end-to-end transfer latency.
