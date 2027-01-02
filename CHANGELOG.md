# Changelog

All notable changes to CXTHub are documented here.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and releases follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- The database is ready for free trials without a card: migration 0216 adds two empty
  tables, for the answers given when a trial starts and for the consent to advertising
  by e-mail, and allows one trial for each repository, space or enterprise and one of
  each plan for each account. Both are deleted with the account. Run
  `schemas/db/runtime_rights/0216.sql` after the migration; the API does not start
  without it.
- The server has free trials of Basic and Pro, 14 days each and without a card: whoever
  may buy a plan can start its trial after five short questions (`POST /billing/trial`).
  A trial ends by itself and charges nothing. It never ends, stops or refuses a plan
  somebody pays for, the plan can be bought during it, and what is over its limit when a
  trial ends has seven days. In a space where somebody pays for a repository's Basic, a
  trial of Pro gives each private repository 10 GiB of its own, so that the others cannot
  use up what Basic gives. An e-mail says beforehand that the trial ends. The answers are
  deleted after twelve months or with the account, or by the operator for a person who asks
  for it (`cxt-admin billing-trials --delete-answers`); `cxt-admin billing-trials` shows
  the trials and the answers. **Trials open on 2027-01-07 at 00:00 in Seoul**;
  `BILLING_TRIALS_FROM` takes another time, or `off`.
- An account can agree to advertising by e-mail, when it starts a trial (`marketing`) or
  at any time (`marketing_consent` in `PATCH /me`), and take that back; `GET /me` says
  what it said last. It is never a condition. `cxt-admin billing-trials --mail-list`
  lists who agreed. Nothing sends such e-mail.
- Six more articles in English under the guide, twenty in all: a test of raw context
  against summaries with 336 sessions, with its data as a file to download, why Claude Code
  forgets a project, how to build shared memory for coding agents, how to search a team's
  conversations, five memory tools compared, and claude-mem and CXTHub compared.
- In the list at the left of a repository's sessions, the worktrees, the branches, the pull
  requests and the setup address each open and close by their heading. A closed group says how
  many items it holds, and stays closed in this browser for every repository. When the page
  comes to an item of a closed group, the group opens, and no group closes by itself while the
  list is in use. Closed again over the item the page shows, its heading has a bar at the left.
- An agent can name a commit in `session_commit` by the first 7 or more digits of its
  number, as `git blame` prints them. When several commits begin so, the answer lists
  them. On the web an address with such a short number (`?commit=1a2b3c4d`) opens the
  search for it instead of the default list.
- `session_commit` also gives the notes people wrote about the commit, to whoever reads
  them on the web, and also when no session made the commit.
- The landing page links to four articles of the guide, and the link of every article
  shows a picture with its title.
- The files of the landing page and of the price list hold their whole text in English,
  so a search engine or a reader without JavaScript gets the page. The landing page also
  says in the words of schema.org whose site it is.
- Basic and Pro can each be tried for free for 14 days without a card, from the price
  list and from Settings > Billing. Five short questions start a trial, and it ends by
  itself. Billing says how long it still runs, what follows, what a purchase does to it,
  and which pages of the guide to begin with, chosen from the answers. A consent to
  advertising by e-mail is asked for apart from it, is never needed to start, and can be
  given and taken back in the account settings. Trials open on 2027-01-07 at 00:00 in
  Seoul, and until then nothing of this shows.
- A search that finds nothing as one phrase looks for its words separately: all of them
  in one message, title or note, then in one segment, then most of them. The web says so
  above the results and marks each word; `session_search` answers `match` and `words`.
  Common endings do not matter ("uploads" finds "uploading"), nor does a Korean particle
  behind a word or a number, and "PR #882" finds the pull request.
- A search for two characters also finds conversations, once the server has prepared
  them: a Korean word of two syllables, or two letters as a word of their own.
- When `session_search` finds nothing, the answer names the repository that was searched
  and says why, and what to try.
- The page of your own session says when teammates cannot read what follows its last commit, or
  only its beginning: under the title once that part has rested for an hour, with a link to it,
  and beside the part in the list of segments and in the conversation. The line under the title
  also leads to the last commit, where you can write a note. `session_list` of the MCP server
  tells your assistant the same of your own sessions (`uncommitted_open`), so that it can say so
  when you hand a session over, and `cxt segments push` says how many of the sessions on the
  server have conversation that is not committed yet.
- Sessions go by the title they have in Claude Code or Codex, for example "Main work session",
  in the lists, on their page, at the commits they made and in the MCP server's `session_list`
  and `session_commit`. The subject of the newest commit, their name until now, stands on a
  second line. cxt uploads the title masked as the conversation is, and leaves out one that holds
  a string that looks like a secret; teammates see it once the point it was given at is open to
  them, and never a name the session carried over from the one it was begun from (`/clear`,
  `--fork-session`, a fork in Codex). Codex names a thread by your first message when its model
  gives it no name; such a name is not taken, nor one that Codex cut in the middle of what looks
  like a key. A cloud session has to ask for its own title once (`get_session`), and cxt
  tells it so when it begins; the rest of that answer, such as the session's to-do list, is not
  uploaded. Sessions without a title, and those of an older cxt, are named as before.
- `cxt` is ready for showing teammates what you say in your sessions before it is pushed. You will
  turn that on for one repository, on the web ("Show teammates what is not pushed yet"); it is off
  at first, and the server and the web bring it later. For it, each report now says from which
  place on everything was said in the session itself, in this repository, and since when. What was
  copied from another session, was said in a folder of another repository, or has no certain time
  gives no such place and stays closed, with all before it. Only positions and times are sent. A
  session in which nothing was said since 2026-12-30 is not uploaded again, and an older server is
  sent the report without them. Once you have it on, `cxt segments push` says so.
- A session that starts or goes on is told where to read what teammates show before it is pushed,
  when the server names any: whose session it is, the commit it follows, the `session_read`
  call for it, and, quoted when the server gives it, the last answer of the agent there.
- cxt tells the agent session when its automatic uploads keep failing. They run in the
  background, where nobody sees that they do, and commits then show no session in CXTHub.
  When every run has failed for three hours or more, a session is told at its start, and
  once at a prompt, to run `cxt segments doctor` and to tell the person what is wrong and
  which command puts it right; it runs that command only when the person says so.
  `cxt segments doctor` also says since when every run has failed.
- What Claude Code writes down of a session when it compacts the conversation, its own
  memory of the work, is given on its own, the newest one of each session: on the
  session's page above the conversation, in `session_read` with `segment: "memory"`, and
  beside the commits' summaries in `session_summaries`. Its uploader always reads it, and
  a teammate once everything it tells of is pushed. It is found in the conversations
  already uploaded, too. Of Codex it is given where Codex compacts with a model provider
  other than OpenAI: cxt now uploads what Codex wrote then, at its place in the conversation.
  What OpenAI's service compacts for Codex is encrypted, so there is none of such a session.

### Changed

- The guide and the landing page say what `cxt` 0.7.0 masks: also a value that follows the
  name of a secret, such as `DB_PASSWORD=…`.
- The MCP server's instructions begin with the arguments each tool requires. Some
  clients call a tool before they have read what it needs, and failed.
- The web's build has two pages where it had one: `index.html` is the landing page, and
  `_app.html` is what a web host must serve for every other address without a file.
  `vercel.mjs` and the Cloudflare Worker do. A host set up by hand that sends unknown
  addresses to `index.html` keeps working, but search engines then read the landing
  page's address on every profile: point it to `_app.html`.
- A new session is told what the newest commits did, instead of the last answers of
  earlier sessions. The text names the newest eight commits of the branch from your own
  Git, three of them with their message and files, and at those three the last answer of
  the session that made the commit and how to read the rest. An answer that is too long is
  cut without its tables, which mostly list what was done, so that its sentences have the
  room. The text is at most 8,000 characters; before, a long one could pass the 10,000
  characters Claude Code takes from a hook, and the session got only its beginning. Commit
  messages are quoted, so that no line in one passes for a line of cxt. When the server
  cannot be reached the commits are given all the same.
- A new session is also told what people noted by hand about those commits: at most three
  notes, each with its commit, its author and its beginning, quoted. Before, an agent found
  a note only when it asked for that very commit. `session_summaries` gives them as well,
  and the API in `notes` of `GET /repos/{repoID}/anchored-memory`, to whoever may read them.
- A new session is told which of your other sessions went on after their last commit on that
  branch, with the call that reads that part: no commit and no summary holds it, so a
  decision made there was easily missed. Only you are told. `session_summaries` and the API
  name them in `own_rests`.
- The note a session starts with names the repository as the MCP tools take it, so the
  agent need not list the repositories first.
- A commit's summary keeps the answers that closed a turn, not the notes an agent writes
  between two steps. It also holds what you chose when Claude Code asked you a question,
  and what the session's task list still had to do at the commit. When a turn goes on
  after its commit, the summary is written again with how the turn ended.
- An organization, enterprise or repository that is deleted for good keeps no
  display name, logo or settings in the database: only identifiers, dates and
  who created, owned and deleted it. Migration 0215 does the same for what was
  deleted for good before. It has no rights script.
- A commit that a coding tool made under its own name, such as "Claude", now names the session
  that made it, on the commit's page and in the list of commits. A commit without a session of its
  own takes it from the pull request squashed into it, or from what it was before a rebase;
  several sessions are counted. Commits under another name, and those of no known session, are as
  before.
- A member can write a note at a commit that a session made, too, for what was decided
  after it. The button stands with the commit's other actions, and the notes stand before
  the conversation. Until now the web offered this only where no session explained the
  commit.
- The page of an organization that has a public repository opens for everyone, signed in
  or not, and shows its name and its public repositories. Its members, private
  repositories, teams, logo and settings stay hidden, also in
  `GET /api/v1/public/organizations/{slug}` and `GET /api/v1/public/namespaces/{slug}`,
  which leave `id`, `logo` and `created_at` out for people who are not members. An
  organization without a public repository is still not found, like an address that does
  not exist. Before, the page of every organization was found by its members only, so the
  link to it from a public repository led nowhere for anyone else.
- The terms of service, the refund policy and the privacy policy of cxthub.io now say what
  a free trial of Basic or Pro is, what the answers given at its start are used for and
  how long they are kept, and that advertising is e-mailed only to people who separately
  agreed. Article 11 of the terms now limits the use of personal data to the purposes the
  privacy policy states, no longer to providing the service. The privacy policy also says
  that a person can choose, for a repository, to show its members conversations that are
  not pushed yet, which is off at first; the setting comes later. It names two facts more:
  the title of a session is received, and anyone can see the name of an organization that
  has a public repository. All of this applies from January 7, 2027. People who are signed
  in see a notice of it.
  The first version of the privacy policy stays readable at `/legal/privacy/2027-01-01`,
  and the policy links to it.
- The note `cxt fork` writes in place of the beginning it left out has the time of that
  beginning. It had the time of what follows it, as if it had been said then.
- The timings of the web app in Sentry keep the numbers of the web vitals, and no longer
  the element each was measured on.
- The search of a repository's sessions takes less time and finds the same, most of all when
  the words of the query are looked for separately. It gains little for words that are in one
  message when a repository has more conversation than the word lists hold. The first
  `session_search` after the MCP server started is prepared while the agent makes another
  call, such as `session_list`, and then takes about as long as any other.
- A commit without a session whose push many computers with cxt may have made names the two
  that were heard last and counts the others; a fold below lists them all, and there you
  rename your own. Before, the sentence named every one of them, which took most of the page
  in a repository with many cloud sessions.
- A form in a dialog that is longer than the window, such as the one that starts a trial,
  has Close beside its title as well. On a phone the only button that left it stood at the
  end of the form.
- A new session is also given the coding tool's own memory of one of the sessions that
  made the newest commits, at the end of the text it starts with: up to 2,000 characters,
  quoted as a record, without what that session was asked and had still to do.
- What a coding tool wrote when it compacted a conversation also tells of the parts before
  it. A teammate now reads it, finds it in a search and gets it over MCP only once those
  are pushed, too, and until then the page says that it stands there.

### Fixed

- A masked session recording of a visitor who consented can be looked at: it holds the
  site's own style sheets, which were masked with the texts, so that a page played back
  without any layout. The page is taken whole once in place of three times, and what is
  sent to the analytics is packed. It also keeps the theme the visitor chose, which
  choice of each group is on, and where a drawing places its words.
- Beside a guide page, the line that says how many pages are further up or down stays in
  line with the names above it while the list is scrolled.
- In the list at the left, the bar beside the page that is open can be seen in dark mode,
  where it had the color of the page, and in high contrast, where it was not drawn. While
  the keyboard is in a list whose edges fade, they do not: the ring around the chosen item
  faded with them.
- The analytics count a page that does not exist as such, not as somebody's profile.
- A page that says that no user, organization, enterprise or repository has its address
  names no canonical address and asks search engines not to list it. On Cloudflare an
  address that no page can have, such as `/wp-login.php` or an unknown page of the guide,
  is answered with the status 404.
- `robots.txt` lets a search engine that draws a page ask the API what a public address
  holds and whether the server is up. Kept from both, it would draw every profile as
  "CXTHub cannot be reached right now".
- When the server fails, the page of a user, an organization or a public repository says so
  and offers to try again. It said that nobody has the address, or asked to sign in.
- A change in the account settings while the browser is offline says at once that it was
  not saved. Before, it waited for the connection, and a switch looked changed meanwhile.
- cxt hides your home folder in an uploaded conversation also where a tool writes it
  without its whole path: in the folder names `ls ~/.claude/projects` prints, in an
  archive's list, inside an address, and as Claude Code's search command on a Mac names
  its `Library`.

## [0.7.0] - 2026-12-30

### Added

- A line above each segment of an open conversation says which MCP servers, skills and
  plugins it used, and opens to their names with the number of calls, also for what was
  uploaded before (`GET .../anchored-sessions/{provider}/{sessionID}/tools`).
- The activation funnel of `docs/TELEMETRY.md` now goes on to a paid plan: how many
  accounts opened a checkout, started a plan and reached its first payment, a free
  first month told apart. Its queries are one read-only script,
  `schemas/db/maintenance/activation_funnel.sql`, which
  `deploy/render-activation-funnel.yaml` runs inside the database's private network;
  it prints counts only and can leave named accounts out.
- The web can be deployed to Cloudflare Workers as well as to Vercel, from the same
  rules (`npm run build:cloudflare`, `deploy/CLOUDFLARE.md`).
- Settings > Billing shows the plans you pay for whose payments stopped because the
  repository, organization or enterprise was deleted, and you can cancel them there
  (`paused` in `GET /api/v1/billing`). Until now nobody could while it was deleted,
  because PayPal's own page has no button to cancel a suspended subscription.
- A link to cxthub.io shows a picture where it is shared, and a link to the price
  list, the guide or a legal page shows that page's own title and text. Before, no
  link had a picture, and each of these showed the landing page's.
- Fourteen articles in English under the guide: how a team shares Claude Code's memory,
  how to share sessions with teammates, what Claude Code remembers by itself, when to use
  `CLAUDE.md`, `MEMORY.md` or the session history, where that history is stored, how to
  export it, how to attach sessions to Git commits, how to move work between Claude Code
  and Codex, how Entire CLI and CXTHub differ, how to run the server yourself, how to
  review AI-generated code with the conversation behind it, how to keep an agent's context
  across sessions, how to hand off a task to another developer, and how to keep secrets
  out of an agent's memory. Each can be read without JavaScript.
- Each part of the guide for teams has a page of its own, with a title and an address
  for search engines, and can be read without JavaScript. The list of all pages and
  articles stays in sight at the left, and under it what the page holds, with the
  heading you are at; the text stands in the middle of the window. A list
  that is longer than its room fades at the edge where it goes on, and says how many
  items are further down. An old address such as `/guide#setup` leads to the new page.

### Changed

- On the price list a plan's button opens the list of what you manage that the plan is
  for, and the one you pick is the one its checkout opens for. A place that has the plan
  already is grey and says "Subscribed", one whose plan was provided until a date says that
  date, and one that is public or covered by a larger plan says so. Before, the checkout
  opened for the first place that could buy the plan.
- With annual billing chosen, the price list shows what a month then costs beside the
  monthly price it replaces, struck through, what is charged once a year, and how much that
  saves against twelve months at the monthly price. The launch offer is shown only to
  someone who can still have it.
- A plan you are subscribed to says so. Under Settings > Billing an organization that
  its enterprise covers is shown as subscribed, with where its plan is changed or
  cancelled, and a plan that was provided without a payment says why there is nothing to
  cancel. The settings of an organization and of an enterprise name the plan and lead
  there.
- cxt masks more by default before it uploads: the value after the name of a secret, as in
  `DB_PASSWORD=…`, `"api_key": "…"` or `aws_secret_access_key = …`, and the keys and tokens
  of Stripe, Google, GitLab, npm, PyPI and Hugging Face, temporary AWS keys and Slack's app
  tokens. A random-looking string without a name is left as before, unless
  `secrets.suspected ask` is on. What is uploaded already is not built again by itself;
  `cxt push` uploads the conversations whose records are still on your computer again,
  masked this way. Change a real key all the same. The formats are masked in notes typed on
  the web, too.
- `cxt secrets suspected` asks about every value cxt masks by its name, however it is
  written, and about all of it. A string you said is no secret stays as written once
  `secrets.suspected` is off again.
- The web shows the hour of a limit within a day, in your time zone, not only its date:
  until when an invite link works, a repository's transfer or a request to join an
  enterprise can be answered, uploads go on past a storage limit, an enterprise's
  settings can change without enough bundles or without a subscription, and the launch
  offer applies.
- Five questions say what they are about: revoking an invite link, deleting a note,
  disconnecting GitHub, disabling an identity connection and cancelling a plan. The
  buttons that cancel a plan say whose plan it is to a screen reader.
- The question before GitHub is disconnected says that sessions stop appearing under new
  commits, and speaks of team memberships only for an organization.
- The e-mails about a deletion give the hour, in UTC, until when a restore lets a paid
  plan go on, also when that is the same day, and the last notice the hour until when
  what was deleted can be restored.
- The terms, the privacy policy and the e-mail that says so say that content deleted for
  good stays in backups for 30 days, and that erasing it there can take days or weeks
  more. They said at most 30 days, which the object store does not promise.
- The privacy policy names Cloudflare in place of Vercel: it serves the website and
  forwards requests to the servers.
- An open Sessions page that nobody uses asks for news less often: every 15 seconds
  after five minutes, and once a minute after half an hour. Whoever comes back to it
  sees what is new at once.
- The commit graph of the Sessions tab shows what a rebase left as one line under the new
  version: "Branch before the rebase · 2 commits · 3 sessions". It opens to the old
  commits, with a thin line down to the commit the old branch started from. The list
  counts them apart ("Commits 210 · 190 before a rebase"), and a branch rebased several
  times has one such line for all its versions. What a force-push left is named and
  counted as that. A pull request merged by squash meets main
  in a large dot with the number of its commits; its own commits say "part of #42". An
  empty ring ends a pull request that is open, a cross one that was closed.
  Round dots lead to the commit a cherry-pick came from, and to nothing else. A line of
  more than ten old commits can be closed from its end, too, and one that is marked, by a
  chosen branch or pull request for example, says why. An opened commit names its own old
  ones by what left them: "Before the rebase" or "Before the force-push". In high contrast
  the graph keeps its lines and shows which commit is open.

### Fixed

- A page opened in the seconds in which a new version of the web reaches the web host's
  servers no longer stays without its styles, and no longer says that CXTHub could not be
  loaded: it asks for the files that are not there yet, puts the styles in when they
  come, and is loaded again by itself when the app could not begin without them.
- A message keeps the stars of a product, a power or a file pattern: `n*n is 4*k*(k+1)`
  read as "nn is 4k*(k+1)", and `logs-*.txt, web-*.md` lost its stars too, with the words
  between them in italics. A search result reads a message the same way.
- The commit graph of the Sessions tab joins the work of a branch that was rebased into
  another pull request, also while the old branch still exists: its commits read "Rebased
  as". Before, they read as cherry-picked, each with a dotted line of its own, and so did
  every rebased commit until the whole history was opened (`complete` in
  `GET /repos/{id}/remote-git`). A version a force-push replaced with a changed subject or
  author time leads to the one that took its place, and the last commit of a pull request
  that is not merged says that it is open or was closed.
- A value listed in `.cxtsecrets` is masked also when it holds a `"` or a `\` together with
  an `&`, a `<` or a `>`. Such a value was uploaded as written.
- The operator is told when PayPal reports a payment of a subscription that had already
  ended, or that a deletion is stopping at that moment, so that it can be refunded.
- A checkout is recorded with its PayPal environment from the moment it is opened, not
  only once PayPal is read again, so an unfinished one is counted too.
- With `secrets.suspected ask`, cxt no longer asks about the checksum of a Go
  module (`h1:…`), as `go version -m` prints it.
- After a plan is cancelled the keyboard focus goes to the name of what it was for. The
  button that had it is gone, and the focus was lost.
- Billing no longer calls a day that has passed the next payment when a plan is short of
  seats or bundles: an enterprise reads that its settings are locked, and seats are asked
  for before the payment that really comes next.
- The day `.cxtsecrets` were saved is shown in your language and time zone.
- What was deleted is no longer deleted for good before the time its last notice gives.
  The notice named a day more than the month that was really waited.
- A last notice that has to be sent a second time, because the organization of a deleted
  repository was deleted and restored in between, reaches the owners. The mail provider
  could refuse it, and a new one was tried only a month later.
- A commit title, a summary, a note or a search that holds an example from code, such
  as `${env:NAME}`, is no longer refused by a firewall in front of the server that takes
  it for an attack. cxt and the web send what was refused once more in a form that such
  a firewall does not read as text. Until now cxt gave up that summary, or stopped before
  the repository's other sessions, and said that the account was refused.

### Upgrade notes

- Server: there is no migration. Update the API and the MCP server before computers get cxt
  0.7.0, so that notes typed on the web are masked by the same list of formats.
- macOS and Linux: nothing to do; computers with automatic updates install cxt 0.7.0 by
  themselves.
- Windows: run `cxt update`.
- What is uploaded from now on is masked by the new rules, also what is read of an open
  conversation again. Nothing that is uploaded already is built again by itself: run
  `cxt push` in a clone for the conversations whose records are still on that computer. A
  real key that was uploaded as written is to be changed all the same.
- Test passwords are masked, too. To keep a value that is no secret as written, turn on
  `cxt config secrets.suspected ask`, and answer "Not a secret" when cxt asks about it.
- A clone where `secrets.suspected` was turned off after an answer "Not a secret" uploads
  its conversations once more by itself.

## [0.6.1] - 2026-12-27

### Added

- `CXT_PRIVATE_PROXY_HOPS` on the API and the MCP server: how many of the proxies
  nearest to the server have a private address. When the hosting platform adds or
  removes one, IP allowlists refuse instead of reading a wrong address. Unset, it
  checks nothing. See `docs/ENTERPRISE_IDENTITY.md`.
- The API and the MCP server log at start with which proxy settings they read a
  client's address, so that a misspelled name shows. The line holds no secret.
- IP allowlists can be used on cxthub.io: an Enterprise owner turns one on in
  Settings → IP allowlist. The pricing page no longer marks them as coming.

### Changed

- A single sign-on verification that is refused ends on a page that says why and,
  when the enterprise is known, leads back to it, instead of an error in JSON. It tells a sign-in at
  the identity provider that is older than the request from a login to CXTHub that
  is older than ten minutes. The server's log names the reason, and
  `enterprise=unknown` when the enterprise is not known. The settings and the
  documentation say what a provider must send: over OpenID Connect, Google is not
  supported today, and Microsoft Entra ID does not send it by default.
- A search in a repository's sessions keeps the pull requests, branches and
  commit subjects it reads of the Git hosting provider in the server's memory,
  at most 16 MB of all repositories together, and reads a list again only when
  it changed. On a small database this was most of what a search still took.
  There is no migration. See `docs/ARCHITECTURE.md`.
- A search for a phrase of frequent words, such as `safe-merge`, reads few
  messages: the search index also lists where one word ends and the next begins.
  It took seconds on a small database when many messages have the words apart.
  There is no migration. The server makes its index again by itself in the first
  minutes after the update, and searches with the old one until then. The index
  takes about three times the disk, 45 MB for each 100,000 messages. See
  `docs/ARCHITECTURE.md`.
- A question before something ends or is removed names what its safe button keeps:
  "Stay in the organization", "Keep the domain", "Keep it connected". Deleting a
  repository, an organization or an enterprise offers "Keep it".
- With `secrets.suspected ask`, cxt no longer asks about the integrity values of
  a lock file (`sha512-…`) that the repository does not track yet, as after a
  dependency was added.

### Fixed

- On a phone, the pictures in the guide are shown at the size they were taken, or
  as wide as the page on a narrower one, so that their small words can be read.
  On a phone 375 px wide they were shrunk by up to a fifth.
- On a narrow screen, opening the settings, the members or the code repositories
  of a repository directly no longer moves the page down when the search field
  arrives: the field is there from the first moment.
- On a narrow screen, the owner's name in the bar is seen while the Tab key stands
  on it; it was a stop on something hidden. The bar of a profile says whose it is.
- Removing the link between a GitHub team and a CXTHub team asks first, and says
  who leaves the CXTHub team with it. It took them out at the first press.
- The question before a link to a GitHub repository or team is removed names both
  sides. It asked "Remove this link?", and did not show which one.
- Linking a GitHub team, or removing its link, no longer takes the people of the
  other linked teams out until the next synchronization.
- When people lose access because a GitHub team could not be read for seven days,
  the e-mail to the Enterprise's owners and admins says so, how the access comes
  back, and leads to the GitHub connections. It said only that a change ended it.
- Server: when a later report of a session has records before or between those
  of the one before it, or no longer has some, what is open to the team stays with
  the records it was opened for. It stayed at the same positions, where other
  records then were. A part the server cannot place closes, and opens again at
  once if the report names a commit for it that is on the remote. A sub-session
  whose place in its parent is not known any more closes too, and the answer to
  the upload asks cxt to send it once more. The session's tokens count for others
  again once cxt has sent its token use, right after the report. There is no
  migration. See `docs/ARCHITECTURE.md`.
- The link to leave an organization, in the e-mail to somebody a GitHub team
  added, says why there is nothing to leave: you left before, or the account you
  are signed in with is another one. The page said nothing.
- Under Deleted, the paid plan of a repository inside a deleted organization is no
  longer called the plan of the organization.
- The analytics question, the page for an unexpected error and the name after a
  person you remove from an organization no longer show a focus frame around text.
- With `CXT_WEB_PROXY_SECRET` set on Vercel, the web matches addresses in any
  letter case, as it does without it: `/MCP` and `/API/...` would have answered
  with the app's page.
- Codex threads converted with `codex migrate-rollouts` no longer lose the
  beginning of their conversation in the upload. Codex can give the messages of
  two converted threads the same names, and cxt took those of the second thread
  for copies of the first one's. The next upload adds what was left out. With
  `secrets.suspected ask`, it looks through them first, also in a thread uploaded
  before the setting was turned on, and the question says when an earlier upload
  may hold a string as written. What a session you removed from the server held is
  not added to another thread that has it under the same names; a fork Codex made
  of the removed thread itself has other names, and has to be removed as well.
  Turns of the removed thread that a fork left out of its upload stay out, also
  once the removed thread's file is deleted.
- A session is uploaded before the sessions it spawned, and a spawned session
  names the point it was spawned at only where the server's report of its parent
  has that record. While a parent's report was held back, the point could be
  another record's position there, so that a commit of the parent opened the
  spawned session too early. When the server no longer knows that place after a
  new report of the parent, it says so, and cxt sends the spawned session once
  more in the same run.
- A suspected secret you called "not a secret" and then have masked after all is
  masked on the server too: the conversations are uploaded again, also while
  `secrets.suspected` is off, and the question says that an earlier upload may
  hold it as written. While it is no secret, `cxt secrets suspected show` says
  that it is uploaded as written instead of that it is masked.
- A question about several suspected secrets says which of them were uploaded as
  written before. It said so of all when it was true of one.
- When you turn `secrets.suspected` off and on again with this version,
  `cxt secrets suspected --scan-uploaded` no longer says of a string that was
  masked all the time that it was uploaded as written.

### Upgrade notes

- Server: there is no migration. Update it before computers get cxt 0.6.1, which
  adds the beginnings of converted Codex threads before messages the server has:
  this server keeps what is open with the messages it was opened for.
- Server: the search index is made again by itself in the first minutes, by the
  API or, where it runs, by `cxt-worker`: update both. Plan disk for it, about
  45 MB for each 100,000 messages. `CXT_PRIVATE_PROXY_HOPS` is optional.
- macOS and Linux: nothing to do; computers with automatic updates install
  cxt 0.6.1 by themselves.
- Windows: run `cxt update`.
- No conversation is uploaded again, except converted Codex threads whose
  beginning was left out: the next upload completes them by itself.
- With `secrets.suspected ask`, integrity values that cxt 0.6.0 already asked
  about stay masked until you answer "Not a secret" once.

## [0.6.0] - 2026-12-24

### Added

- Where `cxt config secrets.suspected ask` is set, a Codex session is told too
  that strings wait for your answer, and its agent asks you: with Codex's
  question tool in Plan mode, in a message otherwise. There you can keep a string
  masked; "Not a secret" and adding to the team keys take your own terminal,
  because Codex's records do not show whether a person answered.
- `cxt secrets suspected` takes your answers in a Windows terminal too.
- `cxt secrets suspected --scan-uploaded` looks for text that looks like a secret
  in the conversations uploaded before you set `secrets.suspected ask`, only when
  you run it. It lists and asks; the conversations are uploaded again, masked,
  only once you answer. Change every string that is a real key: others may have
  read it.
- GitHub teams in an Enterprise's settings: an owner of the Enterprise and of
  its organization can give the people of a GitHub team access to the
  organization, and to one of its teams, without inviting each of them. The page
  says first how many it adds. Only people who verified their GitHub account and
  agreed to this are added; they are told by e-mail. When the teams can no longer
  be read, the page and an e-mail say why and until when; the access ends after
  seven days, with an undo. Where an identity provider sends people, the page
  names who has access through GitHub only. Apply migrations 0212 and 0213 and
  run `schemas/db/runtime_rights/0212.sql` and `0213.sql` before starting the API.
- Anyone can leave an organization by themselves, on its page; owners do it at
  the end of its settings. The page says first what they lose and what stays.
  GitHub teams do not add them again until they accept an invitation or choose to
  come back.
- A guide for teams at `/guide`, in English and Korean: what CXTHub keeps and
  what stays private, set-up for Claude Code and Codex, a day in a team, the MCP
  tools and prompts for them, reading the history, handing over and reviewing,
  and secrets. The footer of the public pages and a repository without sessions
  lead to it. `guide` can no longer be taken as the name of an account or an
  organization.
- The web app announces a planned maintenance: from a week before it, every page
  says at its top when it is, in the reader's time zone, until the reader closes
  it. `frontend/web/public/maintenance.json` names the site it is for in
  `origin`; without that, or at another address, its windows are neither
  announced nor counted down to.
- The links of the account e-mails that Firebase sends can open the web app
  instead of Firebase's page: `/login/email` lets a person choose a new
  password, verifies an address and takes a change of address back. They do so
  once the Firebase project names that address (deploy/RENDER.md).
- A new password signs its owner in at once and signs every other browser of the
  account out. cxt on their computers and the applications connected through MCP
  stay connected; the page leads to the account settings, where each can be
  disconnected. With a server from before this the page says that other browsers
  may still be signed in.
- A privacy policy at `/legal/privacy`, in Korean and English, linked in the
  footer of the public pages and from article 11 of the terms.
- The sign-up form and the Google and GitHub buttons say that signing up agrees
  to the terms and confirms the age of 14, with links to the terms and the
  privacy policy. A build that publishes other terms, or none, shows nothing.
- A deletion pauses the paid plans of what it deletes instead of cancelling
  them: the payments are suspended at PayPal at once, and a restore within the
  period already paid for lets the plan and its automatic payment go on until
  and from the same day. Once that period is over, or when it is deleted for
  good, the subscription is cancelled. The payments do not go on when the
  account that pays has no access any more. `GET /api/v1/deletions` says in
  `plans` what comes back, and Settings > Deleted shows it before a restore.
  The account that pays is told by e-mail after a restore, the owners' e-mail
  about a deletion names the plan it pauses and says when something in it has a
  paid plan too, and `cxt-admin billing-pause` lets the operator decide when
  PayPal would charge too early. Apply migration 0211 and run
  `schemas/db/runtime_rights/0211.sql` before starting the API.
- `cxt-admin account` lets the operator delete an account on request: it shows
  what the deletion does, then cancels the plans the person pays for, deletes
  the personal repositories for good and empties the account, which others see
  as "Deleted account". The names of the person's computers go out of the
  session reports that stay in other people's repositories. It refuses while the
  person is the only owner of an organization or enterprise. An answer from the
  account's e-mail address proves who asks; ending an organization or
  enterprise deleted less than three months before also needs an online meeting.
  Nobody can take a handle that looks like a deleted account's. The steps are in
  `docs/INSTALLATION.md`.

### Changed

- The audit log of an organization or enterprise is erased one year after it was
  deleted for good; before, it was kept without an end. A legal hold keeps it.
  Apply migration 0214 and run `schemas/db/runtime_rights/0214.sql` before
  starting the API.
- While the pages of an account, an organization, an enterprise and billing are
  read, the shape of what comes stands in its place, so little moves when it is
  there. It shows only after 300 ms; until a list is read, the page no longer
  shows a count of 0 or says that there is nothing. A screen reader hears
  "Loading" once for the page.
- A repository's page stands at once with the names in its address, and its
  commits, menu and conversation hold their place while they are read. The
  sessions of a commit stay on one line of its row, or on a line of their own on
  a phone; the open commit shows all of them. The menu no longer explains On
  Hold; the page On Hold does.
- A table that is wider than the page fades at the edge that hides more of it and
  says "More columns" above its right end, until the end is reached. Before,
  nothing told a reader on a phone that there was more.
- The notice of a planned maintenance is one line on a wide window. Signed-in
  people still read there that a cloud session can be lost; that cxt sends what
  it recorded afterwards is said on the maintenance page.
- The page of a repository shows its commits as soon as they are read, before the
  sessions, or the sessions first when they come first. Nothing is said to be
  missing before it is read, and what was scrolled to, focused or picked stays
  where it is while the rest arrives.
- After a repository, an organization or an enterprise is deleted, the app opens
  Settings > Deleted and says that it was deleted and can be restored there.
  Before, it went to the start page without a word. The safe buttons there say
  what stays: "Keep it" and "Keep the legal hold".
- In a narrow window the account pages no longer have a button above them that
  lists the pages: the account menu leads to the same ones. Beside the page the
  list stays. The menu marks the page that is open. After a page is chosen in it,
  the keyboard's focus is on the menu's button and not back at the start of the
  page.
- The list of a person's repositories and the public entry of a repository tell
  `context_repo_id`, the id of its content, to whoever may read that content. The
  page of a repository then starts its reads one answer earlier. With a server
  that does not tell it, the page reads as before.
- A question before something that cannot be undone, such as deleting a team or
  revoking a recovery code, names what stays on its other button ("Keep the
  team") where it said "Cancel".
- While the server is down, the time left is the largest thing on the page, with
  its unit under each number, and small in the band above an open page. The
  browser's tab names the maintenance, and a screen reader hears once that the
  server is back.
- While Require SSO is on, the web app no longer asks before a new SAML signing
  certificate is prepared or that is cancelled: neither ends anybody's
  verification any more. It still asks before a certificate is activated,
  restored or retired.
- The web app looks the same on every device. Korean text, arrows and marks come
  with the site and no longer from each system's own typefaces; the triangle of a
  fold, number fields, the search field and the slider are drawn by the app; the
  month of the storage page is a list, where some browsers had only a text field;
  and a phone no longer makes links of numbers that look like a telephone number.
- A new invitation link of a repository ends after one day unless another time
  is chosen. Before, it never ended unless one was. Links that were made
  already stay as they are.
- "Decline" in the analytics choice stops everything that goes to PostHog, also
  what was waiting to be sent, in every open tab. The SDK is not loaded for a
  visitor who declined. Someone who has not answered is still counted
  anonymously.
- The analytics choice says in three sentences what is sent and what consent
  adds, and links to section 8 of the privacy policy. On a phone it takes about
  a third of the screen.
- The terms, the refund policy and the privacy policy take effect on January 1,
  2027. Page-load timings for every visitor and, with consent, clicks, heatmaps
  and the masked screen recording begin that day, and never before both the terms
  and the privacy policy are in effect.
- The terms say that an admin of the organization or enterprise above a
  repository can confirm its permanent deletion too (article 10), and how an
  account is deleted (article 13).
- The announcement of the change of the terms also names the deletion of an
  account and the new privacy policy, with a link to it. People who closed the
  announcement before see it once more.
- Article 11 of the terms says that nothing is sent to PostHog after Decline.
- The legal documents are read with the legal pages and no longer with the first
  page: about 8 kB less for everybody else.
- The session search, on the Sessions tab and through MCP `session_search`,
  answers from an index of the words in current conversations. It finds and
  shows exactly what it did. On a database with a tenth of a CPU a search for
  a word takes 10 to 20 ms where a word not searched for before took up to one
  and a half seconds, and the first search after a start half a second instead
  of two. A phrase of very common words can still take seconds. Migration 0210
  adds the tables, and the server fills them in the background: about 15 MB for
  each 100,000 messages. It needs the rights script
  `schemas/db/runtime_rights/0210.sql`; without it the search works as before.
  See `docs/DATABASE_MIGRATIONS.md`.
- Whoever could delete a repository, its admins too, may delete it for good after
  the three months. Organizations and enterprises stay with their owners.

### Fixed

- On the members page of an Enterprise, empty boxes no longer stay under the
  members once their organizations are read.
- A session continued in Codex with `cxt fork … --to codex` is uploaded, with the
  commits made in it. cxt wrote the session in a form of which Codex lists
  nothing, so `cxt doctor` said that the thread keeps its history in an older
  rollout file. Sessions that cxt 0.5.0 made are read too, from their file; do
  not run `codex migrate-rollouts` on them before, as it leaves out the commands.
- A session continued in Claude Code with `cxt fork` no longer counts the commits
  of the part it copied as its own; they stay with the session they were made in.
  This holds for sessions made from now on.
- A Codex session made from a Claude Code conversation no longer shows Claude
  Code's own lines, such as the caveat after `/clear`, as your messages. The
  model is still given them.
- Under Settings > Deleted, the keyboard's focus no longer gets lost when
  something is restored, deleted for good or released from a legal hold. When one
  of several new names is taken, the others are not marked as wrong, and the
  buttons of a row stay where they are when a part of it is opened.
- On a phone, the commit list of a repository could be pushed to the side when a
  commit names three or more others, as after several cherry-picks. The names go
  on in a new line now.
- The SAML settings no longer say that the provider's assertions must be valid for
  at most ten minutes. Longer ones are taken too, for ten minutes after their issue.
- The keyboard's focus ring can be seen on the chosen theme, in high contrast
  too, and the time left of a maintenance no longer skips a second.
- SAML verification no longer refuses two defaults of Okta and Microsoft Entra ID.
  An identity provider's entity ID may begin with `http`, as Okta's does: it is a
  name, compared exactly and never fetched, and the sign-in address still has to
  be `https`. An assertion that says it is valid for longer than ten minutes, as
  Entra's do, is no longer refused; it is accepted for at most ten minutes after
  its issue, and once. Checked with local fixtures, not with a real tenant.
- After a new password is chosen from an e-mail's link, the focus goes to the
  title of what follows, and a screen reader reads what the page says under it.
  Going to or from the GitHub connections in the list of the account pages keeps
  the focus too.
- A table in a conversation that is wider than the page can be scrolled with the
  keyboard in every browser, and the name "Enterprise features" stays in sight
  while the comparison of the plans scrolls sideways.
- The e-mails that verify an address come in the language the web app is in, as
  the one for a forgotten password did already.
- The notice a repository sends to its webhook when somebody joins names the
  username only. For a member without one it carried the e-mail address.
- On a phone the menus of the landing and pricing pages opened past the left
  side of the screen for people who were signed in. They stand at the right end
  of the bar now, and a menu that would pass the left side opens to the right.
- A long word (a path, an address, a name) in a pull request's title, a member's
  organization or a repository's settings no longer makes the page wider than
  the phone. Tables in a conversation scroll sideways and are not squeezed until
  their words break.
- An address that names a section, such as section 13 of the terms, opens the page
  at that section also on a slow connection. The typefaces arrived after the page
  had moved there, wrapped the lines anew and left the reader some lines too low.
- The CLI writes the summary of a commit made by hand after the session's
  conversation was uploaded. Until now it was written only when the session went
  on. The next automatic run also writes the summaries that were left out so, for
  the sessions whose records are still on the computer.
- `cxt update --check` no longer names a time of an automatic install where cxt
  installs nothing by itself, as on Windows or with automatic updates off.
- Search lists the commits that only uploaded sessions name, not GitHub, newest
  first. With more than twenty of them the newest could be missing.

### Upgrade notes

- Server: in a maintenance window, before the new API and MCP servers start,
  apply migrations 0210 to 0214, then run the scripts 0210 to 0214 of
  `schemas/db/runtime_rights` in that order. See "Upgrading to 0210" to
  "Upgrading to 0214" in docs/DATABASE_MIGRATIONS.md. For access through GitHub
  teams the GitHub App needs the organization permission "Members: read".
- macOS and Linux: nothing to do; computers with automatic updates install
  cxt 0.6.0 by themselves. No conversation is uploaded again.
- Windows: run `cxt update`.
- Sessions that cxt 0.5.0 continued in Codex: nothing to do. They are uploaded
  from their files. Do not run `codex migrate-rollouts` on them before that.

## [0.5.0] - 2026-12-23

### Added

- "Forgot your password?" on the sign-in card: people who signed up with an
  e-mail address and a password get a link to choose a new one. The answer is
  the same for every address, so it never tells whether there is an account.
- The server learns what became of its e-mails from a webhook in Resend
  (`RESEND_WEBHOOK_SECRET`, optional). An invitation whose e-mail bounced shows
  it, and the last notice before a deletion's year ends counts only if it did
  not fail to arrive. The steps are in `docs/INSTALLATION.md`. Apply migration
  0209 and run `schemas/db/runtime_rights/0209.sql` before starting the API.
- Deleted repositories, organizations and enterprises can be restored, with
  everybody who had access, by whoever could delete them, until they are
  deleted for good. That is possible for its owners from three calendar
  months after the deletion, and happens by itself after a year, a month after the owners were
  told by e-mail; a legal hold stops it. The storage of a deleted repository
  does not count for the three months. Settings > Deleted in the web app
  (`/settings/deletions`) lists them, restores them without the people taken
  out, and deletes for good; the API is `/api/v1/deletions`. `cxt-admin deletion` lets the operator delete one earlier, on
  request after an online meeting, and `cxt-admin identity-keys` also reseals
  the secrets of deleted enterprises. Apply migration 0208 and run
  `schemas/db/runtime_rights/0208.sql` before starting the API.
- The terms of service and the refund policy say what becomes of a deleted
  repository, organization or enterprise: its content is kept for at least three
  months and normally up to a year. Its plan and its payments stop at once, and
  go on when it is restored within the period already paid for. These clauses
  take effect on January 1, 2027, after the rest of the terms, and people who
  are signed in to cxthub.io see an announcement they can close.
- When the server is down, the web app says so. An address opened meanwhile
  shows a maintenance page and opens by itself when the server is back; a page
  that was open stays as it is under a band, a form keeps its text, and nothing
  is sent until the reader sends it again. `frontend/web/public/maintenance.json`
  names planned windows, whose end is counted down to. One failed request, an
  error of the server's own or the reader's lost connection does not bring it up.
  In a planned window the page comes after the first failed try, and nobody is
  asked about analytics while it is shown.
- Enterprise IP allowlists can tell a client's address on both ways into the
  servers. With `CXT_WEB_PROXY_SECRET` set on Vercel and on the API and MCP
  servers, requests through the web prove it with a request header and are read
  under `CXT_WEB_PROXY_HOPS`; every other request keeps `CXT_TRUSTED_PROXY_HOPS`,
  so a direct client cannot choose its address with `X-Forwarded-For`. A wrong
  secret, or Vercel's headers without one, leaves the address undetermined, which
  a list refuses. `CXT_PROXY_PROBE_TOKEN` lets the operator measure both counts.
  Unset, nothing changes. The steps are in `deploy/RENDER.md`.
- Groups give access: an owner of an Enterprise and of one of its
  organizations maps a SCIM group to that organization, and to a team if they
  choose. The people in it become members, never more, until no mapped group
  gives it. Memberships given or changed by hand stay, and whoever stays
  behind is listed. What a change ended can be restored for 30 days, and
  owners and admins get an e-mail when one change ends the access of 20
  people or more (`/api/v1/enterprises/{id}/groups`, `/group-mappings`,
  `/group-changes`, `/group-stays`). Apply migration 0207 and run
  `schemas/db/runtime_rights/0207.sql` with those of 0206, before starting the
  API.
- SCIM Groups (RFC 7643 §4.2): an Enterprise's identity provider can send its
  groups and who is in them to `/api/v1/scim/v2/enterprises/{id}/Groups` (list
  with `displayName`, `externalId` or `id eq` filters, create, get, replace,
  PATCH, delete), with the token, errors and ETags of SCIM Users,
  `excludedAttributes=members`, up to 1,000 groups of 5,000 members and
  bodies up to 1 MiB. `ResourceTypes` and `Schemas` list Group. A group gives
  access only where an owner maps it. Changes are audited. Deleting a provisioned identity takes it out of
  its groups. Checked with local fixtures of Okta's and Entra's requests, not
  with a real tenant. Apply migration 0206 and run
  `schemas/db/runtime_rights/0206.sql` right after it, before starting the
  API.
- `GET /billing` says what the next payment charges (`next_payment_cents`)
  when the server is certain of it: a configured plan whose prices PayPal
  confirmed. Otherwise the field is left out.
- `cxt config secrets.suspected ask` (off by default) masks text that looks like
  a secret, but is not in `.cxtsecrets`, as `«redacted:suspected»` in
  uploaded conversations until you say what it is. `cxt secrets suspected`
  lists the questions, each with where the string comes from and the string
  shortened, and takes your answers in a terminal: mask it on this computer
  only, or it is not a secret, which uploads it as written. In a Claude Code
  session a hook tells the agent once that strings wait, the listing gives it
  the exact questions, and your answer there counts without another command;
  "Not a secret" counts only from a session in your terminal.
  `cxt secrets suspected mask <code>` keeps strings masked. "Mask and add to
  team keys", or `cxt secrets add --suspected <code>` in your terminal, puts a
  string in `.cxtsecrets` and shares that list encrypted. Without the
  setting every upload is what it was. `cxt secrets suspected --count` now
  leaves out random-looking names made of words, such as a test's name, and
  its JSON is version 3.
- An Enterprise's settings show what its identity provider's groups give
  access to: owners map groups to organizations and teams after seeing who
  gets access, undo a change with one button, and keep or remove people who
  stayed behind. The e-mail about people who lost access links to it.
- Product analytics count more of the site: opening the sign-in card and
  from where, sign-in and sign-up failures by category, resending the
  verification e-mail, signing out, approving `cxt login` on
  `/login/device`, MCP application approvals and revocations, CLI and
  upload tokens and web sessions, every copy button (`cxt` install, `cxt
  login`, upload tokens, `cxt segments remove`, invitation links and the two
  `cxt setup` steps on `/connect/github`), leaving for GitHub, linking GitHub
  to the account, unpairing a GitHub repository, the pricing page's plan
  buttons, billing switch and contact link, and profile changes. Every property is a fixed value; `docs/TELEMETRY.md` lists them.
- Product analytics count changes to how people work together, each with
  whether it succeeded and, if not, the category of the error (never its text):
  invitations, members, teams, creating, renaming and deleting organizations,
  enterprises and repositories, repository settings and transfers, enterprise
  join requests, enterprise and organization settings, requests to change a
  setting, notes, archived sessions, and the computers that report pushes. The
  sessions tab also counts a switch between its lists. Nothing names the
  repository, person, team or value changed. See `docs/TELEMETRY.md`.
- With the visitor's consent, and from the date the current terms take effect,
  product analytics also keep a masked session recording: the page's layout,
  the pointer and scrolling, with every text and everything typed replaced
  by asterisks, every link, image, label and other attribute that is not
  layout masked, and every address a route template. Console logs, network
  requests and other recorder data are not sent. The recorder is fetched
  from this site only when a consenting visitor's recording starts. The banner
  says so in English and Korean, and the browser test now also checks that no
  private text on the page reaches a recording. See `docs/TELEMETRY.md`.
- With the visitor's consent, product analytics also count clicks, rage
  clicks and dead clicks, and draw heatmaps, from the date the current terms
  take effect. Only the kind of element, its position on the page and the
  page's route template are sent, never its text, link or what was typed. The
  banner says so in English and Korean, declining stops them at once, and a
  browser test checks that no private text on the page reaches PostHog. See
  `docs/TELEMETRY.md`.
- `docs/TELEMETRY.md` documents read-only SQL that measures activation in our
  own database: accounts and repositories whose first `cxt` upload happened
  each day and how long after sign-up or creation it came, and a weekly
  sign-up funnel (connected GitHub, joined a repository, set up `cxt`, first
  upload, came back on a later day) within seven days of signing up, with an
  optional list of test accounts to leave out. Only counts, percentages and
  medians come out, and nothing is sent to PostHog.
- Account settings have "Show my computer's name on my sessions", off by
  default. While it is off, no one but you sees your computer's name:
  sessions, summaries, search, worktrees, the computers that report pushes and
  the MCP tools show "alex's computer" instead, with the name your profile
  shows, and "alex's computer 2" for your second computer. The setting applies
  when sessions are read, to past and future sessions alike; stored names are
  never rewritten. Names given to a computer that reports pushes stay visible.

### Changed

- Preparing a new SAML signing certificate, or cancelling that, no longer ends
  what people verified with the identity provider, their approved CLI and MCP
  credentials and sign-ins under way. While servers of the old and the new
  version run together, an old one can still ask to verify again.
- The web app asks before unsaved changes of a settings form or a note are
  dropped by a link, a tab, a search, signing out, Back or Forward; before, only
  closing the page asked, and not for every form.
- In the commit graph of a repository with many branches the lines stand further
  apart, and a commit's text starts beside the lines its row draws.
- The web app loads less at first: the landing, pricing, legal and sign-in pages
  come with the reader's language only, and the pages of a repository, a profile
  and the settings follow. A file that could not be loaded is said on the page,
  with a button to load the page again, and never leaves it blank.
- The settings of a repository start with a list of their sections, and the search
  of its sessions is on every tab.
- Deleting a repository, an organization or an enterprise asks in a box over
  the page. It says that what is deleted is kept for at least three months and
  how it can be restored, and its button is "I agree".
- The settings of an account and of an enterprise start with such a list too, the
  account menu leads to what was deleted, and an invite link that has expired can
  no longer be copied. The only owner of an enterprise reads why their role stays,
  as in an organization; the server refused the change before as well.
- The audit logs of organizations and enterprises say in words, in English and
  Korean, everything the server records there. More than 90 kinds of entry, such
  as SCIM changes, deletions and sent sessions, were shown under the server's
  names. The reason of a failed audit log delivery is a sentence as well.
- In Korean, the roles of a repository have Korean names, with the English word
  beside them where a role is chosen.
- The pricing page lists MFA enforcement as included in Enterprise, and the IP
  allowlist on a line of its own as coming.
- The settings for SCIM provisioning, audit log delivery and SAML begin with what
  one can do there and what follows; what only the identity provider's or the
  receiving side's administrator needs is closed below it.
- A repository transfer request on the profile comes first, and what becomes of a
  Basic plan is said in the question before accepting. An organization's "People"
  tab is called "Members", like its heading.
- On a phone, what each repository role may do is a list of the roles with what
  each adds, not a table that runs off the screen.
- On a phone the list of the account pages is one closed line that opens it, and an
  organization or enterprise shows its whole head on the first tab only, so that a
  page begins with its own content.
- A person can unlink the GitHub account they verified for collaboration, under
  GitHub connections. The page says first which teams they leave with it. It
  also asks whether an organization's GitHub teams may, in a later release,
  make them a member without an invitation; an account verified before counts
  only once its owner agrees. The API is `DELETE /api/v1/github/identity` and
  `POST /api/v1/github/identity/team-access`. No migration is needed.
- The web app asks before a member is removed, an invitation cancelled, an
  invite link revoked, a repository's visibility handed over to GitHub, a note
  deleted, or an identity connection, a domain or a recovery code given up. An
  owner also reads when, with Require SSO on, everybody has to verify again to
  open the repositories, and is asked before a domain is renewed or a previous
  signing key retired.
- An empty repository says how to install `cxt` before it says how to connect a
  clone, search hits are links as a whole, and roles and policies are explained
  in plain words. On a phone the theme is in the account menu.
- The e-mails that an audit sink was suspended, and that a group's change ended
  many people's access, are queued and tried again; each was sent once.
- E-mails that Resend refuses because the day's or the month's quota is used up
  wait until midnight UTC instead of being given up. When 80 of the Free plan's
  100 a day are used, the e-mails about requests to change a setting wait too,
  so that invitations still go; from 90 on invitations wait too, so that sign-up
  and password e-mails sent with the same account still go.
- One account causes at most 20 invitation e-mails in 24 hours. Beyond that an
  invitation is made without an e-mail, and the inviter copies its link.
- The default sender of e-mail is `noreply@notification.cxthub.io`. A server
  that sends from another address without `RESEND_FROM` must set it now.
- The e-mails about invitations, setting change requests, deletions, people who
  lost access through a group and a stopped audit log delivery have the design of the web app, in a light and a
  dark form, and write dates as "December 29, 2026". An invitation says who sent
  it, by the username. `CXT_CONTACT_EMAIL` sets the address they name for
  answers. The logo is served by the web app: deploy it before the server.
- The content of a deleted repository, also one deleted with its organization or
  enterprise, is kept on the server until it is deleted for good; it was
  deleted about a minute later. It is out of everybody's reach at once, as
  before.
- Every page of the web app has a new design, in a light and a dark theme that
  follows the system or is chosen in the bar. A commit shows its conversation
  right under its segments, on a phone from the first screen. Billing starts
  with the next payment and shows an amount only when the server gives it. The
  commands that start work from a commit each have a copy button. Every
  address keeps working.
- A cloud session is called by its session's name wherever the web app says
  where work was done, and the name is the link to it where the address is
  known. The page of a session says once, above its segments, where they were
  worked, and again only at a segment worked elsewhere.
- The web app draws its own scrollbar, a thin thumb that shows while something
  scrolls. The line between the commits and what is open is always there; its
  handle comes out of the list's scrollbar when the pointer rests on the line
  or the keyboard reaches it. On a touch screen and in high contrast mode the
  system's own scrollbars stay.
- The web app follows the browser's language: Korean when the browser's first
  preferred language is Korean, English for every other language. The language
  switcher is gone, and a language chosen earlier, in the browser or saved
  with the account, no longer counts. The legal pages link to the Korean
  original, which governs, and from it to the English translation, whatever
  the browser's language is (`?lang=ko`, `?lang=en`).
- Making a repository public asks first and says who can read what from then on.
- A sub-session that made no commit of its own is named by the segment of its
  parent it worked in, not as work that was never committed.
- The server hides computer names from other readers by default. A hidden
  computer is `computer-<number>-<12 hex>`: the computer's number, given in
  the order the server first saw it and never changed, and a digest keyed with
  a random per-account key, so it is stable across reads but cannot be guessed
  from the host name. The identifiers of computers that report pushes now use
  the same key, so they change once after the upgrade (the names members gave
  them are kept). Migration 0205 adds the setting, the key and the numbers to
  `users`, and numbers the computers already known; see
  `docs/DATABASE_MIGRATIONS.md`. `cxt` is unchanged.
- `scripts/paypal-billing-setup.sh` registers PayPal's webhook at
  `https://api.cxthub.io/api/v1/billing/paypal/webhook` by default, the API's
  own domain, instead of going through the web host's `/api` rewrite, so
  deliveries that carry a subscriber's name and email reach the API directly.

### Fixed

- Cancelling an invitation that was accepted a moment before says so instead of
  naming an error, and a cancelled one no longer says to copy its link.
- The server refuses a report of a session whose identifier is only `.` or
  `..`, as cxt sends none. One stored before stays readable.
- `cxt doctor` names the commands that connect a clone to a repository that was
  deleted and created again, instead of `cxt segments push`.
- `cxt setup` no longer waits for a browser login in CI when `CXT_TOKEN` is set.
- `cxt setup` with `CXT_TOKEN` says whether the server can read the repository on
  GitHub and where to connect it, and does not fail the CI job when it cannot.
- `cxt setup` ends with exit status 1 when it could not add the CXTHub MCP
  server, instead of saying that everything is complete.
- cxt says that a settings file of an agent ends too early, instead of "EOF",
  when the file was cut off.
- Deleting a repository no longer makes the MCP tools fail for every account
  until the deleted repository's content is gone, and neither does a repository
  whose record cannot be read.
- When a repository was deleted and created again under the same name, an upload
  from a clone of the deleted one is answered with how to connect the clone to
  the new one (`cxt remote remove origin`, then `cxt setup <address>`) instead
  of only `not found`.
- The documentation says that Require MFA is enforced under Require SSO, where
  it still called MFA enforcement not built.
- Deleting an Enterprise ends its SCIM tokens at once. A request that was
  already authenticated could still add a person after the deletion.
- `cxt secrets pull` and `cxt init` write `.cxtsecrets` only where Git ignores
  it. They add the entry to `.git/info/exclude`, and stop with an explanation
  when the file is tracked or a `.gitignore` takes it back in.
- A conversation continued as a Codex session (`cxt fork … --to codex`, or a
  Codex session without `--to`) opens in Codex. The new session's file had no
  start time, so Codex neither listed nor opened it. A message without a time
  of its own is no longer left out of the conversation either.
- `cxt setup` says when the server refused the account, instead of "Unable to
  connect to server", and then ends as set up for reading only instead of
  "Complete".
- A command that needs the server, run in a folder that is not connected to
  one, says to run `cxt setup <url>` instead of `unsupported protocol scheme`.
- Search in the Sessions tab of a large repository took seconds, and while it
  ran, opening a conversation or an upload could be refused as busy (503). The
  server now keeps the sessions and the newest conversation texts it searched
  in memory, within fixed sizes, reads only what changed since, and finds the
  rest with the database's text index. A search no longer takes the one place
  that uploads and conversation reads share. Two people reading conversations
  at once wait for each other instead of one being refused after a second.
- The first search after a server started read the whole table of where
  conversation texts are, with the rows of every earlier version of each
  conversation: over a minute on the hosted server. It now looks up where the
  texts of the newest conversations are, one by one, and finds older ones from
  the texts that match; the server lists the rest after it answered. Until
  then an answer says that it may leave something out. Opening the Sessions
  tab also has the first search prepared, and the log line of a search says
  where its time went.
- Two visitors who were not signed in and searched at the same time counted as
  one person, and the second was refused (429). A person's second search now
  waits for the first instead of being refused at once, and visitors share
  four searches at a time. The search box asks again when the server says it
  is busy for a moment.
- The GitHub connections page shows a repository added in the installation's
  settings on GitHub also when GitHub opened in a background tab or in a window
  side by side. The page now also reads the connections again when its window
  takes the focus, and a click on "Add repository…", "Add on GitHub" or
  "Missing a repository?" starts reading them every 5 seconds for 2 minutes
  at once, without waiting for the page to be hidden and shown again.
- Right after "Verify GitHub account", when the GitHub App is not installed
  yet, the connections page says that installing the App is the next step,
  instead of asking to choose repositories that cannot be chosen yet.
- `distrib/install` creates the folder `CXT_INSTALL_DIR` names when it does
  not exist yet, as it already did for its default folder, instead of
  stopping. `install.ps1` already did.
- `docs/GITHUB_CONNECTIONS.md` says which origin each GitHub App URL uses:
  the callback and setup URLs are on `CXT_PUBLIC_URL` (the web origin), and
  the webhook URL can be on the API origin, as in production.
- An automatic upload that was interrupted, or whose report was refused, after
  the conversation went up left the commit without its summary until the
  session went on. The next run now writes it. A summary the server does not
  take no longer makes every run read the conversation again.

### Security

- cxt masks secrets in the subjects of the commits a session's report names,
  before the report leaves the computer: the values `.cxtsecrets` lists and the
  known formats of secrets. Until now only the conversation and the summaries
  were masked. After the update, the next automatic run or `cxt segments push`
  replaces a report on the server that holds such a subject. A commit whose
  subject was masked is not matched with its cherry-picked or rebased copies.

### Upgrade notes

- Server: in a maintenance window, before the new API and MCP servers start,
  apply migrations 0205 to 0209, then run the scripts 0062, 0206, 0207, 0208
  and 0209 of `schemas/db/runtime_rights`. See "Upgrading to 0205" to
  "Upgrading to 0209" in docs/DATABASE_MIGRATIONS.md. Deploy the web app before
  the API, whose e-mails show the logo it serves, and set `RESEND_FROM` if the
  server sends e-mail from another address than the new default.
- macOS and Linux: nothing to do; computers with automatic updates install
  cxt 0.5.0 by themselves. No conversation is uploaded again.
- Windows: run `cxt update`.
- Repositories whose `.cxtsecrets` is committed: run `git rm --cached .cxtsecrets`
  once. Until then `cxt secrets pull` and `cxt init` do not write the file and say
  why.
- Scripts that run `cxt setup`: it now ends with exit status 1 when it could not
  add the CXTHub MCP server. With `CXT_TOKEN` it no longer waits for a login,
  and a repository that is not connected to GitHub does not fail the job.
- If the subject of a commit in one of your sessions held a secret, change that
  secret: whoever may read the repository on the server could read it until
  the report was replaced.

## [0.4.1] - 2026-12-21

### Added

- The analytics banner, the terms' personal-data article and
  `docs/TELEMETRY.md` now say that PostHog derives an approximate location
  (country, region and time zone) from the connection and that the IP address
  is discarded, which is already the case. The web app reports page-load
  timings (web vitals: LCP, CLS, FCP, INP, TTFB) for every visitor, by route
  template and without attribution, from the day the terms take effect,
  which moves to 2026-12-28 (seven days after this change). The terms also
  describe, for visitors who consent, clicks, heatmaps and a
  masked screen recording, which later releases turn on from the same day.
  The observers are bundled, so nothing is loaded from PostHog and the
  Content Security Policy does not change.

- GitHub repositories can be added from the GitHub connections page. A
  connection lists by name the CXTHub repositories you maintain whose GitHub
  remote lies in the installation's account but that the installation cannot
  read yet. The GitHub repository picker is now a keyboard- and
  screen-reader-friendly menu whose last item, "Add repository…", opens the
  installation's settings on GitHub in a new tab, as do "Add on GitHub" and
  "Missing a repository?"; choosing it keeps the repository already chosen.
  When you come back to the tab, the page reads the connections at once and
  then every 5 seconds for 2 minutes, and each newly reachable GitHub
  repository is offered with the CXTHub repository of the same Git remote,
  to pair with one click; nothing is paired without that click. Choosing a
  GitHub repository in the form also preselects that repository. Before the
  App is installed, the page says what choosing "All repositories" means.
  The App asks for no new permission. `/api/v1/github/setup` now answers
  `setup_action=update` without a state (GitHub's "Redirect on update") by
  sending the browser to the connections page with `result=updated`, signed
  in or not, which says "Saved on GitHub. You can close this tab."; it
  changes nothing and ignores the `installation_id`.

- cxthub.io now tells search engines and link previews what each page is. The
  page declares English and carries a title, a description and Open Graph
  and Twitter card text; on each navigation the public
  pages (landing, pricing, the legal pages, profiles and public repositories)
  set their own title, description and canonical address, and settings,
  invitations, sign-in and other screens for one person are marked
  `noindex`. `robots.txt` and a sitemap of the static public pages are served,
  and a reader without JavaScript sees a short page saying what CXTHub is,
  with links to sign up, pricing and the documentation.
- Connecting a new repository with GitHub is now guided. The GitHub
  connections page shows the order (clone, `cxt setup`, pair, `cxt setup`
  again, make it public in Settings) with copy buttons where nothing is
  waiting to be paired, naming the repository when the link carries it.
  Repository Settings have a GitHub section: the GitHub repository it is
  paired with and whose connection pairs it, or the steps and a link to the
  connections page. An organization without an installation of its own no
  longer reads as "Not connected": its row says each person pairs repositories
  under their own connection and links to it. `cxt setup` that ends not
  connected now prints the page and says to pair the repository there and run
  it again. Where no GitHub repository is left to pair, the page says that
  an installation on selected repositories only must be given the new one
  on GitHub, and links to that installation's settings (under the person or
  the organization it is installed on); a "Missing a repository?" link under
  the list goes there too, and a connection being checked says that the lists
  come back once the check ends. `cxt doctor`'s `github-not-connected` fix
  adds that a repository missing from the list is added to the App's
  repository access on GitHub. `GET /api/v1/repos/{repoID}/github-connection` adds
  `github_repository` and `connected_through` for maintainers; older clients
  ignore them, and a web app on an older server shows the pairing without its
  name. The server needs a deploy for these fields.
- Product analytics now counts a short list of product events from the web app
  besides page views: sign-up and sign-in completed, repository created,
  GitHub connected and repository paired, setup command copied, conversation
  opened, search performed, fork started and completed, checkout started,
  completed and failed, and plan changed. Each carries only fixed values (the
  plan, the billing period, the result and an error category, the language
  of the page), never a name, a path, search text or an identifier; the
  `before_send` allow-list drops any other event, property or value. The
  taxonomy is in `docs/TELEMETRY.md`. A banner (English and Korean) asks the
  visitor whether PostHog may keep one random anonymous ID in `localStorage`
  so that funnels can span visits; until they accept, after they decline,
  and with Do Not Track or Global Privacy Control, nothing is stored, as
  before. An “Analytics choice” link in the footer shows the choice again,
  and withdrawing deletes the stored ID. Still no cookie, no `identify` and
  no person profile. The terms' personal-data article (art. 11) describes
  the ID, the choice and how to withdraw it, and the terms' effective date
  moves to a week after this change (2026-12-28, see above). No server or
  environment variable changes.
- A commit that no session made, by hand or by another tool, now opens the
  work it holds: cxt links it to a session whose Claude Code writing calls
  (`Edit`, `MultiEdit`, `Write`, `NotebookEdit`) named only files of the
  repository that the commit changed, in the turns after the session's last
  link that ended before the commit (`holds-written-files`). The first turn
  that wrote a file the commit did not change stops it; files outside the
  repository do not count. Before, such work stayed in the session's
  uncommitted part and never opened, though its files were on GitHub.
  `cxt segments` counts these links, and `cxt segments doctor` names each as
  `held-work-link`, something to check: the commit holds the files, not
  necessarily what the session wrote in them. Codex's `apply_patch` is not
  read for this yet. The server takes the rule from migration 0203 (it
  replaces the check on `anchored_session_commits.rule`; no row changes), so
  deploy the server before this cxt. A server from before refuses such a
  report (`validation`); the collector then sends its reports without these
  links for a day before it offers them again, and `cxt segments push` says
  that it needs a newer server. Claude Code's read cache moves to layout 4,
  so the first run after the update reads every Claude Code file once.

### Changed

- A first sign-in with Google or GitHub that creates the account now counts
  as a sign-up in product analytics (`signup_completed` with method `google`
  or `github`), and every `login_completed` says whether the sign-in created
  the account (`new_account`). The server's answer to `POST
  /api/v1/auth/session` carries `account_created: true` on the sign-in that
  created the account, and nothing new otherwise. Page views now carry the
  page's language and, on a repository page, its tab, and a change of tab is
  a page view. Needs a cxthub-api deploy for the sign-up count.
- The analytics banner now says plainly what is never sent (e-mail
  addresses, names, repository names, paths, search text and uploaded
  context) and that without consent each page load is still counted on its
  own while nothing is stored in the browser. The Korean text is formal.
  What is sent and stored is unchanged.

- An uploaded conversation no longer shows the home folder, whose name is
  often the person's own name, or where the repository is kept. A path inside
  a checkout of the repository (the main working tree, a linked worktree, or
  a Claude Code worktree under `.claude/worktrees/<name>`) is written
  relative to that checkout's root (`src/a.go`; a root of one folder name
  outside the home folder, such as `/app`, is left as written, as code uses
  it), and any other path under the home folder as `~/...`, in message text, tool inputs, tool outputs,
  summaries and the tool's own memory, for Claude Code and Codex alike. This
  covers the paths Claude Code adds of its own after a summary ("read the
  full transcript at: ...") and for a large output ("saved to ..."), macOS,
  Linux and Windows spellings, and the forms JSON escapes. Locked reasoning
  and image bytes are not touched, and secrets are still masked. An account
  name outside a path, such as the owner column of `ls -l`, is not hidden:
  list it in `.cxtsecrets`. A `.cxtsecrets` that already writes the home
  folder as `~` (`secrets.redact '~'`) gets the same result, with nothing
  replaced twice. `cxt config segments.hide_paths off` uploads paths as the
  tools wrote them. A session continued with `cxt segments fork` holds the
  relative and `~` paths. The readers' content version is now `content-4`,
  so the next automatic run builds once more the conversations of the
  sessions whose records are still on the computer.

- A message from another Claude session is uploaded with its words, masked
  like the rest of the conversation, so the conversation view shows what that
  session said rather than one line that names it. It is still stored as that
  session's message, never as the person's words or a tool notice, and branch
  and session summaries still leave it out. Words Claude Code wrote without
  the frame that names the session are put in it. That session may work in
  another repository: `cxt config segments.peer_messages off` keeps the
  one-line stub instead, as before. The readers' content version is now
  `content-3`, so the next automatic run builds once more the conversations
  of the sessions whose records are still on the computer, and earlier
  messages of those sessions show their words too; changing the setting
  builds them again the same way.

- Codex's own context on the user's side of a conversation is uploaded as a
  notice of one line instead of its text: the environment context
  (`<environment_context>`, which names this computer's working folder, shell
  and date) and the instructions read from `AGENTS.md` files
  (`# AGENTS.md instructions for …`, `<user_instructions>`), including the
  personal ones in the Codex home. Before, a Codex user message that held it
  was uploaded word for word as the person's prompt. The conversation view
  shows the line collapsed like other notices, and summaries leave it out.
  It comes with the same content version, `content-4`, as the change to paths
  above, so the conversations are built once more only once for both.

- When a session starts another in the Claude desktop app, the new session's
  first message ("Background (from the session that started this one)", the
  starting session's background and task, and the shared notes folder) is
  uploaded as a message from another Claude session instead of a prompt the
  person typed. It keeps its words, or is one stub line when
  `segments.peer_messages` is off, and the line naming the shared notes
  folder (a path of this computer) is left out either way. Branch and session
  summaries leave it out. It comes with the same content version,
  `content-4`, as the changes to paths and to Codex's context above, so the
  conversations are built once more only once for all three.

- A public repository no longer counts toward its space's shared storage
  (Pro's 10 GiB a seat, or a plan the operator provisioned), as it already
  had no limit of its own: its uploads are no longer refused when the space
  is full, and its settings show its own count with no limit. A document it
  shares with a private repository of the space still counts once. Made
  private, it counts in the space again in the same transaction; the change
  is never refused for storage, and a space then past its limit takes no
  upload that grows it until it holds less. The operator alert for Free
  spaces still watches public repositories, now from the repositories' own
  counts, and a transfer of a public repository no longer weighs its size
  against the destination's limit. Migration 0204 changes the space's
  counting (the view `storage_source_objects`, the counting functions, and
  a new trigger on `repositories.visibility`) and counts every measured
  space with a public repository again once; it deletes nothing and needs no
  rights script.

### Fixed

- `cxt segments doctor` reports a session that was removed from the server as
  `removed` even after its folder moved, instead of counting it among
  `records-gone`. The web's Archive explains that archiving only hides a
  session, which still opens by its address, and gives the
  `cxt segments remove` command that takes it off the server.

- The web app no longer leaves a person at a dead end when they may not see or
  change something. Signed in, a repository that is private to them or does
  not exist now shows the app's header and the same words in both cases, with
  links to their repositories and home and a way to sign in with another
  account; the repository settings denial offers the same, or sign-in when
  signed out.
- Text and form controls meet WCAG AA contrast. The faint text token, the
  warning text and the purple of compression marks and badges now reach 4.5:1
  on white, the page and their tinted backgrounds; inputs, selects, textareas
  and switches have a new control border token at 3:1, while dividers keep
  their light line. Inputs show a keyboard focus ring again, and the
  repository settings and the secrets dialog label every field. End-to-end
  tests run axe (`@axe-core/playwright`) on the settings screens, and a unit
  test measures every token pair.
- `install` and `landing` are reserved: no new user or organization can take
  them, since the site serves them itself. An account that already holds one
  keeps it.
- `https://cxthub.io/install` and `https://cxthub.io/install.ps1` redirect
  (307) to the install scripts on the main branch, instead of answering with
  the web app's HTML. The install commands shown in the README and the web
  app are unchanged.
- The Windows install script makes a download again when the connection
  drops or GitHub answers with a server error, three tries in all, instead of
  stopping the install. One dropped request for a signature file that the
  release does not have (and need not have) stopped an install of 0.4.0. A
  file is still taken as missing only when GitHub answers that it is not
  there; a download that has no answer after the last try still stops the
  install, before anything is replaced. The script is read from the main
  branch, so this holds for installs of 0.4.0 too.

### Upgrade notes

- Server: deploy the server before this cxt reaches computers. In the
  maintenance window, before the new API, MCP and worker start, apply
  migrations 0203 and 0204; neither needs a rights script. A database that
  does not hold 0202 yet takes it first, with
  `schemas/db/runtime_rights/0202.sql` right after it (see 0.4.0). See
  "Upgrading to 0203" and "Upgrading to 0204" in
  docs/DATABASE_MIGRATIONS.md.
- macOS and Linux: nothing to do; computers with automatic updates install
  cxt 0.4.1 by themselves. Each then rebuilds the conversations it still
  holds once (content version 4).
- Windows: run `cxt update`.

## [0.4.0] - 2026-12-15

### Added

- Public repositories are free, with unlimited storage (fair use), so
  open-source repositories cost nothing. Billing puts no storage limit on a
  public CXTHub repository (with GitHub sync on, its visibility follows the
  GitHub repository's), with or without Basic. Basic is not sold for a public
  repository (409), and Pro and Enterprise no longer count a person whose only
  write access is to public repositories. Changing a repository's visibility,
  in its settings or through the GitHub sync, puts its new limit at once;
  making it private brings back its plan's limit (Free's 1 GiB: reads keep
  working, only new uploads past it are refused), and the settings warn
  before that change. Nothing is refused for size: the existing operator
  alert for a space that pays nothing, public repositories included, watches
  fair use, and the size limit of one upload stays. The pricing page, its
  questions, the billing page and the repository settings say so. For now a
  public repository of a space on Pro still counts toward the space's shared
  storage (docs/PRICING.md).
- `schemas/db/maintenance/unnamed_documents.sql`, read only, counts the
  conversation documents no session report names by their likely cause (the
  capture era before 2026-11-28; after it, a session with no stored report,
  one with a later accepted report, or one whose report did not change since),
  and how many each session left, for an operator to run on a read-only
  connection (deploy/RENDER.md).
- `cxt login` adds cxt's agent hooks to your home folder after a successful
  sign-in, as `cxt hooks install --user` does (Claude Code added or repaired,
  Codex added only), so a checkout of a repository already on CXTHub connects
  the first time an AI session starts in it without `cxt setup` in that clone.
  Hooks turned off with `cxt hooks uninstall --user` stay off; a tool that is
  not installed is skipped; `git config --global cxt.adopt false` stops the
  connecting.
- `cxt` for Windows 10 and 11, on x64 and Arm (cxt 0.4.0). Install it in
  PowerShell, not as administrator, with
  `irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex`
  (Windows PowerShell 5.1 or PowerShell 7). The script installs
  `%LOCALAPPDATA%\Programs\cxt\cxt.exe` (or `CXT_INSTALL_DIR`) and adds
  the folder to your user `PATH`. Before it replaces anything, it verifies
  the release's signed statement `cxt-release-2.txt` against the cxt release
  keys, checks the zip, its entries and `cxt.exe` against it (and
  `CXT_SHA256` when given), and starts the new program. It moves a running
  `cxt.exe` aside instead of overwriting it. Everything else works as on
  macOS and Linux: `cxt setup`, the Git hooks (through Git for Windows),
  Claude Code's hooks, the collector, uploads and `cxt doctor`. Codex
  sessions need the `sqlite3` program (`winget install SQLite.SQLite`).
  `cxt update` replaces a running `cxt.exe`; cxt does not install updates by
  itself on Windows yet, and the collector only says once a day when a newer
  release is out. `cxt update` refuses in an administrator's terminal, for a
  `cxt.exe` that is not yours, and for one under `Program Files`,
  `ProgramData` or the Windows folder or installed by winget, the Microsoft
  Store, Scoop or Chocolatey (docs/CLI.md). In Git Bash, the macOS and Linux
  installer prints the PowerShell command. docs/INSTALLATION.md has the details.
- Since 0.3.5, releases have carried `cxt_windows_amd64.zip` and
  `cxt_windows_arm64.zip`, which the owner rebuilds and compares byte for
  byte before signing, as for macOS and Linux, and a second signed
  statement, `cxt-release-2.txt`, which lists every platform, Windows
  included; SECURITY.md shows how to check it by hand. `cxt-release.txt` and
  the four `.tar.gz` archives are unchanged, so every cxt from 0.3.2 on keeps
  updating as before.
- Enterprise retention policy (migration 0201): an Enterprise owner sets a
  retention period of 30 to 3650 days in **Settings → Retention period**, and
  the server removes the sessions of the repositories of the enterprise's
  organizations whose report was last uploaded longer ago, as a removal from
  the server does (remembered, with their conversations; object store bodies
  are queued for deletion), and the reports kept after a replacement that were
  replaced longer ago. The page counts what a period would delete before it is
  saved; a first or shorter period needs a confirmation and deletes nothing
  for 7 days. An owner can place a legal hold on a repository: no retention
  deletes what it holds and no one may remove a session of it (409
  `legal_hold`). Runs take one enterprise at a time under a lease, at most 500
  sessions each, and each change, hold and run that deleted something is in
  the enterprise's audit log by counts. The worker runs in the API process
  without external workers. The pricing page lists retention policies as
  included. Apply 0201 and run `schemas/db/runtime_rights/0201.sql` right
  after it.
- SCIM 2.0 provisioning for an enterprise (RFC 7643, RFC 7644): an owner
  creates bearer tokens for the identity provider in **Settings → SCIM
  provisioning** (shown once, stored hashed, at most five, revocable, with
  their last use), and the provider calls
  `/api/v1/scim/v2/enterprises/{id}/Users` (list with `userName`,
  `externalId` or `id eq` filters, create, get, replace, PATCH, delete) and
  `ServiceProviderConfig`, `ResourceTypes` and `Schemas`, with ETags and
  `If-Match`, the SCIM error format, a 64 KiB body limit and 600 requests a
  minute per enterprise. A provisioned identity is not an account: it links
  only to the account whose OIDC or SAML binding in the enterprise verified
  the same subject as its `externalId` (never by e-mail), and that account is
  an enterprise member while the identity is active. A provisioned person
  verifies from the enterprise's join page. Deactivating or deleting the
  identity removes the account's memberships in the enterprise and its
  organizations and its direct grants on their repositories, and revokes its
  CLI and MCP approvals for the enterprise; the last owner and repository
  creators are kept and shown. Every change is audited. Groups are not
  supported yet. Migration 0200 adds the tables; run
  `schemas/db/runtime_rights/0200.sql` after it (the API does not start
  without those rights). Setup for Okta and Microsoft Entra ID is in
  `docs/ENTERPRISE_IDENTITY.md`.

- Enterprise IP allowlist: an Enterprise owner keeps up to 100 IPv4 and IPv6
  networks in **Settings → IP allowlist**. While it is on, repository reads
  and writes (web, `cxt`, MCP) on the repositories of the enterprise's
  organizations from other addresses are refused with 403
  `enterprise_ip_not_allowed`, shown as a message naming the address in the
  web, `cxt` (`network_not_allowed`, exit code 4) and MCP. Reads a public
  repository gives everyone are not restricted. A list without the saving
  owner's address needs a confirmation and a saved owner recovery code; from
  outside a list in force only an owner repair session (a redeemed recovery
  code, ten minutes, one browser) may change it. Changes and refusals (once
  per account and address every ten minutes) are in the enterprise audit log.
  The client address follows `CXT_TRUSTED_PROXY_HOPS` on the API and MCP
  server; forwarding headers a client writes are never read. `GET` and `PUT
  /api/v1/enterprises/{id}/ip-allowlist`. Migration 0199 adds the tables; run
  `schemas/db/runtime_rights/0199.sql` after it: neither service starts
  without its rights.
- Enterprise **Require SSO** and **Require MFA** (Identity tab, owners;
  `GET`/`PUT /api/v1/enterprises/{id}/access-policy`). While Require SSO is
  on, every read and write of a repository of the Enterprise's organizations,
  on the REST API (web and CLI), over MCP and inside transactional writes,
  needs a credential whose credential assessment is verified for the
  Enterprise: the verified browser, or a CLI or MCP connection approved under
  CLI and MCP identity approvals. Anything else is refused with 403
  `enterprise_sso_required` (`enterprise_mfa_required` under Require MFA),
  with `details.verify_path`; the web shows a banner with the link, the CLI
  prints the full address and MCP tools answer the same text. Upload tokens
  are always refused for these repositories. Require MFA accepts only the
  signed OIDC `amr` values or SAML authentication context classes the owner
  lists. Activation needs the owner's own credential to pass the new policy
  and an owner with a saved recovery code; a redeemed recovery code can only
  turn Require SSO off. Changes, repairs and refusals (at most once an hour
  per person and reason) go to the Enterprise audit log. A lapsed Enterprise
  plan keeps the policy enforced and sign-in working. Migration 0198 adds
  the policy tables; run `schemas/db/runtime_rights/0198.sql` right after it.
  The pricing page lists Required SSO as included.
- cxt connects another Git checkout of a repository already on CXTHub with no
  setup: when an agent hook runs in a checkout where cxt is not set up, a
  detached cxt process connects it if its Git origin belongs to
  exactly one CXTHub repository, either one set up on this computer
  (`~/.cxt/repositories.json` now keeps each repository's Git origin) or the
  one the servers you are signed in to list for that origin, asked once a day
  with a backoff. The checkout's Git remote address is sent to those servers
  only. It connects as `cxt setup <url>` does, changes no file Git tracks,
  creates nothing on the server, tells the next session in the checkout,
  logs to `~/.cxt/adopt/log`, and is turned off with
  `git config cxt.adopt false` (`--global` for every checkout).
- cxt repairs its own agent hook entries in `~/.claude/settings.json`: an
  entry naming a cxt program that is no longer on this computer is rewritten
  and a duplicate goes, from `cxt setup`, `cxt hooks install --user`,
  `cxt update` and, once a day, the collector. Only exact cxt commands of a
  shape cxt wrote are touched; the plain command and a program still here are
  current, and `cxt update` and the collector add nothing. In
  `~/.codex/hooks.json` a missing entry is added by setup, but an existing one
  is not rewritten, since Codex asks to approve a changed hook again.
- The agent hook commands in the home folder run the installed cxt by its
  absolute path, and cxt from `PATH` when that file is gone.
- `cxt doctor` says when Claude Code and Codex last ran a cxt hook in a set-up
  repository, on a line of its own.
- `GET /api/v1/repository-connections/by-git-origin?git_origin=` lists the
  repositories the signed-in person can write to whose connected Git origin
  is the one given, so that cxt can connect another clone of a repository
  already on CXTHub without being told where. It creates nothing and does
  not accept upload tokens.
- The MCP server logs one line for each tool call, so that its use can be
  measured: `mcp_call tool=session_read ok=true ms=84 record_age_h=312
  caller=3f9a1c0b7e21`. `tool` is one of the six tool names, or `unknown` for
  any other name; `ok` says whether the tool answered without error; `ms` is
  the call's duration; `record_age_h` is the age in hours of the one record
  read by `session_read` (the session), `session_commit` (its latest segment
  end) or `session_summaries` (the latest summary), absent otherwise; `caller`
  is the first 12 hexadecimal digits of HMAC-SHA256 over the UTC date and the
  user ID, keyed with the new optional `CXT_MCP_USAGE_LOG_KEY` (at least 32
  characters; a shorter value stops startup), and absent without it. The line
  holds no user ID, name, e-mail address, token, IP address, argument or
  answer. Render keeps application logs for about 7 days, so a longer
  measurement needs the lines collected; see `docs/MCP.md#usage-log` and
  `deploy/RENDER.md#measuring-mcp-use`.
- The web app can delete a repository, an organization or an enterprise from
  its settings, for those the server allows, after the name is typed.
- The web app shows the CXTHub logo as its browser tab icon and as the icon
  of a shortcut saved to a phone's home screen.
- Deleting repositories, organizations and enterprises (owner decision,
  2026-12-07): `DELETE /api/v1/repositories/{id}`,
  `/api/v1/organizations/{id}` and `/api/v1/enterprises/{id}`, with the name
  typed back as `confirm` (400 `confirmation_mismatch` otherwise), answer 204.
  The repository, organization and enterprise objects say whether the caller
  may in `can_delete`. A personal repository is deleted by its user; an
  organization's repository by someone who belongs to it and holds an owner
  or admin role over it (also an enterprise owner or admin); an organization
  by its owners, or, in an enterprise, by the enterprise's owners alone; an
  enterprise by its owners. An organization goes with its repositories, an
  enterprise with its organizations and theirs, at most 500 repositories at
  once (409 otherwise). The server decides again in the deletion's
  transaction. Live PayPal subscriptions are cancelled first,
  with no refund of the rest of the period; a live operator contract, or a
  subscription bought meanwhile, refuses the deletion (409), and so does any
  other PayPal failure (502). What is deleted answers 404 everywhere at once,
  and its name and old addresses can be used again at once; memberships,
  teams, invitations, GitHub connections and SSO configuration go in the same
  transaction, while audit events, billing rows and storage ledgers stay. The
  API's maintenance then deletes the repository's content a batch at a time;
  a blob another repository holds stays. Migration 0196 adds the tombstone
  columns and the functions the deletion goes through; run
  `schemas/db/runtime_rights/0196.sql` after it.

- Cold conversation chunk bodies can be kept in the S3 bucket of
  `CXT_DOCUMENT_STORAGE=s3`. The chunks that the report of a session updated
  within 30 days names stay in PostgreSQL (`CXT_DOCUMENT_MOVER_COLD_DAYS`, 0
  to 3650, sets the days for the worker; 0 keeps none); every other stored chunk body can
  move, including those of documents no stored report names any more, and
  only bodies every grant names as a chunk: manifests, memory, session
  reports, summaries and the indexes stay in PostgreSQL. A moved body keeps its `blobs` row, grants and
  ownership checks, and counts the same bytes toward storage. With `s3`, a
  read of a moved body checks S3's SHA-256, the length and SHA-256 kept in
  the database and the content hash, and fails on any mismatch; a writer
  that uploads a moved chunk again accepts it by hash; the worker deletes
  the objects of deleted bodies through a queue. Bodies move only with
  `cxt-admin document-move` (`--dry-run` counts the bodies and bytes that
  would move and writes nothing; `--cold-days 0` keeps none; `--after`
  resumes a run that stopped at its limit) or `CXT_DOCUMENT_MOVER=on` on the
  process that runs the worker (`cxt-worker` in the bounded workers profile,
  `cxtd` otherwise), which walks the bodies once a day in batches of 500 and
  reads only the manifests of recent sessions, each once a cycle. `cxt-admin document-orphans` compares the bucket with the database,
  read only. With `CXT_DOCUMENT_STORAGE` unset or `postgres`, nothing
  changes. Migration 0197 adds `blob_remote_bodies` and
  `blob_remote_deletions` and makes the storage counts read a moved body's
  stored size; run `schemas/db/runtime_rights/0197.sql` right after it.

### Changed

- The Render Blueprints (`render.yaml` and the one-off jobs in `deploy/`)
  name the Oregon region, where the hosted API, MCP server and database now
  run, and the database's real name, `cxthub_postgres_sjxc`. A job in
  another region than the database cannot reach it over Render's private
  network.
- A cxt for Windows checks for updates against the release's second signed
  statement, `cxt-release-2.txt`, which lists the Windows programs, instead
  of `cxt-release.txt`, which does not; it never falls back to the other.
  A release without a line for its platform has no build for it, which is
  not a verification alarm. macOS and Linux keep reading `cxt-release.txt`
  exactly as before. The format 2 rules are frozen from this first reader
  on (docs/RELEASING.md).
- The pricing page and the checkout say that a PayPal account registered in
  South Korea cannot pay for now: PayPal does not allow payments between two
  accounts registered in Korea.
- The server asks GitHub for read-only installation tokens, limited to
  Metadata, Contents, Pull requests and organization Members, even when its
  GitHub App holds more. An installation without one of these (a personal
  account has no organization Members) gets read access to what it holds. A
  token GitHub issues with more than read access is refused and not used.
  The server only ever reads from GitHub, so nothing it does changes.

### Removed

- `CXT_WINDOWS_PREVIEW`: a Windows build of `cxt` now runs every command.
  Before, it ran only `version`, `help` and `doctor`, and its hooks ended at
  once.

### Fixed

- The orphan chunk cleanup now finishes on very large repositories. Under the
  repository lock it used to list every document of the repository again, and
  gave up after two seconds (`chunk cleanup failed: ... listing the
  repository's documents again (limit 2s)`), so a repository of more than
  roughly 250,000 documents was never cleaned or reported; its own listing
  could also run past the visit's 20 seconds (`timeout: context deadline
  exceeded`). Migration 0202 stamps each write of a document with its
  transaction, so the check under the lock reads only the documents written
  since the listing began. The listing outside the lock pauses when the
  visit's reading budget is spent and goes on in the next visit, logging
  `chunk cleanup: repository <id>: listed N stored document(s) so far ...`,
  and the listing of chunk ownership rows stops in time for a deletion batch.
  `report` mode still deletes nothing and logs the same lines.
- The collector no longer uploads a session's conversation documents again
  and again while the server refuses its report. When the server refuses a
  report for a reason another upload meets again (`409` another account or
  removed, `413` too large, `422` over a limit or not well formed), the
  documents that went up before the refusal stayed on the server with no
  report naming them, and every new turn of the session uploaded more. The
  session's log under `.cxt/sessions` now keeps the server's code for the
  refusal and the cxt version that met it, and the collector uploads nothing
  of that session, neither documents nor report, for 7 days or until cxt is
  updated. `cxt push` and `cxt segments push` by a person always try again.
  The run lists such a session as `refused` with the reason and counts it in
  `paused`; `cxt segments doctor` says it under `not-on-server`, or under the
  new `upload-paused` when the server keeps an earlier report of it. A refusal
  the next upload puts right (`content_not_held`) pauses nothing. Nothing on
  the server is deleted.
- **Security:** a `.cxtsecrets` that cxt could not read no longer lets a
  conversation go up with its listed values in the clear. Before, a file
  saved with a UTF-8 byte order mark left its first value unmasked, one
  saved as UTF-16 (what Windows PowerShell 5.1 writes with `>`) or in a
  legacy code page such as CP949 left every value or the non-ASCII ones
  unmasked, and a file another program held open, a link or a folder in its
  place counted as no list at all, all without a warning. cxt now reads
  UTF-8 with or without a byte order mark and UTF-16 with one; any other
  file that exists but cannot be read stops the upload of the conversation
  (the report goes up without it, and `cxt push` and `cxt doctor` say why),
  and the tool's own memory is then left out of the commit summaries.
  `cxt init` reads a UTF-16 `.env`, and says so instead of writing
  unreadable bytes into `.cxtsecrets` when `.env` is in another encoding.
- `cxt doctor` (`cxt segments doctor`) asks Git which of the server's
  commits origin holds with four Git commands in all instead of one for
  each commit. A repository with many sessions took more than a minute on
  Windows, where starting a process is slow.
- `cxt push`, `cxt doctor`, `cxt log` and the collector ask Git where the
  repository and its `.cxt` folder are once for each folder in a run,
  instead of three times for every session whose records they read or
  write. In a repository with 420 sessions `cxt log` ran Git 1,260 times and
  now 4, and `cxt doctor` 1,309 times and now 23; on Windows, where starting
  a process takes about 50 ms, that was a minute. What Git said is asked
  again when the folder, its worktree or the Git directory is gone, and a
  folder where cxt is not set up is asked each time.
- `cxt doctor` no longer says a push is unseen when the server
  finished reading GitHub while the diagnosis was reading the server: when
  the server last read GitHub is read before its sessions, so the time it
  names is never newer than the sessions it compares.
- `cxt doctor` says when the last upload of a session could not send its
  conversation, with the reason that upload logged, such as a `.cxtsecrets`
  it could not read (`conversation-not-uploaded`). Before, it said nothing
  when the server kept the earlier report and conversation of a session
  uploaded before, and for a session that went up without its conversation
  it said `summary-missing`, as if the conversation had nothing to write
  down; for such a session neither `summary-missing` nor `server-behind` is
  said now. The upload that sends the conversation again is logged even when
  nothing else of it is new, so the finding ends with it. A session removed
  from the server is left out of it, since nothing of it is uploaded until
  it is allowed again (`removed` says so), whether the server or, when the
  server is not read, this computer's log says it was removed. So is a
  session whose earlier report and conversation the server kept where it
  already holds every record this computer has of it, since nothing is
  missing there until something new is recorded.
- `cxt doctor` gives the server time to read a push: a commit that came onto
  origin in this clone less than 2 minutes before, as Git's own records of
  origin's branches say, is something to know (`push-not-read-yet`) instead
  of the problem `push-not-seen`. Run right after `git push`, it said most
  times that the server had not seen a push the server read seconds later.
  Only this computer's clock is read, never compared with the server's.
- `cxt setup` and `cxt settings pull` no longer take cxt's hooks away when
  they replace `.claude/` with the team's folder: when the folder held the
  hooks and the team's `settings.json` has none, they are put back, so the
  sessions of this clone are still read.
- `cxt setup` reports a team settings folder it could not replace instead of
  saying there are no team settings, and exits with status 1 when any step
  failed (each marked ✗) after running the remaining steps. `cxt settings
  restore` names a folder it could not restore and exits nonzero instead of
  saying nothing. A settings folder that Windows cannot move, because a
  program has a file in it open or a terminal has its current folder inside
  it, is said to be so; a hold of a moment is waited out.
- The Claude Code and Codex hooks go into a `settings.json` or `hooks.json`
  saved as UTF-8 with a byte order mark or as UTF-16 with one (as Windows
  PowerShell 5 writes it); the file is written back as UTF-8. UTF-16 without a byte order
  mark is said to be so instead of "not JSON".
- When Git refuses to work in a folder, `cxt setup`, `cxt push`, `cxt doctor`
  and the other commands that read the repository now say why, in Git's own
  words, instead of "not a git repository". The common case is a checkout
  owned by another user account, which Git refuses as "dubious ownership"
  and which `git config --global --add safe.directory <folder>` allows, as
  Git's message says. A missing `git` program is said as such.
- Sessions that Claude Code or Codex recorded in a worktree reached through
  a link are found: on Windows, a junction to the repository's folder or to
  a folder above it (`C:\work` pointing at `D:\src`), and on macOS and Linux,
  a symbolic link. cxt compares the folder that holds the session's `.git`
  with the repository's worktrees as folders, not by how their paths are
  spelled, and reports the session in that worktree. A link to a folder
  inside a worktree, and a folder that no longer exists, are still not
  found this way; network folders (`\\server\share`) are not looked at.
- Billing that runs in live no longer counts a launch promotion had on a
  subscription recorded as made in the PayPal sandbox, which charged nobody:
  the account that bought it, its PayPal payer and its space keep the
  promotion for a live purchase. Billing in sandbox counts it as before.
- A Codex thread from a second clone of the same repository that is set up
  with cxt is no longer uploaded as a thread of a removed worktree of the
  first: checkouts are told apart by their Git directory.
- In a bare repository with linked worktrees, every worktree shares the `.cxt`
  of the worktree where cxt was set up, instead of only that worktree working.
- The pricing page lists Enterprise audit log export and SIEM delivery as
  included rather than coming: the export API and HTTPS delivery to a SIEM
  are built.
- `cxtd` without external workers now runs the worker of moved chunk bodies
  itself, as its other workers: before, only `cxt-worker` ran it, so a
  deployment of `cxtd` and `cxt-mcp` alone moved nothing with
  `CXT_DOCUMENT_MOVER=on` and never deleted the bucket objects of deleted
  bodies.
- The guide and `deploy/render-cleanup.yaml` warn that cleanup step B can
  delete the only copy of a conversation, and say to leave it out until the
  owner has decided what to keep.
- The billing page no longer says a payment waits for approval at PayPal after
  an abandoned checkout is older than 72 hours or a later subscription of the
  same space activated, and an organization removed from its enterprise no
  longer reads as still covered by its Enterprise plan.

### Upgrade notes

- Server: migration 0202 (document change stamps for the orphan chunk
  cleanup) must be applied, and `schemas/db/runtime_rights/0202.sql` run, in
  the maintenance window before the new API, MCP and worker start. It adds a
  column and an index to `repo_blobs` and the table `blob_rewrites`, and
  changes no row. See "Upgrading to 0202" in docs/DATABASE_MIGRATIONS.md.
- macOS and Linux: nothing to do; computers with automatic updates on install
  cxt 0.4.0 by themselves, as before.
- Windows: install cxt with the PowerShell command above, open a new
  terminal, restart Claude Code and your editor, and run `cxt setup` in each
  repository. To update, run `cxt update`. Repositories in
  folders OneDrive syncs, and a clone used from both Windows and WSL, are not
  supported yet; `cxt doctor` says when either applies.

## [0.3.5] - 2026-12-06

### Added

- Custom contracts (owner decision, 2026-12-06): an enterprise may pay for
  Enterprise under a contract for at least 5 bundles (50 seats), at most 1,000,
  paid by invoice on an annual term (at least twelve months). A contract
  holds at least one bundle for every 10 of the enterprise's people, past
  PayPal's 100. The operator
  records the contract with `cxt-admin billing-contract`; it is refused while
  a PayPal subscription or recent checkout of the enterprise may still
  collect. The operator sends each invoice by hand on net 30 terms and records
  it, its payment or its void. An invoice of any of the enterprise's
  contracts owed 30 days past its due date freezes the enterprise's settings
  (402 `enterprise_subscription_required`, reason `invoice_overdue`), in the
  grace before billing too, until it is paid or voided; sign-ins, the organizations' plan and data are
  untouched. A contract past its term is marked ended by the billing pass and
  may be replaced, either way recorded as ended; `--end` ends one early. Every change is kept in the
  contract's append-only history and the enterprise's audit log, and the pass
  tells the operator daily about invoices past due. A contract may record
  agreed storage, which moves the operator's storage alert for an enterprise
  above 1 TiB. The billing page shows the contract, its term and the invoices
  owed, in UTC, with no PayPal actions. Migration 0192 adds
  `billing_contracts`, `billing_contract_invoices` and
  `billing_contract_events`; run `schemas/db/runtime_rights/0192.sql` after
  it (the API only reads).
- An account past its storage limit gets a grace and a notice instead of an
  immediate refusal: a repository or a space that is past its limit when the
  storage worker first measures it, or when billing first gives it a limit
  (every repository when billing is turned on, a repository whose space's
  Pro ends, a space that buys Pro with fewer seats than what it holds), may
  hold up to 10 times its limit for 7 days, and a running grace is kept
  through a plan change while it is still past the limit. Before, only a
  Free repository that predated the limits had one, and billing's pass
  cleared a space's grace every five minutes. The repository's page shows
  its owners a banner while it or its space is past the limit (until when it
  takes uploads and up to how much, or that it takes none), and its settings
  say the same; no e-mail is sent, as the server has no e-mail path to
  owners. Migration 0191 (no rights script) also indexes repositories by
  space, so that a space's daily reconciliation reads only its own
  repositories (about 1 ms instead of 15 ms with 200,000 repositories).
  `schemas/db/maintenance/storage_over_limit.sql` recounts every repository
  and space from what is stored, read only, lists those past their limit
  and the grace they would get, and measures the documents that only kept
  replaced reports name. What storage counts is unchanged: session summaries
  and the bodies of kept replaced reports stay out, as internal records; the
  documents only kept reports name still count, as conversation documents,
  until the retention period ends or the session is removed.

- The agent hooks act wherever a session starts (user decision, 2026-12-06).
  `cxt setup` also adds cxt's Claude Code hooks to `~/.claude/settings.json`
  when `~/.claude` exists (`cxt hook --provider claude --event <event>@user`,
  for `SessionStart`, `UserPromptSubmit`, `Stop` and `SessionEnd`; an older
  cxt takes such an event as nothing to do and exits 0), keeping every other
  key, hook and entry of the file in its order and layout, and lists each
  repository where `cxt setup`, `cxt init` or a Git hook of cxt ran in
  `~/.cxt/repositories.json` (mode 0600) with its origin. Codex's hooks and
  the user-level ones act in a set-up repository only when it is listed with
  that origin, so a clone that brings its own `.cxt` is not acted for. In a
  folder that is not a set-up repository, such as a folder of projects or a
  cloud container's home folder, a hook wakes the collector of the listed
  repositories under it (at most eight) and of the one holding it, and gives
  summaries only when the folder is in no Git repository and holds that one
  repository and no other. The repository's `.claude/settings.json` keeps its
  entries for the team. When Claude Code runs both entries for one event, the
  user-level one steps aside for the project's, and a short claim in
  `~/.cxt/agent-hooks` gives a summary once. `cxt hooks uninstall --user`
  removes exactly cxt's commands from `~/.claude/settings.json` and
  `~/.codex/hooks.json` and keeps them off until `cxt hooks install --user`.
  `cxt doctor` reports `claude-user-hooks-missing`, `codex-hooks-missing`,
  `codex-hooks-not-run` (for two weeks after setup added the Codex hooks) and
  `agent-hooks-off`.

- Upload tokens (user decision, 2026-12-06), so that cxt in a cloud agent's
  container or a CI job uploads sessions without `cxt login`. A signed-in
  person makes one in Account settings → Upload tokens. It is named and shown
  once (`cxt_up_` and 64 hex characters). The server keeps only its hash. The
  list shows when each was made and last used, and from which computer. A
  token can be revoked at once. An account has at most 20 live tokens and
  makes at most 10 an hour. Making and revoking one go to the account audit.
  The token acts as its account, with the account's role checked on every
  request. It is accepted only in the `Cxt-Upload-Token` header, only on the
  routes the automatic collector uploads with, and on the address lookup of
  `cxt setup`. Every other route answers `401 upload_token_not_allowed`. A
  test walks every registered route. With a login or a session cookie, the
  header is ignored. cxt with no login sends `CXT_UPLOAD_TOKEN`. In a Claude
  Code cloud container it sends a placeholder that the environment's network
  secret replaces, and says once when the server refuses it. `cxt setup` no
  longer starts a device login when it has an upload token. `cxt doctor` shows
  whom uploads go as. Captured sessions mask `cxt_up_` tokens. Migration 0190
  adds the table `upload_tokens`, with the rights script
  `schemas/db/runtime_rights/0190.sql`. See [Cloud and CI](docs/CLOUD_AND_CI.md).

- Optional error and performance reporting to Sentry for `cxtd`, `cxt-mcp`,
  `cxt-worker` and the web app (user decision, 2026-12-06). It is off unless
  `SENTRY_DSN` is set on a server, or `VITE_SENTRY_DSN` when the web app is
  built: with none set nothing is initialized, no Sentry code is in the web
  build, and no network call is made, so forks and self-hosted servers stay
  silent. Servers send panics and every 500-or-higher answer, and traces
  (sampled at 0.1 in production, `SENTRY_TRACES_SAMPLE_RATE` to change it)
  named by the route pattern the server matched; the web app sends uncaught
  errors, errors its new error boundary catches, and page-load and navigation
  traces named by route template (`/:owner/:repo`). Never sent: request and
  response bodies, query strings, cookies, authorization headers, paths, user
  or IP data, conversation content, page titles, the referrer and console
  output; error texts are redacted first, and Session Replay, logs, profiling
  and the feedback widget are not used. The web app shows a plain "Something
  went wrong" page, in English and Korean, if a page fails to draw. Source
  maps are uploaded only by a build that has `SENTRY_AUTH_TOKEN`, and are not
  served. When a DSN is set, the web app's Content Security Policy allows its
  origin in `connect-src`, and the deployment fails if the value is not a
  Sentry DSN. See [telemetry](docs/TELEMETRY.md).
- Optional product analytics for the web app in PostHog (user decision,
  2026-12-06). It is off unless the build has both `VITE_POSTHOG_KEY` and
  `VITE_POSTHOG_HOST`: otherwise the PostHog code is not in the build and the
  page loads nothing from PostHog. One event is sent, a page view named by
  route template (`/:owner/:repo`), when a page opens and when its path
  changes; the query, the fragment, the document title and the address are
  not sent, a referrer on another site is reduced to its origin, and the SDK
  is configured cookieless (page memory only, nothing written to cookies or
  storage), without person profiles, autocapture, session recording, surveys,
  heatmaps, exception capture, feature flags or any script loaded from
  PostHog, and it respects Do Not Track. When both variables are set the
  host's origin is added to the Content Security Policy's `connect-src`, and
  the deployment fails if the host is not an HTTPS origin. See
  [telemetry](docs/TELEMETRY.md).
- The Sessions tab no longer says "origin not known yet" for weeks (user
  decision, 2026-12-06). A push that came without a session waits only for
  the computers with cxt heard from in the 7 days before it, and for at most
  the repository's wait period: a whole number of days from 0 to 30, 3 by
  default, 0 for no wait. After that it shows as having no session; when a
  computer stayed silent it says "no cxt reported it" and names that
  computer, instead of saying it was pushed without cxt. A "Waiting" section
  at the top of the tab, shown while a push waits, lists the commits that
  wait and each computer they wait for (its name, whose it is, when it was
  last heard from, when the wait ends). "Stop waiting" stops waiting for one
  computer in the repository, for its own account and for owners and
  maintainers; its next report makes it waited for again. Owners and
  maintainers set the wait period with a slider there; others read it. Both
  are written to the organization's audit (`collector.waiting_stopped`,
  `collector.wait_days.updated` with what it changed from and to). Each
  cloud session is now a collector of its own: cxt sends the session's
  identifier (`CLAUDE_CODE_REMOTE_SESSION_ID`) and says the computer is
  short-lived, and an older server that refuses those fields is sent the
  report again without them. A collector is named by the name its member
  gave it (one per account, the same in every repository; renamed in the
  Waiting section and in a commit's origin note), else by the title of its
  cloud session when the reader may read that session, else by its machine
  or "Cloud session" and a short identifier. While nothing waits, one line
  says how long a push would wait, and owners and maintainers change it
  there. A reader is told only of the collectors the pushes name, and of
  their own; the collector of a short-lived computer is deleted 30 days after
  it was last heard from. Migration 0189 adds the columns and the table
  `collector_names`; its rights script, `schemas/db/runtime_rights/0189.sql`,
  gives the table only to the accounts that write `repos`, and lets them
  delete from `reported_collectors`.


- A repository's Settings tab shows its storage to its owners: what it uses
  of its limit and the plan it comes from ("0.4 GiB of 1 GiB used · Free
  plan"), whether the limit is the repository's own (Free, Basic) or shared
  by its space's repositories (Pro or the operator's plan, with the space's
  total and what this repository holds of it; Enterprise, what the
  organization holds, with no limit), or that no plan limits it. The space's
  numbers go only to those who may already read the space's storage (its
  user, or the organization's owners and admins); another owner of the
  repository sees that the limit is shared, the plan, the state and what the
  repository holds. How to get more is shown to those who may buy it. Read
  from `GET /api/v1/repositories/{id}/storage` (owners only), which answers
  from the storage accounts in one query.
- An enterprise's audit log can be delivered to an external sink (owner
  decision, 2026-12-06): one HTTPS endpoint, such as a SIEM's HTTP intake, with
  an optional authentication header. Events go at least once, oldest first, in
  batches of up to 100 JSON lines signed with HMAC-SHA256
  (`X-CXTHub-Signature: t=...,v1=...`) under a key shown once; for a day after
  the key is replaced, batches carry a second signature under the old key.
  Failed attempts back off from 30 seconds to an hour (or as `Retry-After`
  asks); a batch refused as too large or malformed is halved, an event refused
  three times on its own is skipped once the endpoint accepts the event after
  it, and a sink that fails at least 10 times and delivers nothing for 7 days
  is suspended until an owner saves it again (each recorded in the audit log,
  and the suspension shown on every page of the enterprise). Owners configure, test and stop it in **Settings → Audit log
  delivery**; admins see its state and the endpoint's origin. The endpoint's
  URL, the header and the keys are sealed with the identity encryption key and
  take part in `cxt-admin identity-keys` rotation; the stored header is sent
  only to the host it was saved for (hosts in ASCII; an internationalised name
  in its `xn--` form). Changing the sink needs the Enterprise
  plan; delivery and new credentials go on while it has lapsed. Migration 0193
  adds `enterprise_audit_sinks` and `enterprise_audit_outbox`; run
  `schemas/db/runtime_rights/0193.sql` after it: the API does not start
  without those rights.
- An enterprise's owners and admins can read its whole audit log a page at a
  time (`GET /enterprises/{id}/audit/page`) and export it as JSON lines for a
  security tool (`GET /enterprises/{id}/audit/export`, following
  `X-Next-Cursor` until it is empty), as organizations already could. The
  cursor is bound to the enterprise, events written during an export shift no
  page, and the export is not cached. The audit tab of an enterprise loads
  older events with **Load more**; it showed only the latest 100. The log
  covers the enterprise's own events; an organization's log stays with the
  organization. No migration.

- Basic is sold again, for one repository, by seat (user decision,
  2026-12-06): $6 a month or $60 a year for each person with write access to
  the repository, readers free, at least one seat, with 10 GiB for the
  repository whatever its seats. The launch promotion applies as for Pro
  (the first month free; the first year 30% off, $42 a seat), once for each
  account and each PayPal payer. Seats are counted, bought (at least what the
  writers need), and approved past at PayPal as for Pro. A repository is
  managed by the owners of its space and by its own owners; one of a space on
  Pro, of an organization of an enterprise on Enterprise, or of a space with
  a plan the operator provisioned buys nothing (409). A Basic whose
  repository a plan above comes to cover stops renewing at PayPal and stays
  until its paid period ends; one approved after its repository is already
  covered is cancelled when it activates. Transfer requests say that a
  repository's Basic moves with it. The pricing page shows a Basic card between
  Free and Pro, and the billing page each repository under its space with
  its storage, checkout, and seats bought against those needed.
  `cxt-admin billing-grant --repository OWNER/SLUG` gives Basic. Migration
  0188 lets billing put Basic's 10 GiB on a repository again (no rights
  script). The four `PAYPAL_PLAN_BASIC_*` variables are optional
  (`TIERS=BASIC scripts/paypal-billing-setup.sh` creates them): without
  them, or while they name the fixed-price Basic plans, billing stays on and
  only Basic's checkout answers `503 billing_plan_unverified`.

- A member who may not change a setting of a repository or an organization can
  ask the people who may, from its settings tab (a repository's Settings, an
  organization's Policies). At most five of them get an e-mail naming the
  requester by handle, the setting, the value asked for and when, with a link
  to the request in the app (`/settings/requests/{id}`), where they read the
  requester's optional note (up to 500 characters) after signing in; the
  e-mail carries nothing the requester typed. Owners are told first, then
  admins, oldest member first; an organization's request goes to its admins
  and owners, or its owners alone for the default repository role, and a
  repository's to its owners, those of its organization included. No one is
  sent more than five such e-mails an hour, and an e-mail is not sent when
  the requester has left or the recipient may no longer change the setting.
  The requester is never shown who was asked. Sign-in is required; a person
  may send 10 requests an hour, and an organization with its repositories, or
  a personal repository, accepts 20 an hour (refused requests count toward
  neither). Each request is written to the organization's audit
  (`repository.setting_change.requested`,
  `organization.setting_change.requested`). Routes: `POST
  /repositories/{id}/setting-requests`, `POST
  /organizations/{id}/setting-requests` and `GET /setting-requests/{id}`. The
  e-mail goes through the invitation e-mail configuration (`RESEND_API_KEY`);
  a server without it answers `503 email_unavailable`. Migration 0187 adds the
  tables `setting_change_requests` and `setting_change_emails`; run
  `schemas/db/runtime_rights/0187.sql` after it.

- Each segment of a session says where it was worked: a cloud session (with
  its address when cxt ran inside it), Claude Code on a computer, Codex, or
  unknown, read from the session's own records. A commit's `Claude-Session:`
  trailer links it to the cloud session that made it. The Sessions view shows
  it on each segment and commit, and the MCP tools `session_list`,
  `session_read` and `session_commit` answer it as `worked_in` and
  `made_by_session`. The computer's name is sent only after
  `cxt config segments.computer on`, and only its uploader reads it. A CLI
  sends older servers the report without these fields.
- Paid plans on a hosted CXTHub, bought through PayPal subscriptions in US
  dollars, priced by the people with write access (reading is free), with no
  limit on people in any plan: Free (1 GiB for each repository, any number
  of repositories), Pro for a personal space or an organization ($8 a seat a
  month or $80 a year, one seat for each writer, 10 GiB for each seat shared
  by the space's repositories), and Enterprise for an enterprise account
  ($190 a month or $1,900 a year per ten people, counted once across the
  enterprise; its organizations, any number of repositories, no storage
  limit). A checkout buys at least the seats or bundles the people need;
  people past them are let in, and the owners are asked to approve more,
  charged from the next payment (`POST /api/v1/billing/quantity`). A launch
  promotion until `BILLING_PROMO_UNTIL`, for a subject's first subscription
  and once for each account that pays, CXTHub and PayPal alike (migration
  0183 keeps a subscription's PayPal payer for it): the first month of a monthly plan
  free, and the first year of an annual plan 30% off (Pro) or 40% off
  (Enterprise). A plan belongs to its space, not to the person who paid:
  every owner manages it, and it stays when the owner who paid leaves. An
  organization of an enterprise on Enterprise buys nothing of its own.
  Prices are held by the PayPal plans, which the server checks against its
  own; a client never names an amount. A server without the PayPal
  variables has no billing, and its billing routes answer 503. Storage limits are
  enforced by repository (Free's 1 GiB) and by space (Pro). The operator is told about a space without a paid
  plan past 10 GiB and an enterprise past 400 GiB a bundle. See
  [docs/PRICING.md](docs/PRICING.md).
- With billing on, creating or changing an enterprise's domain claims, OIDC
  and SAML connections, SAML signing keys, access approval policy and owner
  recovery needs an Enterprise subscription (`402
  enterprise_subscription_required`); sign-ins and settings already in place
  keep working, and an enterprise that existed before billing keeps them
  open for `BILLING_ENTERPRISE_GRACE_DAYS` (30).
- `cxt-admin billing-grant` gives a personal space or an organization Pro
  (`--seats`) or an enterprise Enterprise (`--bundles`) without payment (the
  operator's own, before billing is turned on), at least what its people
  need, lists a subject's subscriptions, and revokes a grant. It follows the
  billing units: an organization an enterprise on Enterprise covers is given
  nothing.
- Migration 0173 adds the tables `billing_subscriptions`, `billing_events`
  and `billing_state` and the storage plans `basic`, `pro` and
  `enterprise_pool`. Run `schemas/db/runtime_rights/0173.sql` as the
  migration principal before the API starts. See "Upgrading to 0173" in
  [docs/DATABASE_MIGRATIONS.md](docs/DATABASE_MIGRATIONS.md#upgrading-to-0173).
- Migration 0174 lets a subscription name a repository and makes a live
  subscription follow the units in the database. It needs no rights script.
  See "Upgrading to 0174".
- Migration 0175 adds `cxt_billing_put_policy`, the one function through
  which billing puts its policy on a space, since the server's runtime
  account may not write a storage policy itself. Run
  `schemas/db/runtime_rights/0175.sql` as the migration principal before
  turning billing on. See "Upgrading to 0175".
- Migration 0183 lets `cxt_billing_put_policy` put Pro on a space for 1 to
  1,000 seats (10 GiB each) and no longer Basic, the earlier plan for one
  repository, which is sold no more. It stops, changing nothing, while a
  Basic or Pro subscription at the earlier prices is live, and needs no
  rights script. The PayPal plans are now eight
  (`PAYPAL_PLAN_{PRO,ENTERPRISE}_{MONTHLY,ANNUAL}_{PROMO,REGULAR}`); create
  the four Pro ones with `TIERS=PRO scripts/paypal-billing-setup.sh`. See
  "Upgrading to 0183".
- Repository transfer requests (migration 0176, `repository_transfers`, with
  `schemas/db/runtime_rights/0176.sql`): moving a repository to another
  creator, the account or organization whose name is in its address, is now
  a request the creator side makes (the user of a personal repository, an
  owner of the organization of an organization repository) and the
  destination answers (the user, or any owner of the destination
  organization). Only an acceptance moves the repository; it keeps its IDs,
  direct collaborators and sessions, and its old address keeps working on
  the web, the API, MCP and `cxt setup`. The creator side may cancel while
  the request is open; a request expires after 7 days; a repository has one
  open request at a time; and acceptance checks everything again (the
  repository still at the address asked for, the person who asked still
  speaking for its creator, the destination's public-repository policy, a
  free address there). New routes: `POST
  /api/v1/repositories/{id}/transfer-requests`, `GET
  /api/v1/repositories/{id}/transfer-request`, `GET
  /api/v1/me/repository-transfers`, and `POST
  /api/v1/repository-transfers/{id}/accept|decline|cancel`. Requests,
  declines, cancellations and moves are written to the audit log of the
  organizations involved. In the web app, repository settings send and
  withdraw a request, and the recipient answers it from their profile. See
  "Upgrading to 0176". Asking checks only what the person asking may know
  (the destination exists and is another user or organization); the
  destination's policy and a clash with a repository already at the address
  there, which may be private, are met only when it accepts, so a request
  tells the person asking nothing about them. On acceptance the primary
  owner (the one owner nobody can remove or demote) becomes somebody who
  speaks for the destination: it stays when it already does, and otherwise
  the person who accepted takes it, while the previous primary owner keeps an
  ordinary owner membership the destination may change or remove. GitHub
  bindings of the repository in other spaces' connections end on
  acceptance, so the GitHub installation of the space it left stops reading
  into it; whoever maintains it binds it again. A request past its expiry
  leaves the lists 30 days after it expired, also when nobody marked it.
- The hosted service's terms of service and its refund and automatic renewal
  policy, in Korean (the original) and English, at `/legal/terms` and
  `/legal/refund`, with the operator's business details. Set
  `VITE_BILLING_TERMS_URL` and `VITE_BILLING_REFUND_URL` to them to open
  checkout and show them in the footer. `legal` is now a reserved name: no
  user or organization can take it.
- The first step toward keeping conversation document bodies in an S3
  bucket: a document body port with a PostgreSQL reader, and an S3 client behind
  `CXT_DOCUMENT_STORAGE=s3`. Unset or `postgres`, the default, changes
  nothing and reads none of the `CXT_DOCUMENT_S3_*` settings. With `s3`, the
  API, MCP and `cxt-worker` check the bucket settings at startup (an error
  names the setting, never its value), refuse to start without PostgreSQL,
  and log `document storage: s3 configured`; this release still reads and
  writes every body in PostgreSQL and sends no request to S3. The client
  signs its four calls itself, so the server takes no AWS SDK dependency,
  and it reads credentials only from `CXT_DOCUMENT_S3_ACCESS_KEY_ID` and
  `CXT_DOCUMENT_S3_SECRET_ACCESS_KEY`, never from the machine's AWS
  configuration. `cxt-admin document-storage-check` writes, reads and deletes
  a random probe in the configured bucket and reports its storage class,
  encryption and versioning, so the owner can check a bucket and its
  credentials before the next phase.
- `cxt setup` adds the CXTHub MCP server of the repository's server
  (`https://mcp.cxthub.io/mcp` for `cxthub.io`, `<origin>/mcp` for a
  self-hosted one) under the name `cxt`: to the repository's `.mcp.json` for
  Claude Code, and as a table of its own at the end of `~/.codex/config.toml`
  for Codex when `~/.codex` exists. Every other entry is kept, and a file that
  already names that server, or another server named `cxt`, is left as it is;
  setup says which, and how to sign in (`/mcp`, `codex mcp login cxt`). To
  remove the server, delete the entry setup added.
- At the start of a session, the agent hook gives a short note on the CXTHub
  MCP tools: when they are available, read the session of the commit that
  last changed the lines about to change with `session_commit`, search
  earlier decisions with `session_search`, and read recent work along a
  branch with `session_summaries`. It is given only in a folder whose
  repository has a server, also when the server does not answer, and not at
  a prompt.
- Migration 0184 adds `anchored_session_replaced_reports`, where the server
  keeps a session report that a report dropping records replaced. Run
  `schemas/db/runtime_rights/0184.sql` as the migration principal before the
  API starts (the rights job runs it). It also adds
  `repositories.replaced_report_retention_days`, NULL (no time limit) in
  every row. `cxt-admin export-anchored-session
  --replaced-revision N` exports such a kept report as it exports a stored
  one. See "Upgrading to 0184" and "Recovering a replaced session report" in
  [docs/DATABASE_MIGRATIONS.md](docs/DATABASE_MIGRATIONS.md#recovering-a-replaced-session-report).

- Billing: a launch promotion checkout that activates more than 6 hours
  after the promotion ended is refused and cancelled at PayPal; a
  subscription that was never active holds no paid period, whatever PayPal
  says its next billing would be; a subscription PayPal does not know (a
  sandbox one after the switch to live) ends with nothing to refund instead
  of being retried and left to the operator; while an enterprise's plan has
  lapsed, the owner may still replace the credentials of its identity
  provider (new SAML metadata of the same issuer, a new OIDC client secret,
  the SAML signing key's rollover); and an operator storage alert repeats at
  most once a day for a space or enterprise, across restarts, naming a
  personal space by its id. Each PayPal subscription records the
  environment it was made in: once billing runs in live, one recorded as
  made in the sandbox that live PayPal does not know stops entitling and its
  coverage refund ends with nothing to refund; anything else PayPal does not
  know is left to the operator, once. The operator records the earlier
  subscriptions as sandbox ones once, before the switch (Upgrading to 0182). Two processes never settle one coverage refund at once.
  The promotion's grace is measured from when PayPal says the subscription
  activated.

- Storage is counted by repository: Free's 1 GiB for each repository is
  enforced, and Pro's storage stays shared by its space's repositories. Session reports and notes now count, in every account; what
  the server derives (the Git host's records, indexes, usage counters) does
  not. A repository that held more than 1 GiB when the limits began may hold
  up to 10 GiB for 7 days. One account creates at most 20 repositories an hour (429).
  Migration 0179 adds the accounts and measures nothing, so it takes under a
  second; the storage worker then measures every space and repository once
  in the background, one per short transaction, resuming after a restart,
  and logs `storage: first measurement done`. Until a space or repository is
  measured, no limit refuses its uploads; one whose measurement fails waits
  (up to six hours) while the others go on, and the operator is told after
  five failures. The runtime account settles a first measurement through
  two SECURITY DEFINER functions, as it may not mark an account measured. Run
  `schemas/db/runtime_rights/0179.sql` as the migration principal. See
  "Upgrading to 0179" in
  [docs/DATABASE_MIGRATIONS.md](docs/DATABASE_MIGRATIONS.md#upgrading-to-0179).

- An organization joins an enterprise by request and acceptance: an owner of
  one side asks, an owner of the other accepts or declines within seven days,
  and the side that asked may cancel; an owner of both joins at once. Only the
  enterprise's owners and admins remove an organization, which then has its
  own plan (Free without one). They see each organization's name, members,
  repositories and storage, and assign the enterprise's members to its
  organizations, never seeing their repositories or sessions; an owner of
  the enterprise may join any of its organizations as an owner or a member,
  as on GitHub, which is recorded. Migration 0180
  adds the requests; run `schemas/db/runtime_rights/0180.sql`.
- An organization on Pro that joins an enterprise on Enterprise is on
  Enterprise at once: its own plan ends there and then, and the share of its
  last payment for the days left is refunded through PayPal by the billing
  pass (a day begun counts as used; past PayPal's 180 days the operator is
  told to refund by hand). Removed from the enterprise, it is on Free.
  Migration 0182 adds `billing_subscriptions.ended_at` and
  `billing_coverage_refunds`; run `schemas/db/runtime_rights/0182.sql`. The
  refund policy and the cancellation terms say so.

- A repository transfer request shows what the repository holds, to both
  sides, and to the side that answers what its space holds against its
  limit, warning when accepting would pass it (refused with 402) or when the
  repository holds more than Free's 1 GiB. The side that asks still learns
  nothing of the destination.
- A renamed organization's old address opens it with the address bar
  showing its name now, as a repository's old address already did.

- A repository's old address can be taken over, as on GitHub (migration 0181,
  `cxt_release_repository_path`). Creating or renaming a repository to the
  old address of a repository that moved away answers `409
  repository_address_in_use`; the web warns and asks, and an owner of the
  namespace sends `take_over_address`. The old address then leads to the new repository; the
  moved repository keeps its content ID and everything it holds. Clones
  connected through the taken address are refused (`409 repo_address_taken`,
  naming the repository's address now to whoever may see it), and `cxt setup`
  with that address moves them there. A new repository whose address hashes
  to the moved repository's ID gets a content ID from the server.
- cxt keeps the content ID the server gives it: `cxt setup` on a repository
  that moved connects to its address now and keeps its ID in `.cxt/config`
  (`repo_ids`), and every request says the clone's address
  (`X-Cxt-Repo-Origin`). An earlier cxt keeps working with the address a
  repository was first connected at, until another repository takes it over;
  a repository only a newer cxt can connect answers `409
  client_update_required`. A connection the server refuses saves no remote.

### Changed

- An organization's owners and admins no longer add a person to the
  organization without that person's acceptance (user decision, 2026-12-06).
  `PATCH /organizations/{id}/members/{user}` now only changes the role of
  someone who is already a member; for anyone else it answers
  `409 invitation_required`. People join by accepting an invitation
  (`POST /organizations/{id}/invitations`), which they can also decline,
  the inviter can revoke, and which expires after 7 days, each written to
  the organization's audit as before. Existing members are unaffected. No
  migration.

- The conversation documents that only kept replaced reports name, and the
  chunks only they name, no longer count toward a repository's or a space's
  storage (user decision, 2026-12-06): keeping them is the server's safety
  net, not the user's choice. A document that a stored report also names
  still counts. Migration 0195 adds `storage_kept_blobs`, which the storage
  views and triggers leave out; the server fills it when a report replaces
  another and keeps it, empties it of what a stored report names again, and
  the replaced-report maintenance settles the reports kept before, 16
  sessions a minute. Run `schemas/db/runtime_rights/0195.sql` after
  `migrate --apply`.

- Codex's hooks act in a set-up repository only when it is listed in
  `~/.cxt/repositories.json` with the origin it is connected to. A repository
  set up by an earlier cxt is listed at its next Git hook of cxt or
  `cxt setup`; until then Codex's sessions there are uploaded only by Git
  hooks, and `cxt doctor` there reports `repository-not-listed` with the fix
  `cxt setup`.

- The operator alert for a space without a paid plan counts what its Free
  repositories hold together (each object once, from the repositories' own
  counts), leaving out a repository on Basic, which pays for its own
  10 GiB, a repository that holds nothing, a space with a plan the operator
  provisioned, and a space or Free repository not measured yet. Past 10 GiB
  it is still written at most once a day for each space, now as `billing:
  operator alert: space ... without a paid plan holds N bytes in its M Free
  repositories together`, since someone may be spreading what they store over
  many free repositories; it blocks nothing. Before, a Free space with one
  full Basic repository was told about, and the log did not say how many
  repositories held it. The pass reads the candidates' repositories in one
  grouped query (about 23 ms with 20 candidate spaces among 200,000
  repositories).

- The pricing page offers only what can be bought, compares the plans side by
  side, and answers the questions asked before paying. A paid plan's button is
  enabled only when `GET /billing/plans` lists the plan as available; until the
  server has answered it waits, and when billing is off or the request fails
  it says "Not available yet", and no launch offer is shown for it (Basic
  says so until its PayPal plans exist). The cards price a seat ("$6/seat/mo")
  and say that a seat is a person with write access, as the terms and
  `docs/PRICING.md` do. A comparison table lists price, what the plan is
  bought for, storage and Enterprise's features (those not built yet marked
  coming), and a section of questions answers adding seats, renewal,
  cancelling, refunds, the storage limit and payment, in the words of the
  refund policy and the terms. A visitor who is signed out chooses a plan,
  signs in, and lands on that plan's checkout in billing settings (the choice
  is kept in the tab for 30 minutes). The landing page links to the prices.
  The enquiry for a custom contract links to `VITE_BILLING_CONTACT_URL`, else,
  where the build publishes its own `/legal/terms`, to the operator's contact
  address shown in the footer.

- An organization is shown only to its members. To anyone else its page,
  `GET /api/v1/public/organizations/{slug}` and its profile address answer
  404, and in an enterprise the members of one organization do not see the
  others. Its public repositories stay readable at their own addresses.
- The hosted service's terms of service and refund policy (Korean and
  English) describe the plans on sale: Pro for a personal space or an
  organization by seat, and Enterprise; Basic is gone. The launch discount
  applies to a space's first subscription and once for each person who pays,
  and added Pro seats, like Enterprise bundles, are charged from the next
  payment.
- The first upload of a long session is faster: the conversation's parts are
  masked on every core (half of them in the background collector) while the
  reader converts the parts after them, and the
  next document is encoded, chunked and hashed while the server takes the one
  before, one document ahead at most. On a synthetic 119 MB transcript against
  a local server the upload took 7 s instead of 12.6 s.
- A session report that leaves out records the stored report held (fewer
  records, or a record that began or ended a range of the stored report now
  at an earlier position or replaced by another record, as after a tool began
  a session's file anew) no longer deletes at once the conversation documents
  only the stored report named. The report is still taken; the one it replaces is kept with
  its documents, readable by nobody but an operator, with no time limit by
  default. A manager of the repository can set a retention period, a whole
  number of days from 1 to 3650, in the repository's settings ("Keep replaced
  session reports"); the API's maintenance then deletes kept reports older
  than it at its next run, and a change is audited. Their bytes count toward
  the space's storage while they are kept. Removing the session deletes them
  at once. A
  replacement that drops nothing deletes what it no longer names, as before.

- `POST /api/v1/repositories/{id}/transfer-namespace`, which moved a
  repository at once and needed authority over both spaces, is removed; use
  the transfer request routes.
- The web app's words, in English and Korean, keep the creator (the name in a
  repository's address) apart from the owner role: where a text called the
  holder of an address its owner, it now says creator.
- `POST /api/v1/repositories/{id}/transfer` (repository settings' "Change the
  primary owner", formerly "Transfer ownership to a member") applies only to
  organization repositories, where it changes the primary owner and leaves
  the organization as the creator and the address as it is. For a personal
  repository it answers `409`: changing who it belongs to moves it to another
  address, which is a transfer request the destination accepts, and the
  settings no longer offer it there. The member list calls the primary owner
  of an organization repository "owner · primary"; "owner · creator" is
  only the user of a personal repository.

- An upload refused because its space's plan holds no more answers
  `402 storage_limit` instead of `409`, and an upload to a space that already
  holds its plan or more is refused before it is read. cxt 0.3.4 took a 409
  on a session report as that session refused for good; on a 402 it stops
  the run with the server's message, and a later run uploads the sessions
  once the space has room. What a space holds stays readable.
- A session is given the newest three summaries other sessions wrote along its
  branch at commits its folder has, the newest first, instead of the newest
  one. cxt asks the server for ten (`limit=10`, up from 5) to find them; a
  summary that says nothing takes no place, and Git is not asked about more
  summaries than it takes. The text stays at most 16 KiB for all of them: a
  short summary is given whole and the long ones share what it leaves.
- The Windows preview of `cxt` (`CXT_WINDOWS_PREVIEW=1`) compares folders as
  Windows does: `C:\repo`, `c:/repo`, `\\?\C:\repo` and names that differ
  only in case are one folder, so sessions Claude Code and Codex record are
  found in the repository Git names. It reads Codex's idle databases (the
  sqlite3 program refused their URI), finds a linked worktree's HEAD log,
  names itself in Git hook scripts with `/` so that Git for Windows' shell
  runs it, and refuses settings whose file names differ only in case. Linux
  and macOS are unchanged.

- The Windows preview of `cxt` (`CXT_WINDOWS_PREVIEW=1`) waits for the Git
  process that pushes by a handle of it found among the pre-push hook's
  ancestors (Git for Windows' sh passes no Windows process number), asks the
  update question in Windows terminals and Git Bash, runs the background
  update check from the system drive, reads Claude Code's managed settings
  at `C:\Program Files\ClaudeCode\managed-settings.json`, and rewrites
  cxt's hook scripts that a CRLF checkout broke. `cxt doctor` warns about a
  hooks folder inside the worktree, a repository in a OneDrive folder and a
  clone shared between Windows and WSL (also from the Linux build in WSL,
  for a clone under `/mnt/<drive>`), and names `winget install SQLite.SQLite`
  for Codex records that need sqlite3. macOS, and Linux outside WSL, are
  unchanged.

### Removed

- Data no server code reads any more (needs the owner's approval before it
  runs in production). Migration 0194 drops the v2 read index
  (`doc_read_indexes_v2`, `doc_read_events_v2`), the read index of documents
  indexed before 0066: the views `doc_read_index_current` and
  `doc_read_event_locations_current` read the v3 index alone; a held
  document only v2 covered stays readable, its index built in memory on each
  read until `cxtd index`, run once after the migration, stores it. The
  new `schemas/db/cleanup/cleanup_delete.sql` deletes, in batches that each
  commit and take the server's own locks, the memory and memory_chunk grants
  of the capture approach, the documents no stored or kept session report of
  their repository names, and the search rows no event uses, with the bodies
  only they held. It keeps a document uploaded in the last 24 hours (its
  report may be on its way), one a pending or recent job names, and every
  document of a repository without storage accounting; it only counts
  unless told to apply, and runs one step at a time.
  `schemas/db/cleanup/cleanup_measure.sql` measures all of it, read only, and
  `deploy/render-cleanup.yaml` runs both, and `cxtd index`, from inside the
  database's private network. The range tables, the legacy byte stages,
  chunks and bodies no repository holds are kept. See
  [Upgrading to 0194](docs/DATABASE_MIGRATIONS.md#upgrading-to-0194).
- `cxtd index` goes on past a document it cannot index, indexes the others,
  and names the ones it could not (the first 20) in its error; running it
  again tries only the documents still without an index.

### Fixed

- A clone that commits `.cxt/HEAD` or `.cxt/config` (in any letter case, or
  `.cxt` as a symbolic link) counts as not set up,
  and cxt sends neither `CXT_TOKEN` nor an upload token to the server such a
  committed `.cxt/config` names: before, `cxt push`, `cxt doctor`, the
  collector and the project's hook there sent `CXT_TOKEN` to it. Each command
  says so once with the fix, and `cxt setup` refuses to adopt the committed
  origin.

- A GitHub connection that does not complete now says why (production
  incident, 2026-12-06, when the GitHub App's private key was revoked and
  every connection read "Start again while signed in to the account that
  requested it").
  - The server sends the browser back with a reason. The reasons are:
    - the request is unknown, expired, used, or another account's;
    - cancelled on GitHub;
    - GitHub refused the one-time code;
    - GitHub refused the server's own App credentials;
    - GitHub is unreachable, 5xx or rate limited;
    - the installation is gone or suspended, or the GitHub account may not
      connect it;
    - the person may no longer manage the space;
    - the connection changed meanwhile.
  - The page says each reason in its own words, in English and Korean. For
    the App credentials and GitHub being down, it says the problem is on
    CXTHub's or GitHub's side and to try again later.
  - A failed installation setup now returns to the page too, instead of
    showing an API error.
  - Each failure is logged as one line, `github connect: step=… reason=…
    github_status=… user=…`. The line holds no code, state, token or
    installation secret.
  - A refused App JWT or OAuth client secret is logged as `operator alert:`,
    at most every 15 minutes. That happens at server start (`GET /app`), in
    the worker's periodic GitHub reads, and in a connection.

- `cxt push` and `cxt segments resend` exit with an error when they left a
  session because another cxt on this computer was uploading it, so that a
  script knows to run them again, and the push lists that session with its
  reason. A run that cannot take a session's lock says so once and goes on
  without the locks, instead of once for each session. On Windows the send
  counter beside a session's lock is replaced even while another cxt reads
  it.
- A `cxt push` and the automatic collector no longer undo each other's
  upload of a session. When the collector had read a session's records just
  before a push sent more of them, it could send its older report over the
  push's, or take the session as unchanged from its own memory and keep its
  older report as the copy under `.cxt/sessions`. Each run now holds the
  session's lock, shared by every worktree of the repository, while it
  compares, sends and keeps one session, and a run that finds the session's
  send counter moved since it read the records asks the server again and
  keeps the newer report. A push or resend that finds a session busy says so
  and waits at most three minutes for it; where the locks cannot be made it
  says so and uploads without them.
- An organization's page no longer logs a 404 in the browser console: the
  page asks for a person's token activity only once the name is known to be a
  person's. A member's organization page no longer waits for the list of
  every organization the member belongs to: `GET /public/namespaces/{slug}`
  now tells a signed-in caller their role in the organization
  (`viewer_role`), so the organization's own reads start at once, and the
  member list is read only on the tabs that show it. The policies tab reads
  the inherited policy once instead of twice.

- `cxt help` shows `cxt update auto` without a value, which says whether
  automatic updates are on, says that `cxt secrets --rotate` is for a push
  only, and names the placeholders of `cxt login`, `cxt secrets` and
  `cxt hook` as their own usage does. New tests fail when `cxt help` and the
  CLI reference show different commands or subcommands, or when a README shows
  a command or flag cxt refuses.

- A commit's summary says what was done in the segment of the session that
  ends at that commit. cxt wrote it from the whole conversation up to the
  commit, on the newest summary the coding tool had written when it compacted
  the conversation, so every commit after a compaction, days later and on
  another branch too, was summarized by that old text, with its key facts and
  open tasks, and not by its own work. A compaction summary (Claude Code's,
  flagged or opening with its usual line) and the context Codex keeps after a
  compaction are no longer read into a commit's summary, and a segment in
  which nothing was said has none. Summaries already stored keep their text
  until `cxt segments push` writes them again.

- Every repository now belongs to a space (migration 0177). Repositories made
  before spaces existed kept no space and were found by their address alone,
  so storage accounting, plan limits, the billing page and transfers skipped
  them. Each gets the personal space of the user its address names; the
  address keeps resolving, and its storage counts from the migration.

- Reconciling a space's storage took time in proportion to the square of its
  number of objects, because each object updated the space's account row in
  the same transaction: well over an hour for 0177 on production (58,464
  objects), and as long for a transfer of a large repository. Migration 0178
  replaces `cxt_storage_reconcile` with a version that writes each changed
  object by its key and updates the account row once, with the same objects,
  ledger rows and totals as before (24,000 objects: 62 s before, 1 s after;
  moving them to another space: 115 s before, 2 s after).

- A repository that changes space (a transfer) now writes one storage ledger
  row per space, naming the repository, the number of objects and the byte
  delta, instead of one row per object, and writes the objects with one
  statement each way (migration 0185). The first transfer on production
  (58,470 objects, 0.1 CPU) took about two minutes with 0178, wrote 58,471
  ledger rows to each space and held up uploads and cleanups of both spaces.
  Locally on 0.1 CPU the same move took 23 to 28 s before and 8 to 9 s
  after. Uploads, deletions and corrective reconciliations
  keep one row per object.

- The billing page lists a repository whose primary owner holds the owner
  role without a membership row (as a repository made before creators got
  one, or one whose address moved to another creator with its primary owner
  kept) among the repositories of other creators, and that owner may manage
  its plan, as every owner of a repository may.

- `cxt-admin publications --reopen` and `--refresh-usage` now write to a
  repository whose documents were published as manifest roots. They stopped
  at the first such repository, in identifier order, with `document identity
  upgrade required`, because the command did not declare the document
  identities the server's own workers declare; the repositories listed
  before it had already been reopened and refreshed. The audit now writes as
  the read of the Git hosting provider does. Running it again after a run
  that stopped is safe, and counts only the sessions it reopens itself.
  Listing without either switch was not affected.
- `cxt-admin publications` prints a summary by default, whose size has a
  bound whatever the data: per repository the sessions that hide records or
  events with their counts, the sub-sessions grouped by parent with a few
  examples, and the pushes per branch, each list largest first with the rest
  counted, then the totals. The whole listing, which for a repository with
  many sub-sessions runs to thousands of lines and was cut by the Render
  job's log, is printed only with `--detail` (`PUBLICATIONS_DETAIL=true`).
  The last line, on standard error, says the run finished and what it
  changed, so a log that was cut can be told from one that was not. The job
  of `deploy/render-publications.yaml` now prints the summary as text.

## [0.3.4] - 2026-12-01

### Added

- cxt sends how many tokens Claude Code used in each of your sessions, so that
  your profile can show your token activity day by day. For each answer of
  the model it counts the tokens the model wrote, read, wrote to the prompt
  cache and read from it, once per answer even when Claude Code repeated the
  answer over several records, and sends the counts after the session's
  report, summed in 15-minute slots of time. No text of the conversation goes
  with them. Others are shown only the counts of the parts of a session they
  can open, and you can hide your token activity from others in your account
  settings. Codex sessions send no token counts yet. A session that Claude
  Code resumed under a new identifier and that went on in another repository
  counts the answers it copied from the earlier session again.
- `cxt segments push --usage` (or `cxt push --usage`) sends only the token
  counts of your sessions that are already on the server: no report, no
  conversation and no summary is uploaded. Run it once after updating to fill
  the days before this version. The automatic upload sends counts only for
  the sessions it uploads, those recorded since it began in a repository.
- The upload never stops over token counts. When the server does not take
  them, as a server from before them does not, or answers with an error, the
  upload says so once, sends every report as before and counts no report as
  refused; the next run tries the counts again. Counts the server refuses as
  they are are listed as refused, and the automatic upload sends them again
  only once the session or its report changed. A session removed on the web
  since its report was sent does not hold back the counts of the others.
- The first automatic run after updating sends each Claude Code session's
  report once more, unchanged and without its conversation, so that the
  server names the report the counts belong to, and then the counts. It also
  reads every Claude Code session file once more, because the reader's cache
  now keeps the counts; the Codex cache is kept as it is.
- The server keeps the token usage of each session and adds it up into a
  person's token activity: the output tokens their sessions used per day of
  the viewer's own zone (`GET /api/v1/public/users/{username}/token-activity`).
  A cxt that counts usage sends it per session, in 15-minute slots, to
  `PUT /api/v1/repos/{repoID}/anchored-sessions/{provider}/{sessionID}/usage`,
  against the stored report it names. Only work the viewer can already open is
  counted: repositories the viewer may open, whole sessions for the profile
  user and the opened parts for everyone else. Archived sessions, and the
  sessions they spawned, are not counted, also when a manager of the
  repository archived them. One tool session uploaded to two repositories
  counts once. The amount per day is new information all the same, so the
  account setting `show_token_activity` (`PATCH /api/v1/me`) hides it from
  everyone but the person; it is shown by default.
- Migration 0172 adds the table `anchored_session_usage` and the column
  `users.show_token_activity`. It destroys nothing, but a server of the
  previous release does not start on a database with it, and this release
  does not start without it: apply it in a window, then run
  `schemas/db/runtime_rights/0172.sql` as the migration principal, before the
  API and MCP start. See "Upgrading to 0172" in
  [docs/DATABASE_MIGRATIONS.md](docs/DATABASE_MIGRATIONS.md#upgrading-to-0172).
- `cxt` builds for Windows, as a preview that no release publishes yet. A
  Windows build runs only `cxt version`, `cxt help` and `cxt doctor`, and
  the agent hooks (`cxt hook`) and the Git hooks that `cxt hooks install`
  adds end at once without doing anything, so that the hooks a Windows
  computer shares with macOS and Linux teammates neither fail nor collect
  sessions; `CXT_WINDOWS_PREVIEW=1` runs every command, unsupported. A
  Windows `cxt` does not replace itself, keeps no update state and reads no
  `/etc/cxt/update.json`. Nothing changes on macOS and Linux.
- `cxt-admin export-anchored-session --repo REPO --provider claude|codex
  --session ID --as NEW_ID --out DIR [--expect-revision N]
  [--expect-body-hash HASH] [--json]` recovers a session report that a later
  report replaced, and whose conversation the server deleted with the
  replacement, from a point-in-time copy of the database. It reads the stored
  report and each document of its conversation, reassembled from the stored
  chunks and checked against its hash, and writes them where cxt keeps what
  it sent for a session, under `DIR/.cxt/sessions/<tool>/NEW_ID/`.
  `cxt segments resend <tool> NEW_ID` then sends it to the server as a new
  session with the same report, commit links, spawn point and documents,
  beside the session the server holds. It writes nothing to the database: its
  connections are read-only by default, its reads run in one read-only
  transaction, and it neither checks nor migrates the schema, so it reads a
  copy of an earlier release. A missing or mismatched document or chunk
  writes nothing and is listed. It never writes into a folder that exists,
  and refuses a `NEW_ID` that the database holds a session under, of any
  account, or records as removed: the server would replace that session's
  report with the copy and delete the conversation it named. Its output
  names the uploader by username, as `cxt login` prints the account cxt is
  signed in as, since the server stores the copy as the session of the
  account that sends it. For an archived session it says that the copy is
  sent unarchived and prints the `cxt segments archive` command that archives
  it again. The commit summaries stored for the session are listed in its
  output, since resend writes its own. See "Recovering a replaced session
  report" in [docs/DATABASE_MIGRATIONS.md](docs/DATABASE_MIGRATIONS.md#recovering-a-replaced-session-report).

### Fixed

- A profile page (`/<username>`) opens sooner. It waited for the check of
  who is signed in (`GET /api/v1/me`) before it asked anything, then for two
  lookups of the name, as a person's and as an organization's, of which one
  always failed ("Failed to load resource: 404" in the browser's console for
  `/api/v1/public/organizations/<username>`), and only then asked for the
  token activity: three requests one after another, each a round trip of 350
  to 850 ms to the server from the United States. The page now asks for the
  name once, with `GET /api/v1/public/namespaces/{slug}`, and for the token
  activity at the same time, without waiting for `/me`; it is drawn as soon as
  the name is answered, the heatmap just after the rest, and its header fills
  in when `/me` answers. Your own page asks for your repositories and
  invitations as soon as `/me` says it is yours. On a local copy with 150 ms
  each way added to every request, a visitor saw the profile after 412 ms
  instead of 779 and the token activity after 484 ms instead of 1,125; your
  own repositories showed after 737 ms instead of 1,114. The token activity
  is still kept under the account `/me` names, so signing in or out never
  shows the answer given to the other. An organization's page, and a name
  nobody holds, still ask for token activity once, before the name is known
  to be no person's; that request's 404 still shows in the console, as the
  person lookup's 404 did before, and it is not asked again while the name
  is looked up. An organization's page showed after 408 ms instead of 752.
- `GET /api/v1/public/namespaces/{slug}` answers what a profile address
  names: the answer of `GET /api/v1/public/organizations/{slug}` for an
  organization with that name, else that of
  `GET /api/v1/public/users/{username}` for the person with that handle as
  they answer the same caller, with `kind` (`organization` or `user`) saying
  which; 404 when neither has the name. It tells no caller more than those
  two do, and both stay. A web of this version asks the two older reads when
  the server answers the new path with its router's plain 404, as a server
  from before it does, so either can be deployed first.
- The built web's files under `/assets/` are kept by browsers for a year
  (`Cache-Control: public, max-age=31536000, immutable`); their names change
  with their content. `index.html` is still checked on every visit, so a new
  deployment is seen at once. A returning visitor no longer asks again for
  the script and the style sheet.
- On Hold, in the Sessions tab, no longer counts your work that the team can
  already read. It counted every part after the last commit of each of your
  sessions and every commit of yours that GitHub does not hold, also what the
  server had already opened, such as the sub-sessions an agent spawned in a
  segment whose commit is pushed: on one computer whose agent spawned 319
  sub-sessions it counted 306 items, of which 10 waited for a push. The list
  now leaves out what is open and counts only what you can open: a commit by
  pushing it, a part after the last commit by committing it and pushing that
  commit, whatever branch it was worked on, or none, which the list says ("Not
  committed yet: commit and push to open"). A sub-session that opens with the
  place in its parent it was spawned at is shown under that place instead of
  on its own, whatever branch it passed through, unless any of it is open
  already or that place was set aside and it was not. A part whose last record
  is under an hour old is shown as still being worked on, and counts once that
  record is an hour old, also while the page stays open and reads nothing new:
  the page classes the list again then, at most once a minute. What was set
  aside for 14 days or more is folded into a
  section of its own, and what the server would
  open as a whole but has not stored as open is shown apart as the server's
  problem, its commits under "Committed" since they can be on GitHub. None of
  those count. The list has one card per root session, 20 at a time, with
  five commits and ten parts each before the rest are asked for. A part whose
  beginning is open says how many turns after it are not; a part the server
  would open the beginning of without having stored it says so and still
  counts for the turns after it; a commit
  whose segment the team reads the beginning of says it is open in part. A
  commit made in two of your sessions is listed with the one whose segment is
  not open. With a server from before this version the list counts as it did,
  folded by root session, under its earlier lead.
- The server tells you, in your own list of sessions
  (`GET /api/v1/repos/{repoID}/anchored-sessions`) and nowhere else, what of
  each session is open to the team, by the ranges that count (see Security): `open` and `open_part` on each commit's
  segment, `open` (`whole`, `partial` or `none`) and `open_by` on the part
  after the last commit, and `open` on where a sub-session was spawned.
  `opens_unstored` marks what the publication rule opens with what the server
  has read but no stored publication holds yet, such as a sub-session reported
  before its parent, which the server stores on its next read of GitHub: on a
  commit it is true, on the part it says whether the rule opens all of it
  (`whole`) or only more of its beginning (`partial`). `held_turns` and
  `held_from` say how many turns of the part the rule does not open, stored or
  not, and when the first of them began. The marks are worked out from what
  the list already reads; nothing new is stored, nothing opens that did not
  before, and another member is never sent them. No migration.
- The commit list of the Sessions tab no longer says "No session" for a
  commit a pull request was merged as, a squash commit on main among them,
  when the pull request's commits have sessions. The row counts those
  sessions, each once, and names the pull request they came through, such as
  "2 sessions via #604"; segments that end at the commit itself are shown
  first, their sessions are not counted again, and opening the commit shows
  what it showed before. On a line too narrow for all of it, such as on a
  phone, the number of sessions stays whole: the pull request's number, which
  the subject also shows, is cut first.
- The server's commit list sends `head`, the newest commit of the push each
  commit came with, as the API description already said. Without it the
  Sessions tab could never say of a commit without a session where it was
  pushed from ("pushed without cxt", "cxt failed"). A test now compares the
  fields the server sends for the commit list with the API description.
- The orphan conversation chunk cleanup on PostgreSQL now gets through
  repositories with more documents than one visit can read. To learn which
  chunks are live it fetched and decoded every stored document of the
  repository in one visit, and on the largest repository every 20-second visit
  ended in `chunk cleanup failed: repository ...: timeout: context deadline
  exceeded`, so that repository was never reported nor cleaned. A visit now
  keeps what it read and reads for about ten seconds; the next visits, one a
  minute, read on and log `chunk cleanup: repository ...: read N stored
  document(s), M left to read`. Orphans are listed only once every document
  has been read, against the documents as they are then: one stored, rewritten
  or deleted between visits counts as it is at the end. Later visits read only
  documents added or rewritten since. The check under the locks before a
  deletion or report still lists the documents again, now 1,024 documents per
  statement, and reads every one not in the exact version the orphans were
  listed against; it used to be one statement over all of them, which
  PostgreSQL could plan as a scan of the whole `blobs` table, under the
  five-second statement timeout. That check now gives up once it has held the
  repository lock for two seconds: the batch rolls back, the visit logs
  `chunk cleanup failed: repository ...: the check under the repository lock
  ran out of time ...`, and the repository is tried again on a later pass. The
  check takes about 0.75 seconds for 100,000 documents and 2.5 seconds for
  300,000, so a repository of more than roughly 250,000 documents is neither
  cleaned nor reported until a migration gives the check a cheaper way to find
  changed documents. On a synthetic repository of 24,800 documents (3 million
  chunk references in their manifests, 110 MB stored), the old code needed 61
  seconds to list orphans and failed every visit; the new code read it in
  five visits of about 10 seconds and one of 1.3 seconds, a visit after that
  takes 0.4 seconds, and the check under the locks 0.2 seconds per
  transaction. What is kept costs about 32 MB for that repository; up to about
  64 MiB is kept for repositories other than the one being visited. A restart
  forgets it, so the first visits after one read everything again. This change
  needs no migration.

- `cxt push` and the automatic upload no longer replace a session's report on
  the server with one that lacks records the server's report holds. A report
  replaces the session's report as a whole, so when a tool began a session's
  file anew, as Claude Code can when it compacts and continues a
  conversation, a push built from the file dropped every record from before
  that point from the server, even though the new report was longer. Before
  anything of a session is sent, its conversation or its report, cxt now
  compares the server's report with the records it read, by the identifier
  the tool gave each record (Claude Code's record `uuid`, Codex's turn and
  item), in the order of the session's files, copies of other sessions'
  records included: each range of the stored report must still be read with
  its first and last record and at least as many records between them, and
  an end, or a withheld record between the ends (see below), that is read but
  not kept is lacking whatever else is kept. A copy
  counts only when the session it now belongs to is stored in the same run:
  that session's upload, which comes first, ended stored or unchanged with its
  conversation, not held back, refused, kept, removed or stored without its
  conversation (as a session's first report can be); a record that its
  session took back from its report on the server counts too, also when that
  session comes later in the run; a
  session the automatic upload took as
  unchanged without asking counts only once the server confirms it still
  holds the report sent last, and is sent by the next run when it does not.
  The records of a session removed from the server are withheld whoever
  started first: those it owns, and those its last report kept under
  `.cxt/sessions` holds as far as it can be told (within its ranges in its own
  files; in other sessions' files the ends of its ranges, the ranges read
  whole, and, of a range read in part, the records within its time, or, with
  neither end read, those whose time is that of an event of the conversation
  kept with that report), so also after its file was begun anew or deleted.
  Every record its files hold is withheld only when that report is not known
  here (no copy, or a later comparison here found the server holding another
  report of it), so removing a resumed session or a fork takes nothing of the
  original's own records. A report names in its log line (`left_out`) the
  records between the ends of its ranges it leaves out, copies of other
  sessions' records and withheld ones, and they are not taken for records it
  holds while the server holds it. A
  withheld record goes into another session's report only when the report the
  server holds of that other session holds it already with its conversation
  (an end of one of its ranges, or a range of it whose two ends are read with
  exactly as many records between them, counted without what that report left
  out when this computer sent it, and over every record read otherwise), so
  removing a fork that took over the original's history
  neither drops that history from the server nor freezes the original, also
  in the runs after; otherwise the records a fork or a resumed session copied
  from a removed session are not sent under it, neither in its report nor in
  its conversation, also when it started first. A removed session uploaded
  only from another computer, whose file is not on this one either, cannot be
  looked for. A range with one end read keeps what lies
  from that end to the nearest end of the next or previous range, so the
  count is what was lost, not all but one of the range's records; a range
  whose end survives only in another session's file is not taken as held. A
  session that went on, the same records cut again by other linking rules or
  read through another cache, a session read from two files, added summaries
  and records that moved to another session sent with it all pass. A session
  that fails is `protected`: nothing of it is sent, the server keeps its
  report and its conversation, the output says on one line how many records
  and from when to when, and why where it is known (gone from the session's
  files; in a file of the session that worked in a worktree since removed,
  with `git worktree add <folder>` to bring them back, said only when no
  folder is there now; in a file of the session that no longer works in the
  repository, as one that began in the home folder; or now belonging to a
  session the run does not send, the server did not store, refused for a
  reason another upload meets again, or removed), the session's
  log gets a line with the same, `cxt segments doctor` reports it as
  `not-replaced` with the fix that loses nothing where there is one, and what
  the log says of a session the records wait on that the server did not take
  (that session's own `not-on-server` finding gives the server's refusal, and
  no push when another upload meets the same refusal), and the other sessions
  are uploaded as usual; it is no failure. A later run that
  finds the session as it last sent it, as once the worktree is back, says so
  in the log, and the doctor no longer reports it. Before a session is sent,
  cxt reads the server's report of it
  (`GET .../anchored-sessions/{provider}/{sessionID}`): a session the server
  holds no report of is sent as before, and a report another computer or
  clone uploaded since decides. A run that compares more than eight sessions,
  as a push of every session, reads one listing of the caller's reports
  (`GET .../anchored-sessions`) for the rest instead: a session it does not
  name has no report there, and the copy under `.cxt/sessions` stands for
  the server's report when its log says the server last took it and the
  listing still gives the hash the server answered for it. The automatic
  upload does not ask the server anything about a session it holds back again
  while the records it reads stay the same. The automatic upload never replaces
  such a report. `cxt push claude|codex <session> --drop-missing` replaces it
  for that one session, and says what it dropped. `cxt segments resend` reads
  the server's report first too, and does not send the copy over one that
  holds records the copy does not have, unless `--drop-missing` is given, nor
  a copy that holds records of another session removed from the server, unless
  the server holds that very copy.
- `cxt segments` and the automatic upload link a commit a session made
  quietly in another folder: `cd <worktree> && git commit -q` or
  `git -C <worktree> commit`, as workflow sub-agents commit. A Bash command of
  Claude Code is now placed where its own text took it: a `cd`, `pushd` or
  `git -C` to a folder the text names literally (also through a variable it
  set, `~` and `$HOME`), `cd -` and `popd` back to such a folder, and
  `$(git rev-parse --show-toplevel)`. A folder the text does not name is not
  guessed. The text also gives each `git commit` and `git merge` its subject:
  from `-m`, from a here-document or here-string on standard input, from
  `-m "$(cat <<'EOF' ... EOF)"`, from a message file the same text wrote with
  `cat > FILE <<'EOF'`, or Git's own "Merge branch 'topic'".
- A commit no HEAD log records, because the worktree it was made in has been
  removed since, is linked to the one session whose command ran `git commit`
  or `git merge` giving that commit's subject while it was created, in a
  folder no worktree holds now or one the text does not name. A command whose
  text does not give the message links no such commit: it cannot be told from
  one that made nothing while someone else committed. A command counts for no
  more commits of a subject than it makes, less the ones it printed or a HEAD
  log recorded, and a commit and its rebased copy count once. Commits in a
  repository the same text made with `git init` or `git clone` are left out.
- Among the commands running in a worktree when its HEAD log records a
  commit, a command that gives the commit's subject is linked alone, also when
  its text commits in a folder it does not name. A command recorded in a
  worktree but run elsewhere by its text, such as a sub-agent reading files in
  a scratch folder while another session committed, is no longer linked. A
  folder under `.claude/worktrees` of a checkout that holds no worktree now is
  a removed worktree, not part of the checkout. All these links are
  `same-folder-and-time`, so `cxt segments doctor` notes them as made by the
  weaker rule. Commits printed by number keep their link, and a rebased copy is
  still linked through its original. Each session file is read again once,
  because its cached read holds none of this.

### Security

- The server no longer opens the part of a session after its last commit when
  a branch it passed through is pushed. It opened that part, up to the turns
  that had begun, when the server's read saw a remote branch of the same name
  move: a push of another worktree or another member to that name opened work
  that was never pushed (a teammate's push or merge to `main` opened the
  uncommitted work of everyone on a local `main`), a push of one branch opened
  turns worked on another, a turn begun before the push opened whole with the
  records it wrote hours later, and the time of the push was the time of the
  server's read, so a late read, a read cut short or the first read after an
  outage opened turns begun after the push. The part now opens with its
  session when the session was spawned at an open point, and otherwise only
  once its work is committed and that commit is pushed, as a segment. Until a
  later release opens a turn by the commit that holds its work, the work after
  a root session's last commit stays closed even where it was pushed later.
- What a branch push opened before is kept as stored but no longer counts: no
  member other than its uploader, and no visitor, reads anything of it, in the
  list, the session, its conversation (content, events and fragments), a
  search, a commit's segments, its summaries, a read along a branch, the MCP
  tools or the token counts on a profile. Its uploader still reads all of it.
  A sub-session counts as opened with its parent only while the point of the
  parent it was spawned at is open by ranges that count, so one spawned where
  only a branch push opened, and what it spawned in turn, is closed too; one
  spawned in a segment whose commit is pushed stays open. A spawned range
  rests on the point of the parent it opened at, which the server now stores
  with it, so a later run that finds the sub-session spawned elsewhere, or
  cannot read its parent and sends no spawn point, takes nothing back; one
  stored before this version is kept, once, at the point it counted at when
  such a report replaces the one that named it, and one that did not count
  there, as where only a branch push opened, is not kept there. A report that
  names another parent closes what opened in the earlier one, and the token
  counts of the session and of what it spawned follow at once. A report that
  names its own session as its parent is refused, and nothing opens in a loop
  of parents. Nothing is deleted, no migration is needed, and the rule that
  decides what counts is one function, so keeping the ranges stored before a
  date is a small change if the owners decide so.
- A sub-session opens with its parent only when the same account reported
  both, as cxt does. Another member could report a session under the
  identifier of a sub-session's parent while the server held none, an
  identifier any reader of the sub-session sees, and so open all of the
  sub-session to every reader, its work never committed and its token counts
  included; that was so before this version too. A spawned range stored in a
  parent another account reported no longer counts, and `cxt-admin
  publications --by branch-push` lists such sub-sessions with the others.
- `cxt-admin publications --by branch-push [--repo REPO] [--json]` lists, per
  repository, the sessions a branch push opened (uploader, records and events,
  when, branch), what of them no range that counts covers any more, the
  sub-sessions spawned where only such a range opened, and the server's push
  records of those branches (when its read saw each, beside the pushed
  commit's committer time). It changes nothing. `--reopen` runs the
  publication rule once for each repository listed, which only adds what
  commits and spawn points open now, so a sub-session whose only stored range
  a branch push opened gets back the range its parent's pushed commit grants;
  `--refresh-usage` computes the open flags of the listed sessions' token
  counts again. Each option can also be given as a `PUBLICATIONS_` variable,
  as the one-off Render job of `deploy/render-publications.yaml` gives them,
  running the command from inside the database's private network as the
  account `cxthub-api` uses. Deploy the API, the MCP server and, in the
  bounded workers profile, `cxt-worker` in the same window, as each reads or
  writes publications: an API or a worker of the earlier release keeps
  opening parts by branch push, their token counts open, after the audit has
  run. Only then run it with `--reopen --refresh-usage`.

## [0.3.3] - 2026-11-30

### Fixed

- The automatic upload reads from the Codex databases only what changed since
  its last run: new threads, threads with new or updated items, and threads
  that newly belong to the repository. A worktree added or removed, as Claude
  desktop does for each session, reads no item again, and a run during which
  Codex wrote is remembered too: before, it was not, so while Codex was in use
  nearly every run read the whole history again. A thread is read again
  whole while no other thread has a row above its first one, as the thread
  Codex writes to has none until another thread writes, because Codex can
  write a thread back under the same row numbers with other content. A run
  writes to the cache only what changed, a few kilobytes, a new thread
  included, instead of the whole history; the whole history is written again
  once what was appended adds up to a quarter of its size, or once loading
  it would go through more rows than the history holds. On a synthetic
  history the size of the one measured (1,584 threads, 174,621 items,
  2.1 GB), a run after one new or updated item reads that one row, with the
  signals of its thread and of one other, and takes a quarter of a second,
  against about 40 seconds for a whole read there and two minutes on the
  computer it was measured on. The first run after this version, and the
  first after Codex migrates its database, read everything once. As a safety
  net, a whole read still happens once a day while Codex writes: the first
  run a day or more after the cache was last made of a whole read (its first
  read, or the one after a migration) reads everything again and makes the
  cache anew of it, unless no database file changed since, so that whatever
  reading only what changed may have missed is put right within a day. A
  read by a command that keeps no cache, such as `cxt segments push`, does
  not put it off. That run brings every row of the history into the cache:
  on the synthetic history it took 57 seconds and 500 MB of memory, against
  41 to 50 seconds and 180 MB for a read without the cache, and it also
  pushes the next automatic run back by up to ten minutes. One that fails is
  tried again an hour later at the earliest, and the runs in between read
  what changed. Whenever the cache cannot vouch for what it read, that run
  reads everything without it, as before, and what it read is used again
  until a database file or the repository's worktrees change: a history
  whose layout the cache cannot read, or that holds a thread identifier the
  sqlite3 program does not print as it is stored, is read whole only when it
  changed, as before this version.
- A Codex database that Codex keeps locked for a moment, as when it closes its
  last connection, is waited for instead of failing the read at once. A read
  that still finds it locked says that another program kept it locked,
  instead of asking for a newer cxt, and a run of the automatic upload reads
  the rest at the next run, instead of reading the whole history again.
- Neither Codex reader fails on a row of a thread that is not in Codex's
  thread list, such as items written before their thread: those rows belong
  to no session and are not read.
- Remove conversation chunks from PostgreSQL once no stored document or pending
  upload names them, such as the tail chunk of a capture replaced by a longer
  one. A background worker finds them and deletes them after a one-hour grace
  period, and storage usage drops with them; no migration is needed. It runs
  in `cxtd serve` with its own workers and in `cxt-worker` with the bounded
  workers profile, and deletes only with `CXT_CHUNK_CLEANUP=delete` there.
  The default, `report`, checks everything a deletion would, rolls back and
  logs per repository what it would remove, so storage and usage do not
  change; `off` does not start the worker, and any other value stops those
  processes at startup. Each logs its mode when the worker starts. Deploy with
  the default, read the `chunk cleanup report:` lines, then set `delete`;
  `off` stops it again with a restart, not a deploy.

### Changed

- The server, the web application and the deployment files (`backend/`,
  `frontend/`, `deploy/`) are now source-available instead of Apache-2.0:
  free for noncommercial use and for small businesses under the PolyForm
  Small Business or PolyForm Noncommercial license, with a commercial license
  for larger companies through sponsorship. The `cxt` CLI, integrations,
  schemas and documentation stay Apache-2.0. Releases up to and including
  0.3.2 remain Apache-2.0 as a whole. See [LICENSING.md](LICENSING.md).

## [0.3.2] - 2026-11-30

### Added

- cxt updates itself. The first time you run a cxt command in a terminal, and
  in `cxt setup` and the install script, it asks once: "Install cxt updates
  automatically? cxt checks once a day and installs signed releases. [Y/n]".
  The answer is kept in `~/.cxt/update-auto`. Until you answer, nothing is
  installed automatically. If you answer no, cxt warns that without the latest
  cxt session uploads can stop when the server changes, and warns again at
  most once a day while a newer release exists, also when another cxt held
  the update lock as you answered.
- With automatic updates on, the background collector checks GitHub Releases
  of `wnsdy95/cxthub` once a day, as the last step of a run. Where no
  collector runs (the automatic upload is off, no server is configured or no
  repository is set up), a command you run starts the check in the
  background, as it ends, once a check is due early: a yes to the question
  starts it at the end of the command where you gave it (after
  `cxt update auto on`, or a yes to the install script's question, at the
  end of the next command you run; when another cxt's check held the update
  lock as you answered, at the end of the next command after that check),
  and so do a server that answered that it
  needs a newer cxt (once the last check is an hour old), a check that could
  not be completed and is due again, and the rollback after crashes when it
  is due. The ordinary daily check is started by a command once none has run
  for two days. A check that cannot be completed is tried again hourly, every
  six hours after a day; when no check has completed for a week, also
  because the check crashed or was stopped, a notice and `cxt doctor` say
  since when. It installs the newest stable release only when the owner's
  signature of its release statement (`cxt-release.txt`) verifies with a key
  built into cxt, the
  statement names that version, its auto-after time has passed (a release
  waits a day after it is published unless the owner marks it urgent), the
  archive's and the program's sha256 match the statement, and the new program
  starts and runs its hooks in a scratch home folder. It replaces its own file
  with one rename, only while that file is still the program doing the update,
  runs it once more, and puts the previous file back if that fails. It never
  updates as root, in CI (unless `CXT_AUTO_UPDATE=on`), with
  `CXT_AUTO_UPDATE=off`, after you answered no (`CXT_AUTO_UPDATE=on` does not
  override that), when a root-owned `/etc/cxt/update.json` does not say
  `{"auto":"on"}`, or a file that root, a package manager or a version manager
  owns; a notice says so and gives the install command pinned to the release
  it verified. A newest release that is not signed by a cxt release key
  (signed by another key, or with no signed statement at all), or that does
  not pass cxt's checks, is never installed and never pointed at the install
  script: after a command you run, at most once a day, and in `cxt doctor`
  (`cxt-update-failing`), cxt says that it did not install it, with the
  fingerprint of the key that signed it or the check that failed, and to
  report it privately as SECURITY.md describes, also while automatic
  updates are off or nobody has answered yet. The cxthub server is never
  asked about versions or downloads. See "Automatic updates" in
  `docs/CLI.md`.
- The install script takes `CXT_SHA256`, the sha256 of the `cxt` program, and
  installs nothing else; cxt prints it with `CXT_VERSION` when it cannot
  replace its own file.
- `cxt update` installs the newest signed release now, without waiting for
  its auto-after time. `cxt update --check` shows what automatic updates
  found and changes nothing. `cxt update --undo` puts back the program the
  last install replaced, from `~/.cxt/update/previous/cxt`, and skips the
  version it replaced. `cxt update auto on|off` turns automatic updates on or
  off, and `cxt update auto ask` asks the question once in a terminal.
- When a version cxt installed panics twice within a week, in the background
  collector or in an agent hook, cxt puts the previous program back, skips
  that version and says so once. When that cannot be done, it says so and
  still installs a fixed release. With automatic updates off, however they
  are off (your answer, `CXT_AUTO_UPDATE=off`, CI or `/etc/cxt/update.json`),
  it changes nothing by itself and says once that `cxt update --undo` puts
  the previous program back.
- After a command you run, cxt prints at most one line about updating on
  standard error: that it updated itself, that it put the previous program
  back, or, at most once a day while a newer release exists, why it did not
  install it. Hooks, `cxt version`, help, `cxt update` and `--json` never
  print one.
- `cxt doctor` reports `cxt-update-available`, `cxt-update-failing` (also
  when no check has completed for a week, and when cxt cannot write `~/.cxt`
  or `~/.cxt/update`, as on a full disk, or cannot lock files there, as on
  an NFS home folder without its lock manager, where it does not ask and
  commands start no check, and `cxt update` names `update.lock` and why it
  cannot be locked rather than saying that another cxt is updating),
  `cxt-update-sandboxed` (something to know: only this process cannot write
  `~/.cxt`, as in a coding agent's sandbox, while cxt saved its update state
  in the last two days),
  `cxt-update-switch` (`/etc/cxt/update.json` is ignored or
  counts as off without saying `{"auto":"off"}`), `cxt-several-binaries` (the
  running cxt, the collector's last run and the Git hook scripts use
  different cxt files) and `cxt-rosetta`.
- An Intel cxt running under Rosetta installs the Apple silicon build at its
  next update.
- A build made with `go install ...@vX.Y.Z` is never replaced; `cxt update`
  and a daily notice say when the Go module proxy has a newer version.

### Changed

- `cxt hook` always exits 0, also for arguments it does not know and for a
  panic, and prints one line on standard error. Claude Code reads exit status
  2 from a prompt hook as "block this prompt" and from a Stop hook as "do not
  stop", which a failure of cxt must never cause. A panic is noted in
  `~/.cxt/update/crashes`.
- The background collector recovers from a panic in a run, notes it, and
  still runs its update step, so that a fixed release can replace a version
  that crashes.
- Requests to the server carry `User-Agent: cxt/<version> (<os>; <arch>)` and
  `X-Cxt-Version`. The server ignores both for now.
- The version a `go install` build reports to the server with its collector
  runs is its module version, as `cxt version` prints it, instead of `dev`.
- Each collector run records the version and the file of the cxt that made it.
  The first run of a newer release after a failed run of an older one does not
  wait out the ten-minute pause after a failure.
- Releases stay drafts until the owner has rebuilt them from the tag on the
  owner's own computer, found the binaries byte-identical, and signed the
  release statement; release builds are reproducible.
- `cxt segments doctor` names in one finding, `converted-on-server`, the
  sessions whose reports the server changed only by converting their
  manifest-root conversation documents (`cxt-admin convert-root-docs`), where
  it gave a `server-differs` problem with its own command for each. It is
  something to know, not a problem: the conversations are the same, and only
  the copies under `.cxt/sessions` and their logs are out of date. Its command
  is one `cxt segments push`. A session counts as converted when its copy
  names k manifest-root documents and the server's revision is the one last
  answered to this computer plus k; one uploaded again since stays
  `server-differs`.
- `cxt segments doctor` counts more than ten `server-differs` sessions in one
  finding with the command `cxt segments push`, as it does for
  `not-on-server`. In `--json`, a finding that counts sessions names each of
  them in `sessions`.
- `cxt segments log --json` gives `root_parts`, the number of documents a
  report copy names in the manifest-root format, when there are any.

### Fixed

- The programs cxt starts in the background (the collector a hook wakes, the
  wait for a push to end, and the update check) no longer keep open a
  descriptor that the program which started cxt handed it without
  close-on-exec, such as a shell's `3>&1` or a tool runner's extra pipe, so
  whoever waits for that pipe's end no longer waits for them.
- `cxt segments resend` sends a copy whose report names manifest-root
  documents, which it refused with "is not the document its report names". A
  document of such a copy whose manifest hash is exactly the one its report
  names is sent in the format the server reads, the report names the
  document that was sent, as the server's conversion did, and the copy and its
  log are kept as an upload keeps them. A copy that is another document is
  still refused, before the report is sent. When the rewritten copy cannot be
  written, the command says why and fails, and the copy stays the one it was,
  which `cxt segments resend` sends again the same way; a run cancelled while
  the summaries are written still keeps the copy and the log of the report
  the server took.
- A copy under `.cxt/sessions` that cannot be written whole, as on a full
  disk, is no longer left with a report that names documents it does not
  hold, beside documents nothing names, and no log line. Every upload writes
  the documents before the report that names them and removes the files of
  documents the report no longer names only after it, so such a copy stays
  the one kept before. The run is logged all the same, with what the server
  answered and, in the new `copy_reason`, why the copy is not what was sent;
  `cxt segments log` shows it.
- The automatic upload no longer reads every Codex thread again at each run
  when one thread keeps its history in an older rollout file, or holds an
  item or an identifier cxt cannot read. What the databases hold is
  remembered until a database changes, and what cannot be read is still
  reported. On a computer with a large Codex history a run took about two
  minutes, which also pushed the next automatic run back by ten.
- The Codex read cache keeps one entry per clone. Adding or removing a
  worktree reads the history again into the same entry, instead of leaving a
  new copy of it (about 35 MB on a large history) behind each time.

### Upgrade notes

- Install this release by hand once on every computer with the install
  script; from then on cxt updates itself. A build made with `go install` is
  never replaced: it only says when a newer version is out, and
  `go install github.com/wnsdy95/cxthub-cli/cmd/cxt@latest` updates it. cxt
  trusts the two release keys whose fingerprints SECURITY.md lists ("Release
  keys").

## [0.3.1] - 2026-11-30

### Added

- `cxt-admin convert-root-docs` converts the conversation documents an earlier
  CLI stored in the manifest-root format, which the server no longer reads,
  into the format it reads, from the chunks the server already holds, and
  points every session report that named one at the new document. It only
  reports what it would do unless given `--apply`. See "Converting the earlier
  conversation documents" in `deploy/RENDER.md`.
- This repository's "Mirror release tag" workflow
  (`.github/workflows/release-tag.yml`) gives the CLI repository the same
  `vX.Y.Z` tag after the Release workflow of a release tag succeeds, so
  `go install github.com/wnsdy95/cxthub-cli/cmd/cxt@latest` installs the
  release and pkg.go.dev shows it. It runs only while the repository variables
  `REPOSITORY_SYNC_ENABLED` and `CLI_RELEASE_TAGS_ENABLED` are `true`, and it
  mirrors only a signed annotated tag of the owner, for the next version, on
  the `main` commit the CLI repository exports. Push each such tag on its own,
  never with `git push --tags`, as `docs/RELEASING.md` says. v0.2.0 and
  v0.3.0, made before signing was required, can be back-filled by a manual
  run. Before setting `CLI_RELEASE_TAGS_ENABLED`, do the owner steps under
  "CLI version tags" in `docs/REPOSITORY_DISTRIBUTION.md`, among them moving
  `REPOSITORY_SYNC_APP_PRIVATE_KEY` into the `repository-sync` environment,
  limited to `main`, and deleting the repository secret of that name. Each
  export is also announced to the Go module proxy.
- `cxt version` prints the module version of a binary built with `go install`.

### Changed

- The package comment of the cxt command, which pkg.go.dev shows, and the
  command list of the CLI repository's README are generated from the table
  `cxt help` prints, and tests fail when either is out of date. Package
  comments say what each package does today. `cxt help <command>` and
  `cxt <command> -h` print the command's usage, its lines of that table and
  the name of the section of the CLI reference (`docs/CLI.md`) that describes
  it. For a session command such as `cxt push -h`, the table lines are the
  command's own, not the whole group's, under the usage line of all the
  session commands.
- cxt sends every conversation in the one format the server reads, each of its
  parts as a whole document and never as a manifest-root document, also in a
  clone where `cxt config capture.identity cxt-manifest-sha256-v1` was set. In
  such a clone the first automatic upload after the upgrade reads again the
  conversation of each session it uploads by itself, those recorded since
  automatic reading began in the clone; the server already holds what it
  converted, so nothing new is sent and those reports are unchanged. It does
  not read the sessions recorded before then, which were uploaded on request:
  their copies under `.cxt/sessions` keep naming the root documents, and
  `cxt segments doctor` reports each as `server-differs` (later versions name
  them all in one `converted-on-server` finding). One `cxt segments push`, not
  one per session, brings them in line. A clone without that setting reads nothing
  again.
- `cxt config capture.identity cxt-manifest-sha256-v1` is refused. The setting
  only clears an earlier preference: `cxt config capture.identity legacy`, which
  works offline. Reading it says when such a preference is still stored and that
  cxt ignores it. `cxt remote set-endpoint` and `cxt setup` moving a clone's
  origin clear the preference instead of asking the server to confirm it.
- The server refuses a new or changed session report that names a
  manifest-root conversation document (409 `unsupported_document_identity`),
  unless it publishes that format.
- A report naming a conversation document the repository does not hold is
  refused (422 `content_not_held`); cxt then forgets the parts it had sealed
  for that session and uploads its whole conversation again on the next run.
- `cxt push --json` gives a session the server kept (see Fixed) the state
  `kept`, and counts such sessions in `kept` (when not zero).
  `content_not_uploaded` now counts only the reports that went up without
  their conversation, not the refused or kept ones. `cxt log` says of such an
  upload "report not replaced".
- Search keeps at most the first 256 KiB of an event's text and leaves out NUL
  characters, so one very large message cannot exhaust a small database's
  memory.
- The web fixes what a review of every screen found (122 of 138 problems
  fixed, 14 in part). For the conversation page,
  `GET /api/v1/repos/{repoID}/anchored-sessions/{provider}/{sessionID}/events`
  gives a deferred tool call or result that is small enough for the server to
  read the optional field `head` (its argument or first line), and with it
  `provider_tool_name` on a call and `is_error` on a result. A conversation hit
  of the session search, also through MCP `session_search`, is dated by when
  its message was recorded, or else by the end of its segment, instead of by
  the end of the session.

### Fixed

- A report that comes without the conversation no longer replaces a stored
  report that has one, which emptied that session's conversation on the
  server: the server answers 409 `conversation_kept`, and cxt shows the session
  as kept and reads it again on its next run.
- A manifest-root document job refused because the server does not publish
  that format is rejected at once instead of being retried.
- The install script's closing hint names
  `cxt setup https://cxthub.io/<owner>/<repository>` instead of cxthub.com.

### Upgrade notes

- Deploy the API and MCP service first, then the web. If the database holds
  manifest-root conversation documents, run `cxt-admin convert-root-docs`
  (below), first without `--apply`, then with it; until then those
  conversations cannot be opened, searched or read through MCP. Then release
  the CLI.
- This release has no migration and needs no new runtime rights. The database
  stays at 0171, with the 171-migration catalog and process admission
  protocol 7 of 0.3.0, so `migrate --apply` has nothing to apply and the
  rights job need not run again. As for every release, "Bounded process
  control compatibility" in `docs/DATABASE_MIGRATIONS.md` asks that the old
  release's API, MCP and worker be stopped before the new ones start.
- Automatic deploys of `cxthub-api` and `cxthub-mcp` stay off:
  `deploy/render-repositories.yaml` sets `autoDeployTrigger: "off"`, and each
  release is deployed by hand. Step 7 of "Upgrading a 0170 database to 0171"
  in 0.3.0's `deploy/RENDER.md` said to turn them back on. If you did, turn
  them off again, so that this release is deployed in the order above, after
  the old release is stopped.
- `cxt-admin convert-root-docs` is for the PostgreSQL store only. It runs as
  the account the API uses (its `CXT_POSTGRES_DSN`), not the operator's
  migration account, while the services keep running. On Render use
  `deploy/render-convert-root-docs.yaml`; elsewhere use the image of
  `deploy/convert-root-docs.Dockerfile`, because the migration image's
  entrypoint is `cxt-admin migrate`. Follow "Converting the earlier
  conversation documents" in `deploy/RENDER.md`. After the report-only run,
  convert one document (`CONVERT_ONLY`), then three (`CONVERT_LIMIT=3`), and
  open their sessions on the web before converting the rest. Apply only with
  2 GB or more of free disk; the job stops once the database reaches
  `CONVERT_MAX_DB_BYTES`, 18 GB by default. Set `CONVERT_APPLY=false` again
  after every apply run, as the job keeps a yearly schedule; at the end,
  remove its `CXT_POSTGRES_DSN` and delete the job.
- A cxt of v0.3.0 or earlier, in a clone where
  `cxt config capture.identity cxt-manifest-sha256-v1` was set, cannot upload
  new or grown sessions to a server that does not publish that format (the
  default) until it is upgraded or `cxt config capture.identity legacy` is
  run in that clone. That command works offline, and the server's 409 refusal
  names it. Such a cxt stops its run at the first conversation it would
  upload, with "unsupported document identity". A changed report that names
  one of its earlier root documents is refused: with 422 `content_not_held`
  once the document was converted, or with 409 `unsupported_document_identity`
  before that. After either fix, the first automatic run reads again the
  conversation of each session it uploads by itself; the server already holds
  what it converted, so nothing new is sent and those reports are unchanged.
  Sessions recorded before automatic reading began in the clone are not read
  again by it; one `cxt segments push` brings their copies in line.
- Until a computer runs this cxt, a cxt of v0.3.0 or earlier lists a session
  the server kept (409 `conversation_kept`) among the refused sessions, which
  it says "are not on the server", and `cxt push` exits with "N of M session
  reports were refused". Nothing is lost: the server keeps the earlier report
  and its conversation, and the next run that can upload the conversation
  sends both. This cxt lists such a session as kept and does not fail.

## [0.3.0] - 2026-11-29

### Added

- The graph of the Sessions tab joins a pull request merged by squash or
  rebase to the newest commit of its branch with a dotted line, so it shows
  when a branch went into main. A merge commit keeps its solid line.
- A session's conversation shows what its agents said to each other apart from
  the tool work. Asking a sub-agent, starting a workflow, messages between
  agents, waits and reports are rows of their own, with what was asked and what
  came back, and a link to the sub-session. A report that arrived only as a task
  notification is shown as the report, with its status. On a sub-session page
  the parent's request, a workflow's relayed request of the person, and the
  report or result sent back are labelled as such. A started workflow is named
  by its script's name and description.
- cxt uploads the messages Claude Code queued while the agent was working: what
  the person typed mid-turn, sub-agents' reports and background notifications.
  They join the record that follows them, so no part, segment or published range
  moves. The words of another Claude session are never uploaded: such a message
  is kept as one line that names the session.
- A sub-session names the parent's tool call that started it (`spawn.call_id`),
  also for the sub-agents of a workflow, and the web links that call to it. A
  session whose records sit in two project folders is read as one session.
- Search hits say whether an agent, the coding tool or a compaction summary said
  the text (`agent`, `notice`, `summary`).

### Changed

- A session's conversation opens with only what was said: the user's prompts
  and the agent's answers. The work before an answer (tool calls, their
  results, reasoning) opens from the button above it. The view can also show
  only the prompts, each opening its turn, or every event.
- Text the coding tool wrote into the conversation (task notifications, hook
  feedback, reminders, interrupts, worker restarts, skill bodies) is no longer
  taken for the person's words. cxt reads Claude Code's own marks on each
  record and stores such text as a notice; the web folds it, labelled by its
  summary, and it starts no turn. Older documents are read with the same rules
  from their text. A message of the person's that holds only an attachment is
  one quiet row in its turn, not an empty prompt.
- The branch summary given to a new session is another session's record of
  work, not its plans. Its opening and closing directives, reminder blocks, the
  other session's request, user messages, current work, next step, tasks and
  recent requests, the tool's notices and home folder paths are left out; key
  facts its text already says are not repeated; over the budget, whole sections
  are dropped rather than the text cut. The server gives the same text to every
  CLI and to the MCP summary tools. The header says which history was walked and,
  for a commit of a squash-merged pull request, which pull request.
- A folder on a branch GitHub does not hold is given the newest summary in the
  history its own commits come from, not the default branch's newest one; the
  walk starts from the newest of the folder's commits the server holds, also for
  a branch GitHub does hold. Summaries carry `at`, `pull` and `base`.
- Calls between agents (Agent, Task, SendMessage, SubagentHandback,
  StructuredOutput, Workflow and Codex collab calls) come in full on a session's
  events page, so their prompt and report show without one read each.
- A session list leaves out, and logs, a stored report the server cannot
  accept, instead of failing the whole repository.

### Removed

- The server reads GitHub only through the GitHub App: a repository that no
  installation was told to read is not read, also where its owner has no
  connection. The operator token `CXT_GITHUB_TOKEN` is no longer read; a server
  without a GitHub App reads public repositories without a credential.
- The repository webhook `/api/v1/hooks/github` (`CXT_GITHUB_WEBHOOK_SECRET`,
  `scripts/github-webhook.sh`, `make webhook-check` and `make webhook-apply`)
  is removed: GitHub tells the server through the App's webhook. Delete such a
  webhook from the GitHub repository's settings.
- The account setting "Context for new sessions", which no longer changed
  anything: `GET /api/v1/me` no longer returns `load_mode`, and
  `PATCH /api/v1/me` ignores it.
- `PATCH /api/v1/repos/{repoID}/about` no longer changes the default branch or
  branch protection: `default_branch` and `protect_default` are accepted and
  ignored. `GET /api/v1/repos/{repoID}` no longer returns `context_protocol` or
  `protect_default`. The OpenAPI contract no longer lists `catalog_version`,
  `catalog_merkle_version`, `branch_pull_version`, `initial_anchor_available`
  or the `initial_branch` query, which the server did not set or read.
  `POST /push/negotiate` no longer returns `snapshot_wants`, and the result of
  `POST /push/objects` no longer has `StoredSnapshots` or `DedupedSnapshots`.
- The CLI no longer reads `CXT_NAME`, `CXT_EMAIL` and `CXT_TEAM`, no longer
  runs Git five times on every command to fill them, and no longer sends
  `X-Cxt-Identity`, which the server never read. The server no longer allows
  that header in CORS.
- `cxt fork` no longer writes `.cxt/session-ledger.json`; an existing one can
  be deleted.
- The `--json` failure codes `index_changed`, `code_position_mismatch`,
  `provider_capability_unknown`, `context_budget_exceeded`, `empty_index` and
  `delivery_failed`, and exit status 6, which no command produced since 0.2.0.
- The CLI module has no third-party dependency any more: the zstd codec and
  the token counter it no longer used are gone.
- `schemas/manifest.schema.json`, `schemas/personal-work.schema.json` and
  `schemas/testdata/`; the cxthub-cli export no longer carries
  `schemas/testdata/`.

### Fixed

- Repository settings say that the notification webhook is called when the
  team secrets change and when someone joins through an invitation link, not on
  push or branch creation. The texts on storage, MCP consent and archiving say
  what they do now; an archived repository also refuses downloading the team
  settings and secrets.

### Upgrade notes

- Deploy the API and MCP service, then the web, then release the CLI. After a
  CLI that sends `spawn.call_id` has uploaded, do not roll the API back, or
  downgrade a self-hosted server, below this release: an earlier build re-hashes
  such a report without the field and fails the whole session list. See
  "Rolling back below the release that accepts spawn.call_id" in
  `deploy/RENDER.md`.
- After the CLI upgrade, the first automatic run rebuilds and re-uploads the
  conversation of every session it uploads, once. The documents it replaces are
  deleted, but their chunks still count toward the workspace's storage use: on
  the file store run `cxtd repack` afterwards; the PostgreSQL store has no such
  step yet.
- Migration 0171 drops the 34 tables of the capture approach that 0169 had to
  leave (captures, their refs, history and settings objects, the Git evidence
  and pull request tables, the journals and wakes triggers kept for them, and
  the legacy normalization checkpoints) and cannot be undone from the database.
  Take a backup first. The previous release does not start on the migrated
  database and this release does not start without it: stop the API, MCP and
  worker, apply with this release's operator image (`migrate --apply`), then
  start this release. Workspace storage usage drops by the size of the settings
  objects of captures. See "Upgrading to 0171" in
  `docs/DATABASE_MIGRATIONS.md`.
- Terraform no longer has the input `github_webhook_secret_id` or the outputs
  `github_webhook_secret` and `github_webhook_url`: remove the input from a
  tfvars file that sets it. Terraform never managed the secret
  `cxt-github-webhook-secret`; delete it from Secret Manager after the apply.
- `scripts/dogfood-daemon.sh restart` drops a `CXT_GITHUB_TOKEN` that an
  earlier version stored in the LaunchAgent; revoke that token at GitHub.
- On a server with a GitHub App, a repository that no installation was told
  to read is not read until a maintainer connects it; connecting it starts
  its first read.

## [0.2.0] - 2026-11-28

Sessions are no longer captured by hooks at the moment something happens.
`cxt` reads what the coding agents and Git already record, uploads it, and the
server reads the Git host. The capture approach this replaces is removed. See
the upgrade notes before deploying.

### Added

- Sessions read from the records of Claude Code and Codex and linked to the
  commits they made: `cxt segments`, with `push`, `log`, `doctor`, `fork`,
  `remove`, `allow`, `archive`, `unarchive`, `refresh` and `resend`, each also
  a top-level command. A collector uploads them without being asked; hooks
  only wake it.
- A Sessions tab: sessions by commit, branch and worktree, their conversation,
  a summary at each commit, search, notes, archive, comparison of two commits
  and fork from a commit.
- The server reads branches, commits and pull requests from GitHub when it is
  told of a push and otherwise every six hours. A session opens, part by part,
  to whoever may view the repository as what it explains is pushed.
- A repository says whether it is connected to GitHub through the GitHub App:
  in the Sessions tab, in `cxt setup` and in `cxt doctor`.
- A long session's conversation is kept in several documents, so a session
  that goes on converts and sends only what was added.
- `cxt-admin repo-address` moves a stored repository, in the database, to the
  address its workspace is reached at now. `cxt setup` with that address then
  moves the origin of a clone that reaches the server through a transport
  endpoint.
- The tool server reads sessions through tools of their own.
- A copy of what was uploaded for each session, kept under `.cxt/sessions`.
- PostgreSQL migrations 0161 to 0168 and 0170 for sessions, branch name
  lifetimes, notes, what the Git host holds, what is open to readers,
  summaries, archive, removal and collector reports.
- Additive PostgreSQL migration 0093 for verified conversation range indexes;
  existing archives and document identities remain unchanged.

### Changed

- `cxt push`, `cxt log`, `cxt fork` and `cxt doctor` now mean the session
  commands.
- Agent and Git hooks capture nothing; they wake the collector.
- A repository opens on the Sessions tab.
- The Git remote cxt follows need not be named `origin`; `cxt setup` chooses
  it.
- The server's document worker is woken when a document is stored, so an
  upload no longer waits up to a second for it.

### Removed

- Capturing: `save`, `add`, `commit`, `restore`, `status`, `diff`,
  `checkout`, `pull`, `stash` and the other capture commands, and the
  wrappers `cxt claude` and `cxt codex`.
- The Context and On Hold tabs with the commit graph of captures, the
  document reader, the memory panel and PR promotions; in settings, the
  default branch, its protection and history protection; on profiles, the
  contribution calendar and the activity list.
- The routes and tool-server tools that took or served captures.
- The tables of the capture approach that nothing depends on (migration 0169).

### Fixed

- Read conversation pages from verified range indexes, load tool details on
  demand, and share bounded resources across reads, uploads and workers.
- Keep global Codex and Claude lifecycle hooks inert in Git repositories that
  have not run `cxt init` or `cxt setup`.
- Preserve and quarantine directory-only `.cxt` residue from older hooks while
  automatically registering `.cxt/` and `.cxtsecrets` in Git ignore files.
- `cxt setup` says whether automatic upload is on in the repository, which it
  is by default, and how to turn it off or on. Sessions that ended before it
  began go with `cxt push`.
- The server logs the cause of every error it answers with "internal server
  error", with the method, path and `X-Request-ID` of the request. Before, an
  operator could not see why a request failed.

### Upgrade notes

- Sessions recorded before the collector first ran on a computer are uploaded
  only by `cxt push`. Run it once on every computer whose sessions should be
  on the server.
- Migration 0169 drops data and cannot be undone from the database. Take a
  backup first. A server of an earlier version does not start on a migrated
  database.
- Migrations 0161 to 0170 create 17 tables that the database accounts of the
  API, MCP and worker may not use until they are given rights on them. After
  `migrate --apply`, run `schemas/db/runtime_rights/0161_0170.sql` as the
  migration account; see "Rights on the tables of this release" in
  `docs/DATABASE_MIGRATIONS.md`. Without it the Sessions tab and every upload
  answer "internal server error".
- Update the CLI and the web before the server: an earlier CLI or web page
  fails against a server without the capture routes.
- With a GitHub App configured on the server, `cxt setup` ends as not complete
  for a repository whose owner has not connected it.

## [0.1.1] - 2026-07-29

### Changed

- Expanded the installation guide and CLI reference with release, update,
  removal, CI, restore-mode, synchronization, and configuration workflows.

### Fixed

- Return a normal empty result when optional team settings or shared secrets
  have not been configured.
- Capture current Codex rollouts that contain tool-search control records or
  object-form function arguments.
- Rebind restored Claude Code and Codex sessions to the destination working
  tree so relocated clones remain discoverable by live capture.
- Keep the symbolic context `HEAD` aligned with branch checkouts while leaving
  tag and direct-snapshot restores detached.
- Preserve the latest user request and valid tool-call structure when a large
  restored session must be reduced to the seed context budget.

## [0.1.0] - 2026-07-26

### Added

- Initial public alpha of the `cxt` CLI, `cxtd` server, and web application.
- Git-integrated capture, branch, restore, stash, push, and pull workflows.
- Claude Code and Codex capture, materialization, and cross-provider support.
- Content-addressed snapshots, chunked document transport, reflog, and
  integrity checks.
- Filesystem and PostgreSQL server stores.
- Workspace access control, pending-session review, shared settings, and
  end-to-end encrypted secret-mask distribution.

[Unreleased]: https://github.com/wnsdy95/cxthub/compare/v0.7.0...HEAD
[0.7.0]: https://github.com/wnsdy95/cxthub/compare/v0.6.1...v0.7.0
[0.6.1]: https://github.com/wnsdy95/cxthub/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/wnsdy95/cxthub/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/wnsdy95/cxthub/compare/v0.4.1...v0.5.0
[0.4.1]: https://github.com/wnsdy95/cxthub/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/wnsdy95/cxthub/compare/v0.3.5...v0.4.0
[0.3.5]: https://github.com/wnsdy95/cxthub/compare/v0.3.4...v0.3.5
[0.3.4]: https://github.com/wnsdy95/cxthub/compare/v0.3.3...v0.3.4
[0.3.3]: https://github.com/wnsdy95/cxthub/compare/v0.3.2...v0.3.3
[0.3.2]: https://github.com/wnsdy95/cxthub/compare/v0.3.1...v0.3.2
[0.3.1]: https://github.com/wnsdy95/cxthub/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/wnsdy95/cxthub/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/wnsdy95/cxthub/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/wnsdy95/cxthub/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/wnsdy95/cxthub/releases/tag/v0.1.0
