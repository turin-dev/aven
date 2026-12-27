package redact

import (
	"regexp"
	"strings"
)

// before는 토큰 앞의 경계다. \b와 달리 이스케이프한 줄바꿈(\n)과 터미널 색 코드([32m) 뒤도 경계로 본다.
const before = `(?:^|[^A-Za-z0-9_]|\\[nrt]|\[[0-9;]*m)`

// pattern의 group은 가릴 부분의 정규식 그룹 번호다. hints 중 하나도 없는 글에는 정규식을 돌리지 않는다.
// fold면 대소문자를 가리지 않는다: 소문자로 바꾼 사본에서 찾으므로 정규식은 소문자로 적는다((?i)보다 훨씬 빠르다).
type pattern struct {
	re    *regexp.Regexp
	group int
	fold  bool
	hints []string
	// keep이 true를 돌려주면 가리지 않는다.
	keep func(s string, m []int) bool
}

var urlPassRe = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.\-]*://)[^\s:/?#@"'\\<>]*:([^\s"'<>/]+)@`)

var patterns = []pattern{
	{re: pemBodyRe, hints: []string{"PRIVATE KEY"}},
	{re: regexp.MustCompile(`(?:AKIA|ASIA)[0-9A-Z]{16}`), hints: []string{"AKIA", "ASIA"}},
	{re: regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}`), hints: []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"}},
	{re: regexp.MustCompile(`eyJ[A-Za-z0-9_\-]{6,}\.[A-Za-z0-9_\-]{6,}(?:\.[A-Za-z0-9_\-]*){0,3}`), hints: []string{"eyJ"}},
	{re: regexp.MustCompile(`AIza[0-9A-Za-z_\-]{30,}|ya29\.[0-9A-Za-z_\-]{20,}|GOCSPX-[0-9A-Za-z_\-]{20,}`), hints: []string{"AIza", "ya29.", "GOCSPX-"}},
	{re: regexp.MustCompile(`xox[a-z]-[A-Za-z0-9\-]{10,}|xapp-[A-Za-z0-9\-]{10,}|hooks\.slack\.com/(?:services|workflows|triggers)/([A-Za-z0-9/_\-]{10,})`), hints: []string{"xox", "xapp-", "hooks.slack.com"}},
	{re: regexp.MustCompile(`discord(?:app)?\.com/api/(?:v\d+/)?webhooks/\d+/([A-Za-z0-9_\-]{20,})`), group: 1, hints: []string{"/webhooks/"}},
	{re: regexp.MustCompile(before + `((?:sk|rk|pk)_(?:live|test)_[A-Za-z0-9]{10,}|whsec_[A-Za-z0-9+/=]{16,}|sk-[A-Za-z0-9_\-]{20,}|glpat-[A-Za-z0-9_\-]{16,}|npm_[A-Za-z0-9]{30,}|hf_[A-Za-z0-9]{30,}|do[opr]_v1_[a-f0-9]{40,}|SG\.[A-Za-z0-9_\-]{16,}\.[A-Za-z0-9_\-]{16,}|pypi-[A-Za-z0-9_\-]{30,}|aven_(?:(?:at|rt|code|req|secret)_)?[A-Za-z0-9._\-]{30,}|dh_[A-Za-z0-9]{40,})`), group: 1,
		hints: []string{"_live_", "_test_", "whsec_", "sk-", "glpat-", "npm_", "hf_", "_v1_", "SG.", "pypi-", "aven_", "dh_"}},
	{re: urlPassRe, group: 2, hints: []string{"://"}},
	{re: regexp.MustCompile(`://([^\s:/?#@"'\\<>]{16,})@`), group: 1, hints: []string{"://"}},
	{re: regexp.MustCompile(`[?&](?:sig|signature|x-amz-signature|x-amz-credential|x-goog-signature|key|code|auth)=([^&\s"'\\<>]+)`), group: 1, fold: true,
		hints: []string{"sig=", "signature=", "credential=", "?key=", "&key=", "?code=", "&code=", "?auth=", "&auth="}, keep: func(s string, m []int) bool { return trivial(s[m[2]:m[3]], 8, 8) }},
	// Authorization: Bearer x, "authorization":"Basic x", map[Authorization:[Bearer x]]
	{re: regexp.MustCompile(`authorization\\*["']?[ \t]{0,4}[:=][ \t]{0,4}[\[\\"']*(?:(bearer|basic|token|digest|negotiate|apikey|aws4-hmac-sha256)[ \t]+)?([^\s"'\\,;\]]+)`), group: 2, fold: true,
		hints: []string{"authorization"}, keep: func(s string, m []int) bool {
			v := s[m[4]:m[5]]
			return trivial(v, 4, 4) || (m[2] < 0 && prose(v))
		}},
	{re: regexp.MustCompile(`(?:bearer|basic)[ \t]+([A-Za-z0-9._~+/=\-]{12,})`), group: 1, fold: true,
		hints: []string{"bearer", "basic"}, keep: func(s string, m []int) bool { return prose(s[m[2]:m[3]]) }},
	{re: regexp.MustCompile(`cookie\\*["']?[ \t]{0,4}[:=][ \t]{0,4}[\[\\"']*([^\s=;"'\\]+=[^"'\\\r\n]+)`), group: 1, fold: true, hints: []string{"cookie"}},
	// --password hunter2
	{re: regexp.MustCompile(`--?[a-z0-9\-]*(?:password|passwd|token|secret|api-?key)[a-z0-9\-]*[ \t]+["']?([^\s"'\-][^\s"']*)`), group: 1, fold: true,
		hints: []string{"password ", "passwd ", "token ", "secret ", "key ", "password\t", "token\t"}, keep: func(s string, m []int) bool { return trivial(s[m[2]:m[3]], 4, 4) }},
	// ALTER USER … PASSWORD 'x', IDENTIFIED BY 'x'
	{re: regexp.MustCompile(`(?:password|identified by)[ \t]+\\*['"]([^'"\\]+)`), group: 1, fold: true,
		hints: []string{"password ", "identified by"}, keep: func(s string, m []int) bool { return trivial(s[m[2]:m[3]], 4, 4) }},
}

// assignRe는 password=…, "token": "…" 꼴이다: 1 이름, 2 이름의 나머지, 3 구분자, 4 값(따옴표 포함 가능).
// 흔한 낱말이 많아 글 전체에 돌리지 않고 assignWords를 찾은 자리에서만 맞춰 본다.
var assignRe = regexp.MustCompile(`^(passwords?|passwd|passphrase|pass|pwd|secret|token|(?:api|access|private|account|encryption|signing|master|auth)[_\-]?key|credentials?)([\w.\-]*)(\\*["']?[ \t]{0,4}(?:=>|[:=])[ \t]{0,4})("(?:[^"\\]|\\.)*"?|'(?:[^'\\]|\\.)*'?|\\+"(?:[^"\\]|\\[^"])*|(?:[^\s"'\\;&<>]|\\[^nrt"'\s])+)`)

var assignWords = []string{"pass", "pwd", "secret", "token", "credential", "api", "access", "private", "account", "encryption", "signing", "master", "auth"}

// assignWindow는 이름, 구분자, 값을 찾아보는 길이다. 값이 더 길면 나머지 전체에서 다시 찾는다.
const assignWindow = 512

// maxName은 이름으로 보는 최대 길이다. 이보다 긴 낱말은 이름이 아니다.
const maxName = 128

func nameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-'
}

func assignSpans(s, lower string, out []span) []span {
	for _, word := range assignWords {
		nameEnd := 0 // 지금 낱말의 끝. 한 낱말 안에 word가 여러 번 있어도 한 번만 찾는다
		for at := 0; ; {
			i := strings.Index(lower[at:], word)
			if i < 0 {
				break
			}
			i += at
			at = i + len(word)
			if at > nameEnd {
				for nameEnd = at; nameEnd < len(lower) && nameByte(lower[nameEnd]); nameEnd++ {
				}
			}
			if nameEnd-i > maxName || nameEnd == len(lower) || strings.IndexByte("\\\"' \t:=", lower[nameEnd]) < 0 {
				continue
			}
			end := min(len(s), i+assignWindow)
			m := assignRe.FindStringSubmatchIndex(lower[i:end])
			long := m != nil && m[1] == end-i && end < len(s)
			if long {
				end = len(s)
				m = assignRe.FindStringSubmatchIndex(lower[i:])
			}
			if m == nil {
				continue
			}
			if keepAssigned(s[i:end], m) {
				if long {
					at = max(at, i+m[1]) // 긴 값을 되풀이해 읽지 않는다
				}
				continue
			}
			a, b := i+m[8], i+m[9]
			for a < b && strings.IndexByte("\\\"'", s[a]) >= 0 { // 따옴표는 남긴다
				a++
			}
			if b > a && (s[b-1] == '"' || s[b-1] == '\'') {
				b--
			}
			if a < b {
				out = append(out, span{a, b})
			}
			at = max(at, b)
		}
	}
	return out
}

// lowerASCII는 바이트 위치가 원문과 같은 소문자 사본이다(strings.ToLower는 길이를 바꿀 수 있다).
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

var plainFieldRe = regexp.MustCompile(`(?i)(?:[_.\-]|^)(url|uri|host|endpoint|port|file|path|dir|name|user|username|type|alg|algorithm|method|ttl|expiry|expires|expires_in|expires_at|length|size|count|limit|prefix|version|enabled)$`)
var shellRefRe = regexp.MustCompile(`^(?:\$\{[^}]*\}+|\$[A-Z_][A-Z0-9_]*|\$\([^)]*\)|%[A-Z_]+%)$`)

// prose는 "token: invalid"의 invalid처럼 비밀이 아니라 문장의 낱말로 보이는지다.
func prose(v string) bool {
	v = strings.TrimRight(v, ".,:;!?)]}")
	if len(v) < 4 {
		return true
	}
	inner := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c >= '0' && c <= '9' || strings.IndexByte("!@#$%^&*+=~", c) >= 0 {
			return false
		}
		if i > 0 && c >= 'A' && c <= 'Z' {
			inner = true
		}
	}
	return !(inner && strings.ToUpper(v) != v)
}

func keepAssigned(s string, m []int) bool {
	word, rest := strings.ToLower(s[m[2]:m[3]]), s[m[4]:m[5]]
	v := s[m[8]:m[9]]
	quoted := strings.ContainsAny(v[:1], "\"'\\")
	v = strings.Trim(v, "\"'\\")
	if notSecretValue(word, rest, v) {
		return true
	}
	return !quoted && strings.Contains(s[m[6]:m[7]], ":") && prose(v)
}

func notSecretValue(word, rest, v string) bool {
	if word == "pass" && rest != "" && alnum(rest[0]) {
		return true // passed, passenger
	}
	if plainFieldRe.MatchString(rest) || shellRefRe.MatchString(v) || (word == "pwd" && strings.HasPrefix(v, "/")) {
		return true
	}
	digits := 8 // max_tokens: 128000
	if strings.HasPrefix(word, "pass") || word == "pwd" {
		digits = 4
	}
	return trivial(strings.TrimRight(v, ",.)]}"), 4, digits)
}

var secretFieldRe = regexp.MustCompile(`(?i)(passwords?|passwd|passphrase|pass|pwd|secret|token|(?:api|access|private|account|encryption|signing|master|auth)[_\-]?key|credentials?)([\w.\-]*)$`)

// secretField는 JSON 객체에서 이름이 비밀인 필드의 값인지다({"DB_PASSWORD": "…"}).
func secretField(key, v string) bool {
	if v == "" || len(key) > 200 {
		return false
	}
	m := secretFieldRe.FindStringSubmatch(key)
	return m != nil && !notSecretValue(strings.ToLower(m[1]), m[2], v)
}

func hasHint(s string, hints []string) bool {
	for _, h := range hints {
		if strings.Contains(s, h) {
			return true
		}
	}
	return false
}

func patternSpans(s string, out []span) []span {
	lower := lowerASCII(s)
	out = assignSpans(s, lower, out)
	for _, p := range patterns {
		text := s
		if p.fold {
			text = lower
		}
		if !hasHint(text, p.hints) {
			continue
		}
		for _, m := range p.re.FindAllStringSubmatchIndex(text, -1) {
			if p.keep != nil && p.keep(s, m) {
				continue
			}
			a, b := m[2*p.group], m[2*p.group+1]
			if a < 0 || a == b {
				continue
			}
			out = append(out, span{a, b})
		}
	}
	return out
}

var (
	keyBeginRe = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
	keyEndRe   = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
	keyBodyRe  = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
)

const maxKeyLines = 200

// keyBody는 줄 끝의 base64 조각이 시작하는 위치다. 개인 키 본문처럼 보이지 않으면 -1이다.
func keyBody(line string) int {
	line = strings.TrimRight(line, " \t\r")
	i := strings.LastIndexAny(line, " \t") + 1
	if f := line[i:]; !keyBodyRe.MatchString(f) || (len(f) < 16 && i > 0) {
		return -1
	}
	return i
}

// maskKeyLines는 줄마다 나뉜 개인 키를 가린다. 로그의 끝부분만 읽어 BEGIN이나 END가 잘린 경우도 다룬다.
func maskKeyLines(lines []string) {
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if !strings.Contains(line, "PRIVATE KEY") {
			// 표시가 모두 잘린 본문: PEM(64), MIME(76), OpenSSH(70)의 꽉 찬 줄
			t := strings.TrimRight(line, " \t\r")
			f := t[strings.LastIndexAny(t, " \t")+1:]
			if (len(f) == 64 || len(f) == 70 || len(f) == 76) && keyBodyRe.MatchString(f) &&
				strings.ContainsAny(f, "0123456789") && strings.ToLower(f) != f && strings.ToUpper(f) != f {
				lines[i] = t[:len(t)-len(f)] + Placeholder
			}
			continue
		}
		begins, ends := keyBeginRe.FindAllStringIndex(line, -1), keyEndRe.FindStringIndex(line)
		if len(begins) > 0 {
			b := begins[len(begins)-1]
			if keyEndRe.MatchString(line[b[1]:]) {
				continue // 한 줄에 다 있으면 Text가 가린다
			}
			end := -1
			for j := i + 1; j < len(lines) && j <= i+maxKeyLines; j++ {
				if keyEndRe.MatchString(lines[j]) {
					end = j
					break
				}
			}
			lines[i] = line[:b[0]] + Placeholder
			if end >= 0 {
				for j := i + 1; j < end; j++ {
					lines[j] = Placeholder
				}
				lines[end] = Placeholder + lines[end][keyEndRe.FindStringIndex(lines[end])[1]:]
				i = end
				continue
			}
			for j := i + 1; j < len(lines); j++ {
				at := keyBody(lines[j])
				if at < 0 && lines[j] != "" && !strings.Contains(lines[j], "Proc-Type:") && !strings.Contains(lines[j], "DEK-Info:") {
					break
				}
				short := at >= 0 && len(strings.TrimSpace(lines[j][at:])) < 16
				lines[j] = lines[j][:max(at, 0)] + Placeholder
				i = j
				if short {
					break // 짧은 줄은 본문의 마지막 줄뿐이다
				}
			}
			continue
		}
		if ends != nil {
			for j := i - 1; j >= 0 && j >= i-maxKeyLines; j-- {
				if lines[j] == Placeholder || strings.HasSuffix(lines[j], " "+Placeholder) {
					continue
				}
				at := keyBody(lines[j])
				if at < 0 || (j < i-1 && len(strings.TrimSpace(lines[j][at:])) < 16) {
					break
				}
				lines[j] = lines[j][:at] + Placeholder
			}
			lines[i] = Placeholder + line[ends[1]:]
		}
	}
}
