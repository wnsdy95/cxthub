import { said, type GuideStory, type GuideText } from '../../guide';

export const story: GuideStory = {
  limit: 'Limit sign-in attempts: after 5 wrong passwords in 15 minutes, answer 429. Count by network address, not by account. Otherwise anybody can lock somebody else out.',
  limitPlan: 'I’ll count wrong passwords by network address, so that nobody can lock another person’s account.',
  limitTest: 'Now a test for the case you described: one address is stopped, another person can still sign in.',
  limitDone: 'Sign-in is limited now: after 5 wrong passwords in 15 minutes, an address gets 429. Attempts count by network address, not by account, so nobody can lock somebody else out.\n\nStill to do: the message people see when they are stopped.',
  commit: 'Commit this.',
  wait: 'Write the message people see when they are stopped. Say how long they have to wait, because support gets asked.',
  waitDone: 'People who are stopped now read: “Too many attempts. Try again in 15 minutes.”',
  conflict: 'Both sides changed signIn. Look up in CXTHub what sam wanted there, then solve the conflict so that both hold.',
  conflictPlan: 'sam wanted the message to say how long to wait, because support gets asked. That does not touch your change: the address in lower case comes first, then sam’s message.',
  conflictDone: 'Both hold now, and the tests pass: capital letters do not matter, and people who are stopped read how long to wait.',
  office: 'A whole office is locked out of the shop. Search CXTHub for “network address”: why do we count that way, and what can we change?',
  officeDone: 'It was decided on purpose. alex asked for it with the first version (commit 3f2a9c1): counted by account, anybody could lock somebody else out.\n\nNobody talked about offices, where many people share one address. So keep the address, and count the pair of address and account: one person’s wrong passwords then stop only that person, from that address.\n\nI would write this reason into the commit. Shall I?',
  committed: 'Committed. Still to do: the message people see when they are stopped.',
  why1: 'I’ll look for the commit that made the limit, and for the conversation behind it.',
  why2: 'The limit counts by network address on purpose (commit 3f2a9c1). alex asked for that: if it counted by account, anybody could lock somebody else out by typing wrong passwords for them.\n\nThe numbers are 5 wrong passwords in 15 minutes, then 429. The message for people who are stopped was left to do.\n\nI would keep the address and change only the numbers. Shall I?',
  catchup: 'Read the CXTHub summaries along this branch and bring me up to date in five sentences.',
  reading: 'I’ll read the newest summaries along main.',
  uptodate: 'alex limited sign-in: after 5 wrong passwords in 15 minutes, an address gets 429 (commit 3f2a9c1). It counts by network address and not by account, so that nobody can lock somebody else out. A test covers both: the address is stopped, another person can still sign in. The message for people who are stopped is still to do. Nothing else changed on main since the shop was started.',
  look: 'I’ll read the session behind sam’s commit first.',
  officeLook: 'I’ll search the sessions for it.',
  searchDay: 'lock',
};

export const guide: GuideText = {
  title: 'Working together with CXTHub',
  lead: 'For people who work with Claude Code or Codex: how a team shares the context of its sessions and goes on from each other’s work, with AI agents as members of the team.',
  see: 'You then see:',
  about: 'The commands and what they print are real. The screens of the app are drawn here as text, in the words the app uses. The people, the shop and what the agents say were made up for this guide.',
  inGuide: 'In this guide',
  pages: {
    'what-cxthub-keeps': {
      title: 'What CXTHub keeps, and what stays private',
      line: 'What is uploaded, when others can read it, and what they never see.',
      lead: 'When you work with Claude Code or Codex, the reasons for a change are in the conversation, and the conversation stays on your computer. CXTHub keeps it with the Git commits it led to, so that your team can read it.',
      blocks: [
        { title: 'A segment for each commit', id: 'segments' },
        'The program on your computer is called cxt. At each commit it cuts the session: the part since the commit before is a **segment** and belongs to the new commit. Open a commit on CXTHub, and you read the conversation that made it.',
        { figure: 'commit', alt: 'A commit on CXTHub: its title, author and branch, the segment of the session that made it, the summary, and the conversation.', points: ['The commit, as it is in Git.', 'The summary: what was asked and what the agent answered, in short.', 'The conversation, from the first request to the commit.'] },
        { title: 'What is uploaded, and when others can read it', id: 'who-reads' },
        'cxt uploads by itself while you work: when a turn of the conversation ends, and when you commit or push. Uploading by itself does not show anything to others. A segment opens when its commit is on GitHub, or earlier to your teammates if you turn that on.',
        { table: {
          name: 'Who can read your work, and when',
          head: ['Your work', 'Who reads it on CXTHub'],
          rows: [
            ['Not committed yet', 'Only you, or your teammates too if you turn that on'],
            ['Committed, not pushed', 'Only you, or your teammates too if you turn that on'],
            ['Committed and pushed to GitHub', 'Everybody who may open the repository. If the repository is public, that is anybody.'],
          ],
        } },
        'If an agent starts a sub-agent, the sub-session opens together with the part of the session that started it. What a push has opened stays open, even if a force push later removes the commit from the branch.',
        { title: 'Showing your teammates what is not pushed yet', id: 'before-the-push' },
        'When you turn it on for a repository, your teammates there can read what is said in your sessions from that moment on, before it is pushed. It is off at first. The switch is **Show teammates what is not pushed yet**, at the top of the list **On Hold** in the Sessions tab, for members, maintainers and owners. It cannot be used in a public or archived repository.',
        { list: [
          'Your teammates are everyone with a role in the repository, also through a team or the organization, and people who join later.',
          'It stays shown when you commit, and opens to everyone who may view the repository when you push. If you turn it off, everything not pushed closes at once.',
          'What was said before stays closed until it is pushed. Summaries of the earlier conversation and answers of the CXTHub tools are left out, but your agent may repeat what was said before in its own words. If your computer’s clock runs ahead, a turn from shortly before can count as new.',
          'What a teammate already copied stays in their sessions, and others may read it there.',
          'It works for sessions of cxt 0.8.0 or later.',
        ] },
        { title: 'What others do not see', id: 'private' },
        { list: [
          'Work that led to no pushed commit, unless you show it to your teammates. Pushing the branch alone does not open it.',
          'The names of your worktrees and of your computer. Others read “alex’s computer”.',
          'The email address in your commits.',
          'Chats outside your coding sessions, such as the Chat tab of the Claude desktop app. cxt does not read them at all.',
        ] },
        { note: 'Private, but uploaded', text: [
          'Private here means that no other member can read it. Work that is not pushed is still stored on the server. cxt masks secrets it knows before it uploads; [Secrets](/guide/secrets) says what that covers and what it does not.',
        ] },
      ],
    },
    setup: {
      title: 'Set up',
      line: 'Connect a repository once, then run one command on each computer.',
      lead: 'You need Git, a code repository on GitHub, and Claude Code or Codex. One person prepares the repository; then everybody sets up their own computer once.',
      blocks: [
        { title: 'Once for the repository', id: 'repository' },
        { steps: [
          { do: 'Sign in on CXTHub and choose **New repository**. It starts private: only its members can open it.', see: 'the page of the repository, with the setup command and its address filled in.',
            look: [{ figure: 'start', alt: 'The page of a new repository, with the commands that install cxt and set it up.', points: ['Installs cxt. Copy it if cxt is not on this computer yet.', 'Connects your clone. The address is already the right one.'] }] },
          { do: 'Install cxt.', run: [
            ['macOS and Linux:', 'curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh'],
            ['Windows, in PowerShell, not as administrator:', 'irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex'],
          ] },
          { do: 'In your clone of the code repository, run setup with the address from the page. Your browser opens so that you can sign in.', run: 'cxt setup https://cxthub.io/<owner>/<repository>', see: 'one line for each thing it set up. The first time, it ends by saying that the repository is not connected to GitHub yet, and names the page to open.',
            look: [{ screen: 'Terminal', text: `$ cxt setup https://cxthub.io/acme-labs/shop
  ✓ .cxt store (repo c0c5c705fd)
  ✓ Git remote origin (cxt reads from it what was pushed)
Check code in browser and approve: T2G-2HK
  https://cxthub.io/login/device?code=T2G-2HK
✓ Logged in to cxthub.io as alex (~/.cxt/auth.json, 0600)
⋯ more lines: the hooks, the CXTHub tools, automatic upload
Install cxt updates automatically? cxt checks once a day and installs signed releases. [Y/n] Y
⋯ more lines: automatic updates, GitHub, the team’s settings
cxt: not complete: this repository is not connected to GitHub — open https://cxthub.io/connect/github, pair the repository there, then run cxt setup again; everything on this computer is set up` }] },
          { do: 'Open that page, **GitHub connections**. Choose **Connect GitHub App** and pick the repositories the App may read; it never writes to them. Back on CXTHub, choose **Pair** beside your repository.', see: 'the repository listed as paired. From now on the server knows which commits are pushed.',
            look: [{ figure: 'github', alt: 'GitHub connections: under “Ready to pair”, the GitHub repository acme-labs/shop with the button Pair.', points: ['The code repository on GitHub, and the CXTHub repository it belongs to.', 'Press **Pair**.'] }] },
          { do: 'Run the same setup command once more.', see: 'a last line that begins with `Complete`.',
            look: [{ screen: 'Terminal', text: `$ cxt setup https://cxthub.io/acme-labs/shop
⋯ one line for each thing that is set up already
  ✓ GitHub connected (the server reads what is pushed through the GitHub App)
⋯ 1 more line: the team’s settings
Complete — use Claude Code/Codex as usual; your sessions are read from their own records and shown with your commits once you push them. Check with: cxt doctor` }] },
        ] },
        { title: 'Once for each person', id: 'each-person' },
        { steps: [
          { do: 'Accept [the invitation](/guide/invite-your-team), install cxt, and run the same `cxt setup` command in your own clone.', see: '`Complete`. The repository is paired already, so there is nothing to do on GitHub.' },
          { do: 'If something does not work, now or later, ask cxt what is wrong. It changes nothing.', run: 'cxt doctor', see: 'what does not fit, and for most findings the command that fixes it.',
            look: [{ screen: 'Terminal', text: `$ cxt doctor
Uploads as: signed in (cxt login, or CXT_TOKEN)
Session upload check: 0 problems, 1 things to know
⋯ 2 more lines: what it looked at, and when the hooks last ran
To know
  [codex-hooks-not-run] Codex has not run cxt's hooks in a set-up repository since cxt setup added them on 2027-03-03
      why: Codex runs new hooks only once they are approved; until then its sessions are uploaded only when a Git hook runs
      fix: run codex, open /hooks and approve the cxt entries` }] },
        ] },
        { title: 'If you use Claude Code', id: 'claude-code', under: true },
        { list: [
          'cxt reads sessions from the terminal, the IDE extensions and the Code tab of the desktop app.',
          'Setup adds hooks to `.claude/settings.json` and the CXTHub tools to `.mcp.json`, both in the repository. Commit the two files, and your teammates have them too.',
          'The next time you start Claude Code, it asks whether to use the server `cxt`. Say yes, then type `/mcp`, choose `cxt` and sign in. Everybody does this once.',
        ] },
        { screen: 'Claude Code', text: `  New MCP server found in this project: cxt

  MCP servers may execute code or access system resources. All tool calls require approval. Learn more in the MCP documentation.

    Use this MCP server
    Use this and all future MCP servers in this project
  ❯ Continue without using this MCP server

  enter to confirm · esc to reject
⋯ choose the first line with the arrow keys; then, once Claude Code has started:
❯ /mcp
     Signed in and connected to cxt.` },
        { title: 'If you use Codex', id: 'codex', under: true },
        { list: [
          'cxt reads sessions from the CLI, the app and the IDE extension.',
          'Setup adds hooks and the CXTHub tools to your own Codex settings in `~/.codex`. Start `codex`, type `/hooks` and approve the entries of cxt. Codex asks for this once.',
          'cxt reads the records of Codex with the program `sqlite3`. On Windows, install it with `winget install SQLite.SQLite`.',
        ] },
        { screen: 'Codex', text: `  Hooks need review
  4 hooks are new or changed.
  Hooks can run outside the sandbox after you trust them.

› 1. Review hooks
  2. Trust all and continue
  3. Continue without trusting (hooks won't run)

  enter confirm · esc skip` },
        { run: 'codex mcp login cxt', use: 'Then sign in to the CXTHub tools:' },
        'Let Codex make its commits, then they are linked to the session. Its sandbox keeps the Git folder closed, so a commit needs an approval: depending on your settings, a reviewer in Codex gives it, or Codex asks you.',
        { title: 'Sessions from before', id: 'earlier-sessions', under: true },
        { run: 'cxt push', use: 'Setup uploads nothing by itself. To upload the sessions you had in this clone before, run:' },
      ],
    },
    'invite-your-team': {
      title: 'Invite your team',
      line: 'One link brings people in. You choose what they may do.',
      lead: 'One link brings your team into the repository, and you choose what they may do there. The invitation is for CXTHub; access to the code itself is still given on GitHub.',
      blocks: [
        { title: 'Send a link', id: 'link' },
        { steps: [
          { do: 'Open the **Members** tab of the repository. You need the role maintainer or owner to invite.' },
          { do: 'Choose a role and how long the link works, then choose **Create invite link**. Enter an email address if only that person may use it.', see: 'a link to send. Without an email address, several people can join with it until it expires or you revoke it.',
            look: [{ figure: 'invite', alt: 'The form for an invitation: role “member”, expires in 7 days, an empty field for an email address, and the button Create invite link.', points: ['What the person may do.', 'How long the link works.', 'An email address, if only one person may use the link.', 'Makes the link.'] }] },
        ] },
        { title: 'What each role may do', id: 'roles' },
        { table: {
          name: 'What each role may do',
          head: ['Role', 'What it may do'],
          rows: [
            ['viewer', 'Read sessions'],
            ['puller', 'Also download the team’s settings and secrets'],
            ['member', 'Also upload sessions and write notes'],
            ['maintainer', 'Also change the team’s settings and secrets, and invite people'],
            ['owner', 'Everything'],
          ],
        } },
        'Whoever works in the code with an agent needs to be a member, since their sessions are uploaded. For somebody who only reads, viewer is enough.',
      ],
    },
    'a-day-in-a-team': {
      title: 'A day in a team',
      line: 'One person works in Claude Code, another goes on from there in Codex.',
      lead: 'alex and sam work on the same service. alex uses Claude Code, sam uses Codex. Follow one reason that alex gives once, and see how sam finds it and goes on from there.',
      blocks: [
        { title: 'alex gives a reason, and commits', id: 'commit' },
        { steps: [
          { do: 'alex asks Claude Code for a limit on sign-in attempts and gives the reason: “Count by network address, not by account. Otherwise anybody can lock somebody else out.” When it is done, alex lets the agent commit.', see: 'the commit, made as always. On CXTHub it is in alex’s list **On Hold**, which only alex can see.',
            look: [{ screen: 'Claude Code', text: `${said('❯', story.limit)}

${said('●', story.limitPlan)}

⋯ the agent writes src/limit.js, src/signin.js and a test, and runs it

${said('●', story.limitDone)}` }, { figure: 'held', alt: 'The list On Hold with one entry: the commit “Limit sign-in attempts” under “Committed, not pushed yet”.', points: ['Committed, but not on GitHub yet. Only alex sees this list.'] }] },
          { do: 'alex pushes.', run: 'git push', see: 'the commit in the **Sessions** tab, with the segment that made it, now for the whole team. If it is not there after two minutes, `cxt doctor` says why.' },
        ] },
        { title: 'sam finds the reason', id: 'find' },
        { steps: [
          { do: 'sam wonders why the limit counts by address, and opens the commit in the Sessions tab.', see: '**Summary at this commit**, with what alex asked for and what the agent answered, in short, and below it the conversation. **Prompts only** shows just what alex asked for, which is often the quickest way to the reason.',
            look: [{ figure: 'prompts', alt: 'The conversation of the commit with “Prompts only” chosen: only the two messages of alex are left.', points: ['Choose **Prompts only**.', 'The request, with its reason.'] }] },
          { do: 'sam does not know which commit it was? Then sam types “lock” in the search at the top.', see: 'pull requests, branches, commits, conversations and notes with that word. A hit in a conversation opens at that place.',
            look: [{ figure: 'search', alt: 'Search results for “lock”: three places in the session of “Limit sign-in attempts”, with the word marked.', points: ['Where it was found: the segment, who said it, and when. Press it to read on from there.'] }] },
        ] },
        { title: 'sam goes on from alex’s commit', id: 'go-on' },
        { steps: [
          { do: 'sam takes over the next part and starts from alex’s commit: **⑂ Fork from this commit**.', see: 'two commands, filled in for this commit. Run `git fetch` in your clone, then one of them; nothing changes on the server.',
            look: [{ figure: 'fork', alt: 'The commit with “Fork from this commit” open, and in it the two commands.', points: ['Press it, and the two commands appear.', 'A branch only.', 'The conversation too.'] }] },
        ] },
        { title: 'With a branch only', id: 'branch-only', under: true },
        { run: 'cxt fork --at 3f2a9c1 --branch sign-in-messages', use: 'This makes a Git branch at the commit. A session you start on it is told the newest summaries along the branch, up to three, but not the conversations. Take this for a new task that builds on the work: the agent starts with a clear head and knows what was done.' },
        { title: 'With the conversation too', id: 'with-conversation', under: true },
        { run: 'cxt fork claude <session id> --at 3f2a9c1 --to codex', use: 'This writes a new session on your computer that holds the conversation up to the commit, of a teammate’s session as far as it is pushed, and prints the command that starts it. Take this when the work is half done and the details of the discussion matter. With `--to`, a Claude Code session goes on in Codex, or the other way round; with `--branch <name>`, the branch is made as well.' },
        { screen: 'Terminal', text: `$ cxt fork claude 4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34 --at 3f2a9c1 --to codex --branch sign-in-messages
A new codex session continues claude 4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34 up to commit 3f2a9c1d41d8cd98f00b204e9800998ecf8427e9: 20 events of its conversation.
The conversation was recorded by claude and is rebuilt for codex; what only claude can read of it is not carried over.
Start it in this folder with:
  codex resume c7262f50-135f-4427-8e08-e5abe6d06758
⋯ 2 more lines: the branch was made
$ git switch sign-in-messages
$ codex resume c7262f50-135f-4427-8e08-e5abe6d06758` },
        { screen: 'Codex', text: `${said('›', story.limit)}

⋯ the work in between is folded

${said('•', story.limitDone)}

${said('›', story.commit)}

${said('•', story.committed)}

⋯ from here on it is sam who asks

${said('›', story.wait)}

${said('•', story.waitDone)}

› Commit it.

• Committed on sign-in-messages.` },
        'A very long conversation is cut to its newest turns, with the summary in place of the rest. The session you go on with is your own: the original does not change. What sam says and commits there opens to the team when sam pushes, like all other work.',
        { note: 'Without any command', text: ['After `git switch` to a teammate’s branch, a new session is told the newest summaries along it as well. For that the work has to be pushed, and pulled into your clone.'] },
      ],
    },
    'three-people-one-week': {
      title: 'Three people, one week',
      line: 'A first day, a merge conflict and a locked-out office, without a meeting.',
      lead: 'The work of alex and sam goes on, and mina joins the team. Nobody holds a meeting for any of this. It begins where [A day in a team](/guide/a-day-in-a-team) ends.',
      blocks: [
        { title: 'Monday: mina’s first day', id: 'monday' },
        { steps: [
          { do: 'mina accepts the invitation, clones the code and runs setup.', run: 'cxt setup https://cxthub.io/acme-labs/shop', see: '`Complete` at the first try, because alex has paired the repository and committed the settings.' },
          { do: 'Before reading any code, mina asks Claude Code what has happened.',
            look: [{ screen: 'Claude Code', text: `${said('❯', story.catchup)}

${said('●', story.reading)}

  Called cxt

${said('●', story.uptodate)}` }], see: 'what alex did, why, and what is open, each with its commit.' },
          { do: 'One thing is new to mina: why by network address? mina opens commit `3f2a9c1` and reads alex’s own words.', see: 'the reason, in the first message. alex was not asked, and nothing was explained twice.' },
        ] },
        { title: 'Tuesday: two people change the same lines', id: 'tuesday' },
        { steps: [
          { do: 'mina makes sign-in accept capital letters in the email address. sam’s message for people who are stopped is on main by now. mina gets main into the branch.', see: 'a conflict: both changed the same lines of `src/signin.js`.',
            look: [{ screen: 'Terminal', text: `$ git pull origin main --no-rebase
⋯ what Git fetched
Auto-merging src/signin.js
CONFLICT (content): Merge conflict in src/signin.js
Automatic merge failed; fix conflicts and then commit the result.` }] },
          { do: 'The code shows what sam wrote, not why. mina lets the agent look that up first.',
            look: [{ screen: 'Claude Code', text: `${said('❯', story.conflict)}

${said('●', story.look)}

  Called cxt 2 times

${said('●', story.conflictPlan)}

⋯ the agent writes src/signin.js without the conflict marks, runs the tests and commits

${said('●', story.conflictDone)}` }], see: 'both changes in the code, and the reason for each in the conversation of the merge commit.' },
          { do: 'mina opens a pull request, and sam [reviews it with the conversation beside it](/guide/hand-over-and-review#review).', see: 'that mina had read sam’s reason. The review is short.' },
        ] },
        { title: 'Friday: a whole office is locked out', id: 'friday' },
        { steps: [
          { do: 'A customer writes: nobody in the office can sign in. sam remembers that the limit counts by network address, and searches for “network address”.',
            look: [{ figure: 'reason', alt: 'The conversation opened from the search result: alex’s first message is marked, with the reason for counting by network address.', points: ['The place the search found, marked.'] }], see: 'where it was decided, and that it was no mistake. Going back to counting by account would open the old hole again.' },
          { do: 'sam asks Codex what can be changed without losing that.',
            look: [{ screen: 'Codex', text: `${said('›', story.office)}

${said('•', story.officeLook)}

⋯ Codex searches CXTHub and reads the commit it finds

${said('•', story.officeDone)}` }], see: 'a way that keeps alex’s reason and lets the office in.' },
          { do: 'sam agrees, writes the reason into the commit message, and pushes.',
            look: [{ figure: 'week', alt: 'The commits of the week with their branch lines, from “Limit sign-in attempts” at the bottom to “Count the pair of address and account” at the top.', points: ['alex: the limit, and why it counts by address.', 'sam: the message, and why it names the time.', 'mina: how both changes were kept.', 'sam: why address and account are counted together.'] }], see: 'the week, one commit after the other. Whoever asks next month finds each answer where it was given.' },
        ] },
        'Nobody wrote a report. The reasons were said once, in the work, and stayed with the commits.',
      ],
    },
    'agents-in-the-team': {
      title: 'The AI as a member of the team',
      line: 'The tools that let an agent look up why the code is as it is, and what to ask it.',
      lead: 'The CXTHub tools let the agent itself look up why the code is as it is. It signs in as you and reads what you may read: your own sessions whole, those of others as far as they are pushed or shown to you. It can only read. It cannot change, upload or delete anything.',
      blocks: [
        { title: 'The six tools', id: 'tools' },
        { table: {
          name: 'The six tools of the CXTHub MCP server',
          head: ['Tool', 'What the agent finds with it'],
          rows: [
            ['`repository_list`', 'The repositories you may read'],
            ['`session_list`', 'The sessions of a repository and the commits each made'],
            ['`session_read`', 'The conversation of a session, or one segment of it'],
            ['`session_commit`', 'The segments behind a commit, and the summary written there'],
            ['`session_summaries`', 'The summaries along a branch, newest first'],
            ['`session_search`', 'Pull requests, branches, commits, conversations and notes with a word'],
          ],
        } },
        'In a clone where you ran `cxt setup`, Claude Code and Codex have the tools already. To use them elsewhere, add the address yourself: in Claude as a custom connector, in the Codex app under Settings → MCP servers → Streamable HTTP.',
        { run: 'https://mcp.cxthub.io/mcp', use: 'The address of the server:' },
        { title: 'Prompts that work well', id: 'prompts' },
        { ask: [
          ['Before you change the sign-in limit, look up in CXTHub why it was built this way, and tell me what we decided.', 'The agent finds the commit that last changed those lines, reads the segment behind it, and answers with the reason before it touches the code.'],
          ['Read the CXTHub summaries along this branch and bring me up to date in five sentences.', 'Good in the morning, after a holiday, or on a branch somebody else began.'],
          ['Search CXTHub for “rate limit”. Did we try this before, and why did we stop?', 'Finds dead ends too, as long as the session around them led to a pushed commit or is shown to you.'],
          ['Read the sessions behind the last three commits and list what was left to do.', 'A start for your own list of tasks. Let the agent check each point against the code: some may be done by now.'],
          ['I am reviewing this branch. Read the sessions behind its commits and list the decisions that the pull request does not mention.', 'Shows what the author and the agent talked about and nobody wrote down.'],
        ] },
        { title: 'What that looks like', id: 'example' },
        'This is the first of these prompts in Claude Code. An agent words its answer differently each time; what it reads is the same.',
        { screen: 'Claude Code', text: `❯ Before you change the sign-in limit, look up in CXTHub why it was built this way, and tell me what we decided.

${said('●', story.why1)}

  Called cxt 2 times, ran 1 shell command

${said('●', story.why2)}

⋯ ctrl+o shows what it looked at:
● Bash(git log --oneline -3 -- src/limit.js)
     3f2a9c1 Limit sign-in attempts
● cxt - session_commit (MCP)(repository: "acme-labs/shop", commit: "3f2a9c1d41d8cd98f00b204e9800998ecf8427e9")
● cxt - session_read (MCP)(repository: "acme-labs/shop", provider: "claude", session: "4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34", segment: "1")` },
        { note: 'History, not instructions', text: ['A session says what somebody wanted on that day. cxt tells the agent so, too. Ask for the commit an answer comes from, and let the code decide when the two differ.'] },
      ],
    },
    'read-the-history': {
      title: 'Read the history',
      line: 'Find a conversation again after a merge, a squash or a rebase.',
      lead: 'The **Sessions** tab lists the commits of the repository with their branches, and beside them the segments that made them.',
      blocks: [
        { title: 'What the menu holds', id: 'menu' },
        { list: [
          '**All sessions**: every session you may read, not sorted into commits.',
          '**On Hold**: your own work that is not pushed yet. Only you see this list.',
          '**Branches** and **Pull requests**: the commits of one branch or one pull request, with their sessions.',
          '**Worktrees**: the worktrees you worked in, on each of your computers. Nobody else sees them.',
        ] },
        { title: 'Merged work', id: 'merged' },
        { list: [
          'After a normal merge, the sessions are on the merged commits. The merge commit says so.',
          'After a squash merge, GitHub makes one new commit. CXTHub shows it as **Squash-merged** with the number of the pull request, and keeps the way to the commits and sessions it came from.',
          'A commit that was rebased or cherry-picked is matched with its copy, so its session is found from either.',
        ] },
        { figure: 'graph', alt: 'The list of commits with the branch lines: “Say how long to wait (#12)” on main, marked as squash-merged, joined to the commit it was made from.', points: ['The new commit GitHub made on main.', 'The commit it came from, with its session.'] },
        { title: 'Commits without a session', id: 'no-session' },
        'Not every commit is made with an agent. CXTHub says what it knows: **no agent session**, if cxt runs on the computer that pushed; **pushed without cxt**, if it probably does not; or **origin not known yet**. A member can choose **Write a note** there and say why the change was made. At a commit with a session, a note adds what was decided after it. Everybody who may open the repository can read the note.',
        { title: 'What happened between two commits', id: 'compare' },
        'Choose **⇆ Set as compare base** at one commit, then open another. You see the commits that lie between them.',
      ],
    },
    'hand-over-and-review': {
      title: 'Hand over and review',
      line: 'Leave work so that somebody else can go on, and read the why in a review.',
      lead: 'Somebody else can finish what you began with an agent, and somebody who was not there can review it. Both start from the conversation.',
      blocks: [
        { title: 'Hand over work', id: 'hand-over' },
        { steps: [
          { do: 'Tell the agent at the end what is done, what is open and what you would try next. Whoever goes on reads these sentences.' },
          { do: 'Commit and push, even if the work is not finished; a branch of its own is enough. What is not committed and pushed, nobody else can read, unless [you show it to your teammates](/guide/what-cxthub-keeps#before-the-push).', run: 'git push -u origin sign-in-messages' },
          { do: 'Send the address of the commit on CXTHub.', see: 'nothing more to do on your side. Your teammate opens the commit, reads the summary and goes on [with a branch or with the conversation](/guide/a-day-in-a-team#go-on).' },
        ] },
        { title: 'Review a pull request with the conversation beside it', id: 'review' },
        { steps: [
          { do: 'In the Sessions tab, choose the pull request in the menu.', see: 'its commits, each with the segments that made it.',
            look: [{ figure: 'pull', alt: 'Pull request 13 on CXTHub: its title and branches, the link to GitHub, and its two commits, each with a segment.', points: ['**Open on GitHub** leads to the change itself.', 'The commits. Press a segment to read its conversation.'] }] },
          { do: 'Open a commit and choose **Prompts only**. Compare what was asked for with what the pull request says.' },
          { do: 'Choose **Open on GitHub** and put the two windows side by side: the change on one, the conversation on the other.', see: 'the answer to most questions that begin with “why”. Write your review on GitHub as always.' },
        ] },
        'Look for three things that are not in the diff: what was tried and given up, what the agent assumed without asking, and what was put off until later.',
      ],
    },
    secrets: {
      title: 'Secrets, and taking a session out',
      line: 'What cxt masks before it uploads, and how to take a session off the server.',
      lead: 'Before anything is uploaded, cxt masks the values your team listed as secrets, text in the known formats of keys and tokens, and a value that follows the name of a secret, such as `DB_PASSWORD=…`. This lowers the risk; it does not remove it.',
      blocks: [
        { title: 'What cxt cannot know', id: 'limits' },
        'A password in a sentence looks like any other word. Paths on your computer are written without your home folder, but the rest of a conversation is uploaded as it is.',
        { list: [
          'Do not paste keys into a conversation. Let the agent read them from the environment.',
          'If a key got into a session, replace it where it was issued, even if it was masked.',
        ] },
        { title: 'A list of secrets for the team', id: 'list' },
        { run: 'cxt secrets push', use: 'Write the values into the file `.cxtsecrets`, one on each line, and share the list. It is encrypted on your computer with a passphrase the server never gets; tell it to your team another way. A maintainer can do this:' },
        { run: 'cxt secrets pull', use: 'Everybody else gets the list with:' },
        { title: 'Text that only looks like a secret', id: 'suspected' },
        { run: 'cxt config secrets.suspected ask', use: 'If you turn this on in a clone, cxt also masks text that looks like a secret, and asks you about it:' },
        'When you use Claude Code in a terminal, the agent asks you in the conversation. You can have the text masked for the whole team, keep it masked on this computer only, or say that it is not a secret. With Codex the agent asks you too, but there you can only keep the text masked; for the other two answers run `cxt secrets suspected` in your own terminal, also on Windows. The same goes for the Claude desktop app. Until you answer, the text stays masked.',
        { screen: 'Claude Code', text: `  Ask · S-KHEB

  Suspected secret S-KHEB: …nswers 401. I started it with PAYM…Nhjh node src/pay.js (random-looking, 56 characters). Source: your message, turn 1. cxt uploads it masked. What should it do?
  ❯ 1. Mask and add to team keys S-KHEB
       Masked for everyone on the team: added to .cxtsecrets and shared encrypted.
    2. Mask on this computer only S-KHEB
       It stays masked, and you are not asked about it again.
    3. Not a secret S-KHEB
       Uploaded as written. Only you read it until it is committed and pushed, unless you show teammates what is not pushed yet.
    4. Type something else` },
        { run: 'cxt secrets suspected --scan-uploaded', use: 'What was uploaded before you turned this on is looked through only when you ask for it:' },
        { title: 'Take a session out', id: 'remove' },
        { run: 'cxt remove claude <session id> --yes', use: 'This takes the session off the server for everybody, with the sub-sessions it started. You can do it for your own sessions, and a maintainer for all. No upload brings it back unless you allow it with `cxt allow`:' },
        { screen: 'Terminal', text: `$ cxt remove claude 4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34 --yes
Removed from the server (1 sessions): the report, the summaries and the conversation of each
  claude 4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34
Nothing on this computer was removed: the tool's records and the copies under .cxt/sessions stay.
The server takes none of these sessions again until it is allowed again, one session at a time:
  cxt segments allow claude 4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34` },
        'The records on your computer stay. Whoever read or copied the session before still knows what was in it. **Archive session** on the web is something else: it only hides a session from the lists, the search and the summaries, and its address still opens it.',
        { figure: 'archive', alt: 'A session with the question about archiving open: it says that archiving only hides the session, gives the command that removes it, and has the button Archive session.', points: ['Takes the session off the server. Run it in your clone.', 'Only hides it.'] },
      ],
    },
    habits: {
      title: 'Habits that make it work',
      line: 'Nine small things that make shared sessions worth reading.',
      lead: 'None of this needs a meeting or a report. These small habits make what your team says to its agents worth reading later.',
      blocks: [
        { title: 'While you work', id: 'work' },
        { list: [
          'Give the reason with the request. “Because …” is what your team will look for later.',
          'Let the agent [look up the history](/guide/agents-in-the-team#prompts) before it changes code it did not write.',
          'Start a new session for a new subject.',
        ] },
        { title: 'At each commit', id: 'commit' },
        { list: [
          'Let the agent commit what it made. A commit you make by hand after work in Codex has no session.',
          'Commit in small steps. Each commit gets its own segment and its own summary.',
          'Write a note at an important commit [that has no session](/guide/read-the-history#no-session), or when something is decided after the commit.',
        ] },
        { title: 'Every day', id: 'every-day' },
        { list: [
          'Push. What is not pushed, nobody else can read, unless you show it to your teammates.',
          'End the day by telling the agent what is left to do.',
          'Look at the list On Hold now and then, and run `cxt doctor` when something is missing.',
        ] },
      ],
    },
  },
};
