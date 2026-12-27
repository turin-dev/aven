// Package redact는 AI 어시스턴트의 모델로 보내는 글에서 비밀을 가린다.
//
// 두 가지를 함께 쓴다: 호출자 범위에서 읽은 실제 비밀 값(Add*)과, 값을 몰라도 모양으로 알아보는 패턴(patterns.go).
// 최선 노력(best effort)이다. 인코딩하거나 잘라 쓴 값, 형식이 알려지지 않은 비밀은 놓칠 수 있다.
package redact

import (
	"bytes"
	"encoding/json"
	"net/url"
	"slices"
	"sort"
	"strings"
)

// Placeholder는 가린 자리에 남기는 글자다. 다시 가려도 결과가 같다.
const Placeholder = "[redacted]"

const (
	// keyLen은 값을 찾을 때 색인으로 쓰는 앞 글자 수이자, 가릴 수 있는 값의 최소 길이다.
	keyLen = 4
	// minLine은 여러 줄 비밀에서 한 줄만으로도 가리는 최소 길이다(로그는 줄마다 따로 저장된다).
	minLine = 12
	// minCut은 잘린 글의 끝에 남은 비밀의 앞부분을 가리는 최소 길이다.
	minCut = 6
)

type literal struct {
	text string
	word bool // 낱말 경계에서만 가린다(짧은 값이 다른 낱말의 일부와 겹치는 것을 막는다)
}

// Redactor는 비밀 값 모음이다. 값을 모두 넣은 뒤에는 여러 goroutine에서 함께 읽어도 된다.
// nil과 New()는 패턴만으로 가린다.
type Redactor struct {
	seen  map[string]bool // 값 → 낱말 경계 여부
	index map[uint32][]literal
	// first는 색인 키의 해시 비트맵이다. 로그의 거의 모든 위치를 map 조회 없이 넘긴다.
	first [1 << 10]uint64
}

func New() *Redactor { return &Redactor{} }

func key4(s string, i int) uint32 {
	return uint32(s[i]) | uint32(s[i+1])<<8 | uint32(s[i+2])<<16 | uint32(s[i+3])<<24
}

func slot(k uint32) (int, uint64) {
	h := (k * 2654435761) >> 16
	return int(h >> 6), 1 << (h & 63)
}

func (r *Redactor) insert(v string, word bool) {
	if len(v) < keyLen || strings.Contains(Placeholder, v) {
		return
	}
	if r.seen == nil {
		r.seen, r.index = map[string]bool{}, map[uint32][]literal{}
	}
	k := key4(v, 0)
	if old, ok := r.seen[v]; ok {
		if old && !word {
			r.seen[v] = false
			for i := range r.index[k] {
				if r.index[k][i].text == v {
					r.index[k][i].word = false
				}
			}
		}
		return
	}
	r.seen[v] = word
	r.index[k] = append(r.index[k], literal{v, word})
	i, bit := slot(k)
	r.first[i] |= bit
}

// add는 값과, 로그·URL·JSON에서 그 값이 나타나는 이스케이프한 모양을 넣는다.
func (r *Redactor) add(v string) {
	v = strings.TrimSpace(v)
	if len(v) < keyLen {
		return
	}
	if strings.ContainsAny(v, "\r\n") {
		for _, line := range strings.FieldsFunc(v, func(c rune) bool { return c == '\n' || c == '\r' }) {
			line = strings.TrimSpace(line)
			if len(line) >= minLine && !strings.HasPrefix(line, "-----") {
				r.variants(line, false)
			}
		}
	}
	r.variants(v, len(v) < 6 || (len(v) < 8 && onlyLetters(v)))
}

func (r *Redactor) variants(v string, word bool) {
	r.insert(v, word)
	// 로그에 JSON으로 적힌 값은 한 번, 잘린 옛 도구 결과 안의 그런 로그는 두 번 이스케이프돼 있다.
	for _, html := range []bool{false, true} {
		once := jsonEscape(v, html)
		r.insert(once, word)
		r.insert(jsonEscape(once, html), word)
	}
	r.insert(url.QueryEscape(v), word)
	r.insert(url.PathEscape(v), word)
	r.insert(strings.TrimPrefix(url.UserPassword("", v).String(), ":"), word)
}

func jsonEscape(v string, html bool) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(html)
	_ = enc.Encode(v)
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(b.String()), "\""), "\"")
}

type span struct{ start, end int }

func alnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// atWord는 s[a:b]가 낱말 경계에 있는지다. 앞의 \n·\t 이스케이프는 글자가 아니라 경계로 본다.
func atWord(s string, a, b int) bool {
	if b < len(s) && alnum(s[b]) {
		return false
	}
	return a == 0 || !alnum(s[a-1]) || (a > 1 && s[a-2] == '\\' && strings.IndexByte("nrt", s[a-1]) >= 0)
}

func (r *Redactor) known(s string, out []span) []span {
	if r == nil || len(r.index) == 0 {
		return out
	}
	for i := 0; i+keyLen <= len(s); i++ {
		k := key4(s, i)
		if w, bit := slot(k); r.first[w]&bit == 0 {
			continue
		}
		end := 0
		for _, l := range r.index[k] {
			if e := i + len(l.text); e > end && strings.HasPrefix(s[i:], l.text) && (!l.word || atWord(s, i, e)) {
				end = e
			}
		}
		if end > 0 {
			out = append(out, span{i, end})
		}
	}
	return out
}

// Text는 s의 비밀을 Placeholder로 바꾼다. 알려진 값과 패턴을 모두 원문에서 찾은 뒤 한꺼번에 바꾸므로,
// 한쪽이 가린 자리 때문에 다른 쪽이 나머지 조각을 놓치지 않는다.
func (r *Redactor) Text(s string) string {
	if len(s) < keyLen {
		return s
	}
	spans := patternSpans(s, r.known(s, nil))
	if len(spans) == 0 {
		return s
	}
	// 이미 가린 자리는 통째로 한 구간이다(여러 번 가려도 늘어나지 않는다).
	for i := 0; ; {
		j := strings.Index(s[i:], Placeholder)
		if j < 0 {
			break
		}
		spans = append(spans, span{i + j, i + j + len(Placeholder)})
		i += j + len(Placeholder)
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for i := 0; i < len(spans); {
		start, end := spans[i].start, spans[i].end
		for i++; i < len(spans) && spans[i].start < end; i++ {
			end = max(end, spans[i].end)
		}
		b.WriteString(s[last:start])
		b.WriteString(Placeholder)
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

type jsonString struct {
	start, end int // 따옴표를 포함한 위치
	key        string
	isKey      bool
	val        string
}

// jsonStrings는 올바른 JSON에서 문자열을 차례로 뽑는다. key는 값이 속한 가장 가까운 객체 키다.
func jsonStrings(raw []byte) []jsonString {
	var out []jsonString
	key := ""
	for i := 0; i < len(raw); i++ {
		if raw[i] != '"' {
			continue
		}
		start, escaped := i, false
		for i++; i < len(raw) && raw[i] != '"'; i++ {
			if raw[i] == '\\' {
				escaped = true
				i++
			}
		}
		if i >= len(raw) {
			break
		}
		t := jsonString{start: start, end: i + 1, key: key}
		if escaped {
			_ = json.Unmarshal(raw[start:i+1], &t.val)
		} else {
			t.val = string(raw[start+1 : i])
		}
		j := i + 1
		for j < len(raw) && (raw[j] == ' ' || raw[j] == '\n' || raw[j] == '\t' || raw[j] == '\r') {
			j++
		}
		if j < len(raw) && raw[j] == ':' {
			t.isKey, key = true, t.val
		}
		out = append(out, t)
	}
	return out
}

// JSON은 JSON 안의 문자열을 풀어서 가리고 다시 적는다. 키 순서와 숫자는 그대로다. JSON이 아니면 글로 다룬다.
func (r *Redactor) JSON(raw []byte) []byte {
	if !json.Valid(raw) {
		return []byte(r.Text(string(raw)))
	}
	tokens := jsonStrings(raw)
	masked := make([]string, len(tokens))
	groups := map[string][]int{}
	truncated := bytes.Contains(raw, []byte(`"truncated":true`))
	for i, t := range tokens {
		masked[i] = t.val
		if !t.isKey {
			groups[t.key] = append(groups[t.key], i)
		}
	}
	// 로그는 한 줄이 한 문자열이다. 같은 키의 값을 이어서 봐야 여러 줄에 걸친 개인 키를 알아본다.
	for _, g := range groups {
		lines := make([]string, len(g))
		for n, i := range g {
			lines[n] = tokens[i].val
		}
		maskKeyLines(lines)
		for n, i := range g {
			masked[i] = lines[n]
		}
	}
	var b bytes.Buffer
	last := 0
	for i, t := range tokens {
		v := masked[i]
		if !t.isKey && secretField(t.key, v) {
			v = Placeholder
		} else {
			v = r.Text(v)
			if truncated && t.key == "preview" {
				v = r.cutTail(v)
			}
		}
		if v == t.val {
			continue
		}
		q, err := json.Marshal(v)
		if err != nil {
			q = []byte(`"` + Placeholder + `"`)
		}
		b.Write(raw[last:t.start])
		b.Write(q)
		last = t.end
	}
	if last == 0 {
		return raw
	}
	b.Write(raw[last:])
	return b.Bytes()
}

// cutTail은 예전 버전이 가리기 전에 잘라 저장한 결과의 끝에 남은 비밀의 앞부분을 가린다.
func (r *Redactor) cutTail(s string) string {
	if r == nil {
		return s
	}
	best := 0
	for v := range r.seen {
		for n := min(len(v)-1, len(s)); n >= max(minCut, best+1); n-- {
			if s[len(s)-1] == v[n-1] && strings.HasSuffix(s, v[:n]) {
				best = n
				break
			}
		}
	}
	if best == 0 {
		return s
	}
	return s[:len(s)-best] + Placeholder
}

// Contains는 값에 가린 자리가 있는지다. 모델이 가린 글자를 실제 값으로 되돌려 보내는 것을 막을 때 쓴다.
func Contains(v string) bool { return strings.Contains(v, Placeholder) }

func onlyLetters(v string) bool {
	return !slices.ContainsFunc([]byte(v), func(c byte) bool { return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') })
}
