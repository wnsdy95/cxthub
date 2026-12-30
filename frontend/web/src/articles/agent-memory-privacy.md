# How to Prevent Sensitive Data Leaks in AI Agent Memory

Keep secrets away from the agent in the first place. Everything it reads or prints ends up in the session file, and from there in any tool that stores or shares sessions. Masking helps with keys that have a known format. It does not recognize a customer’s name or a password in a sentence, so test your tool with made-up data before you connect a real project.

*Written by the maker of CXTHub. Tested on 28 and 29 December 2026 with Claude Code 2.1.358, cxt 0.7.0, Entire CLI 0.14.1 and SpecStory CLI 2.17.1. All secrets below were made up.*

## What gets collected

A Claude Code session file holds your requests, the answers, the content of files that were read, and the output of commands. It is plain text in `~/.claude/projects/` and is kept for 30 days by default. Sessions from the Code tab of the desktop app are kept without a limit. A tool that shares sessions starts from this file.

The usual leak is not a person who types a password. It is a command that prints one: a settings file, a log, a test that shows its environment.

## Step 1: keep secrets out of the session

Deny the agent access to files that hold them. In `.claude/settings.json`:

```json
{
  "permissions": {
    "deny": ["Read(./.env)", "Read(./.env.*)", "Read(./secrets/**)"]
  }
}
```

We tried this with a made-up password in `.env`:

| What the agent was asked to do | Result |
| --- | --- |
| Open `.env` | Refused |
| Run `cat .env` | Refused |
| Run a script that reads `.env` and prints it | The password was printed and is in the session |

The rule stops the direct way and not the indirect one. So also give the agent test credentials instead of real ones, and do not let programs print their settings.

## Step 2: know what masking catches

We printed files with random made-up values in Claude Code sessions and looked at what each tool stored. Every tool saw each kind of value at least three times, and the result was the same each time.

| Value | cxt, default | cxt, asking about suspected secrets | Entire CLI, default | SpecStory CLI, default |
| --- | --- | --- | --- | --- |
| GitHub token, password in a database address | Masked | Masked | Masked | Masked |
| AWS access key ID | Masked | Masked | Masked | Masked only next to its secret key |
| AWS secret access key after its name | Masked | Masked until you answer | Masked | Kept |
| `DB_PASSWORD=...` in a command’s output | Masked | Masked until you answer | Masked | Masked |
| `api_key: "..."` in a settings file | Masked | Masked until you answer | Masked | Masked |
| A random string of 40 characters without a name | Kept | Masked until you answer | Masked | Kept |
| A random string of 24 characters without a name | Kept | Kept | Kept | Kept |
| A passphrase in a normal sentence | Kept | Kept | Kept | Kept |
| A customer’s name, e-mail address and phone number | Kept | Kept | Kept | Kept |
| The address of an internal server | Kept | Kept | Kept | Kept |

At its default setting, cxt before 0.7.0 kept the values in rows three to five. The update does not change what such a version uploaded. Run `cxt push` in each clone, and the conversations whose records are still on that computer are uploaded again, masked by the new rules. Replace a real key anyway: pieces of the earlier upload stay on the server until whoever runs it clears them away. Long random strings without a name still get through, so turn the questions on if your sessions can hold keys.

The last three rows are the important ones. No tool can know that “maple river lantern” is a passphrase or that a name belongs to a customer. E-mail addresses and phone numbers are easier to recognize. Entire CLI has a setting for them, off by default. With it on, it masked both in our test and left the name.

To get the second column, run this in each clone that is [connected to CXTHub](https://cxthub.io/guide/setup). The setting is not shared with your team:

```bash
cxt secrets suspected --count
cxt config secrets.suspected ask
```

The first command counts what the setting would ask you about in this repository’s sessions, including values that are masked by their name already. It shows no values and uploads nothing. The second makes `cxt` ask you about such values from then on. It also masks long random strings until you answer, except those that are also in a file committed to Git. It does not go back over what was uploaded before. For that there is `cxt secrets suspected --scan-uploaded`.

Values you know can be listed in `.cxtsecrets` in the top folder of the clone, one per line. They are masked in the conversations, summaries and commit subjects that this clone uploads, also when they are in a committed file. Keep `.cxtsecrets` out of Git, because it holds the real values.

## Step 3: know who can read it, and when

| Tool | Where conversations go | Who can read them |
| --- | --- | --- |
| Claude Code alone | Your computer | Anyone with access to your account on it |
| SpecStory CLI | A folder in the project; cloud if you sign in | Anyone who gets the folder, for example through Git |
| Entire CLI | Your Git remote, when you push | Anyone who can fetch the repository |
| CXTHub | A server, while you work | You, and whoever runs the server. In a private repository also your teammates, if you turn that on. After a push, everyone who may view the repository there can read the pushed parts |

With each of them, the company that runs the model receives the conversation too.

**A public repository means public conversations.** With Entire, everyone who can fetch the repository can read what was pushed. On CXTHub the setting of the repository there decides: it normally starts as private, and once it is public, visitors can read what belongs to pushed commits. That includes questions you would not have asked in public. Decide this with the team before you connect a public project, not after.

A push cannot be undone quietly. Somebody may have read or copied the text in the meantime.

## Step 4: know what deleting does

- **Claude Code:** `claude purge <folder>` deletes a project’s sessions and its auto memory on this computer. Images you pasted and temporary files can stay for a while. Try it with `--dry-run` first.
- **SpecStory:** delete the file. If it was committed, it is still in the Git history. If you signed in, there is a copy in SpecStory’s cloud too.
- **Entire:** `entire checkpoint delete <id>` deletes a checkpoint in your repository and on its remotes. Later checkpoints of the same session hold the earlier conversation too, so delete those as well. Clones that fetched them keep them.
- **CXTHub:** `cxt remove claude <session id> --yes` takes the session away from all readers and refuses it if it is uploaded again. The stored pieces stay on the server, where no reader can open them, until whoever runs it clears them away. The files on your computer stay too.
- **Backups** keep their copy until they expire, whatever the tool.

**If a real key was in a shared session, replace the key.** Do that before you delete anything.

## Before you connect a real project

1. Files with secrets are denied to the agent, and it works with test credentials.
2. We put made-up secrets in a session and looked at what the tool stored.
3. We know whether the repository is public, on GitHub and in the tool, and what follows from that.
4. We know who runs the server and can read what is on it.
5. Everyone whose sessions are collected knows it and agreed.
6. We know how to stop the automatic upload. For CXTHub, in each clone: `cxt config segments.auto off`. If you turn it on again, the sessions from the time in between are uploaded too.
7. We know how to take a session back, and tried it once.
8. We have decided how long sessions are kept.
9. Somebody is responsible for replacing a key when one leaks.
10. Projects with customer or health data are left out until somebody who is allowed to decide has decided.

This list is practical advice and not legal advice.

**Test it on an empty repository.** Put five made-up secrets in a file, let the agent print it, and search for them in everything your tool stored. Use random values and do not commit the file: `cxt` leaves out words such as `example` and strings that are already in Git.

Next: [How to Self-Host a Claude Code Memory System](https://cxthub.io/guide/self-hosted-claude-code-memory)
