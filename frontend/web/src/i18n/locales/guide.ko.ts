import { said, type GuideStory, type GuideText } from '../../guide';

export const story: GuideStory = {
  limit: '로그인 시도 횟수를 제한해 줘. 15분 안에 비밀번호를 5번 틀리면 429로 답해. 계정이 아니라 네트워크 주소로 세어 줘. 아니면 아무나 남의 계정을 잠글 수 있어.',
  limitPlan: '틀린 비밀번호를 네트워크 주소로 세겠습니다. 그러면 아무도 남의 계정을 잠글 수 없습니다.',
  limitTest: '말씀하신 경우를 테스트로 적겠습니다. 한 주소는 막히고, 다른 사람은 그대로 로그인합니다.',
  limitDone: '이제 로그인이 제한됩니다. 15분 안에 비밀번호를 5번 틀린 주소는 429를 받습니다. 계정이 아니라 네트워크 주소로 세기 때문에 아무도 남의 계정을 잠글 수 없습니다.\n\n남은 일: 막힌 사람에게 보여 줄 메시지.',
  commit: '커밋해 줘.',
  wait: '막힌 사람에게 보여 줄 메시지를 써 줘. 얼마나 기다려야 하는지도 알려 줘. 고객 지원에 자꾸 물어보거든.',
  waitDone: '이제 막힌 사람은 “Too many attempts. Try again in 15 minutes.”를 봅니다.',
  conflict: '양쪽이 signIn을 바꿨어. sam이 거기서 무엇을 하려 했는지 CXTHub에서 찾아보고, 둘 다 살아 있게 충돌을 풀어 줘.',
  conflictPlan: 'sam은 얼마나 기다려야 하는지 메시지에 넣으려 했습니다. 고객 지원에 자꾸 물어보기 때문입니다. 이번 변경과 부딪치지 않습니다. 이메일을 먼저 소문자로 바꾸고, 그다음에 sam의 메시지를 둡니다.',
  conflictDone: '이제 둘 다 살아 있고 테스트도 통과합니다. 대문자로 입력해도 되고, 막힌 사람은 얼마나 기다려야 하는지 봅니다.',
  office: '한 사무실 전체가 로그인을 못 하고 있어. CXTHub에서 “네트워크 주소”를 검색해 줘. 왜 그렇게 세고, 무엇을 바꿀 수 있어?',
  officeDone: '일부러 정한 것입니다. 처음 만들 때 alex가 그렇게 부탁했습니다(커밋 3f2a9c1). 계정으로 세면 아무나 남의 계정을 잠글 수 있기 때문입니다.\n\n여러 사람이 주소 하나를 같이 쓰는 사무실 이야기는 없었습니다. 그러니 주소는 그대로 두고 주소와 계정을 짝으로 세는 것이 좋겠습니다. 그러면 한 사람이 틀려도 그 주소의 그 사람만 막힙니다.\n\n이 이유를 커밋에 적어 두는 것이 좋겠습니다. 그렇게 할까요?',
  committed: '커밋했습니다. 남은 일: 막힌 사람에게 보여 줄 메시지.',
  why1: '제한을 만든 커밋과 그 뒤의 대화를 찾아보겠습니다.',
  why2: '네트워크 주소로 세는 것은 일부러 정한 것입니다(커밋 3f2a9c1). alex가 그렇게 부탁했습니다. 계정으로 세면 아무나 남의 비밀번호를 여러 번 틀려서 그 계정을 잠글 수 있기 때문입니다.\n\n숫자는 15분 안에 5번이고, 그다음은 429입니다. 막힌 사람에게 보여 줄 메시지는 남은 일로 적혀 있습니다.\n\n주소로 세는 것은 그대로 두고 숫자만 바꾸는 것이 좋겠습니다. 그렇게 할까요?',
  catchup: '이 브랜치의 CXTHub 요약을 읽고 지금까지의 상황을 다섯 문장으로 알려 줘.',
  reading: 'main을 따라 있는 최신 요약을 읽겠습니다.',
  uptodate: 'alex가 로그인을 제한했습니다. 15분 안에 비밀번호를 5번 틀린 주소는 429를 받습니다(커밋 3f2a9c1). 계정이 아니라 네트워크 주소로 세는데, 아무도 남의 계정을 잠그지 못하게 하려는 것입니다. 주소가 막히는 것과 다른 사람이 로그인할 수 있는 것을 테스트가 모두 확인합니다. 막힌 사람에게 보여 줄 메시지는 아직 남아 있습니다.',
  look: '먼저 sam의 커밋 뒤에 있는 세션을 읽겠습니다.',
  officeLook: '세션에서 찾아보겠습니다.',
  searchDay: '잠글',
};

export const guide: GuideText = {
  title: 'CXTHub로 함께 일하기',
  lead: 'Claude Code나 Codex로 일하는 사람을 위한 안내입니다. 팀이 세션의 맥락을 나누고, 서로의 작업을 이어받고, AI 에이전트를 팀의 한 사람으로 쓰는 방법을 설명합니다.',
  see: '그러면 이렇게 보입니다:',
  about: '명령과 명령이 출력한 내용은 실제입니다. 앱의 화면은 앱에 나오는 말 그대로 글자로 그렸습니다. 사람들과 상점, 에이전트가 하는 말은 이 안내를 위해 지어냈습니다.',
  inGuide: '이 안내에 있는 글',
  pages: {
    'what-cxthub-keeps': {
      title: 'CXTHub가 보관하는 것과 나만 보는 것',
      line: '무엇이 올라가고, 언제 다른 사람이 읽고, 무엇은 보이지 않는지.',
      lead: 'Claude Code나 Codex로 일하면 왜 그렇게 바꿨는지는 대화에 남고, 그 대화는 내 컴퓨터에만 남습니다. CXTHub는 대화를 그 대화가 만든 Git 커밋과 함께 보관해서 팀이 읽을 수 있게 합니다.',
      blocks: [
        { title: '커밋마다 한 조각', id: 'segments' },
        '내 컴퓨터에서 도는 프로그램의 이름은 cxt입니다. cxt는 커밋할 때마다 세션을 자릅니다. 바로 앞 커밋 뒤부터 이번 커밋까지의 부분이 **조각**이고, 이번 커밋에 붙습니다. CXTHub에서 커밋을 열면 그 커밋을 만든 대화를 읽을 수 있습니다.',
        { figure: 'commit', alt: 'CXTHub에서 연 커밋. 제목, 만든 사람, 브랜치가 있고, 커밋을 만든 세션 조각과 요약, 대화가 차례로 있습니다.', points: ['Git에 있는 그대로의 커밋.', '요약. 부탁한 것과 에이전트의 답이 짧게 있습니다.', '첫 부탁부터 커밋까지의 대화.'] },
        { title: '무엇이 언제 올라가고, 언제 다른 사람이 읽을 수 있나', id: 'who-reads' },
        'cxt는 일하는 동안 저절로 올립니다. 대화의 한 턴이 끝날 때, 그리고 커밋하거나 푸시할 때입니다. 올라간 것만으로 다른 사람에게 보이지는 않습니다. 조각은 그 커밋이 GitHub에 있으면 열리고, 내가 켜 두면 팀원에게는 그 전에도 보입니다.',
        { table: {
          name: '내 작업을 누가 언제 읽을 수 있나',
          head: ['내 작업', 'CXTHub에서 읽을 수 있는 사람'],
          rows: [
            ['아직 커밋하지 않음', '나만. 내가 켜 두면 팀원도'],
            ['커밋했지만 푸시하지 않음', '나만. 내가 켜 두면 팀원도'],
            ['커밋하고 GitHub에 푸시함', '레포지토리를 열 수 있는 모든 사람. 공개 레포지토리라면 누구나 읽습니다.'],
          ],
        } },
        '에이전트가 하위 에이전트를 시작했다면, 하위 세션은 그것을 시작한 부분과 함께 열립니다. 푸시로 한 번 열린 것은 나중에 강제 푸시로 커밋이 브랜치에서 사라져도 계속 열려 있습니다.',
        { title: '아직 푸시하지 않은 대화를 팀원에게 보여 주기', id: 'before-the-push' },
        '레포지토리마다 켤 수 있습니다. 켜면 그때부터 내 세션에서 나누는 대화를 푸시하기 전에도 그 레포지토리의 팀원이 읽을 수 있습니다. 처음에는 꺼져 있습니다. 스위치는 세션 탭의 **아직 푸시 안 함** 목록 맨 위에 있는 **아직 푸시하지 않은 대화를 팀원에게 보여 주기**이고, 멤버, 관리자, 소유자가 켤 수 있습니다. 공개되었거나 보관된 레포지토리에서는 쓸 수 없습니다.',
        { list: [
          '팀원은 이 레포지토리에 권한이 있는 모두입니다. 팀이나 조직을 통해 들어온 사람과 나중에 들어오는 사람도 포함됩니다.',
          '커밋해도 계속 보이고, 푸시하면 이 레포지토리를 볼 수 있는 모두에게 열립니다. 끄면 아직 푸시하지 않은 것은 바로 모두 닫힙니다.',
          '켜기 전에 나눈 대화는 푸시할 때까지 나만 봅니다. 이전 대화의 요약과 CXTHub 도구의 답은 빼고 보여 주지만, 에이전트가 전에 한 말을 자기 말로 되풀이할 수 있습니다. 컴퓨터의 시계가 빠르면 켜기 바로 전의 턴이 새것으로 여겨질 수 있습니다.',
          '팀원이 이미 가져간 내용은 그 팀원의 세션에 남고, 거기서 다른 사람이 읽을 수 있습니다.',
          'cxt 0.8.0 이상에서 나눈 대화만 보입니다.',
        ] },
        { title: '다른 사람에게 보이지 않는 것', id: 'private' },
        { list: [
          '푸시된 커밋으로 이어지지 않았고, 팀원에게 보여 주지도 않는 작업. 브랜치만 푸시해서는 열리지 않습니다.',
          '내 워크트리 이름과 컴퓨터 이름. 다른 사람에게는 “alex의 컴퓨터”로 보입니다.',
          '커밋에 적힌 내 이메일 주소.',
          '코딩 세션이 아닌 대화. 예를 들어 Claude 데스크톱 앱의 Chat 탭은 cxt가 아예 읽지 않습니다.',
        ] },
        { note: '나만 보지만 올라가 있습니다', text: [
          '여기서 “나만”은 다른 멤버가 읽을 수 없다는 뜻입니다. 푸시하지 않은 작업도 서버에는 저장됩니다. cxt는 아는 시크릿을 올리기 전에 가립니다. 무엇이 가려지고 무엇이 가려지지 않는지는 [시크릿](/guide/secrets)에 있습니다.',
        ] },
      ],
    },
    setup: {
      title: '설정하기',
      line: '레포지토리를 한 번 연결하고, 컴퓨터마다 명령 하나를 실행합니다.',
      lead: 'Git, GitHub에 있는 코드 저장소, 그리고 Claude Code나 Codex가 필요합니다. 한 사람이 레포지토리를 준비하고, 그다음 각자 자기 컴퓨터를 한 번 설정합니다.',
      blocks: [
        { title: '레포지토리마다 한 번', id: 'repository' },
        { steps: [
          { do: 'CXTHub에 로그인하고 **새 레포지토리**를 고릅니다. 처음에는 비공개라서 멤버만 열 수 있습니다.', see: '레포지토리 페이지가 열리고, 주소가 채워진 설정 명령이 있습니다.',
            look: [{ figure: 'start', alt: '새 레포지토리 페이지. cxt를 설치하는 명령과 설정하는 명령이 있습니다.', points: ['cxt를 설치하는 명령. 이 컴퓨터에 cxt가 없으면 복사합니다.', '내 클론을 연결하는 명령. 주소가 이미 맞게 들어 있습니다.'] }] },
          { do: 'cxt를 설치합니다.', run: [
            ['macOS와 Linux:', 'curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh'],
            ['Windows는 PowerShell에서, 관리자 권한 없이:', 'irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex'],
          ] },
          { do: '코드 저장소를 클론한 폴더에서, 페이지에 나온 주소로 설정 명령을 실행합니다. 브라우저가 열리면 로그인합니다.', run: 'cxt setup https://cxthub.io/<owner>/<repository>', see: '설정한 것이 한 줄씩 나옵니다. 처음에는 레포지토리가 아직 GitHub와 연결되지 않았다는 말과 열어야 할 페이지로 끝납니다.',
            look: [{ screen: '터미널', text: `$ cxt setup https://cxthub.io/acme-labs/shop
  ✓ .cxt store (repo c0c5c705fd)
  ✓ Git remote origin (cxt reads from it what was pushed)
Check code in browser and approve: T2G-2HK
  https://cxthub.io/login/device?code=T2G-2HK
✓ Logged in to cxthub.io as alex (~/.cxt/auth.json, 0600)
⋯ 줄이 더 나옵니다: 훅, CXTHub 도구, 자동 업로드
Install cxt updates automatically? cxt checks once a day and installs signed releases. [Y/n] Y
⋯ 줄이 더 나옵니다: 자동 업데이트, GitHub, 팀 설정
cxt: not complete: this repository is not connected to GitHub — open https://cxthub.io/connect/github, pair the repository there, then run cxt setup again; everything on this computer is set up` }] },
          { do: '그 페이지, 곧 **GitHub 연결**을 엽니다. **GitHub App 연결**을 누르고 앱이 읽을 코드 저장소를 고릅니다. 앱은 읽기만 하고 쓰지 않습니다. CXTHub로 돌아와 내 저장소 옆의 **짝짓기**를 누릅니다.', see: '저장소가 짝지어진 것으로 나옵니다. 이제 서버는 어떤 커밋이 푸시되었는지 압니다.',
            look: [{ figure: 'github', alt: 'GitHub 연결 화면. “짝지을 수 있음” 아래에 GitHub 저장소 acme-labs/shop과 짝짓기 버튼이 있습니다.', points: ['GitHub의 코드 저장소와 그것이 이어질 CXTHub 레포지토리.', '**짝짓기**를 누릅니다.'] }] },
          { do: '같은 설정 명령을 한 번 더 실행합니다.', see: '마지막 줄이 `Complete`로 시작합니다.',
            look: [{ screen: '터미널', text: `$ cxt setup https://cxthub.io/acme-labs/shop
⋯ 이미 설정된 것이 한 줄씩 나옵니다
  ✓ GitHub connected (the server reads what is pushed through the GitHub App)
⋯ 1줄 더 나옵니다: 팀 설정
Complete — use Claude Code/Codex as usual; your sessions are read from their own records and shown with your commits once you push them. Check with: cxt doctor` }] },
        ] },
        { title: '사람마다 한 번', id: 'each-person' },
        { steps: [
          { do: '[초대](/guide/invite-your-team)를 수락하고, cxt를 설치한 뒤, 내 클론에서 같은 `cxt setup` 명령을 실행합니다.', see: '`Complete`로 끝납니다. 레포지토리는 이미 짝지어져 있으니 GitHub에서 할 일은 없습니다.' },
          { do: '지금이든 나중이든 무언가 안 되면 cxt에게 무엇이 문제인지 물어봅니다. 이 명령은 아무것도 바꾸지 않습니다.', run: 'cxt doctor', see: '맞지 않는 것이 나오고, 대부분은 고치는 명령도 함께 나옵니다.',
            look: [{ screen: '터미널', text: `$ cxt doctor
Uploads as: signed in (cxt login, or CXT_TOKEN)
Session upload check: 0 problems, 1 things to know
⋯ 2줄 더 나옵니다: 살펴본 것, 훅이 마지막으로 실행된 때
To know
  [codex-hooks-not-run] Codex has not run cxt's hooks in a set-up repository since cxt setup added them on 2027-03-03
      why: Codex runs new hooks only once they are approved; until then its sessions are uploaded only when a Git hook runs
      fix: run codex, open /hooks and approve the cxt entries` }] },
        ] },
        { title: 'Claude Code를 쓴다면', id: 'claude-code', under: true },
        { list: [
          'cxt는 터미널, IDE 확장, 데스크톱 앱의 Code 탭에서 한 세션을 읽습니다.',
          '설정 명령은 저장소 안의 `.claude/settings.json`에 훅을, `.mcp.json`에 CXTHub 도구를 추가합니다. 두 파일을 커밋하면 팀원도 함께 쓰게 됩니다.',
          '다음에 Claude Code를 시작하면 `cxt` 서버를 쓸지 묻습니다. 쓰겠다고 답한 뒤 `/mcp`를 입력하고 `cxt`를 골라 로그인합니다. 각자 한 번씩 합니다.',
        ] },
        { screen: 'Claude Code', text: `  New MCP server found in this project: cxt

  MCP servers may execute code or access system resources. All tool calls require approval. Learn more in the MCP documentation.

    Use this MCP server
    Use this and all future MCP servers in this project
  ❯ Continue without using this MCP server

  enter to confirm · esc to reject
⋯ 화살표 키로 첫 줄을 고릅니다. Claude Code가 시작되면:
❯ /mcp
     Signed in and connected to cxt.` },
        { title: 'Codex를 쓴다면', id: 'codex', under: true },
        { list: [
          'cxt는 CLI, 앱, IDE 확장에서 한 세션을 읽습니다.',
          '설정 명령은 `~/.codex`에 있는 내 Codex 설정에 훅과 CXTHub 도구를 추가합니다. `codex`를 시작해 `/hooks`를 입력하고 cxt 항목을 승인합니다. Codex는 이것을 한 번만 묻습니다.',
          'cxt는 `sqlite3` 프로그램으로 Codex의 기록을 읽습니다. Windows에서는 `winget install SQLite.SQLite`로 설치합니다.',
        ] },
        { screen: 'Codex', text: `  Hooks need review
  4 hooks are new or changed.
  Hooks can run outside the sandbox after you trust them.

› 1. Review hooks
  2. Trust all and continue
  3. Continue without trusting (hooks won't run)

  enter confirm · esc skip` },
        { run: 'codex mcp login cxt', use: '그다음 CXTHub 도구에 로그인합니다:' },
        '커밋도 Codex에게 맡기세요. 그래야 커밋이 세션에 이어집니다. Codex의 샌드박스는 Git 폴더를 막아 두므로 커밋에는 승인이 필요합니다. 설정에 따라 Codex의 검토 기능이 승인하거나, Codex가 나에게 묻습니다.',
        { title: '설정 전에 한 세션', id: 'earlier-sessions', under: true },
        { run: 'cxt push', use: '설정 명령 자체는 아무것도 올리지 않습니다. 이 클론에서 전에 한 세션을 올리려면 다음을 실행합니다:' },
      ],
    },
    'invite-your-team': {
      title: '팀 초대하기',
      line: '링크 하나로 초대하고, 할 수 있는 일을 고릅니다.',
      lead: '링크 하나로 팀을 레포지토리에 초대하고, 거기서 무엇을 할 수 있는지 고릅니다. 이 초대는 CXTHub의 초대입니다. 코드에 대한 권한은 지금처럼 GitHub에서 줍니다.',
      blocks: [
        { title: '링크 보내기', id: 'link' },
        { steps: [
          { do: '레포지토리의 **멤버** 탭을 엽니다. 초대하려면 관리자나 소유자여야 합니다.' },
          { do: '역할과 링크의 유효 기간을 고르고 **초대 링크 생성**을 누릅니다. 한 사람만 쓰게 하려면 이메일 주소를 적습니다.', see: '보낼 링크가 나옵니다. 이메일 주소를 적지 않았다면 만료되거나 회수할 때까지 여러 사람이 이 링크로 들어올 수 있습니다.',
            look: [{ figure: 'invite', alt: '초대 양식. 역할은 멤버, 만료는 7일이고, 비어 있는 이메일 주소 칸과 초대 링크 생성 버튼이 있습니다.', points: ['초대받는 사람이 할 수 있는 일.', '링크를 쓸 수 있는 기간.', '한 사람만 쓰게 하려면 이메일 주소.', '링크를 만듭니다.'] }] },
        ] },
        { title: '역할마다 할 수 있는 일', id: 'roles' },
        { table: {
          name: '역할마다 할 수 있는 일',
          head: ['역할', '할 수 있는 일'],
          rows: [
            ['열람자', '세션 읽기'],
            ['받기 전용', '팀 설정과 시크릿 받기까지'],
            ['멤버', '세션 올리기와 메모 적기까지'],
            ['관리자', '팀 설정과 시크릿 변경, 초대까지'],
            ['소유자', '모든 일'],
          ],
        } },
        '에이전트로 코드 작업을 하는 사람은 세션을 올려야 하니 멤버여야 합니다. 읽기만 하는 사람은 열람자면 충분합니다.',
      ],
    },
    'a-day-in-a-team': {
      title: '팀의 하루',
      line: '한 사람이 Claude Code로 한 일을 다른 사람이 Codex에서 이어받습니다.',
      lead: 'alex와 sam은 같은 서비스를 만듭니다. alex는 Claude Code를, sam은 Codex를 씁니다. alex가 한 번 말한 이유를 sam이 어떻게 찾아서 이어 가는지 따라가 봅니다.',
      blocks: [
        { title: 'alex가 이유를 말하고 커밋합니다', id: 'commit' },
        { steps: [
          { do: 'alex가 Claude Code에게 로그인 시도 횟수를 제한해 달라고 하면서 이유를 말합니다. “계정이 아니라 네트워크 주소로 세어 줘. 아니면 아무나 남의 계정을 잠글 수 있어.” 끝나면 커밋도 에이전트에게 맡깁니다.', see: '평소와 같은 커밋이 만들어집니다. CXTHub에서는 그 커밋이 alex의 **아직 푸시 안 함** 목록에 있고, 이 목록은 alex만 볼 수 있습니다.',
            look: [{ screen: 'Claude Code', text: `${said('❯', story.limit)}

${said('●', story.limitPlan)}

⋯ 에이전트가 src/limit.js와 src/signin.js, 테스트를 쓰고 실행합니다

${said('●', story.limitDone)}` }, { figure: 'held', alt: '아직 푸시 안 함 목록. “커밋했지만 아직 푸시하지 않은 것” 아래에 커밋 “Limit sign-in attempts” 하나가 있습니다.', points: ['커밋했지만 아직 GitHub에 없습니다. 이 목록은 alex만 봅니다.'] }] },
          { do: 'alex가 푸시합니다.', run: 'git push', see: '**세션** 탭에 그 커밋이 커밋을 만든 조각과 함께 나옵니다. 이제 팀 모두가 봅니다. 2분이 지나도 없으면 `cxt doctor`가 이유를 알려 줍니다.' },
        ] },
        { title: 'sam이 이유를 찾습니다', id: 'find' },
        { steps: [
          { do: 'sam은 왜 주소로 세는지 궁금해서 세션 탭에서 그 커밋을 엽니다.', see: '**이 커밋의 요약**에 alex가 부탁한 것과 에이전트의 답이 짧게 있고, 그 아래에 대화가 있습니다. **프롬프트만**을 고르면 alex가 부탁한 말만 보입니다. 이유를 찾는 가장 빠른 길일 때가 많습니다.',
            look: [{ figure: 'prompts', alt: '“프롬프트만”을 고른 커밋의 대화. alex가 쓴 두 메시지만 남아 있습니다.', points: ['**프롬프트만**을 고릅니다.', '부탁과 그 이유.'] }] },
          { do: '어느 커밋인지 모른다면 sam은 위쪽 검색에 “잠글”을 입력합니다.', see: '그 말이 들어 있는 PR, 브랜치, 커밋, 대화, 메모가 나옵니다. 대화에서 찾은 것은 바로 그 자리에서 열립니다.',
            look: [{ figure: 'search', alt: '“잠글”의 검색 결과. “Limit sign-in attempts” 세션에서 세 곳이 나오고 찾은 말이 표시되어 있습니다.', points: ['찾은 곳. 어느 조각인지, 누가 말했는지, 언제인지 나옵니다. 누르면 그 자리부터 읽습니다.'] }] },
        ] },
        { title: 'sam이 alex의 커밋에서 이어 갑니다', id: 'go-on' },
        { steps: [
          { do: 'sam이 다음 부분을 맡아 alex의 커밋에서 시작합니다. **⑂ 이 커밋에서 이어 작업하기**를 누릅니다.', see: '두 명령이 이 커밋에 맞게 채워져 나옵니다. 내 클론에서 `git fetch`를 한 뒤 하나를 실행합니다. 서버에서는 아무것도 바뀌지 않습니다.',
            look: [{ figure: 'fork', alt: '“이 커밋에서 이어 작업하기”를 연 커밋. 그 안에 명령 두 개가 있습니다.', points: ['누르면 두 명령이 나옵니다.', '브랜치만.', '대화까지.'] }] },
        ] },
        { title: '브랜치만으로', id: 'branch-only', under: true },
        { run: 'cxt fork --at 3f2a9c1 --branch sign-in-messages', use: '이 커밋에 Git 브랜치를 만듭니다. 그 브랜치에서 시작한 세션은 브랜치를 따라 있는 최신 요약을 세 개까지 받지만, 대화는 받지 않습니다. 앞선 작업 위에 새 일을 시작할 때 고르세요. 에이전트는 무엇이 되어 있는지 알면서도 가볍게 시작합니다.' },
        { title: '대화까지 이어서', id: 'with-conversation', under: true },
        { run: 'cxt fork claude <session id> --at 3f2a9c1 --to codex', use: '이 커밋까지의 대화를, 팀원의 세션이면 푸시된 만큼 담은 새 세션을 내 컴퓨터에 만들고 시작하는 명령을 보여 줍니다. 일이 반쯤 되어 있고 논의의 세부가 중요할 때 고르세요. `--to`를 붙이면 Claude Code 세션을 Codex에서, 또는 그 반대로 이어 갑니다. `--branch <name>`을 붙이면 브랜치도 만듭니다.' },
        { screen: '터미널', text: `$ cxt fork claude 4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34 --at 3f2a9c1 --to codex --branch sign-in-messages
A new codex session continues claude 4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34 up to commit 3f2a9c1d41d8cd98f00b204e9800998ecf8427e9: 20 events of its conversation.
The conversation was recorded by claude and is rebuilt for codex; what only claude can read of it is not carried over.
Start it in this folder with:
  codex resume c7262f50-135f-4427-8e08-e5abe6d06758
⋯ 2줄 더: 브랜치를 만들었습니다
$ git switch sign-in-messages
$ codex resume c7262f50-135f-4427-8e08-e5abe6d06758` },
        { screen: 'Codex', text: `${said('›', story.limit)}

⋯ 중간 작업은 접혀 있습니다

${said('•', story.limitDone)}

${said('›', story.commit)}

${said('•', story.committed)}

⋯ 여기부터는 sam이 부탁합니다

${said('›', story.wait)}

${said('•', story.waitDone)}

› 이것도 커밋해 줘.

• sign-in-messages에 커밋했습니다.` },
        '아주 긴 대화는 최신 턴만 남기고, 나머지 자리에는 요약이 들어갑니다. 이어서 하는 세션은 내 세션이고, 원래 세션은 바뀌지 않습니다. sam이 거기서 나눈 말과 만든 커밋은 다른 작업과 똑같이 sam이 푸시하면 팀에 열립니다.',
        { note: '명령 없이도', text: ['`git switch`로 팀원의 브랜치에 간 뒤 시작한 세션도 그 브랜치의 최신 요약을 받습니다. 그러려면 그 작업이 푸시되어 있고, 내 클론에 받아져 있어야 합니다.'] },
      ],
    },
    'three-people-one-week': {
      title: '세 사람의 한 주',
      line: '첫날, 병합 충돌, 로그인이 막힌 사무실. 회의 없이 지나간 한 주입니다.',
      lead: 'alex와 sam의 작업이 이어지고, mina가 팀에 들어옵니다. 이 일들을 하는 동안 회의는 한 번도 없었습니다. [팀의 하루](/guide/a-day-in-a-team)가 끝난 곳에서 시작합니다.',
      blocks: [
        { title: '월요일: mina의 첫날', id: 'monday' },
        { steps: [
          { do: 'mina가 초대를 수락하고 코드를 클론한 뒤 설정 명령을 실행합니다.', run: 'cxt setup https://cxthub.io/acme-labs/shop', see: '한 번에 `Complete`로 끝납니다. alex가 레포지토리를 짝짓고 설정을 커밋해 두었기 때문입니다.' },
          { do: '코드를 읽기 전에 mina는 Claude Code에게 그동안 무슨 일이 있었는지 묻습니다.',
            look: [{ screen: 'Claude Code', text: `${said('❯', story.catchup)}

${said('●', story.reading)}

  Called cxt

${said('●', story.uptodate)}` }], see: 'alex가 한 일과 이유, 남은 일이 커밋과 함께 나옵니다.' },
          { do: '한 가지가 궁금합니다. 왜 네트워크 주소로 셀까? mina는 커밋 `3f2a9c1`을 열어 alex가 쓴 말을 읽습니다.', see: '첫 메시지에 이유가 있습니다. alex에게 묻지 않았고, 같은 설명을 두 번 하지도 않았습니다.' },
        ] },
        { title: '화요일: 두 사람이 같은 줄을 바꿨을 때', id: 'tuesday' },
        { steps: [
          { do: 'mina는 이메일을 대문자로 입력해도 로그인되게 고칩니다. 그사이 막힌 사람에게 보여 주는 sam의 메시지가 main에 들어갔습니다. mina가 main을 브랜치로 가져옵니다.', see: '충돌이 납니다. 둘 다 `src/signin.js`의 같은 줄을 바꿨습니다.',
            look: [{ screen: '터미널', text: `$ git pull origin main --no-rebase
⋯ Git이 받은 것
Auto-merging src/signin.js
CONFLICT (content): Merge conflict in src/signin.js
Automatic merge failed; fix conflicts and then commit the result.` }] },
          { do: '코드에는 sam이 무엇을 썼는지만 있고 왜 썼는지는 없습니다. mina는 에이전트에게 그것부터 찾아보게 합니다.',
            look: [{ screen: 'Claude Code', text: `${said('❯', story.conflict)}

${said('●', story.look)}

  Called cxt 2 times

${said('●', story.conflictPlan)}

⋯ 에이전트가 충돌 표시를 없앤 src/signin.js를 쓰고, 테스트를 실행하고, 커밋합니다

${said('●', story.conflictDone)}` }], see: '코드에는 두 변경이 모두 있고, 병합 커밋의 대화에는 각각의 이유가 있습니다.' },
          { do: 'mina가 PR을 열고, sam은 [대화를 옆에 두고 리뷰합니다](/guide/hand-over-and-review#review).', see: 'mina가 sam의 이유를 읽고 고쳤다는 것이 보입니다. 리뷰는 짧게 끝납니다.' },
        ] },
        { title: '금요일: 한 사무실 전체가 로그인을 못 할 때', id: 'friday' },
        { steps: [
          { do: '고객이 사무실에서 아무도 로그인하지 못한다고 알려 옵니다. sam은 제한을 네트워크 주소로 센다는 것을 떠올리고 “네트워크 주소”를 검색합니다.',
            look: [{ figure: 'reason', alt: '검색 결과에서 연 대화. 네트워크 주소로 세는 이유가 적힌 alex의 첫 메시지가 표시되어 있습니다.', points: ['검색으로 찾은 자리가 표시됩니다.'] }], see: '어디서 정했는지 나오고, 실수가 아니었다는 것도 압니다. 다시 계정으로만 세면 예전의 구멍이 열립니다.' },
          { do: 'sam은 그것을 잃지 않고 무엇을 바꿀 수 있는지 Codex에게 묻습니다.',
            look: [{ screen: 'Codex', text: `${said('›', story.office)}

${said('•', story.officeLook)}

⋯ Codex가 CXTHub에서 검색하고 찾은 커밋을 읽습니다

${said('•', story.officeDone)}` }], see: 'alex의 이유를 지키면서 사무실도 로그인할 수 있는 방법이 나옵니다.' },
          { do: 'sam은 그렇게 하기로 하고, 이유를 커밋 메시지에 적어 푸시합니다.',
            look: [{ figure: 'week', alt: '브랜치 선이 있는 한 주의 커밋. 맨 아래의 “Limit sign-in attempts”부터 맨 위의 “Count the pair of address and account”까지 있습니다.', points: ['alex: 제한, 그리고 주소로 세는 이유.', 'sam: 메시지, 그리고 시간을 알려 주는 이유.', 'mina: 두 변경을 모두 살린 방법.', 'sam: 주소와 계정을 함께 세는 이유.'] }], see: '한 주가 커밋으로 남습니다. 다음 달에 누가 물어도 답은 그때 그 자리에 있습니다.' },
        ] },
        '아무도 보고서를 쓰지 않았습니다. 이유는 일하면서 한 번 말했고, 커밋과 함께 남았습니다.',
      ],
    },
    'agents-in-the-team': {
      title: 'AI도 팀의 한 사람으로',
      line: '코드가 왜 이런지 에이전트가 찾아보게 하는 도구와, 잘 통하는 부탁.',
      lead: 'CXTHub 도구가 있으면 코드가 왜 지금 모습인지 에이전트가 직접 찾아봅니다. 에이전트는 내 이름으로 로그인하고 내가 읽을 수 있는 것을 읽습니다. 내 세션은 전부, 다른 사람의 세션은 푸시되었거나 나에게 보여 주는 만큼입니다. 읽기만 하며, 바꾸거나 올리거나 지울 수 없습니다.',
      blocks: [
        { title: '도구 여섯 가지', id: 'tools' },
        { table: {
          name: 'CXTHub MCP 서버의 도구 여섯 가지',
          head: ['도구', '에이전트가 찾는 것'],
          rows: [
            ['`repository_list`', '내가 읽을 수 있는 레포지토리'],
            ['`session_list`', '레포지토리의 세션과 각 세션이 만든 커밋'],
            ['`session_read`', '세션의 대화, 또는 그중 한 조각'],
            ['`session_commit`', '커밋에 붙은 조각과 거기 적힌 요약'],
            ['`session_summaries`', '브랜치를 따라 있는 요약, 최신 것부터'],
            ['`session_search`', '어떤 말이 들어 있는 PR, 브랜치, 커밋, 대화, 메모'],
          ],
        } },
        '`cxt setup`을 실행한 클론에서는 Claude Code와 Codex에 이미 이 도구가 있습니다. 다른 곳에서 쓰려면 주소를 직접 추가합니다. Claude에서는 사용자 지정 커넥터로, Codex 앱에서는 Settings → MCP servers → Streamable HTTP에서 추가합니다.',
        { run: 'https://mcp.cxthub.io/mcp', use: '서버 주소:' },
        { title: '잘 통하는 부탁', id: 'prompts' },
        { ask: [
          ['로그인 제한을 바꾸기 전에, 왜 이렇게 만들었는지 CXTHub에서 찾아보고 우리가 무엇을 정했는지 알려 줘.', '에이전트가 그 줄을 마지막으로 바꾼 커밋을 찾아 조각을 읽고, 코드를 건드리기 전에 이유를 답합니다.'],
          ['이 브랜치의 CXTHub 요약을 읽고 지금까지의 상황을 다섯 문장으로 알려 줘.', '아침에, 휴가 뒤에, 또는 다른 사람이 시작한 브랜치에서 좋습니다.'],
          ['CXTHub에서 “rate limit”을 검색해 줘. 전에 해 본 적이 있어? 왜 그만뒀어?', '막다른 길도 찾습니다. 다만 그 세션이 푸시된 커밋으로 이어졌거나, 나에게 보여 주는 것이어야 합니다.'],
          ['최근 커밋 세 개의 세션을 읽고 남은 일을 목록으로 만들어 줘.', '할 일 목록의 출발점이 됩니다. 이미 끝난 것도 있을 수 있으니 하나씩 코드와 맞춰 보게 하세요.'],
          ['이 브랜치를 리뷰하는 중이야. 커밋 뒤의 세션을 읽고 PR 설명에 없는 결정을 정리해 줘.', '작성자와 에이전트가 이야기했지만 아무도 적지 않은 것이 보입니다.'],
        ] },
        { title: '실제로는 이렇게 보입니다', id: 'example' },
        '위의 첫 번째 부탁을 Claude Code에서 한 모습입니다. 에이전트의 말은 매번 다르지만 읽는 내용은 같습니다.',
        { screen: 'Claude Code', text: `❯ 로그인 제한을 바꾸기 전에, 왜 이렇게 만들었는지 CXTHub에서 찾아보고 우리가 무엇을 정했는지 알려 줘.

${said('●', story.why1)}

  Called cxt 2 times, ran 1 shell command

${said('●', story.why2)}

⋯ ctrl+o를 누르면 무엇을 봤는지 나옵니다:
● Bash(git log --oneline -3 -- src/limit.js)
     3f2a9c1 Limit sign-in attempts
● cxt - session_commit (MCP)(repository: "acme-labs/shop", commit: "3f2a9c1d41d8cd98f00b204e9800998ecf8427e9")
● cxt - session_read (MCP)(repository: "acme-labs/shop", provider: "claude", session: "4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34", segment: "1")` },
        { note: '지시가 아니라 기록입니다', text: ['세션에는 그날 누군가 원한 것이 적혀 있습니다. cxt도 에이전트에게 그렇게 알려 줍니다. 답이 어느 커밋에서 왔는지 물어보고, 코드와 다르면 코드를 따르세요.'] },
      ],
    },
    'read-the-history': {
      title: '기록 읽기',
      line: '병합, 스쿼시, 리베이스 뒤에도 대화를 다시 찾습니다.',
      lead: '**세션** 탭에는 레포지토리의 커밋이 브랜치와 함께 있고, 옆에 그 커밋을 만든 조각이 있습니다.',
      blocks: [
        { title: '메뉴에 있는 것', id: 'menu' },
        { list: [
          '**전체 세션**: 내가 읽을 수 있는 모든 세션. 커밋별로 나누지 않습니다.',
          '**아직 푸시 안 함**: 아직 푸시하지 않은 내 작업. 이 목록은 나만 봅니다.',
          '**브랜치**와 **PR**: 브랜치 하나 또는 PR 하나의 커밋과 그 세션.',
          '**워크트리**: 내 컴퓨터마다 내가 일한 워크트리. 다른 사람은 보지 못합니다.',
        ] },
        { title: '병합된 작업', id: 'merged' },
        { list: [
          '보통 병합에서는 세션이 병합된 커밋에 있습니다. 병합 커밋을 열면 그렇게 적혀 있습니다.',
          '스쿼시 병합을 하면 GitHub가 새 커밋 하나를 만듭니다. CXTHub는 PR 번호와 함께 **스쿼시 병합**이라고 표시하고, 원래 커밋과 세션으로 가는 길을 남겨 둡니다.',
          '리베이스하거나 체리픽한 커밋은 그 사본과 맞춰 둡니다. 어느 쪽에서든 세션을 찾을 수 있습니다.',
        ] },
        { figure: 'graph', alt: '브랜치 선이 있는 커밋 목록. main에 “Say how long to wait (#12)”가 스쿼시 병합으로 표시되어 있고, 원래 커밋과 선으로 이어져 있습니다.', points: ['GitHub가 main에 만든 새 커밋.', '원래 커밋과 그 세션.'] },
        { title: '세션이 없는 커밋', id: 'no-session' },
        '모든 커밋을 에이전트와 만들지는 않습니다. CXTHub는 아는 만큼 말합니다. 푸시한 컴퓨터에 cxt가 있으면 **에이전트 세션 없음**, 없는 것 같으면 **cxt 없는 컴퓨터**, 아직 모르면 **출처 확인 중**입니다. 멤버는 거기서 **메모 적기**를 눌러 왜 바꿨는지 적을 수 있습니다. 세션이 있는 커밋에는 그 뒤에 정한 것을 메모로 덧붙일 수 있습니다. 메모는 레포지토리를 열 수 있는 모든 사람이 읽습니다.',
        { title: '두 커밋 사이에 있었던 일', id: 'compare' },
        '한 커밋에서 **⇆ 비교 기준으로 정하기**를 누르고 다른 커밋을 엽니다. 두 커밋 사이에 있는 커밋이 보입니다.',
      ],
    },
    'hand-over-and-review': {
      title: '넘겨주기와 리뷰',
      line: '다른 사람이 이어 갈 수 있게 일을 남기고, 리뷰에서 이유를 읽습니다.',
      lead: '내가 에이전트와 시작한 일을 다른 사람이 끝낼 수 있고, 그 자리에 없던 사람이 리뷰할 수 있습니다. 둘 다 대화에서 시작합니다.',
      blocks: [
        { title: '작업 넘겨주기', id: 'hand-over' },
        { steps: [
          { do: '마지막에 에이전트에게 무엇이 끝났고, 무엇이 남았고, 다음에 무엇을 해 볼지 말합니다. 이어받는 사람이 이 문장을 읽습니다.' },
          { do: '일이 끝나지 않았어도 커밋하고 푸시합니다. 따로 만든 브랜치면 충분합니다. 커밋하고 푸시하지 않은 것은 [팀원에게 보여 주기](/guide/what-cxthub-keeps#before-the-push)를 켜지 않았다면 다른 사람이 읽을 수 없습니다.', run: 'git push -u origin sign-in-messages' },
          { do: 'CXTHub에서 그 커밋의 주소를 보냅니다.', see: '내가 더 할 일은 없습니다. 팀원이 커밋을 열어 요약을 읽고 [브랜치만으로, 또는 대화까지 이어서](/guide/a-day-in-a-team#go-on) 계속합니다.' },
        ] },
        { title: '대화를 옆에 두고 PR 리뷰하기', id: 'review' },
        { steps: [
          { do: '세션 탭의 메뉴에서 PR을 고릅니다.', see: 'PR의 커밋이 나오고, 커밋마다 그것을 만든 조각이 있습니다.',
            look: [{ figure: 'pull', alt: 'CXTHub에서 연 PR #13. 제목과 브랜치, GitHub 링크, 그리고 조각이 하나씩 붙은 커밋 두 개가 있습니다.', points: ['**GitHub에서 열기**를 누르면 변경 내용으로 갑니다.', '커밋 목록. 조각을 누르면 대화를 읽습니다.'] }] },
          { do: '커밋을 열고 **프롬프트만**을 고릅니다. 부탁한 것과 PR 설명을 견주어 봅니다.' },
          { do: '**GitHub에서 열기**를 눌러 두 창을 나란히 둡니다. 한쪽에는 변경, 다른 쪽에는 대화입니다.', see: '“왜”로 시작하는 질문의 답은 대부분 여기 있습니다. 리뷰는 평소처럼 GitHub에 씁니다.' },
        ] },
        'diff에 없는 세 가지를 찾아보세요. 해 보다가 그만둔 것, 에이전트가 묻지 않고 가정한 것, 나중으로 미룬 것입니다.',
      ],
    },
    secrets: {
      title: '시크릿, 그리고 세션 빼기',
      line: 'cxt가 올리기 전에 가리는 것과, 세션을 서버에서 빼는 방법.',
      lead: 'cxt는 올리기 전에 팀이 시크릿으로 등록한 값, 형식이 알려진 키와 토큰, 그리고 `DB_PASSWORD=…`처럼 시크릿의 이름 뒤에 오는 값을 가립니다. 위험을 줄일 뿐 없애지는 못합니다.',
      blocks: [
        { title: 'cxt가 알 수 없는 것', id: 'limits' },
        '문장 속의 비밀번호는 다른 낱말과 똑같아 보입니다. 내 컴퓨터의 경로는 홈 폴더를 빼고 적지만, 대화의 나머지는 있는 그대로 올라갑니다.',
        { list: [
          '대화에 키를 붙여 넣지 마세요. 에이전트가 환경 변수에서 읽게 하세요.',
          '키가 세션에 들어갔다면 가려졌더라도 발급한 곳에서 새로 바꾸세요.',
        ] },
        { title: '팀의 시크릿 목록', id: 'list' },
        { run: 'cxt secrets push', use: '`.cxtsecrets` 파일에 값을 한 줄에 하나씩 적고 목록을 공유합니다. 목록은 내 컴퓨터에서 암호 문구로 암호화되고, 서버는 그 문구를 받지 않습니다. 문구는 다른 방법으로 팀에 알려 주세요. 관리자가 할 수 있습니다:' },
        { run: 'cxt secrets pull', use: '다른 사람은 이렇게 목록을 받습니다:' },
        { title: '시크릿처럼 보이는 글자', id: 'suspected' },
        { run: 'cxt config secrets.suspected ask', use: '클론에서 이것을 켜면 cxt가 시크릿처럼 보이는 글자도 가리고 나에게 물어봅니다:' },
        '터미널에서 Claude Code를 쓰면 에이전트가 대화에서 물어봅니다. 팀 전체에서 가리거나, 이 컴퓨터에서만 가리거나, 시크릿이 아니라고 답할 수 있습니다. Codex에서도 에이전트가 물어보지만, 거기서는 계속 가려 두기만 할 수 있습니다. 다른 두 가지로 답하려면 내 터미널에서 `cxt secrets suspected`를 실행합니다. Windows에서도 됩니다. Claude 데스크톱 앱도 마찬가지입니다. 답할 때까지는 가려져 있습니다.',
        { screen: 'Claude Code', text: `  Ask · S-E4YU

  Suspected secret S-E4YU: 결제 샌드박스가 401로 답해. 이렇게 실행했어: PAYM…Ei4G node src/pay.js (random-looking, 56 characters). Source: your message, turn 1. cxt uploads it masked. What should it do?
  ❯ 1. Mask and add to team keys S-E4YU
       Masked for everyone on the team: added to .cxtsecrets and shared encrypted.
    2. Mask on this computer only S-E4YU
       It stays masked, and you are not asked about it again.
    3. Not a secret S-E4YU
       Uploaded as written. Only you read it until it is committed and pushed, unless you show teammates what is not pushed yet.
    4. Type something else` },
        { run: 'cxt secrets suspected --scan-uploaded', use: '이것을 켜기 전에 올린 대화는 이 명령을 실행할 때만 살펴봅니다:' },
        { title: '세션 빼기', id: 'remove' },
        { run: 'cxt remove claude <session id> --yes', use: '세션과 그 세션이 시작한 하위 세션을 모든 사람에게서, 서버에서 뺍니다. 내 세션은 내가, 모든 세션은 관리자가 할 수 있습니다. `cxt allow`로 다시 허락하지 않는 한 어떤 업로드도 되살리지 않습니다:' },
        { screen: '터미널', text: `$ cxt remove claude 4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34 --yes
Removed from the server (1 sessions): the report, the summaries and the conversation of each
  claude 4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34
Nothing on this computer was removed: the tool's records and the copies under .cxt/sessions stay.
The server takes none of these sessions again until it is allowed again, one session at a time:
  cxt segments allow claude 4b1c7e02-9d53-4f1a-8a60-2c7f5be91d34` },
        '내 컴퓨터의 기록은 남습니다. 그 전에 세션을 읽거나 복사한 사람은 내용을 이미 압니다. 웹의 **세션 보관**은 다릅니다. 목록, 검색, 요약에서 숨길 뿐이고 주소로는 여전히 열립니다.',
        { figure: 'archive', alt: '세션 보관 확인을 연 화면. 보관은 숨길 뿐이라는 설명과 세션을 빼는 명령, 세션 보관 버튼이 있습니다.', points: ['세션을 서버에서 빼는 명령. 내 클론에서 실행합니다.', '숨기기만 합니다.'] },
      ],
    },
    habits: {
      title: '잘 쓰는 습관',
      line: '세션을 나중에 읽을 만한 기록으로 만드는 작은 습관 아홉 가지.',
      lead: '회의도 보고서도 필요 없습니다. 이런 작은 습관이 있으면 팀이 에이전트에게 한 말이 나중에 읽을 만한 기록이 됩니다.',
      blocks: [
        { title: '일하는 동안', id: 'work' },
        { list: [
          '부탁할 때 이유도 말하세요. 나중에 팀이 찾는 것은 “왜냐하면” 뒤의 말입니다.',
          '내가 쓰지 않은 코드를 바꾸기 전에 에이전트가 [기록을 찾아보게](/guide/agents-in-the-team#prompts) 하세요.',
          '주제가 바뀌면 새 세션을 시작하세요.',
        ] },
        { title: '커밋할 때', id: 'commit' },
        { list: [
          '에이전트가 만든 것은 커밋도 에이전트에게 맡기세요. Codex로 작업한 뒤 직접 커밋하면 그 커밋에는 세션이 붙지 않습니다.',
          '작게 나누어 커밋하세요. 커밋마다 조각과 요약이 따로 생깁니다.',
          '중요한 커밋에 [세션이 없거나](/guide/read-the-history#no-session) 커밋 뒤에 정한 것이 있으면 메모를 적으세요.',
        ] },
        { title: '매일', id: 'every-day' },
        { list: [
          '푸시하세요. 푸시하지 않은 것은 팀원에게 보여 주기를 켜지 않았다면 다른 사람이 읽을 수 없습니다.',
          '하루를 마칠 때 남은 일을 에이전트에게 말해 두세요.',
          '아직 푸시 안 함 목록을 가끔 보고, 빠진 것이 있으면 `cxt doctor`를 실행하세요.',
        ] },
      ],
    },
  },
};
