import { t } from "@/lib/i18n";

type Choice = readonly [value: string, label: string];
export type ConfigFieldSpec = {
  label: string;
  hint?: string;
  placeholder?: string;
  inputMode?: "url" | "email" | "numeric";
  choices?: readonly Choice[];
  defaultLabel?: string;
  customInterval?: boolean;
  flag?: "nonempty" | "one";
  aliases?: string;
};

export type ConfigCategory = "general" | "access" | "network" | "github" | "mail" | "advanced";
type FieldGroup = { title?: string; fields: Record<string, ConfigFieldSpec> };
type Category = { id: ConfigCategory; label: string; aliases: string; groups: FieldGroup[] };

const onOff: readonly Choice[] = [["on", t("켜기")], ["off", t("끄기")]];

// Order follows operator tasks. The API remains authoritative for presence, masking and writability.
export const configCategories: Category[] = [
  {
    id: "general", label: t("일반"), aliases: "general",
    groups: [{ fields: {
      AVEN_PUBLIC_URL: { label: t("서버 주소"), hint: t("대시보드, GitHub 콜백, 에이전트 설치에 사용하는 공개 주소입니다."), placeholder: "https://aven.example.com", inputMode: "url", aliases: "server address dashboard url" },
      AVEN_BASE_DOMAIN: { label: t("기본 도메인"), hint: t("자동 생성되는 서비스 주소에 붙는 도메인입니다."), placeholder: "example.com", inputMode: "url" },
      AVEN_SELF_UPDATE_INTERVAL: {
        label: t("업데이트 확인 주기"), hint: t("새 릴리스가 있으면 알립니다. 설치는 직접 시작합니다."), aliases: "release update check interval",
        defaultLabel: t("기본값 (30분마다)"), customInterval: true,
        choices: [["30m", t("30분마다")], ["1h", t("1시간마다")], ["6h", t("6시간마다")], ["24h", t("하루에 한 번")], ["off", t("자동 확인 끄기")]],
      },
    } }],
  },
  {
    id: "access", label: t("접근 권한"), aliases: "access permissions authentication",
    groups: [{ fields: {
      AVEN_SUPERADMINS: { label: t("서버 소유자 이메일"), hint: t("서버 소유자 권한을 부여할 계정의 이메일을 쉼표로 구분하세요."), inputMode: "email" },
      AVEN_ADMIN_PASSWORD: { label: t("관리자 비밀번호"), hint: t("기본 계정 admin@local의 비밀번호(8자 이상).") },
      AVEN_API_TOKEN: { label: t("레거시 API 토큰"), hint: t("이 토큰은 모든 작업 공간에 접근할 수 있습니다.") },
      AVEN_INSECURE_COOKIE: { label: t("HTTP 세션 쿠키 허용"), hint: t("HTTP로 접속하는 개발 환경에서 세션 쿠키를 전송합니다."), flag: "nonempty" },
      AVEN_AGENT_LEGACY_BEARER: { label: t("레거시 에이전트 인증"), hint: t("이전 에이전트가 Bearer 토큰으로 연결하도록 허용합니다."), choices: onOff },
    } }],
  },
  {
    id: "network", label: t("네트워크"), aliases: "network networking",
    groups: [
      { title: t("공개 연결"), fields: {
        AVEN_INGRESS_MODE: { label: t("외부 트래픽 연결 방식"), defaultLabel: t("노드 설정 사용"), choices: [["direct", t("직접 연결")], ["cloudflare_tunnel", "Cloudflare Tunnel"]] },
        AVEN_INGRESS_HOSTNAME: { label: t("CNAME 대상 호스트"), hint: t("커스텀 도메인이 CNAME으로 가리킬 이 노드의 이름.") },
        AVEN_TLS: { label: t("도메인 TLS 방식"), defaultLabel: t("기본값 (자동 발급)"), choices: [["auto", t("공인 인증서 자동 발급")], ["internal", t("내부 인증 기관")], ["off", t("HTTP만 사용")]] },
        AVEN_ACME_EMAIL: { label: t("인증서 연락처 이메일"), hint: t("TLS 인증서를 발급할 때 쓰는 이메일입니다."), inputMode: "email" },
        AVEN_PUBLIC_IPV4: { label: t("공개 IPv4 주소"), placeholder: t("자동 감지") },
        AVEN_PUBLIC_IPV6: { label: t("공개 IPv6 주소"), placeholder: t("자동 감지") },
        AVEN_IPV6_POOL: { label: t("도메인용 IPv6 대역"), placeholder: "2001:db8:1::/80" },
        AVEN_IPV6_IFACE: { label: t("IPv6 네트워크 인터페이스"), placeholder: "eth0" },
      } },
      { title: t("수신 주소 및 프록시"), fields: {
        AVEN_LISTEN: { label: t("대시보드 및 API 수신 주소"), placeholder: "127.0.0.1:7070" },
        AVEN_LISTEN_UNIX: { label: t("추가 Unix 소켓 경로") },
        AVEN_PROXY_BIND: { label: t("프록시 수신 IP") },
        AVEN_HTTP_PORT: { label: t("HTTP 포트"), placeholder: "80", inputMode: "numeric" },
        AVEN_HTTPS_PORT: { label: t("HTTPS 포트"), placeholder: "443", inputMode: "numeric" },
        AVEN_TLS_CERT: { label: t("서버 TLS 인증서 경로"), hint: t("인증서와 개인 키의 파일 경로를 함께 설정하세요.") },
        AVEN_TLS_KEY: { label: t("서버 TLS 개인 키 경로") },
        AVEN_TRUSTED_PROXIES: { label: t("신뢰할 프록시"), hint: t("프록시 IP 또는 CIDR을 쉼표로 구분하세요.") },
        AVEN_SELF_ROUTE: { label: t("프록시를 통한 대시보드 연결"), hint: t("서버의 공개 HTTPS 주소를 aven-server로 연결합니다."), choices: onOff },
        AVEN_TCP_PROXY_DOMAIN: { label: t("TCP 프록시 호스트") },
        AVEN_TCP_PORT_MIN: { label: t("TCP 프록시 시작 포트"), placeholder: "20000", inputMode: "numeric" },
        AVEN_TCP_PORT_MAX: { label: t("TCP 프록시 끝 포트"), placeholder: "29999", inputMode: "numeric" },
        AVEN_EXTERNAL_UPSTREAMS: { label: t("외부 업스트림"), hint: t("aven-proxy가 보낼 수 있는 Aven 밖의 upstream(host:port, 쉼표로 구분).") },
        AVEN_PROXY_NETWORKS: { label: t("추가 Docker 네트워크"), hint: t("aven-proxy를 더 붙일 docker 네트워크(쉼표로 구분).") },
      } },
      { title: t("노드 간 네트워크"), fields: {
        AVEN_MESH: { label: t("사설망 연결"), defaultLabel: t("기본값 (자동)"), choices: [["auto", t("사설 IP가 있으면 연결")], ...onOff] },
        AVEN_PRIVATE_ADDRESS: { label: t("노드의 사설 IP") },
        AVEN_MESH_PORT: { label: t("사설망 포트"), placeholder: "7443", inputMode: "numeric" },
        AVEN_NETWORK_LOGS: { label: t("DNS 및 네트워크 흐름 로그"), choices: onOff },
      } },
    ],
  },
  {
    id: "github", label: "GitHub", aliases: "github oauth repository",
    groups: [{ fields: {
      AVEN_GITHUB_CLIENT_ID: { label: t("OAuth 앱 클라이언트 ID") },
      AVEN_GITHUB_CLIENT_SECRET: { label: t("OAuth 앱 클라이언트 시크릿") },
      AVEN_GITHUB_WEBHOOK_SECRET: { label: t("웹훅 서명 시크릿") },
      AVEN_GITHUB_TOKEN: { label: t("대체 액세스 토큰"), hint: t("GitHub 연결이 없을 때 쓰는 대체 토큰.") },
      AVEN_GITHUB_API_URL: { label: t("GitHub API 주소"), placeholder: "https://api.github.com", inputMode: "url" },
      AVEN_ALLOW_FILE_REPO: { label: t("로컬 파일 저장소 허용"), flag: "nonempty" },
    } }],
  },
  {
    id: "mail", label: t("메일"), aliases: "mail email smtp",
    groups: [{ fields: {
      AVEN_SMTP_HOST: { label: t("SMTP 서버 주소"), placeholder: "smtp.example.com" },
      AVEN_SMTP_FROM: { label: t("보내는 사람 주소"), hint: t("SMTP 서버를 사용할 때 필요한 발신 주소입니다."), placeholder: "Aven <aven@example.com>" },
      AVEN_SMTP_TLS: { label: t("메일 연결 보안"), defaultLabel: t("기본값 (STARTTLS)"), choices: [["starttls", "STARTTLS"], ["tls", "TLS"], ["none", t("암호화 안 함")]] },
      AVEN_SMTP_PORT: { label: t("SMTP 포트"), hint: t("기본 포트는 STARTTLS 587, TLS 465, 평문 25입니다."), inputMode: "numeric" },
      AVEN_SMTP_USERNAME: { label: t("SMTP 사용자 이름") },
      AVEN_SMTP_PASSWORD: { label: t("SMTP 비밀번호") },
    } }],
  },
  {
    id: "advanced", label: t("고급"), aliases: "advanced environment variables",
    groups: [
      { title: t("서버 운영"), fields: {
        AVEN_DEBUG: { label: t("디버그 로그"), flag: "nonempty" },
        AVEN_OTLP_ENDPOINT: { label: t("OTLP 전송 대상") },
        AVEN_OTLP_LISTEN: { label: t("OTLP 수신 주소") },
        AVEN_TRACE_RETENTION: { label: t("트레이스 보관 기간"), placeholder: "168h" },
        AVEN_NOTIFY_ALLOW_PRIVATE: { label: t("사설 주소로 알림 허용"), flag: "one" },
        AVEN_CLOUDFLARE_API_URL: { label: t("Cloudflare API 주소"), inputMode: "url" },
      } },
      { title: t("빌드 및 설치"), fields: {
        AVEN_RAILPACK_FRONTEND: { label: t("Railpack 프런트엔드 이미지") },
        AVEN_IAC_RUNNER: { label: t("IaC 실행기"), hint: t("bun, node 또는 실행 파일 경로를 입력하세요.") },
        AVEN_CADDY_BIN: { label: t("Caddy 실행 파일") },
        AVEN_SELF_REPO: { label: t("서버 프로젝트의 기본 저장소") },
        AVEN_SELF_BRANCH: { label: t("서버 프로젝트의 기본 브랜치"), placeholder: "main" },
        AVEN_SELF_PROJECT: { label: t("첫 설치 시 서버 프로젝트 생성"), choices: onOff },
      } },
    ],
  },
];

export const fixedLabels: Record<string, string> = {
  AVEN_DATA: t("데이터 디렉터리"), AVEN_GATEWAY_SECRET_FILE: t("게이트웨이 시크릿 파일"),
  AVEN_AGENT_BIN_DIR: t("에이전트 실행 파일 디렉터리"), AVEN_RAILPACK_BIN: t("Railpack 실행 파일"),
  AVEN_DOCKER_BIN: t("Docker 실행 파일"), DOCKER_HOST: t("Docker 호스트"),
  AVEN_SELF_ENV_FILE: t("서버 환경 파일"), AVEN_SELF_SERVICE: t("서버 서비스 ID"),
};

export const knownFields = new Map(configCategories.flatMap(category => category.groups.flatMap(group =>
  Object.entries(group.fields).map(([name, field]) => [name, { category, field }] as const),
)));
