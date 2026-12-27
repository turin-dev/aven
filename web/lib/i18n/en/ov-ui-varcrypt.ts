const dict: Record<string, string> = {
  "백업에는 master.key가 들어 있지 않습니다. 변수와 비밀값은 master.key로 암호화되어 있어 같은 키가 없으면 복원할 수 없습니다. master.key를 따로 보관하세요.": "Backups do not include master.key. Variables and secrets are encrypted with it, so a backup cannot be restored without the same key. Keep a separate copy of master.key.",
  "변수를 암호화하기 전 사본이라 변수가 평문으로 들어 있습니다. 이전 버전으로 되돌릴 때 필요하니, 새 버전이 잘 도는지 확인한 뒤 지우세요.": "This copy was made before variables were encrypted, so it holds them in plain text. You need it to go back to the previous version. Delete it once the new version works for you.",
  "저장된 변수를 master.key로 암호화했습니다. 이 키를 잃으면 변수를 복구할 수 없으니 서버 밖에 사본을 보관하세요. 암호화 전 DB 사본에는 변수가 평문으로 남아 있습니다.": "Stored variables are now encrypted with master.key. If you lose this key they cannot be recovered, so keep a copy outside the server. The database copy from before encryption still holds variables in plain text.",
  "DB 사본 보기": "View database copies",
  "키를 보관했습니다": "I have stored the key",
};
export default dict;
