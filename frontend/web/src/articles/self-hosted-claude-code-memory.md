# How to Self-Host a Claude Code Memory System

You can run CXTHub’s server on your own machine and keep the archive of your coding-agent conversations there. The company that runs the model still receives each conversation. A local trial needs Go, Node.js and Git and takes a few commands. A server for a team needs more: PostgreSQL, sign-in, HTTPS and backups. Do the trial first, then decide.

*Written by the maker of CXTHub. Tested on 28 and 29 December 2026 with cxt 0.6.1 and the server’s source of 29 December, on Linux.*

## Before you start

- **You need** Git 2.28 or later, Go 1.26.12 or later, Node.js 22 or later, and `make`.
- **Check the license.** The `cxt` client is under Apache-2.0. The server and the web application are source-available: free for noncommercial use and for companies with fewer than 100 people and less than $1 million in yearly revenue (in 2019 dollars). A larger company needs a [commercial license](https://github.com/wnsdy95/cxthub/blob/main/LICENSING.md).
- **Know what it stores.** The server holds conversations: requests, answers, commands and their output. Whoever runs it can read all of them.

## Local trial

**1. Build it.** This took about a minute on our machine.

```bash
git clone https://github.com/wnsdy95/cxthub.git
cd cxthub
make build
(cd frontend/web && npm ci)
```

**2. Start the server and the web application,** each in its own terminal:

```bash
CXT_PUBLIC_URL=http://localhost:5173 bin/cxtd serve --addr 127.0.0.1:8907 --data ./cxt-data
```

```bash
make dev-web
```

`CXT_PUBLIC_URL` makes the sign-in link that `cxt` prints point to the web application. Without it the link leads to a page that does not exist.

**3. Create a repository in the browser.** Open `http://localhost:5173`, sign in with any e-mail address and a name, and choose **Create a repository**. The address of its page is the one you need next; the `<owner>` in it comes from your e-mail address, not from the name you typed. Do this before the next step, or `cxt setup` answers `not found`.

**4. Connect a Git repository.** [Install the client](https://cxthub.io/guide/setup), then:

```bash
cd your-repository
cxt setup http://localhost:5173/<owner>/<repository>
cxt doctor
```

`cxt setup` signs you in as well: it shows a code and a link. Approve the code in the browser, and the setup continues. Then run a Claude Code session, commit, and look at the repository’s page.

## Limits of the trial

- **There is no real sign-in.** Anyone who can open the page can enter as anyone. Keep it on `127.0.0.1`; the server refuses to listen on other addresses in this mode unless you insist.
- **There is no MCP server.** The MCP service needs PostgreSQL, also on one computer.
- **A push opens sessions to other people only for commits on GitHub.com.** The server asks GitHub what was pushed. In our trial with a plain Git remote, the author saw three sessions and a second member saw none. In a private repository, the author can show teammates what is not pushed yet; it was off in this trial.

## What a team server needs

| Part | What to prepare |
| --- | --- |
| Server build | `cxtd` and `cxt-mcp` built with `-tags postgres`; the images in `deploy/` are |
| Database | PostgreSQL with the schema applied by `cxt-admin migrate --apply` |
| Sign-in | A Firebase project and `CXT_AUTH=firebase` |
| Address | HTTPS in front of the server, and `CXT_PUBLIC_URL` set to the HTTPS address of the web application |
| Web application | Its own hosting |
| Private repositories | A GitHub App; without one the server reads public repositories only |
| Operations | Backups, rate limits, secret management, monitoring |

The [deployment guide](https://github.com/wnsdy95/cxthub/blob/main/deploy/README.md) has the templates, and [SECURITY.md](https://github.com/wnsdy95/cxthub/blob/main/SECURITY.md) lists what the operator is responsible for. Data from the local trial is not carried over. In a clone you used for the trial, run `cxt remote remove origin` and delete the `cxt` entry in `.mcp.json`. Then run `cxt setup` with the new address, and upload again with `cxt push`.

## Backup and deletion

**Backup.** The conversations are in PostgreSQL, so a database backup covers them. Try to restore one before you invite people. Keep in mind that a restored backup brings back sessions somebody has removed since.

**Deletion.** `cxt remove claude <session id> --yes` takes a session away from every reader at once and refuses it if it is uploaded again. The stored pieces are erased separately:

- on the local file store, with `bin/cxtd repack --data ./cxt-data`. It leaves pieces from the last ten minutes alone, so do not run it at once;
- on PostgreSQL, by a background cleanup that is set to report only. Read its report for a few hours, then set `CXT_CHUNK_CLEANUP=delete` and restart the server.

Copies on each person’s computer stay where they are: Claude Code’s own files, and what `cxt` keeps under `.cxt/sessions`.

## Host it yourself or use cxthub.io?

Self-hosting pays off when a rule says that no further company may store your conversations, and somebody already looks after a PostgreSQL database. If neither is true, the hosted service gives you the same product without the upkeep, and public repositories are free there.

If you want no server at all, compare [Entire CLI Alternative: Git-Native Context Sharing](https://cxthub.io/guide/entire-cli-alternative). Entire keeps transcripts in your Git remote.

**Start with the trial.** Connect one test repository, make two commits, and remove the session again. Then you know what the server does before you plan the rest.

Next: [How to Build Shared Memory for AI Coding Agents](https://cxthub.io/guide/build-shared-agent-memory)
