// These aliases are matching data, independent of the current display language.
// For example "배포" should find the deployment settings on an English screen,
// and "database" should open the category on a Korean screen.

export const CREATE_TERMS = {
  database: "database db 데이터베이스",
  repository: "git github repo 저장소",
  bucket: "bucket s3 object storage minio 버킷 객체 저장소 파일",
  function: "function serverless bun typescript javascript 함수 코드 cron",
  template: "template 템플릿",
  image: "docker image 이미지",
  compose: "compose stack yaml 스택",
  empty: "empty 빈",
  volume: "volume disk 볼륨 디스크",
} as const;

export const SERVICE_TERMS = {
  deployHook: "deploy webhook hook url ci curl trigger 웹훅",
  placement: "regions replicas node region server placement multi 노드 서버 리전 레플리카 배치 멀티",
  limits: "replica limits resource limits memory cpu vcpu gpu vram nvidia cuda mps accelerator 자원 제한 메모리 코어 그래픽",
  cpuSocket: "cpu socket numa dual affinity cpuset 듀얼 멀티 소켓",
  scheduling: "kubernetes node selector toleration taint 노드 레이블",
  autoscale: "autoscale autoscaling hpa cpu memory rps 메모리",
  ssh: "ssh key 키",
  root: "root directory monorepo 모노레포",
  branch: "branch git auto deploy push webhook 자동 배포 웹훅",
  source: "source image docker registry tag auto update 태그 자동 업데이트",
  buildNode: "build node 노드 원격",
  skipBuild: "skipped builds skip build cache feature flag 캐시 재사용",
  secrets: "build secrets buildkit secret 변수",
  draining: "teardown overlap draining sigterm zero downtime 무중단 오버랩 드레이닝 배포 전환",
  cron: "cron schedule job 작업 예약",
  health: "healthcheck health check path http tcp timeout 헬스체크",
  sleep: "serverless sleep idle 슬립 유휴",
  preDeploy: "pre-deploy predeploy migrate migration 마이그레이션",
} as const;

export const EDGE_TERMS = {
  overview: "edge cdn cache waf firewall rules under attack 캐시 방화벽 규칙 공격",
  cache: "edge cdn cache caching x-cache 캐시",
  protection: "under attack mode ddos bot challenge 공격 봇",
  firewall: "waf firewall ip block allow rate limit 차단 허용 요청 제한 sql xss log4shell",
  rules: "edge rules redirect rewrite header block 리다이렉트 헤더 차단",
} as const;

export const EGRESS_TERMS = {
  ipv6: "outbound ipv6 egress 외부 연결",
  staticIp: "static outbound ip egress 고정 ip 화이트리스트 allowlist firewall 방화벽",
} as const;

export const NETWORK_TERMS = {
  public: "public networking domain 도메인 tcp proxy 프록시 dns https 인증서 cloudflare port 포트",
} as const;

export const DANGER_TERMS = {
  stop: "stop pause 멈춤",
  delete: "delete service remove 제거",
} as const;

export const PALETTE_TERMS = {
  addService: "new service create add database template postgres postgresql mysql redis mongodb docker image github repo 데이터베이스 템플릿 이미지 저장소",
  deploy: "deploy redeploy build release 배포 재배포 빌드",
  variables: "variables env environment secrets 변수 환경 변수",
  logs: "deployments logs history 배포 로그 기록",
  metrics: "metrics cpu memory 지표 메모리",
  shell: "shell terminal exec ssh 셸 터미널",
  settings: "settings config 설정 재시작 restart",
  domain: "domain public url networking https 도메인 공개 네트워킹",
} as const;
