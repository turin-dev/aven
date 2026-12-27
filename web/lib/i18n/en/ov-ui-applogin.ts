// "Aven 로그인 필요"(도메인 앞에 두는 Aven 로그인) 화면의 영어 사전.
const en: Record<string, string> = {
  "Aven 로그인": "Aven login",
  "Aven 로그인 필요": "Require Aven login",
  "켜면 이 프로젝트를 볼 수 있는 Aven 사용자만 앱을 엽니다(제한된 환경은 프로젝트 관리자만). 평소의 로그인(SAML, 패스키, 2단계 인증)을 거칩니다. 로그인하지 않은 API 호출과 WebSocket은 401을 받습니다.":
    "When on, only Aven users who can view this project can open the app (project admins only in a restricted environment). They use the normal sign-in, including SAML, passkeys and two-factor authentication. API calls and WebSockets without a login get 401.",
  "리다이렉트 도메인에는 Aven 로그인을 켤 수 없습니다.": "A redirect domain cannot require Aven login.",
  "HTTPS가 필요합니다. TLS 모드를 바꾸거나, 앞단이 TLS를 끝낸다면 X-Forwarded-Proto 신뢰를 켜세요.":
    "HTTPS is required. Change the TLS mode, or trust X-Forwarded-Proto if a proxy in front terminates TLS.",
  "Aven 로그인 끄기": "Turn off Aven login",
  "{host}에 누구나 로그인 없이 접속할 수 있게 됩니다.": "Anyone will be able to open {host} without signing in.",
  "앱에 사용자 정보 전달": "Send user details to the app",
  "앱에 로그인한 사용자 정보를 {header} 헤더로 전달": "Send the signed-in user to the app in {header} headers",
  "로그인 없이 여는 경로(한 줄에 하나, 예: /webhooks/*). 이 경로는 누구나 부를 수 있으니 앱이 서명을 직접 확인해야 합니다.":
    "Paths open without a login (one per line, e.g. /webhooks/*). Anyone can call them, so the app must verify signatures itself.",
  "/*는 도메인 전체를 엽니다. 대신 Aven 로그인을 끄세요.": "/* opens the whole domain. Turn off Aven login instead.",
  "경로를 확인하세요: {path} (영문, 숫자, - . _ ~와 /만, 끝의 /*는 그 아래 전체)": "Check this path: {path} (letters, digits, - . _ ~ and / only; a trailing /* covers everything below)",
  "공개 경로는 20개까지 둘 수 있습니다": "You can list up to 20 public paths",
  "공개 경로 저장": "Save public paths",
};

export default en;
