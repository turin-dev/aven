package prcomment

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"unicode"

	"github.com/turin-dev/aven/internal/store"
)

// 댓글은 PR을 보는 누구나 읽는다. 서비스 이름, 정해진 상태 문구, 공개 도메인, 대시보드 링크만 넣고
// 변수 값, 배포 오류 문구(Deployment.Error), 커밋 메시지는 넣지 않는다.

const (
	maxRows    = 100
	maxBytes   = 60000 // 표가 이만큼 커지면 멈춘다(GitHub 댓글은 65536자까지)
	maxDomains = 3
)

// row는 표의 한 줄(서비스 하나)이다.
type row struct {
	service string
	inst    *store.Instance
	dep     *store.Deployment // 최신 배포(없으면 nil)
}

// escape는 이름을 Markdown과 HTML 어디서도 문법으로 읽히지 않게 바꾼다. 글자와 숫자, 공백, '-'만 그대로 두고 나머지는
// 문자 참조(&#124;)로 쓴다. 역슬래시 이스케이프는 @멘션과 #번호 링크를 막지 못하므로(렌더링 뒤에 처리된다) code()로 감싸 쓴다.
func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		case unicode.Is(unicode.C, r) || r == unicode.ReplacementChar: // 제어 문자, 방향 바꿈 문자
		case r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			fmt.Fprintf(&b, "&#%d;", r)
		}
	}
	return b.String()
}

// code는 이름을 <code>로 감싼다. GitHub는 code 안의 멘션과 이슈 번호를 링크로 만들지 않는다.
func code(s string) string { return "<code>" + escape(s) + "</code>" }

// statusText는 서비스 상태를 정해진 문구로 바꾼다.
func statusText(in *store.Instance, d *store.Deployment) string {
	if d == nil {
		return "Not deployed"
	}
	text := ""
	switch d.Status {
	case store.DepWaiting:
		return waitingText(d.Gate)
	case store.DepQueued:
		return "Queued"
	case store.DepInitializing, store.DepBuilding, store.DepPreDeploy, store.DepDeploying, store.DepHealthchecking:
		return "Deploying"
	case store.DepLive:
		switch in.Status {
		case store.InstOffline:
			return "Stopped"
		case store.InstCrashed:
			return "Crashed"
		}
		return "**Ready**"
	case store.DepCrashed:
		return "Crashed"
	case store.DepRemoved:
		return "Stopped"
	case store.DepFailed:
		text = "**Failed**"
	case store.DepCancelled:
		text = "Cancelled"
	case store.DepSkipped:
		if d.Error == nil || *d.Error == "" { // 집중형 PR 환경에서 바뀌지 않은 서비스
			if in.CurrentDeploymentID == nil {
				return "Not deployed (unchanged, uses the base environment)"
			}
			return "Unchanged"
		}
		text = "Not deployed" // 배포 차단, 정지 등. 이유는 내부 정보라 넣지 않는다
		if strings.HasPrefix(*d.Error, "CI 실패") {
			text = "Not deployed (CI failed)"
		}
	default:
		return "Unknown"
	}
	if in.CurrentDeploymentID != nil && *in.CurrentDeploymentID != d.ID && (in.Status == store.InstOnline || in.Status == store.InstSleeping) {
		text += ", the previous version is still running"
	}
	return text
}

// waitingText는 기다리는 배포의 첫 번째 이유다(deploy/gate.go). 기록이 없으면 CI를 기다리던 배포다.
func waitingText(g *store.DeployGate) string {
	switch {
	case g == nil || g.CI == store.GatePending:
		return "Waiting for CI"
	case g.Approval == store.GatePending:
		return "Waiting for approval"
	}
	return "Waiting for a deploy freeze to end"
}

// previewLinks는 서비스의 공개 주소다. 리다이렉트와 와일드카드 도메인은 열어 볼 주소가 아니라 뺀다.
func previewLinks(in *store.Instance, d *store.Deployment, plainHTTP bool) string {
	if in.CurrentDeploymentID == nil && (d == nil || d.Status == store.DepSkipped) {
		return "–" // 이 환경에 배포한 적이 없다
	}
	var links []string
	for _, dm := range in.Domains {
		if dm.Host == "" || dm.Redirect != nil || strings.Contains(dm.Host, "*") {
			continue
		}
		scheme := "https"
		if (dm.TLS == "off" || (dm.TLS == "" && plainHTTP)) && !dm.TrustForwardedProto {
			scheme = "http"
		}
		u := url.URL{Scheme: scheme, Host: dm.Host, Path: "/"}
		links = append(links, link(escape(dm.Host), u.String()))
		if len(links) == maxDomains {
			break
		}
	}
	if len(links) == 0 {
		return "–"
	}
	return strings.Join(links, "<br>")
}

// link는 HTML 링크다. href는 url 패키지로 인코딩한 값만 받고, 표와 속성을 깨는 문자를 한 번 더 바꾼다.
func link(text, href string) string {
	href = strings.NewReplacer("&", "&amp;", "\"", "%22", "<", "%3C", ">", "%3E", "|", "%7C", "\n", "", "\r", "").Replace(href)
	return `<a href="` + href + `">` + text + "</a>"
}

func logsLink(publicURL string, env *store.Environment, r row) string {
	q := url.Values{}
	q.Set("project", env.ProjectID)
	q.Set("env", env.Name)
	q.Set("svc", r.inst.ServiceID)
	if r.dep != nil && r.dep.Status != store.DepSkipped {
		q.Set("dep", r.dep.ID)
	}
	return link("View logs", strings.TrimRight(publicURL, "/")+"/?"+q.Encode())
}

func renderActive(project string, env *store.Environment, rows []row, publicURL string, plainHTTP bool) string {
	sort.Slice(rows, func(i, j int) bool { return rows[i].service < rows[j].service })
	var b strings.Builder
	fmt.Fprintf(&b, "### Aven preview\n\nEnvironment %s of project %s\n\n", code(env.Name), code(project))
	if len(rows) == 0 {
		b.WriteString("This environment has no services.\n")
		return b.String()
	}
	if publicURL != "" {
		b.WriteString("| Service | Status | Preview | Logs |\n| --- | --- | --- | --- |\n")
	} else {
		b.WriteString("| Service | Status | Preview |\n| --- | --- | --- |\n")
	}
	for i, r := range rows {
		line := fmt.Sprintf("| %s | %s | %s |", code(r.service), statusText(r.inst, r.dep), previewLinks(r.inst, r.dep, plainHTTP))
		if publicURL != "" {
			line += " " + logsLink(publicURL, env, r) + " |"
		}
		if i == maxRows || b.Len()+len(line) > maxBytes {
			fmt.Fprintf(&b, "\n%d more services are not shown.\n", len(rows)-i)
			break
		}
		b.WriteString(line + "\n")
	}
	if publicURL != "" {
		b.WriteString("\nThe logs need an Aven account with access to this project.\n")
	}
	return b.String()
}

const (
	removedBody = "### Aven preview\n\nThis preview environment was removed. Its preview URLs no longer work.\n"
	offBody     = "### Aven preview\n\nAven no longer updates this comment because preview comments were turned off for the project.\n"
)
