import type { GuideText } from '../../guide';

export const guide: GuideText = {
  title: 'Working together with CXTHub',
  lead: 'For people who work with Claude Code or Codex: how a team shares the context of its sessions and goes on from each other’s work, with AI agents as members of the team. The names in the examples, such as alex and sam, are made up.',
  contents: 'On this page',
  see: 'You then see:',
  sections: [
    {
      id: 'keeps',
      title: 'What CXTHub keeps, and what stays private',
      blocks: [
        'When you work with Claude Code or Codex, the reasons for a change are in the conversation, and the conversation stays on your computer. CXTHub keeps it with the Git commits it led to, so that your team can read it.',
        'The program on your computer is called cxt. At each commit it cuts the session: the part since the commit before is a **segment** and belongs to the new commit. Open a commit on CXTHub, and you read the conversation that made it.',
        'You can look at this before you set anything up. The repository below is public; no account is needed. Choose a commit in its list to read the session behind it.',
        { link: 'Open the public example: dlyks/demo-design-system', to: '/dlyks/demo-design-system' },
        { title: 'What is uploaded, and when others can read it' },
        'cxt uploads by itself while you work: when a turn of the conversation ends, and when you commit or push. Uploading does not show anything to others. A segment opens only when its commit is on GitHub.',
        { table: {
          name: 'Who can read your work, and when',
          head: ['Your work', 'Who reads it on CXTHub'],
          rows: [
            ['Not committed yet', 'Only you'],
            ['Committed, not pushed', 'Only you'],
            ['Committed and pushed to GitHub', 'Everybody who may open the repository. If the repository is public, that is anybody.'],
          ],
        } },
        'If an agent starts a sub-agent, the sub-session opens together with the part of the session that started it. What has opened stays open, even if a force push later removes the commit from the branch.',
        { title: 'What others do not see' },
        { list: [
          'Work that led to no pushed commit. Pushing the branch alone does not open it.',
          'The names of your worktrees and of your computer. Others read “alex’s computer”.',
          'The email address in your commits.',
          'Chats outside your coding sessions, such as the Chat tab of the Claude desktop app. cxt does not read them at all.',
        ] },
        { note: 'Private, but uploaded', text: [
          'Private here means that no other member can read it. Work that is not pushed is still stored on the server. cxt masks secrets it knows before it uploads; see Secrets below for what that covers and what it does not.',
        ] },
      ],
    },
    {
      id: 'setup',
      title: 'Set up',
      blocks: [
        'You need Git, a code repository on GitHub, and Claude Code or Codex. One person prepares the repository; then everybody sets up their own computer once.',
        { title: 'Once for the repository' },
        { steps: [
          { do: 'Sign in on CXTHub and choose **New repository**. It starts private: only its members can open it.', see: 'the page of the repository, with the setup command and its address filled in.' },
          { do: 'Install cxt.', run: [
            ['macOS and Linux:', 'curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh'],
            ['Windows, in PowerShell, not as administrator:', 'irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex'],
          ] },
          { do: 'In your clone of the code repository, run setup with the address from the page. Your browser opens so that you can sign in.', run: 'cxt setup https://cxthub.io/<owner>/<repository>', see: 'one line for each thing it set up. The first time, it ends by saying that the repository is not connected to GitHub yet, and names the page to open.' },
          { do: 'Open that page, **GitHub connections**. Choose **Connect GitHub App** and pick the repositories the App may read; it never writes to them. Back on CXTHub, choose **Pair** beside your repository.', see: 'the repository listed as paired. From now on the server knows which commits are pushed.' },
          { do: 'Run the same setup command once more.', see: 'a last line that begins with `Complete`.' },
        ] },
        { title: 'Once for each person' },
        { steps: [
          { do: 'Accept the invitation (see the next section), install cxt, and run the same `cxt setup` command in your own clone.', see: '`Complete`. The repository is paired already, so there is nothing to do on GitHub.' },
          { do: 'If something does not work, now or later, ask cxt what is wrong. It changes nothing.', run: 'cxt doctor', see: 'what does not fit, and for most findings the command that fixes it.' },
        ] },
        { title: 'If you use Claude Code' },
        { list: [
          'cxt reads sessions from the terminal, the IDE extensions and the Code tab of the desktop app.',
          'Setup adds hooks to `.claude/settings.json` and the CXTHub tools to `.mcp.json`, both in the repository. Commit the two files, and your teammates have them too.',
          'The next time you start Claude Code, it asks whether to use the server `cxt`. Say yes, then type `/mcp`, choose `cxt` and sign in. Everybody does this once.',
        ] },
        { title: 'If you use Codex' },
        { list: [
          'cxt reads sessions from the CLI, the app and the IDE extension.',
          'Setup adds hooks and the CXTHub tools to your own Codex settings in `~/.codex`. Start `codex`, type `/hooks` and approve the entries of cxt. Codex asks for this once.',
          'cxt reads the records of Codex with the program `sqlite3`. On Windows, install it with `winget install SQLite.SQLite`.',
        ] },
        { run: 'codex mcp login cxt', use: 'Then sign in to the CXTHub tools:' },
        { title: 'Sessions from before' },
        { run: 'cxt push', use: 'Setup uploads nothing by itself. To upload the sessions you had in this clone before, run:' },
      ],
    },
    {
      id: 'team',
      title: 'Invite your team',
      blocks: [
        { steps: [
          { do: 'Open the **Members** tab of the repository. You need the role maintainer or owner to invite.' },
          { do: 'Choose a role and how long the link works, then choose **Create invite link**. Enter an email address if only that person may use it.', see: 'a link to send. Without an email address, several people can join with it until it expires or you revoke it.' },
        ] },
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
        'Whoever works in the code with an agent needs to be a member, since their sessions are uploaded. For somebody who only reads, viewer is enough. The invitation is for CXTHub; access to the code itself is still given on GitHub.',
      ],
    },
    {
      id: 'day',
      title: 'A day in a team',
      blocks: [
        'alex and sam work on the same service. alex uses Claude Code, sam uses Codex.',
        { steps: [
          { do: 'alex asks Claude Code for a limit on sign-in attempts and gives the reason: “Count by network address, not by account. Otherwise anybody can lock somebody else out.” Then alex commits as always.', run: 'git commit -m "Limit sign-in attempts"', see: 'nothing new in the terminal. On CXTHub, the commit is in alex’s list **On Hold**, which only alex can see.' },
          { do: 'alex pushes.', run: 'git push', see: 'the commit in the **Sessions** tab, with the segment that made it, now for the whole team. If it is not there after two minutes, `cxt doctor` says why.' },
          { do: 'sam wonders why the limit counts by address, and opens the commit in the Sessions tab.', see: '**Summary at this commit**, with what is worth keeping and what is left to do, and below it the conversation. **Prompts only** shows just what alex asked for, which is often the quickest way to the reason.' },
          { do: 'sam does not know which commit it was? Then sam types “sign-in” in the search at the top.', see: 'pull requests, branches, commits, conversations and notes with that word. A hit in a conversation opens at that place.' },
          { do: 'sam takes over the next part and starts from alex’s commit: **⑂ Fork from this commit**.', see: 'the commands below, filled in for this commit. Run `git fetch` in your clone, then one of them; nothing changes on the server.' },
        ] },
        { title: 'Two ways to go on from a commit' },
        { run: 'cxt fork --at 3f2a9c1 --branch sign-in-messages', use: '**A branch only.** This makes a Git branch at the commit. A session you start on it is told the newest summaries along the branch, up to three, but not the conversations. Take this for a new task that builds on the work: the agent starts with a clear head and knows what was done.' },
        { run: 'cxt fork claude <session id> --at 3f2a9c1 --to codex', use: '**The conversation too.** This writes a new session on your computer that holds the conversation up to the commit, as far as you may read it, and prints the command that starts it. Take this when the work is half done and the details of the discussion matter. With `--to`, a Claude Code session goes on in Codex, or the other way round; with `--branch <name>`, the branch is made as well.' },
        'A very long conversation is cut to its newest turns, with the summary in place of the rest. The session you go on with is your own: the original does not change.',
        { note: 'Without any command', text: ['After `git switch` to a teammate’s branch, a new session is told the newest summaries along it as well. For that the work has to be pushed, and pulled into your clone.'] },
      ],
    },
    {
      id: 'agents',
      title: 'The AI as a member of the team',
      blocks: [
        'The CXTHub tools let the agent itself look up why the code is as it is. It signs in as you and reads what you may read: your own sessions whole, those of others as far as they are pushed. It can only read. It cannot change, upload or delete anything.',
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
        { title: 'Prompts that work well' },
        { ask: [
          ['Before you change the sign-in limit, look up in CXTHub why it was built this way, and tell me what we decided.', 'The agent finds the commit that last changed those lines, reads the segment behind it, and answers with the reason before it touches the code.'],
          ['Read the CXTHub summaries along this branch and bring me up to date in five sentences.', 'Good in the morning, after a holiday, or on a branch somebody else began.'],
          ['Search CXTHub for “rate limit”. Did we try this before, and why did we stop?', 'Finds dead ends too, as long as the session around them led to a pushed commit.'],
          ['Read the sessions behind the last three commits and list what was left to do.', 'A start for your own list of tasks. Let the agent check each point against the code: some may be done by now.'],
          ['I am reviewing this branch. Read the sessions behind its commits and list the decisions that the pull request does not mention.', 'Shows what the author and the agent talked about and nobody wrote down.'],
        ] },
        { note: 'History, not instructions', text: ['A session says what somebody wanted on that day. cxt tells the agent so, too. Ask for the commit an answer comes from, and let the code decide when the two differ.'] },
      ],
    },
    {
      id: 'history',
      title: 'Read the history',
      blocks: [
        'The **Sessions** tab lists the commits of the repository with their branches, and beside them the segments that made them. What you find in its menu:',
        { list: [
          '**All sessions**: every session you may read, not sorted into commits.',
          '**On Hold**: your own work that others cannot read yet. Only you see it.',
          '**Branches** and **Pull requests**: the commits of one branch or one pull request, with their sessions.',
          '**Worktrees**: the worktrees you worked in, on each of your computers. Nobody else sees them.',
        ] },
        { title: 'Merged work' },
        { list: [
          'After a normal merge, the sessions are on the merged commits. The merge commit says so.',
          'After a squash merge, GitHub makes one new commit. CXTHub shows it as **Squash-merged** with the number of the pull request, and keeps the way to the commits and sessions it came from.',
          'A commit that was rebased or cherry-picked is matched with its copy, so its session is found from either.',
        ] },
        { title: 'Commits without a session' },
        'Not every commit is made with an agent. CXTHub says what it knows: **no agent session**, if cxt runs on the computer that pushed; **pushed without cxt**, if it probably does not; or **origin not known yet**. A member can choose **Write a note** there and say why the change was made. Everybody who may open the repository can read the note.',
        { title: 'What happened between two commits' },
        'Choose **⇆ Set as compare base** at one commit, then open another. You see the commits that lie between them.',
      ],
    },
    {
      id: 'review',
      title: 'Hand over and review',
      blocks: [
        { title: 'Hand over work' },
        { steps: [
          { do: 'Tell the agent at the end what is done, what is open and what you would try next. Whoever goes on reads these sentences.' },
          { do: 'Commit and push, even if the work is not finished; a branch of its own is enough. What is not committed and pushed, nobody else can read.', run: 'git push -u origin sign-in-messages' },
          { do: 'Send the address of the commit on CXTHub.', see: 'nothing more to do on your side. Your teammate opens the commit, reads the summary and goes on in one of the two ways above.' },
        ] },
        { title: 'Review a pull request with the conversation beside it' },
        { steps: [
          { do: 'In the Sessions tab, choose the pull request in the menu.', see: 'its commits, each with the segments that made it.' },
          { do: 'Open a commit and choose **Prompts only**. Compare what was asked for with what the pull request says.' },
          { do: 'Choose **Open on GitHub** and put the two windows side by side: the change on one, the conversation on the other.', see: 'the answer to most questions that begin with “why”. Write your review on GitHub as always.' },
        ] },
        'Look for three things that are not in the diff: what was tried and given up, what the agent assumed without asking, and what was put off until later.',
      ],
    },
    {
      id: 'secrets',
      title: 'Secrets, and taking a session out',
      blocks: [
        'Before anything is uploaded, cxt masks the values your team listed as secrets, and text in the known formats of keys and tokens. It writes paths on your computer without your home folder. This lowers the risk; it does not remove it. A password in a sentence looks like any other word.',
        { list: [
          'Do not paste keys into a conversation. Let the agent read them from the environment.',
          'If a key got into a session, replace it where it was issued, even if it was masked.',
        ] },
        { title: 'A list of secrets for the team' },
        { run: 'cxt secrets push', use: 'Write the values into the file `.cxtsecrets`, one on each line, and share the list. It is encrypted on your computer with a passphrase the server never gets; tell it to your team another way. A maintainer can do this:' },
        { run: 'cxt secrets pull', use: 'Everybody else gets the list with:' },
        { title: 'Text that only looks like a secret' },
        { run: 'cxt config secrets.suspected ask', use: 'If you turn this on in a clone, cxt also masks text that looks like a secret, and asks you about it:' },
        'When you use Claude Code in a terminal, the agent asks you in the conversation. You can have the text masked for the whole team, keep it masked on this computer only, or say that it is not a secret. With Codex, or in the desktop app, answer in your own terminal with `cxt secrets suspected` (not on Windows yet). Until you answer, the text stays masked.',
        { title: 'Take a session out' },
        { run: 'cxt remove claude <session id> --yes', use: 'This takes the session off the server for everybody, with the sub-sessions it started. You can do it for your own sessions, and a maintainer for all. No upload brings it back unless you allow it with `cxt allow`:' },
        'The records on your computer stay. Whoever read or copied the session before still knows what was in it. **Archive session** on the web is something else: it only hides a session from the lists, the search and the summaries, and its address still opens it.',
      ],
    },
    {
      id: 'habits',
      title: 'Habits that make it work',
      blocks: [
        { list: [
          'Give the reason with the request. “Because …” is what your team will look for later.',
          'Commit in small steps. Each commit gets its own segment and its own summary.',
          'Push every day. What is not pushed, nobody else can read.',
          'Let the agent look up the history before it changes code it did not write.',
          'Start a new session for a new subject.',
          'Write a note at an important commit that has no session.',
          'End the day by telling the agent what is left to do.',
          'Look at the list On Hold now and then, and run `cxt doctor` when something is missing.',
        ] },
      ],
    },
  ],
};
