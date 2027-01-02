# Suspected secrets

Status: phase 0, the count (`cxt secrets suspected --count`), and phase 1 are
built: the setting, the masking step, the list of questions, answers in a
terminal, asking in a Claude Code conversation, and adding to the team keys. Phase
2 is built too: asking in a Codex conversation, answers in a Windows terminal and
looking through what was uploaded before; see [Phasing](#phasing). Baseline: `3f4ea2d`, 2026-12-21. The decisions below were
made by the owner; the open points are listed under [Open points](#open-points).

cxt masks a conversation before it leaves the computer: the values listed in
`.cxtsecrets`, then local paths, then the pattern scrub of the configured tier
(`secrets.scrub`), all in `capture.ScrubDoc`. This design adds one step for
text that looks like a secret but is not registered: cxt masks it until the
person says what it is, and the coding agent asks the person in its own
conversation.

It covers Claude Code and Codex. Gemini CLI is out of scope.

## Contract

- **Off by default.** The step runs only in a repository where
  `cxt config secrets.suspected ask` was set. Off, every upload is what the
  steps before it make of it, and so is the masking policy's fingerprint.
- **Registered keys are never asked about.** A value in `.cxtsecrets` is
  masked as today. So is everything the patterns of the standard tier mask by
  their format. A [named secret](#named-secrets) is asked about: the answer masks
  it wherever it stands, or releases it.
- **Commit subjects are outside it.** In the subject of a commit that a report
  names, only registered values and the known formats are masked; a named secret or
  a suspected string there is neither masked nor asked about.
- **A session's title is never asked about.** It is masked as the conversation is.
  One that holds a named secret or a suspected string is left out of the report,
  also where the setting is off.
- **Nothing is blocked.** Git and the agent run as today. The step changes
  what is uploaded, never whether a command or a turn completes.
- **No answer means masked.** A suspected string leaves the computer only
  masked, as `«redacted:suspected»`, until a person answers that it is not a
  secret.
- **The value is never shown in full** in a question, the conversation, a
  command line, shell history, hook output or a cxt log.
- **The passphrase is never asked for in a conversation.**

## Detection

What the pattern scrub masks today
(`cli/internal/adapters/capture/secret_scrubber.go`, called for each part by
`scrubPart` in `cli/internal/adapters/sessionrecords/part_scrub.go`):

| Tier | Masks |
|---|---|
| `off` | No patterns. Local paths are still hidden. |
| `standard` (default) | Private key blocks, AWS access keys (`AKIA…`, `ASIA…`), CXTHub upload tokens (`cxt_up_…`), GitHub tokens (`github_pat_…`, `ghp_` and its kin), `sk-…` keys, Slack tokens (`xox…`, `xapp-…`), Stripe keys (`sk_live_…`, `rk_live_…`, their test keys, `whsec_…`), Google keys (`AIza…`, `AQ.…`, `GOCSPX-…`), GitLab tokens (`glpat-…` and its kin), npm, PyPI and Hugging Face tokens (`npm_…`, `pypi-…`, `hf_…`), JWTs, `Bearer …` values, the password in `scheme://user:password@host`, and [named secrets](#named-secrets). |
| `strict` | `standard`, plus `NAME=value` where an upper-case name holds SECRET, TOKEN, PASSWORD, PASSWD, APIKEY, API_KEY, PRIVATE_KEY or CREDENTIAL and the value has six characters or more, plus runs of 40 or more characters of `[A-Za-z0-9+/_=-]` that hold upper case, lower case and digits, are not plain hexadecimal, and have a Shannon entropy of at least 4.2 bits per character. |

**Decided:** only the uncertain middle is asked about. The first version left the
automatic scrub as it was. Since 2026-12-29 the scrub also masks what is a key by its
name or its format; a random-looking string without a name stays as written unless
the step is on. A string is suspected when it is:

1. the value of a secret-named `NAME=value` (the `strict` rule);
2. a high-entropy run (the `strict` rule);
3. the value of a settings-style assignment: `password: …`, `"api_key": "…"`,
   `token = …`, `client_secret=…` and their kin, in any case, when the value
   has eight characters or more and holds both letters and digits;
4. any other [named secret](#named-secrets). Where 1 or 3 find one too, the string asked
   about is the value as the scrub masks it, without a bracket, the rest of an address or
   an escaped line end that stands around it. In the middle of a line it goes on past a
   `;`, a `,` or a quote with text behind it, which may be of it.

With `secrets.suspected ask` these are masked until answered, whatever the
tier. With `secrets.scrub strict` they were masked already; the step lets the
person release a string that is not a secret. With `secrets.scrub off` the
step does nothing.

A candidate is not asked about when it:

- looks like a path (two or more `/`);
- is a placeholder (`xxxx`, `example`, `changeme`, `<…>`, `${…}`, `$NAME`, a
  call such as `getenv(…)`), but not a named secret that only holds a `$`, a `*` or a
  bracket;
- is a random-looking name made of words (see
  [Names made of words](#names-made-of-words));
- is a random-looking string that is, as a whole, `sha256-`, `sha384-` or
  `sha512-` and the base64 of exactly as many bytes as that algorithm gives: a
  digest as lock files and `integrity` attributes write it. A dependency that was
  just added is in no tracked file yet. Of such strings with random bytes, 63 to
  86 of 100 were asked about before; the others hold two slashes;
- is a random-looking string with `h1:` before it that is, as a whole, the base64
  of 32 bytes: the checksum of a Go module, as `go.sum` and `go version -m` write
  it;
- is in a file the repository tracks at `HEAD` (one batched `git grep -F`):
  the team holds it already, and this removes most test data, hashes and
  lock-file integrity values;
- is listed in `.cxtsecrets`, or was answered before (see
  [Remembered answers](#remembered-answers)).

Commit SHAs, other hexadecimal hashes and UUIDs never reach the step: the
entropy rule leaves plain hexadecimal out.

### Names made of words

Phase 0 left 156 random-looking strings in four repositories. 110 of them were
words of letters between separators, 32 were unbroken, 14 were neither, and none
began like a service key. A random-looking string is therefore left out when it
is a name made of words (`SuspectedWordy` in
`cli/internal/adapters/capture/suspected_words.go`):

- UUIDs are taken out, and what is left is cut at `_ - . / + =`;
- a word is three letters or more with a vowel, in one case or with a capital
  first, as in camelCase;
- there are two words or more, and at least 65 % of the letters are in words;
- no part of 13 characters or more, other than one of digits only, has less than
  80 % of its characters in words, so a key is asked about however many words
  stand before it.

The value of a secret-named assignment is asked about whatever it is made of.
On synthetic strings the entropy rule finds, 10,000 of each key and 5,000 of each
name (`TestSuspectedWordyLeavesNamesAndCatchesKeys` prints them with
`CXT_MEASURE_WORDS=1`):

| Shape | Asked about |
|---|---:|
| Key: base62, 40 | 10,000 of 10,000 (100.00 %) |
| Key: base62, 64 | 10,000 of 10,000 (100.00 %) |
| Key: base64url with - and _, 43 | 10,000 of 10,000 (100.00 %) |
| Key: base64url with - and _, 64 | 10,000 of 10,000 (100.00 %) |
| Key: base64url with - and _, 86 | 10,000 of 10,000 (100.00 %) |
| Key: base64 with + and /, 44 | 9,999 of 10,000 (99.99 %) |
| Key: base64 with + and /, 88 | 10,000 of 10,000 (100.00 %) |
| Key: prefix_live_ and 32 | 9,999 of 10,000 (99.99 %) |
| Key: three words and 32 | 9,999 of 10,000 (99.99 %) |
| Key: four words and 24 | 9,993 of 10,000 (99.93 %) |
| Key: word_ and hexadecimal, 32 | 10,000 of 10,000 (100.00 %) |
| Key: word_ and base64url, 43 | 9,998 of 10,000 (99.98 %) |
| Key: four words, v2 and 16 | 9,937 of 10,000 (99.37 %) |
| Key: 8 groups of 5 | 9,997 of 10,000 (99.97 %) |
| Name: test names, `TestAbcDef_GhiJkl2` | 305 of 5,000 (6.10 %) |
| Name: snake case with a capital and a number | 0 of 5,000 (0.00 %) |
| Name: kebab case with a date | 0 of 5,000 (0.00 %) |
| Name: screenshots and downloads | 0 of 5,000 (0.00 %) |
| Name: tools of a connector, `mcp__uuid__Name` | 185 of 5,000 (3.70 %) |
| Name: slugs with a short random end | 0 of 5,000 (0.00 %) |
| Name: generated classes, `Name-module__part__hash` | 0 of 5,000 (0.00 %) |

It does not catch a passphrase made of words that no secret name stands before.

### Named secrets

A value that stands after the name of a secret is masked by default, where it stands,
as `«redacted:secret»` (`cli/internal/adapters/capture/named_secret.go`). It is the
last thing the scrub does, in conversations and in the tool's own memory, at the
`standard` and `strict` tiers.

The name is the word before `=`, `:`, `:=` or `=>`, in quotes or not, or the key of a
tool's input. Its last words say what it is, in any spelling (`DB_PASSWORD`,
`dbPassword`, `db-password`):

- a password, a passphrase, or the secret of something (`client_secret`);
- an API, access, private, secret, signing, encryption, master, auth or account key;
- a token, after a word that makes it a credential (`access_token`, `authToken`), or
  after any word in capitals (`NPM_TOKEN`), so not `nextPageToken` or `max_tokens`;
- `token` or `secret` alone, unless the value is made of words, as the name of a
  design token or of a Kubernetes secret is.

The value has eight characters or more and holds a letter and a digit. After the
capital name of a password or a secret, as in `DB_PASSWORD=sunshine`, six characters of
any kind are enough. Left as written are stand-ins (`your-api-key`, `changeme`, `xxxx`),
places a value is taken from (`$NAME`, `${…}`, `{{ … }}`, `process.env.…`, `arn:…`),
paths, names of files, addresses, names and calls in code, the pattern of a format or of a
search, and `PWD=`, the folder a shell is in.

A value in quotes ends with them. Without quotes it ends at white space, and at a `;`, a
`,`, a `<`, a `>` or a quote, also where JSON holds them escaped. A password can hold
those: where `NAME=value` has its line, or the quotes around it, for itself, the value
goes on to their end, unless another `name=value` follows a `;` or a `,`. It has its line
also behind the line number, the file name or the `+` that a tool prints before it. Where
an earlier step masked a part of a value (a listed value, a string that `strict` or the
asking step found), what it left goes as well.

What this cannot do:

- a password in a sentence, and an option such as `--password VALUE`, have no such name;
- nor have `ENV NAME value`, `setx NAME value`, `define("NAME", "value")` and XML;
- a value in YAML's block form (`password: |`) stands on another line;
- a short or plain word after `password:` stays, and so do a password with a space, but for
  `NAME="two words"`, one that reads as names in code (`password=SunnyDay2024`) or as a
  variable (`$ecr3t`), one that begins with a bracket and has no quotes, and one that holds
  a stand-in such as `example`;
- a password that holds a `;`, a `>` or a quote in the middle of a line is masked up to it;
- beside a replacement text of your own (`secrets.redact`) the rest of a value may stay.

Where a value is masked after its name, it stays as written elsewhere in the
conversation; `secrets.suspected ask` masks it everywhere, but for a value it does not ask
about (a tracked one, a stand-in). Test passwords are masked too, also those a tracked file
holds. List what matters in `.cxtsecrets`: that is masked wherever it stands.

Measured on 2026-12-29:

| Text | Size | Places masked |
|---|---:|---|
| Claude Code sessions in which cxthub was built | 549 MB | 32, all test values and patterns of formats |
| This repository's text files | 26 MB | 8, all test values and examples |
| Type definitions, documents and settings of its npm packages | 45 MB | 1, a token in an address |
| Go's standard library and modules | 267 MB | 25, nearly all keys and tokens of tests and examples |

The same sessions held no named value that a person would call a key and that was left.
On one core it takes two to six seconds for a gigabyte.

What was uploaded before is not built again by itself: the masking policy's fingerprint is
the same. A conversation that goes on is masked by these rules in what is read of it again,
and `cxt push` uploads the conversations whose records are still on the computer again. A
real key that was uploaded as written is to be changed all the same.

### Paths

A random-looking string with two or more slashes is left out as a path. That
rule would also leave out many keys that a secret name stands before: standard
base64 holds two slashes in 5 to 40 of 100 strings.

**Decided:** the value of a secret-named assignment is asked about with two
slashes or more too, unless it reads as a path (`SuspectedPath` in
`cli/internal/adapters/capture/suspected.go`). It does when, with UUIDs taken
out and cut at `/` and the other separators:

- no part of 13 characters or more, other than one of digits only, has less than
  80 % of its characters in words; and
- less than 30 % of the characters are in parts that hold small and capital
  letters and have less than 65 % of their characters in words.

So `/run/secrets/db`, `~/keys/x.pem` and `./certs/dev/key.pem` are not asked
about. A path with a long random folder in it is. On synthetic values, 20,000 of
each length with two slashes or more
(`TestSuspectedPathLeavesPathsAndCatchesKeys`):

| Value after a secret name | Holds two slashes | Of those asked about, before | Now |
|---|---:|---:|---:|
| base64, 24 characters | 5.4 % | none | 99.11 % |
| base64, 32 | 8.8 % | none | 99.83 % |
| base64, 40 | 12.9 % | none | 99.97 % |
| base64, 44 | 15.1 % | none | 99.98 % |
| base64, 64 | 26.5 % | none | 100.00 % |
| base64, 88 | 40.0 % | none | 100.00 % |
| paths made of words, 20,000 | all | none | none |

The count (`--count`) follows the same rule.

### Measured so far

Counted without printing any string:

| Corpus | Size | Hits before filters | After filters |
|---|---|---|---|
| One Claude Code session | 1.1 MB | 19 distinct entropy runs, every one a path | 0 |
| This repository's tracked text files, standing in for files an agent reads | 18.6 MB | 412 entropy runs, 98 assignments | 148 + 9 by shape; 0 once strings the repository tracks are left out |
| Phase 0 on one computer (958 Claude Code session files, 3.3 GB), four repositories | 41 sessions | 757 distinct strings, 701 of them random-looking | 130 in 11 sessions, 125 of them random-looking |

The last row was counted before names made of words were left out. The same
computer after that, at the `standard` tier, on 2026-12-22; 12 runs gave the same
counts for each repository:

| Repository | Sessions | Found | Left | Assignments | Random-looking |
|---|---:|---:|---:|---:|---:|
| cxthub | 28 | 624 | 73, in 7 sessions | 2 | 71 |
| cxthub-design-system | 4 | 135 | 6 | 3 | 3 |
| a third repository | 9 | 183 | 0 | 0 | 0 |
| a fourth | 0 | 0 | 0 | 0 | 0 |

Random-looking strings went from 156 in the count that led to that filter to 74.
On the same data the filter alone takes them from 190 to 77. The 71 in cxthub:

| By shape | Strings | Sessions | | By source | Strings | Sessions |
|---|---:|---:|---|---|---:|---:|
| words between separators | 38 | 2 | | output of another tool | 40 | 3 |
| unbroken | 25 | 6 | | output of a command | 21 | 6 |
| other | 8 | 3 | | the person's prompt | 8 | 3 |
| | | | | the agent's message | 1 | |
| | | | | a file the agent wrote | 1 | |

38 of the 74 are in two sessions. A guess, not checked: those may be the sessions
that worked on this feature. No filter was added for them. The count took 2.6 s
the first time in cxthub and then 0.6 s, and 0.25 to 0.5 s in the others.

Asking about every `strict` hit would mean about twenty questions per
megabyte of conversation. With the filters, an ordinary session is expected to
give none or a few. One session is not enough to say so; see
[Open points](#open-points).

### Time budget

**Decided:** `cxt secrets suspected --count` finishes within 1 second in every
repository, and every step of this design that runs at a hook or at upload
stays within the same budget. The target was 3 seconds first.

Most of the first count's 30 to 40 seconds went to finding a repository's
sessions: every Claude Code session file on the computer was decoded, whatever
folder it worked in. The count now decodes only the files whose working
folders (their `"cwd"` fields, found by a scan of the bytes) are in the
repository, and stops the scan of a file at the first folder that is.

A file of the repository is read once. Each line is parsed in one pass, several
lines at a time, and looked through for suspected strings while it is there;
the sessions are then cut, and what was found in the records that count is put
together. A line of an unusual shape is left to the full decoder, so the result
is the same. The search runs its expressions only on the pieces of a text that
hold a secret name, a key or a long mixed run. `git grep` looks only for the
strings the filters before it leave and a single pass over the tracked files
has seen. Git's reads that need nothing of each other run at the same time, and
so do those of the Codex history.

The settings and the values `.cxtsecrets` lists are read once, and one pass over
a line looks for all of the listed values. Reading them for every line took
most of the time in a repository that lists any.

On synthetic data on 4 cores with a warm disk cache, with the same counts:

| | First fast version | Now |
|---|---:|---:|
| 28 sessions and 84 sub-agents | 18.5 s | 2.5 s |
| four sessions of 520 MB together | 30.2 s | 2.7 s |

On a computer with real sessions, four repositories took 0.24 to 0.59 s once
their files were in the disk cache. The first run in the largest one took 2.9 s.
The count keeps no index and no cache on disk, so what is left grows with the
session files on the computer: about 0.6 s of the 2.5 and 2.7 s above is reading
4.4 GB of them and the Codex history to find the repository's own.

The step at upload looks only at the sessions being uploaded, while they are
converted, and does not find sessions again. On synthetic sessions, 4 cores and a
local server (`TestMeasureSuspectedStep`):

| | Off | On |
|---|---:|---:|
| 28 sessions and 84 sub-agents, 147 MB: a session went on by 200 KB | 0.38 s | 0.46 s |
| the same: `cxt push` of every session | 8.00 s | 8.95 s |
| two sessions of 130 MB: one went on, with a new string | 0.70 s | 0.96 s |
| the same: `cxt push` of every session | 9.63 s | 9.54 s |
| four sessions of 130 MB, 520 MB: one went on, with a new string | 0.95 s | 1.23 s |
| the same: `cxt push` of every session | 19.6 s | 18.8 s |

**The 520 MB set is over the limit of one second:** a run takes 1.23 s with the
step, and 0.95 s without it. The last two rows were timed once, with the second
part of phase 1. With a
question open, a run also reads the asking session's file from where the
question was given, which added nothing measurable. A run that applies "Not a
secret" reads every session again: 4.3 s for one of 130 MB, 15.5 s for the four,
in the background.

A hook takes 0.01 s beside the server's answer. Listing the questions takes
0.8 s with one session of 130 MB, and 1.1 s with four.

## What is held while a question is open

**Decided:** only the string is held, by masking it. The session is uploaded,
cut and opened as today.

The answer "not a secret" changes the masking policy's fingerprint
(`ScrubPolicyFingerprint` in `cli/internal/adapters/capture/cxtsecrets.go`).
A changed policy makes the collector read the session from its beginning and
upload its conversation again (see "Automatic upload" in [CLI](CLI.md)), sealed
parts included, now with the string as written. Answers given before one run
are applied in one rebuild.

Masking stays deterministic: the same records and the same answers give the
same document, so chunks the server holds are not sent again.

**Built so:**

- A string is masked wherever it stands, not only where it was found: a password
  first met as `PASSWORD=…` is masked in the sentence that repeats it, in parts
  uploaded before, and in the other sessions of the clone, once they are
  uploaded again. Without that the string would leave beside its own mask. A
  value of less than eight characters, or without both letters and digits, is
  masked elsewhere only where it stands alone.
- A string once masked stays masked whatever a filter or `HEAD` says later; one
  a tracked file held when it was first met is not asked about later. So the
  document depends on the records and the answers alone.
- Turning the setting on does not change the fingerprint. "Not a secret" does,
  and the collector then reads every session it uploads by itself again, not
  only those that hold the string; chunks the server holds are not sent again.
  So does an answer that masks a string said to be no secret before: it was
  uploaded as written in between. The state remembers that (`released`), so that
  the conversations are uploaded again also while the setting is off, and the
  question says that an earlier upload may hold it as written.
- Turned off, the setting asks about and masks nothing new, and what was masked
  stays so. A string said to be no secret stays as written, also after the name of a
  secret, where the scrub would mask it. Turning it off takes a person's terminal, and so does
  `secrets.scrub off` meanwhile.
- A state file that is lost or broken is replaced by a new one, and everything
  that looks like a secret is masked and asked about again. While it cannot be
  read or locked, the report goes up without the conversation, as with a
  `.cxtsecrets` that cannot be read.
- A value cut off by a tool's output limit, or split over two records, is
  another string: a piece that still looks like a secret has its own question,
  and one that does not (no secret name before it, less than 40 characters) is
  not found.
- Codex conversations are masked by the same step; what can be answered in one
  is under [Asking](#asking).
- Text cxt makes of a tool's own memory is masked by the same step. A string met
  only there is not asked about and stays masked.

The collector keeps the questions it has not had answered under
`<git-dir>/cxt/`. An entry holds where the value is (the session file, the
record and the position in it) and a keyed HMAC of the value, never the value.

## Asking

The collector finds candidates while it masks. The agent learns of them from
hooks cxt already registers:

- `UserPromptSubmit` and `SessionStart` add one line to the
  `additionalContext` they already give (`writeContext` in
  `cli/internal/adapters/delivery/hook/handler.go`): how many strings were
  masked as suspected, that the agent should run `cxt secrets suspected` and
  ask the person, and that it must not answer for them.
- No new hook is added and `Stop` is not used: a `Stop` hook that keeps the
  agent going would block it, and nothing is urgent while the strings are
  masked.

`cxt secrets suspected` prints each question with a short code (for example
`S-7Q4K`), the exact question text and the exact option labels. The agent asks
with its question tool, or in plain text where it has none, and the person
answers. The answer is written by the tool into its own records, which the
collector reads anyway. Neither the agent nor the person needs to run another
command for the answer to count.

A commit made in a terminal or a graphical Git program, or a session that has
ended, changes nothing: the strings are masked by the collector either way.
They are asked about at the next prompt of an agent session in the
repository, or answered in a terminal with `cxt secrets suspected`.

The MCP server stays read-only and plays no part: the server never holds a
suspected string unmasked.

**Built so (Claude Code):**

- The line is given at the start of a session and at the first prompt after new
  questions, not at every prompt. A session without a person (its entry point
  is `sdk-…`, as with `claude -p`) is given none.
- Run by the agent of a session, the listing ends with the input of the
  question tool, at most four questions a call, and notes for each the session,
  the time, the size of the session's file and a keyed HMAC of its text and
  options. Answers are looked for from there on, only in the sessions named, and
  only while a note stands: until an answer, or for 30 days.
- A question about several strings offers "Mask all on this computer only" and
  "Choose one by one", which is no answer: the agent then runs
  `cxt secrets suspected show <code>`, which gives a question for each string.
- Answers are applied before a run reads the masking policy, so several cause
  one rebuild, and before a listing. When a string is answered twice, the later
  answer counts.
- A string as a question shows it (`●●●`, `Hq3m…0dLs`) is not asked about when
  it stands in the conversation again.
- Typed while the agent works, an option is queued by the tool in another kind
  of record and does not count; typed again it does.

**Built so (Codex):** checked with Codex 0.180.0 and a local stand-in for the
model.

- Codex gives the agent what a `SessionStart` or `UserPromptSubmit` hook adds, so
  the line is the same. A session whose file says that nobody sits at it (source
  `exec` or `mcp`, or started by another agent) is given none.
- Codex has a question tool, `request_user_input`, with at most three questions
  a call. It works in Plan mode only; in the default mode Codex refuses the call.
  The listing therefore ends with the input of that tool for Plan mode, and with
  the instruction to ask in a message otherwise.
- The options are "Mask on this computer only" and "Decide in a terminal".
  Codex's records cannot show that a person answered (see [Trust](#trust)), so
  nothing is noted and none of them is read. The agent records "mask", which it
  may do alone, with `cxt secrets suspected mask <code>`.
- Codex's sandbox lets a command read the repository and Codex's own records, but
  not write in the Git directory, where cxt keeps the questions. The listing
  works in it; `mask` says that it has to run outside, for which Codex asks the
  person. Without that no answer is noted, and the strings stay as they are.
- `mask` with the code alone answers for every string of the question nobody
  answered about, and for the only string of a question also after "not a
  secret". When an upload may hold one as written, it says so and has the
  conversations uploaded again.

### Options

| Option | Who may choose it |
|---|---|
| Mask and add to team keys | A person (see [Trust](#trust)) |
| Mask on this computer only | A person, or the agent alone (`cxt secrets suspected mask <code>`) |
| Not a secret | A person |

## What the person sees

Each question says where the string came from, so that the person can decide.
For each string:

1. **Session and turn:** the turn number, the local time to the minute, and the
   first few words of that turn's prompt.
2. **Source,** from the record that holds the string: the output of a command
   (the command line, for example `env` or `cat .env`); a file read (the path
   relative to the repository and the line, `~/…` outside it); a file the agent
   wrote or edited (path and line); the output of another tool (its name); the
   agent's own message; or the person's prompt.
3. **One line of context,** about 60 characters around the string.
4. **The value, shortened:** its kind, its length, and at most four leading and
   four trailing characters, together no more than a quarter of its length. A
   value shorter than 16 characters shows no characters at all.
5. **Whether it opens to the team:** already open (its commit, or a copy with
   the same author time, author and subject, is on the remote, so the masked
   text is what others read, and "not a secret" would show them the value); may
   open once pushed (committed, not on the remote), or not committed (only the
   uploader reads it until it is committed and pushed); both may open earlier to
   teammates when the uploader shows them what is not pushed yet. It is decided
   from local Git with the rule the server opens by (`PublishableRanges`) and
   says "may", since the local copy of the remote's branches can be stale.

Every text in a question (the prompt excerpt, the command line, the context
line) is taken after masking, and any other suspected string in it is masked
too. The full value is shown only by
`cxt secrets suspected show <code> --reveal`, and only to a terminal.

Strings from one source, such as one read of `.env`, form one question: the
source once, then one line per string. Its options are "mask all and add to
team keys", "mask all on this computer only" and "choose one by one"; "not a
secret" is given one string at a time, with codes such as `S-7Q4K.2`. A string
found in several places is one question that names the first and counts the
others. At most five questions are given at a time.

```text
3 suspected secrets from one source (S-7Q4K)
Turn 12 · 14:32 · "check the deploy settings"
Source: output of `cat .env`
  line 2  DB_PASSWORD=●●● (assignment, 14 characters)
  line 3  STRIPE_KEY=rk_l…Q9vZ (random-looking, 32 characters)
  line 5  SESSION_SECRET=Hq3m…0dLs (random-looking, 64 characters)
Opens to the team: in commit a1b2c3d, may open once pushed, or earlier if you show teammates what is not pushed yet
All three were uploaded masked.
[Mask all and add to team keys S-7Q4K] [Mask all on this computer only S-7Q4K] [Choose one by one S-7Q4K]
```

## Trust

The agent runs commands as the person's own user. It can act without asking:
by mistake, in an auto-approve mode, in a headless or cloud session with
nobody present, or because text it read told it to.

**Decided:** the agent alone may only mask on this computer. "Not a secret" and
"add to team keys" take effect only on an answer that a person gave. No command
lets an agent answer "not a secret".

The collector takes an answer as the person's when all of these hold:

1. it carries the code cxt issued;
2. it is a record the tool writes for the person: the result of the agent's
   question tool, or a prompt the person typed. Text the agent wrote and the
   output of any other tool (a web page, a file) never count;
3. its text is exactly one of the option labels, and the question-tool call
   holds cxt's question text;
4. it was given in the same session, after the code was issued.

**Which records are a person's** was checked with Claude Code 2.1.355 and a
local stand-in for the model, by comparing the records of each way to answer:

| Who answers | What the record shows | "Not a secret", "add to team keys" |
|---|---|---|
| A person picks, in the terminal | entry point `cli`, decision from `user_temporary`, a part of kind `answer` | counts |
| A person types a prompt, in the terminal | entry point `cli`, source `typed`, origin `human` | counts |
| A `PreToolUse` or `PermissionRequest` hook fills the answer in | decision from `hook`, `executedInput` | no |
| A `PostToolUse` hook rewrites the answer | no part of kind `answer` | no |
| The question times out (`askUserQuestionTimeout`) | `afkTimeoutMs`, no part of kind `answer` | no |
| A program that runs Claude Code through the SDK, by itself | decision from `user_temporary`, as a person's; entry point not `cli` | no |
| A person in an app that runs Claude Code through the SDK | cannot be told from the row above | no |

**In Codex no record is a person's.** Checked with Codex 0.180.0: its terminal
gives a typed prompt the originator `codex-tui` and the turn trigger `user`, and
keeps an answer of the question tool as the tool's plain output. Both names are
free text that a program sends to `codex app-server`; one that sends them, and
answers the question tool by itself, leaves the same records. "Not a secret" and
"add to team keys" are therefore not offered in any Codex session, nor taken.

A field that is missing or unknown counts as no person, so a version of the tool
that writes other records keeps the strings masked. The entry point of an app is
taken from an environment variable that any program can set or inherit, so it is
no evidence. In every session but one in the terminal the question therefore
offers "Decide in a terminal" in place of both, with the command to
run there. If the person says "Not a secret" all the same, the agent is told to
say plainly that it was not taken, that the string stays as it was, and that
command. A cloud session has no terminal of the person's: there the option is
"Decide later" and the string stays masked. The accepted entry points are one
list, `suspectedPersonPrompts` in `cli/internal/domain/suspected_answers.go`. `claude -p` alone is
never offered the question tool.

An option also has to stand in the call with cxt's own description and nothing
beside it, so that the agent cannot say something else about it. Two questions
with the same text in one call do not count: the record does not say under which
one the person picked. Masking
counts in every session and whoever asked for it: it is what happens without an
answer.

An answer typed into `cxt secrets suspected` in a terminal also counts. A
program can imitate a terminal, so this is weaker evidence. The command takes no
answer when standard input or output is not a terminal, or when `CLAUDECODE`,
which Claude Code sets for the commands it runs, `CODEX_THREAD_ID` or
`CODEX_SANDBOX` is set.

What this guarantees: no mistake of the agent, no auto-approve mode, no
session without a person and no instruction hidden in a page or a file
uploads a suspected string unmasked. What it cannot guarantee: a program that
deliberately edits the tool's records or cxt's state as the same user, or types
into a terminal in place of a person, or a
person who answers without reading. The value also stays in the tool's own
records on the computer, which cxt does not change.

## Adding a team key

The answer "mask and add to team keys" adds the value to the repository's
`.cxtsecrets` and shares it encrypted, as `cxt secrets push` does. From then on
it is masked for everyone, like any registered key.

```text
cxt secrets add --suspected <code>
```

- It takes a code, never a value, and only the code of a question cxt asked:
  an agent cannot use it to mask ordinary words. It reads the value again from
  the place the question recorded, checks it against the HMAC, and prints
  nothing of it.
- It needs the person's answer, given in a Claude Code session in a terminal
  (see [Trust](#trust)). Run by a person in their own terminal, the command is
  the answer. Without one, the string stays masked on this computer only, and
  the command says so. Its question stays open: the tool writes its records a
  moment after the agent goes on, so the command waits up to 3 seconds for the
  answer, and one that comes later still counts.
- Git has to ignore `.cxtsecrets`: the command sees to it with
  `.git/info/exclude`, and stops when the file is tracked or taken back in. It
  could be committed otherwise. Also, Claude Code 2.1.355 shows what a command
  changed in files Git does not ignore and keeps it in its records, so the
  value would be on the screen. `cxt secrets pull` and `cxt init` check the same
  before they write the file.
- The passphrase comes from `CXT_SECRETS_PASSPHRASE` or from the credential
  `--remember` saved; `-p` is refused, since a command line is recorded. With
  no passphrase the string is masked on this computer only, and the person is
  told to run the command in their own terminal. An agent must never ask for
  the passphrase in the conversation; the question and the command output say
  so.

It follows the editing revision and baseline of `cxt secrets push` and `pull`
(`syncSecrets` in `cli/internal/adapters/delivery/cli/secrets_sync.go`), under
the same lock:

1. When the local `.cxtsecrets` is what the baseline recorded, it pulls the
   newest list, adds the value and pushes with that revision. On
   `secrets_conflict` it does so again, at most twice: the change only adds a
   line.
2. When the person has edits they have not pushed, it pushes nothing: it does
   not send someone's draft. The string is masked on this computer only, and
   the person is told to push their edits first.
3. With no baseline, it pulls when the server holds a list and no local file
   exists, and stops with an explanation when a local file exists. It never
   suggests deleting the baseline.
4. With no baseline, no list on the server and no local file, it creates the
   list. A local file that was never shared may hold more than the person means
   to share, as `cxt init` fills it from `.env`: it is not sent, and the person
   is told to push it.

The local file is written only once the server has the list, and not when it was
edited meanwhile. Its encoding and line ends are kept.

On success the question is closed: the string counts as masked on this computer
too, so that it stays masked if the team takes it out of the list, and no agent
adds it again. Until then the listing names it. The server records the change as it records
any push of the list (`repository.secrets.updated`). On any failure the string
stays masked on this computer, and the message names the reason and the
command to run again.

## Remembered answers

**Decided:** "not a secret" and "mask on this computer only" are kept as keyed
HMACs, per person and repository, on this computer, under `<git-dir>/cxt/`. The
key is random and stays on the computer. A string answered once is not asked
about again in that clone. Another computer asks once more.

## Sessions uploaded before

**Decided:** only on request.
`cxt secrets suspected --scan-uploaded` reads the sessions already uploaded
from the tools' records and asks about what it finds. A string masked then is
masked in a new upload of the conversation, which replaces the stored one. The
earlier document is deleted when no report names it, but its pieces stay in
the server's storage until the operator removes unused pieces, and others may
have read it. The command says to revoke the key.

**Built so:** the state names the sessions uploaded before the setting was
turned on, with the time of the last record sent. Records up to that time are
not looked through, except those of a Codex thread that `codex migrate-rollouts`
converted from a file without turns (`rollout-2/item-1`): cxt up to 0.6.0 could
take them for copies of another thread's and leave them out, so their time does
not say that they were sent. They are looked through when they are read, which a
sealed part of a long conversation is not while it stays the same. A string
without an answer that also stands in a record from before that time is marked
(`maybe_sent`), and its question says that an earlier upload may hold it as
written, of the strings it is true of and also once their record is gone. A
string stays masked while the setting is off. When it is turned on again, the
marks a string was asked about with are kept for it (`earlier`), so that what
was uploaded in between is not taken for an upload that holds it as written, and
what was uploaded before still is. What `secrets.scrub off` let through as
written is not noted. The command lifts the marks, reads each uploaded session
that is still on this computer as an upload does, so that its strings become
questions, and uploads nothing itself. A string that stands in a record sent
before is marked so (`sent`), and its question says of that string that it left
as written and that a real key has to be changed. A card that says something of
single strings gives each its reference. Looking uploads nothing and leaves the
masking policy's fingerprint as it is. An answer that masks such a string
changes it, which has every conversation built and uploaded again, as after "Not
a secret"; a string answered as masked before it was known to have left as
written is therefore asked about again. A session that goes on is uploaded with
every string without an answer masked, as always. A session that cannot be read
now, or is no longer on the computer, is counted and said.

## Several computers, Windows, offline

- Each computer's collector masks and asks about its own records. Answers kept
  on one computer do not reach another; team keys do, through
  `cxt secrets pull`.
- Clones keep their state apart under their own Git directory; the worktrees of
  one clone share it.
- On Windows `.cxtsecrets` may be UTF-16 (`LoadSecrets`); `add` keeps a file
  readable as it was. Answers in a terminal are tested in a real Windows
  console (`TestWindowsAPersonAnswersSuspectedInAConsole`).
- Offline, masking and questions work as usual; adding a team key fails and
  the string stays masked on this computer.

## Server and deployment

**Decided:** the first version is the CLI only. The setting and the answers are
local, and team keys use the existing encrypted list. There is no migration, so
only cxt is released.

A later web setting, syncing answers or counting them on the server needs a
migration. Every server checks migrations at startup and refuses a newer
schema, so the database and all servers (`cxtd`, `cxt-mcp`, workers) go out
together in one offline window, then the web app, then cxt.

## Audit and analytics

- Adding a team key is recorded as `repository.secrets.updated`, with who and
  when; the server cannot read the value.
- "Not a secret" is local in the first version and has no audit record. When
  answers are synced, `secrets.suspected_dismissed` records who, when, the
  kind and how many, never a string or a hash.
- cxt sends no product analytics today. The first version shows counts locally
  (`cxt secrets suspected --stats`). Counts per kind (found, asked, masked,
  added to team keys, not a secret, time to answer in buckets) may later go in
  the collector's report and in [Telemetry](TELEMETRY.md). No string, hash or
  shortened value is ever sent.

## Tests

- Off: uploads are what the scrub makes of them, and the policy fingerprint is
  unchanged; every existing masking test passes.
- Named secrets: each way a name and its value are written; what is no secret; text
  masked twice; a value of which another step masked a part; a released value, with the
  setting on and off; what is asked about; tool input; memory.
- On: each kind is masked as `«redacted:suspected»`; the standard patterns
  still mask as before; each filter; the same input and answers give the same
  document.
- "Not a secret" uploads the string as written, and several answers cause one
  rebuild.
- Answers: a code in the agent's text, in a web page or file result, in another
  session, or with another option text does not count; a question-tool answer
  and a typed prompt do; in both Claude Code and Codex records.
- Sources: command output, file read with path and line, file write, another
  tool, the agent's message and the prompt, in both tools' records; grouping;
  the three states of opening to the team.
- No full value in any question, command output, hook output or log: all output
  is searched for the raw string.
- `add`: refuses `-p`; without a passphrase masks locally; retries a conflict;
  pushes nothing over unpushed edits; both cases without a baseline; UTF-16.
- Hooks still always exit 0.
- A corpus of false positives: hashes, SHAs, UUIDs, base64 test data,
  lock-file integrity values, long paths.

## Docs to change when it is built

- [CLI](CLI.md): `cxt secrets` (`suspected`, `add --suspected`), the masking
  steps under "Automatic upload", `secrets.suspected` under `cxt config`, and
  the hook line under "Hooks".
- [Architecture](ARCHITECTURE.md): the fourth masking step.
- README (privacy) and CHANGELOG.

The text for the later web setting:

- English: "Ask me about strings that look like secrets". "When this is on,
  cxt masks text that looks like a secret but is not in .cxtsecrets, and your
  coding agent asks you about each one. You can mask it and add it to the
  team's keys, mask it on this computer only, or say it is not a secret. Until
  you answer, it stays masked. Keys in .cxtsecrets are always masked and never
  asked about."
- `ko.ts`: the keys `suspectedSecretsLabel`, `suspectedSecretsHint` and
  `suspectedSecretsError`, with the Korean text written in that file when the
  web setting is built.

## Phasing

0. `cxt secrets suspected --count`: counts only, to measure false positives on
   real sessions before anything is masked. Built: it reads Claude Code and
   Codex sessions through the readers `cxt segments` uses, with `.cxtsecrets`
   and local paths masked as on upload, and looks for suspected strings after
   the standard patterns, so what it counts is what the step would ask about,
   named secrets among it.
   A value that holds a mark of the standard scrub (`API_TOKEN=«redacted:…»`)
   is masked already and not counted. Values `.cxtsecrets` lists are masked
   before it looks, so the `listed` column is normally zero; it counts only a
   listed value that step leaves, such as one shorter than `secrets.minlen`.
   What is left is broken down by where it was seen and, for random-looking
   strings, by shape. It prints counts only; see [CLI](CLI.md#cxt-secrets).
1. The CLI, Claude Code first, in three parts:
   1. Built: the setting, the fourth masking step, the list of open questions,
      `cxt secrets suspected` with answers in a terminal, and remembered answers.
   2. Built: the hook line, and reading answers from Claude Code's records.
   3. Built: `cxt secrets add --suspected`, and the option "Mask and add to
      team keys".
2. In three parts:
   1. Built: asking in a Codex conversation.
   2. Built: answers in a Windows terminal.
   3. Built: `cxt secrets suspected --scan-uploaded`.
3. The web setting, synced answers, counts and audit records (a server change).

## Open points

- **"Not a secret" in the desktop app and editors.** It counts only in the
  terminal, since a program's answer leaves the same record there (see
  [Trust](#trust)). The records of the real desktop app were not seen; should
  they show that a person answered, they can be added.
- **"Not a secret" in Codex.** Not taken, since its records do not show who
  answered (see [Trust](#trust)). Should a later version show it, it can be added.
- **False positives beyond one session.** The figures above come from one
  session and from the repository's own files. Step 0 measures real sessions
  before the filters are settled.
