package redact

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"

	"github.com/turin-dev/aven/internal/catalog"
)

const (
	minSealed = 4 // 사용자가 직접 비밀이라고 표시한 값
	minNamed  = 6 // 이름이 비밀처럼 생긴 변수의 값
)

var (
	// catalog.LooksSecret이 보는 이름에 더해 비밀로 다루는 이름.
	secretNameRe = regexp.MustCompile(`(?i)PASS|PWD|CREDENTIAL|SALT|WEBHOOK|DSN`)
	// 비밀에 관한 설정이지만 값 자체는 비밀이 아닌 이름(TOKEN_URL, SECRET_FILE …). 값의 모양은 그래도 본다.
	plainNameRe = regexp.MustCompile(`(?i)[_.-](URL|URI|HOST|HOSTNAME|ENDPOINT|PORT|FILE|PATH|DIR|NAME|USER|USERNAME|TYPE|ALG|ALGORITHM|METHOD|TTL|EXPIRY|EXPIRES|EXPIRES_IN|LENGTH|SIZE|COUNT|LIMIT|PREFIX|REGION|VERSION|ENABLED)$`)
	hashNameRe  = regexp.MustCompile(`(?i)SHA|COMMIT|DIGEST|CHECKSUM|VERSION`)
	// Aven의 리소스 ID(store.NewID). 가리면 모델이 도구를 부를 수 없다.
	resourceIDRe = regexp.MustCompile(`^[a-z]{1,5}_[a-z2-7]{13}$`)
	hostLikeRe   = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+(:\d+)?$`)
	pemBodyRe    = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|\z)`)
)

// trivialWords는 비밀 자리에 있어도 가리지 않는 흔한 값이다. 가리면 비밀은 못 지키면서 글만 읽을 수 없게 된다.
var trivialWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`true false yes no on off none null nil undefined empty unset default auto
		enabled disabled enable disable required optional missing invalid valid expired hidden masked redacted sealed
		password passwd secret token user username admin root guest test testing example changeme change_me
		postgres postgresql mysql mariadb mongo mongodb redis localhost public private
		production prod development dev staging local debug info warn warning error trace
		bearer basic string number boolean object value http https trust <sealed> •••`) {
		m[w] = true
	}
	return m
}()

// trivial은 가리지 않을 짧거나 흔한 값인지다. digits는 숫자만 있는 값을 비밀로 보는 최소 자릿수다(포트, 시간, 개수를 피한다).
func trivial(v string, minLen, digits int) bool {
	if len(v) < minLen || trivialWords[strings.ToLower(v)] || resourceIDRe.MatchString(v) {
		return true
	}
	if strings.Trim(v, v[:1]) == "" { // 같은 글자만 되풀이(****, ----)
		return true
	}
	return len(v) < digits && strings.Trim(v, "0123456789.") == ""
}

// AddSecret은 그 자체로 비밀인 값(토큰, 비밀번호, 개인 키)을 넣는다.
func (r *Redactor) AddSecret(v string) {
	if v = strings.TrimSpace(v); !trivial(v, minNamed, 8) {
		r.add(v)
	}
}

// AddVariable은 환경변수 하나를 넣는다. 봉인한 값과 이름이 비밀처럼 생긴 값은 흔한 값만 빼고 모두 가리고,
// 나머지는 값이 자격 증명처럼 보일 때만 가린다(LOG_LEVEL=debug 같은 설정까지 가리면 로그를 읽을 수 없다).
func (r *Redactor) AddVariable(key, value string, sealed bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	r.addURLPasswords(value)
	if strings.Contains(value, "${{") {
		return // 참조는 가리키는 변수와 배포에 넣은 값에서 따로 읽는다
	}
	if sealed {
		if !trivial(value, minSealed, 6) {
			r.add(value)
		}
		r.addJSONLeaves(value, 0)
		return
	}
	named := (catalog.LooksSecret(key, "") || secretNameRe.MatchString(key)) &&
		(!plainNameRe.MatchString(key) || strings.Contains(strings.ToUpper(key), "WEBHOOK"))
	if json.Valid([]byte(value)) && strings.HasPrefix(value, "{") {
		// 서비스 계정 파일 같은 JSON은 값마다 자기 이름으로 판단한다.
		if named {
			r.variants(value, false)
		}
		r.addJSONLeaves(value, 0)
		return
	}
	if named {
		if !trivial(value, minNamed, 8) {
			r.add(value)
		}
		return
	}
	if strings.HasPrefix(strings.ToUpper(key), "AVEN_") || hashNameRe.MatchString(key) {
		return
	}
	for _, m := range pemBodyRe.FindAllString(value, -1) {
		r.add(m)
	}
	for _, m := range catalog.SecretLiterals(value) {
		if m.Reason != "-----BEGIN" {
			r.AddSecret(value[m.Start:m.End])
		}
	}
	if credentialShaped(value) {
		r.AddSecret(value)
	}
}

func (r *Redactor) addJSONLeaves(value string, depth int) {
	if depth > 2 || !strings.HasPrefix(value, "{") || !json.Valid([]byte(value)) {
		return
	}
	for _, t := range jsonStrings([]byte(value)) {
		if t.isKey {
			continue
		}
		if strings.HasPrefix(t.val, "{") {
			r.addJSONLeaves(t.val, depth+1)
			continue
		}
		r.AddVariable(t.key, t.val, false)
	}
}

// addURLPasswords는 연결 문자열 안의 비밀번호를 넣는다. 로그에는 비밀번호만 따로 나오기도 한다.
func (r *Redactor) addURLPasswords(value string) {
	for _, m := range urlPassRe.FindAllStringSubmatchIndex(value, -1) {
		pw := value[m[4]:m[5]]
		if strings.Contains(pw, "${{") {
			continue
		}
		r.AddSecret(pw)
		if plain, err := url.PathUnescape(pw); err == nil && plain != pw {
			r.AddSecret(plain)
		}
	}
}

// credentialShaped는 이름이 평범한 변수의 값이 비밀번호나 키처럼 보이는지다.
func credentialShaped(v string) bool {
	if len(v) < 8 || strings.ContainsAny(v, " \t\r\n/") || hostLikeRe.MatchString(v) {
		return false
	}
	var upper, lower, digits, symbols int
	for i := 0; i < len(v); i++ {
		switch c := v[i]; {
		case c >= '0' && c <= '9':
			digits++
		case c >= 'A' && c <= 'Z':
			upper++
		case c >= 'a' && c <= 'z':
			lower++
		case strings.IndexByte("!@#$%^&*+=~", c) >= 0:
			symbols++
		}
	}
	letters := upper + lower
	switch {
	case digits == 0 || letters == 0:
		return false
	case upper > 0 && lower > 0, symbols > 0:
		return true
	}
	return len(v) >= 16 && letters+digits == len(v) && digits >= 3 && letters >= 3
}
