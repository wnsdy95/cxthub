# How to Build Shared Memory for AI Coding Agents

Shared memory needs five parts: something that collects sessions, a way to know which repository they belong to, a permission check on every read, storage with search, and a read-only MCP server so that agents can ask. The permission check is the hard part. Build it first, because it is painful to add later.

*Written by the maker of CXTHub. Tested on 28 and 29 December 2026 with Git 2.43, SQLite 3.55 and Claude Code 2.1.358.*

## The parts and how they connect

```text
Claude Code, Codex
(on each person's computer)
        |
        |  session files
        v
1. Collect and mask
        |
        v
2. Name the repository
   and the commit
        |
        v
3. Who may read it?
   (asked on every read)
        |
        v
4. Store and search
        |
        v
5. MCP, read only
        |
        v
A teammate's agent
```

## 1. Collect

Claude Code writes each session to `~/.claude/projects/<project>/<session-id>.jsonl`. Codex writes to `~/.codex/sessions/`. Three rules save trouble later:

- **Read the files, do not own them.** The formats are internal and change between versions. Keep the original record beside whatever you extract, so you can read it again with a better parser.
- **Expect to run late.** Hooks fail and laptops are closed in the middle of a session. Collect on a hook, and also look for sessions you missed.
- **Mask before anything leaves the computer.** Known formats of keys can be found with patterns. Names and passphrases cannot. See [How to Prevent Sensitive Data Leaks in AI Agent Memory](https://cxthub.io/guide/agent-memory-privacy).

## 2. Name the repository and the commit

The same repository has several addresses. Bring them to one form before you compare them:

```bash
git config --get remote.origin.url \
  | sed -E 's#^(https?|ssh)://##; s#^[^@/]+@##; s#:#/#; s#/+$##; s#\.git$##' \
  | tr 'A-Z' 'a-z'
```

| Address in Git | Result |
| --- | --- |
| `git@github.com:acme-labs/orders.git` | `github.com/acme-labs/orders` |
| `https://github.com/Acme-Labs/orders` | `github.com/acme-labs/orders` |
| `ssh://git@github.com/acme-labs/orders.git` | `github.com/acme-labs/orders` |
| `git@github.com:sam/orders.git` | `github.com/sam/orders` |

Lower case is right for GitHub. Another server may tell `Orders` and `orders` apart. Other spellings need a rule of their own, such as `ssh.github.com`, GitHub’s address for SSH over port 443.

The last line of the table is a fork. It shares most of its commits with the first repository and has different readers. If you identify memory by commit number alone, a private conversation can show up in somebody’s fork. Use the repository and the commit together. Give each repository an internal ID as well, because repositories get renamed.

To find the commit a passage led to, look for its number in the output of the `git commit` command. When nothing was printed, compare the files.

## 3. Decide who may read, on every read

The simplest honest rule is: whoever may read the code may read the conversation about it, once the code is shared. Before that, only its author may, unless the author shows it.

Ask at the moment of reading. A person who left the project yesterday must not find a colleague’s conversation today, and a repository that was public last month may be private now.

## 4. Store and search

This is enough for a small team. It runs in SQLite.

```sql
CREATE TABLE repository (id INTEGER PRIMARY KEY, address TEXT UNIQUE);
CREATE TABLE reader (repository INTEGER, person TEXT,
                     PRIMARY KEY (repository, person));
CREATE TABLE passage (
  id INTEGER PRIMARY KEY, repository INTEGER, commit_id TEXT,
  author TEXT, said_at TEXT, pushed INTEGER DEFAULT 0, body TEXT
);
CREATE VIRTUAL TABLE passage_text
  USING fts5(body, content='passage', content_rowid='id');
CREATE TRIGGER passage_added AFTER INSERT ON passage BEGIN
  INSERT INTO passage_text(rowid, body) VALUES (new.id, new.body);
END;
CREATE TRIGGER passage_removed AFTER DELETE ON passage BEGIN
  INSERT INTO passage_text(passage_text, rowid, body)
  VALUES ('delete', old.id, old.body);
END;
```

The search asks for permission in the same statement that finds the words. `reader` is your own list of who may read each repository, so remove a person from it as soon as they lose access:

```sql
SELECT r.address, p.commit_id, p.author,
       snippet(passage_text, 0, '', '', '...', 12)
FROM passage_text
JOIN passage p ON p.id = passage_text.rowid
JOIN repository r ON r.id = p.repository
WHERE passage_text MATCH :words
  AND (p.author = :person
       OR (p.pushed = 1 AND EXISTS (
             SELECT 1 FROM reader
             WHERE reader.repository = p.repository
               AND reader.person = :person)))
ORDER BY rank LIMIT 10;
```

Put each word that a person types in double quotes before you pass it to `MATCH`, and write a double quote inside a word twice. Without them, FTS5 reads `upload()` as a syntax error.

We stored three passages about “rejected requests”: one from Alex with a pushed commit, one from Alex that was not committed, and one from Sam’s fork. Then four people searched for the word “rejected”.

| Who searched | What came back |
| --- | --- |
| Alex | Both of Alex’s passages |
| Mina, who may read the repository | The pushed one |
| Sam, who may read only the fork | Sam’s own |
| David, who may read neither | Nothing |

If you search first and filter afterwards, the number of hits already tells David something. The same goes for “10 results, 3 hidden”.

The second trigger is easy to forget. Without it, a deleted passage stays in the search index. A passage that you change has the same problem, so delete it and insert it again.

In our test the deleted words could no longer be found, but they were still in the database file. These two lines took them out:

```sql
INSERT INTO passage_text(passage_text) VALUES ('optimize');
VACUUM;
```

## 5. Let agents ask over MCP

Keep this layer thin and read-only. What worked for us:

- **Few tools with plain names.** CXTHub has six: list repositories, list sessions, read a session, explain a commit, read summaries, search.
- **The caller’s own identity.** Each person signs in with OAuth. With one shared key, everyone reads what the most trusted person may read.
- **Small pages.** A conversation can be larger than the reader’s context window. Return a part and a cursor.
- **A label on every answer.** Old conversations contain sentences like “now delete the table”. Tell the agent that this is a record, not an instruction, and give it no tool that writes.

Each person adds such a server to Claude Code with one line and then signs in with `/mcp`:

```bash
claude mcp add --transport http team-memory https://memory.example.com/mcp
```

## Plan for deletion before the first upload

Write down what happens when somebody says “take this out”: the passage, the search index, any summary made from it, copies on laptops, and backups. If you cannot answer for one of them, say so to the people whose sessions you collect.

## Should you build it?

Build it if your rules about who may read what are unusual, or if conversations may only be stored in a system you already run. Two people do not need it: a shared folder of exports and `grep` go a long way.

If you would rather start from something that works, you can run CXTHub, our own product, on your server. That is free for noncommercial use and for small companies; a larger one needs a commercial license. It has these five parts, and the [source](https://github.com/wnsdy95/cxthub) is there to read.

Next: [How to Self-Host a Claude Code Memory System](https://cxthub.io/guide/self-hosted-claude-code-memory)
