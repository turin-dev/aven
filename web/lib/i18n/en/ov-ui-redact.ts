// Aven Agent의 비밀 가리기 안내: components/AgentSettings.tsx.
const en: Record<string, string> = {
  "보내기 전에 저장된 변수·토큰의 값과 흔한 비밀 형식(클라우드 키, 토큰, 개인 키, URL 비밀번호 등)을 [redacted]로 가립니다. 최선 노력이라 형식이 알려지지 않았거나 인코딩된 비밀은 그대로 전송될 수 있습니다. 이름만으로 비밀인지 알기 어려운 변수는 봉인하면 이름과 상관없이 가립니다.":
    "Before sending, Aven replaces the values of stored variables and tokens, and common secret formats (cloud keys, tokens, private keys, URL passwords and similar), with [redacted]. This is best effort. Secrets in an unknown format or an encoded form can still be sent. Seal a variable to have its value masked even when its name does not look secret.",
};

export default en;
