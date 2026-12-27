// 알림 채널(Telegram)과 인증서 알림: components/NotificationSettings.tsx, app/(main)/settings/page.tsx.
const en: Record<string, string> = {
  "인증서 문제": "Certificate problems",
  "봇 토큰": "Bot token",
  "@BotFather가 준 토큰입니다. 암호화해 저장하고 다시 보여 주지 않습니다.": "The token from @BotFather. It is stored encrypted and never shown again.",
  "토큰이 설정되어 있습니다. 비워 두면 그대로 둡니다.": "A token is set. Leave this empty to keep it.",
  "봇 토큰을 입력하세요.": "Enter the bot token.",
  "봇 토큰 형식이 올바르지 않습니다(숫자:키).": "The bot token is not valid (number:key).",
  "채팅 ID": "Chat ID",
  "숫자 ID(그룹은 음수) 또는 @채널이름. 봇을 먼저 그 채팅에 추가하세요.": "A numeric ID (negative for groups) or @channelname. Add the bot to the chat first.",
  "채팅 ID를 입력하세요.": "Enter the chat ID.",
  "채팅 ID는 숫자이거나 @채널이름이어야 합니다.": "The chat ID must be a number or @channelname.",
  "토픽 ID (선택)": "Topic ID (optional)",
  "포럼 그룹에서 메시지를 올릴 토픽입니다.": "The topic to post to in a forum group.",
  "토픽 ID는 1 이상의 정수여야 합니다.": "The topic ID must be a whole number of 1 or more.",
  "토픽 {id}": "topic {id}",
  "프로젝트 이벤트를 webhook, Slack, Discord, Telegram, 이메일로 보냅니다.": "Sends project events via webhook, Slack, Discord, Telegram, or email.",
};

export default en;
