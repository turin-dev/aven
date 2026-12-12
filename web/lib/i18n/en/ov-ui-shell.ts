// English translations added by the ui-shell overhaul.
const en: Record<string, string> = {
  // canvas / projects empty states
  "이 작업 공간에는 아직 프로젝트가 없습니다. 프로젝트를 만들면 이 캔버스에 서비스가 나타납니다.": "This workspace has no projects yet. Create one and its services appear on this canvas.",
  "프로젝트에 서비스, 데이터베이스, 환경을 모아 둡니다. 빈 프로젝트로 시작하거나 템플릿을 배포해 보세요.": "A project holds your services, databases and environments. Start with an empty project or deploy a template.",
  "{workspace}에 볼 수 있는 프로젝트가 없습니다. 작업 공간 admin에게 초대를 요청하세요.": "There are no projects you can see in {workspace}. Ask a workspace admin to invite you.",
  "볼 수 있는 프로젝트가 없습니다. 작업 공간 admin에게 초대를 요청하세요.": "There are no projects you can see. Ask a workspace admin to invite you.",
  "템플릿 둘러보기": "Browse templates",
  "내 작업 공간으로 돌아가기": "Back to my workspace",

  // project cards
  "{count}개 배포 중": "{count} deploying",
  "상태를 불러오지 못했습니다": "Could not load status",
  "마지막 배포: {time}": "Last deploy: {time}",

  // agent panel
  "코드 복사": "Copy code",
  "Aven Agent가 아직 연결되지 않았습니다": "Aven Agent is not connected yet",
  "설정 > Aven Agent로 이동": "Go to Settings > Aven Agent",
  "응답을 중지했습니다": "Response stopped",
  "({count}자 생략)": "({count} characters omitted)",
  "인자": "Arguments",
  "승인 대기 중": "Awaiting approval",
  "승인할 작업을 불러오지 못했습니다.": "Could not load the action awaiting approval.",
  "실행을 시작하는 중…": "Starting run…",
  "실행 상태 새로고침": "Refresh run status",
  "실행 중단": "Cancel run",
  "실행 기록": "Run history",
  "실행 기록이 없습니다": "No run history yet",
  "새 작업": "New task",
  "어떤 작업을 실행할까요?": "What would you like the agent to do?",
  "실행 단계": "Run steps",
  "실행 상태 확인 중…": "Checking run status…",
  "실행에 실패했습니다.": "The run failed.",
  "에이전트 작업 지시": "Task for the agent",
  "실행할 작업을 입력하세요": "Describe a task to run",
  "작업 실행": "Start run",
  "실행 상태 미확인": "Run status unknown",
  "요청한 실행을 확인하지 못했습니다.": "Could not identify the requested run.",
  "실행 상태를 받기 전에 연결이 끊겼습니다.": "Live updates stopped before the agent reported its status.",
  "실행 기록의 이벤트 번호가 올바르지 않습니다.": "The run journal returned an invalid event ID.",
  "실행 기록이 이어지지 않습니다 (예상 {expected}, 수신 {received}).": "Run history skipped an event (expected {expected}, received {received}).",
  "실행 이벤트의 데이터가 올바르지 않습니다.": "The run returned an invalid event.",
  "알 수 없는 실행 이벤트입니다.": "The run journal returned an unknown event.",

  // command palette
  "명령 팔레트 열기": "Open command palette",
  "Aven 에이전트에게 묻기": "Ask Aven agent",
  "서비스 · {env}": "Services · {env}",
  "페이지": "Pages",
  "환경설정": "Preferences",
  "다크 테마로 바꾸기": "Switch to dark theme",
  "라이트 테마로 바꾸기": "Switch to light theme",
  "시스템 테마 따르기": "Use system theme",
  "페이지, 서비스, 프로젝트 검색 또는 명령 실행…": "Search pages, services, projects or run a command…",
  "명령 검색": "Search commands",
  "이동": "Navigate",
  "검색 및 명령": "Search and commands",

  // inbox
  "읽지 않음 {count}개": "{count} unread",
  "알림을 불러오지 못했습니다.": "Could not load notifications.",
  "읽지 않음": "Unread",
  "더보기": "More",
  "{online}개 온라인": "{online} online",
};

export default en;
