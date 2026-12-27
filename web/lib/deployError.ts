import { t } from "@/lib/i18n";

/** What a failed deployment's raw error means, in words, and what to do about it. The raw text
 *  (git/docker/railpack output) stays available next to it; it is often the only thing that says
 *  *why*, but read alone ("exit status 128: Cloning into …") it told people nothing. */
export type DeployErrorHelp = { summary: string; hint?: string };

export function explainDeployError(raw: string | null | undefined): DeployErrorHelp | null {
  if (!raw) return null;
  const e = raw;
  const ref = /reference "?([^"\s:]+(?::[^"\s]+)?)"?/.exec(e)?.[1];

  if (/docker pull/.test(e) && /(not found|manifest unknown)/i.test(e))
    return {
      summary: ref ? t("이미지 {image}를 찾을 수 없습니다", { image: ref }) : t("이미지를 찾을 수 없습니다"),
      hint: t("이미지 이름과 태그가 맞는지 확인하세요. Docker Hub 공식 이미지는 nginx:alpine처럼 씁니다."),
    };
  if (/docker pull/.test(e) && /(pull access denied|unauthorized|denied: requested access|authentication required)/i.test(e))
    return {
      summary: t("이미지를 받을 권한이 없습니다"),
      hint: t("비공개 이미지라면 프로젝트 설정 › 레지스트리에 인증 정보를 추가하세요. 이미지 이름이 틀려도 이렇게 보입니다."),
    };
  if (/git clone/.test(e) && /Remote branch (\S+) not found|couldn't find remote ref/.test(e)) {
    const branch = /Remote branch (\S+) not found/.exec(e)?.[1];
    return {
      summary: branch ? t("브랜치 {branch}가 저장소에 없습니다", { branch }) : t("브랜치가 저장소에 없습니다"),
      hint: t("설정 › 소스에서 브랜치 이름을 확인하세요."),
    };
  }
  if (/git clone/.test(e) && /(Repository not found|Authentication failed|could not read Username|terminal prompts disabled)/i.test(e))
    return {
      summary: t("저장소에 접근할 수 없습니다"),
      hint: t("주소가 맞는지 확인하세요. 비공개 저장소라면 계정 › GitHub 연결이 필요합니다."),
    };
  if (/could not determine how to build the app/i.test(e))
    return {
      summary: t("어떻게 빌드할지 알아내지 못했습니다"),
      hint: t("지원하는 언어의 프로젝트 파일(package.json, go.mod, requirements.txt 등)이나 Dockerfile이 필요합니다. 모노레포라면 설정 › 소스에서 루트 디렉터리를 지정하세요."),
    };
  if (/시작 직후 종료되었습니다|exited right after/.test(e))
    return {
      summary: t("앱이 시작하자마자 종료됐습니다"),
      hint: t("계속 실행되는 서버 프로세스인지, 시작 명령이 맞는지 로그 보기에서 확인하세요."),
    };
  if (/healthcheck timed out/.test(e))
    return {
      summary: t("헬스체크가 제한 시간 안에 통과하지 못했습니다"),
      hint: t("앱이 PORT 환경 변수의 포트에서 응답하는지, 헬스체크 경로가 맞는지 확인하세요."),
    };
  if (/(clone|build|pull) timed out/.test(e))
    return { summary: t("시간 제한을 넘겨 중단했습니다"), hint: t("네트워크 상태를 확인하고 다시 배포하세요.") };
  if (/no space left on device/i.test(e))
    return { summary: t("서버 디스크가 가득 찼습니다"), hint: t("서버에서 docker system df로 사용량을 보고, 쓰지 않는 이미지와 빌드 캐시를 정리하세요.") };
  return null;
}
