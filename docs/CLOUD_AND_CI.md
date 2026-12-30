# Cloud and CI

A cloud agent's container (Claude Code on the web, Codex cloud) or a CI job
cannot finish `cxt login`: nobody is there to approve it in a browser. Such
a computer uploads its sessions with an **upload token** instead.

## What an upload token can and cannot do

It can:

- upload the sessions cxt records there, as you, to repositories where your
  role lets you upload. Your role is checked on every request, so a token
  stops working in a repository you leave or where your role drops below
  member;
- look up a repository by its address, so that `cxt setup <address>` works.

It cannot:

- read sessions or documents. It reads back only your own session reports,
  which the uploader compares with what it is about to send;
- change settings or secrets, manage members, billing or notes, archive or
  remove sessions, create or register repositories, or use MCP or OAuth;
- make, list or revoke upload tokens.

Every other request with it is refused with `401 upload_token_not_allowed`.
It travels in its own header, `Cxt-Upload-Token`, never in `Authorization`; a
token sent as a bearer is refused. On a computer where cxt is signed in (a
device login or `CXT_TOKEN`), the login is used and the upload token is not
sent. If a request carries both, the login decides and the token is ignored.

## Making and revoking a token

Make a token while signed in to the web: **Account settings → Upload
tokens**. Give it a name, for example `Claude cloud: cxthub`, and choose
**Make token**. The token (`cxt_up_` and 64 hexadecimal characters) is shown
once; copy it then. The server keeps only its hash and its last eight
characters.

The list shows each live token's name, when it was made, when it was last used
and the name of the computer that used it (written down at most once a
minute).

To revoke a token, choose **Revoke** next to it. The next request with it is
refused (`401 upload_token_invalid`). Remove it from the environment's
network secrets or the CI secret store too.

## Limits and audit

- An account has at most **20** live tokens (`409 upload_token_limit`);
  revoke one to make room.
- An account makes at most **10** tokens an hour (`429`).
- Making and revoking a token are written to your account's audit as
  `upload_token.created` and `upload_token.revoked`, with the token's ID.
- Captured sessions mask anything that looks like an upload token
  (`«redacted:cxthub-upload-token»`), as they mask other known secrets.

## Before the first upload: one signed-in `cxt setup`

An upload token does not register a new clone of a repository. Run
`cxt setup <address>` for the repository once on a computer where you are
signed in (the usual setup). After that, any number of cloud containers and CI
jobs can upload to it with a token.

## Claude Code on the web

The token stays out of the container: the environment's proxy adds it to
requests on the way out.

1. Make an upload token.
2. In the cloud environment's settings, add a **network secret**:
   - host: the host of your repository's address, `cxthub.io` for
     `https://cxthub.io/<owner>/<repository>` (cxt sends uploads to
     `https://<host>/api/v1`);
   - header: `Cxt-Upload-Token`, with no prefix;
   - value: the token.
3. Add one line to the environment's setup script. The settings page shows it
   ready to copy, with your repository filled in:

   ```sh
   curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh && cd <folder> && cxt setup https://cxthub.io/<owner>/<repository>
   ```

   `<folder>` is the repository's checkout, beside the others where the
   script starts.

New sessions in the environment then upload.

CXTHub names a session by its title in the app, for example "Main work
session", once the session has asked for its own title with the `get_session`
tool; cxt says so to each session when it begins. A session begun before cxt
said so can be asked to call it once. Of the answer only the title is uploaded.
A title changed in the app later is read when the session asks again. A name
typed with `/rename` needs no such call. Without either the session is named by
the subject of its newest commit.

How it works: in a Claude Code cloud container (`CLAUDE_CODE_REMOTE` is set),
a cxt with no login and no `CXT_UPLOAD_TOKEN` sends `Cxt-Upload-Token` with a
fixed placeholder. The proxy puts the real token in its place. Without the
network secret, the placeholder reaches the server and is refused
(`upload_token_invalid`). cxt then says once that no upload token is set for
the environment and how to add one. It says so again only after a token has
worked in between, and `cxt doctor` shows it every time.

## CI and other clouds

Put the token in the platform's secret store as `CXT_UPLOAD_TOKEN`, install
cxt, and run `cxt setup <address>` in the checkout:

```sh
export CXT_UPLOAD_TOKEN=...   # from the secret store
cxt setup https://cxthub.io/<owner>/<repository>
```

With no login, cxt sends `CXT_UPLOAD_TOKEN` with its uploads, and only with
them. It sends it only to an HTTPS server, or to plain HTTP on the same
computer (`localhost` or a loopback address); never to plain HTTP elsewhere.
`cxt setup` does not start a browser login when an upload token or `CXT_TOKEN`
is set.

With `CXT_TOKEN`, `cxt setup` also asks the server whether it reads the
repository on GitHub. When it does not, setup names the page to pair it on and
still ends with exit status 0; after a login it ends with 1. It does not pull
the team's default settings, which would change files in the checkout.

## Which identity uploads use

`cxt doctor` starts with one line:

- `Uploads as: signed in` — a device login or `CXT_TOKEN`;
- `Uploads as: upload token (CXT_UPLOAD_TOKEN)`;
- `Uploads as: cloud upload token` — the environment's network secret;
- `Uploads as: nobody` — none of these.

Below it, it shows the last refusal of the token since it last worked, if any.

## When the header does not reach the server

The server answers a request with no credential at all with
`401 unauthenticated`, and an unknown or revoked upload token with
`401 upload_token_invalid`. So when cxt sent the header and got
`unauthenticated`, something between the computer and the server (a proxy or
a rewrite) dropped it. cxt and `cxt doctor` then say the token did not reach
the server; they do not say it is wrong.

## Checking a deploy

After a deploy, check that the `Cxt-Upload-Token` header passes the web
host's `/api` rewrite to the API. Send a made-up token to an upload route of
a repository:

```sh
curl -s -X PUT https://cxthub.io/api/v1/repos/<repo-id>/collector \
  -H 'Content-Type: application/json' -H 'Cxt-Upload-Token: cxt_up_bogus' -d '{"pushes":[]}'
```

- `upload_token_invalid` in the answer: the header arrived.
- `unauthenticated`: the header was dropped on the way; upload tokens do not
  work through this host until it passes.

The same request without the header answers `unauthenticated`.
