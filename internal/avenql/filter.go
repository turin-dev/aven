package avenql

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Event는 이벤트 소스의 기록 하나다.
type Event struct {
	Time time.Time
	// Key는 같은 시각의 이벤트 순서를 정하는 값이다(같은 이벤트는 같은 Key).
	Key string
	// Values는 내장 이름과 행 열의 값이다: string, float64, 또는 JSON 열의 값.
	// service는 서비스 이름이고 service_id가 그 ID다.
	Values map[string]any
	// Message는 logs, build_logs의 메시지 검색 대상이다.
	Message string
	// Custom은 @이름으로 읽는 애플리케이션 데이터다(구조화 로그 키, span 속성).
	Custom map[string]any
	// Resource는 span에 속성이 없을 때 찾아보는 리소스 속성이다.
	Resource map[string]any
	// FlatKeys면 Custom의 키는 점이 든 평평한 이름이다(span 속성).
	FlatKeys bool
}

// textMatcher는 =, != (와일드카드 *)와 =~, !~ 의 텍스트 비교 함수다.
func textMatcher(v Value, fold bool) func(string) bool {
	if !v.Wild() {
		want := v.Text
		if fold {
			return func(s string) bool { return strings.EqualFold(s, want) }
		}
		return func(s string) bool { return s == want }
	}
	quoted := make([]string, len(v.Parts))
	for i, p := range v.Parts {
		quoted[i] = regexp.QuoteMeta(p)
	}
	expr := "(?s)^" + strings.Join(quoted, ".*") + "$"
	if fold {
		expr = "(?i)" + expr
	}
	re := regexp.MustCompile(expr)
	return re.MatchString
}

// matchFilter는 이벤트가 필터와 맞는지다. nil 필터는 모든 이벤트와 맞는다.
func matchFilter(n FilterNode, ev *Event) bool {
	switch f := n.(type) {
	case nil:
		return true
	case *AndFilter:
		for _, it := range f.Items {
			if !matchFilter(it, ev) {
				return false
			}
		}
		return true
	case *OrFilter:
		for _, it := range f.Items {
			if matchFilter(it, ev) {
				return true
			}
		}
		return false
	case *NotFilter:
		return !matchFilter(f.Item, ev)
	case *GroupFilter:
		return matchFilter(f.Inner, ev)
	case *MessageFilter:
		return strings.Contains(strings.ToLower(ev.Message), strings.ToLower(f.Text))
	case *Compare:
		return f.match(ev)
	}
	return false
}

func (c *Compare) match(ev *Event) bool {
	negated := c.Op == "!=" || c.Op == "!~"
	var candidates []any
	switch {
	case c.Ref.Any:
		candidates = leafValues(ev.Custom, nil)
		candidates = leafValues(ev.Resource, candidates)
	case c.Ref.Custom:
		if v, ok := customValue(ev, c.Ref.Path); ok {
			candidates = []any{v}
		}
	case c.Ref.Name == "service":
		// 서비스는 이름이나 ID로 고른다.
		for _, k := range []string{"service", "service_id"} {
			if v, ok := ev.Values[k]; ok && v != "" {
				candidates = append(candidates, v)
			}
		}
	default:
		if v, ok := ev.Values[c.Ref.Name]; ok && v != nil && v != "" {
			candidates = []any{v}
		}
	}
	if c.Value.Exists && (c.Op == "=" || c.Op == "!=") {
		return (len(candidates) > 0) != negated
	}
	found := false
	for _, v := range candidates {
		if c.matchValue(v) {
			found = true
			break
		}
	}
	return found != negated
}

// matchValue는 값 하나를 비교한다(부정 연산자도 긍정 쪽으로 본다).
func (c *Compare) matchValue(v any) bool {
	switch c.Op {
	case ">", ">=", "<", "<=":
		n, ok := toNumber(v)
		if !ok {
			return false
		}
		switch c.Op {
		case ">":
			return n > c.number
		case ">=":
			return n >= c.number
		case "<":
			return n < c.number
		}
		return n <= c.number
	case "=", "!=":
		if c.numeric {
			n, ok := toNumber(v)
			return ok && n == c.number
		}
		if c.Ref.Custom && !c.Value.Wild() {
			// 사용자 필드는 숫자 42와 문자열 "42"를 같게 본다.
			if want, err := strconv.ParseFloat(c.Value.Text, 64); err == nil {
				if n, ok := toNumber(v); ok && n == want {
					return true
				}
			}
		}
	}
	return c.matcher(toText(v))
}

func toNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

func toText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	case nil:
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// customValue는 @경로의 값이다.
//
//	logs:  @error.code는 {"error": {"code": …}} 또는 {"error.code": …}, @"error.code"는 평평한 키만, @error."code"는 중첩만.
//	spans: 속성 키는 평평한 이름이라 @http.route와 @"http.route"가 같고, 없으면 리소스 속성을 본다.
func customValue(ev *Event, path []PathSeg) (any, bool) {
	if ev.FlatKeys {
		keyEnd := len(path)
		for i, seg := range path {
			if seg.IsIndex {
				keyEnd = i
				break
			}
		}
		keys := make([]string, keyEnd)
		for i := range keyEnd {
			keys[i] = path[i].Key
		}
		key := strings.Join(keys, ".")
		for _, m := range []map[string]any{ev.Custom, ev.Resource} {
			if v, ok := m[key]; ok {
				return walkPath(v, path[keyEnd:])
			}
		}
		return nil, false
	}
	if v, ok := walkPath(ev.Custom, path); ok {
		return v, true
	}
	allPlain := len(path) > 1
	keys := make([]string, 0, len(path))
	for _, seg := range path {
		if seg.IsIndex || seg.Quoted {
			allPlain = false
			break
		}
		keys = append(keys, seg.Key)
	}
	if allPlain {
		v, ok := ev.Custom[strings.Join(keys, ".")]
		return v, ok
	}
	return nil, false
}

func walkPath(v any, path []PathSeg) (any, bool) {
	for _, seg := range path {
		switch x := v.(type) {
		case map[string]any:
			if seg.IsIndex {
				return nil, false
			}
			next, ok := x[seg.Key]
			if !ok {
				return nil, false
			}
			v = next
		case []any:
			if !seg.IsIndex {
				return nil, false
			}
			i := seg.Index
			if i < 0 {
				i += len(x)
			}
			if i < 0 || i >= len(x) {
				return nil, false
			}
			v = x[i]
		default:
			return nil, false
		}
	}
	return v, true
}

func leafValues(v any, out []any) []any {
	switch x := v.(type) {
	case map[string]any:
		for _, e := range x {
			out = leafValues(e, out)
		}
	case []any:
		for _, e := range x {
			out = leafValues(e, out)
		}
	case nil:
	default:
		out = append(out, x)
	}
	return out
}

// ---- 로그 줄 ----

// ParseLogLine은 런타임 로그 한 줄에서 메시지, 정규화한 level, 구조화 로그 키를 꺼낸다.
// JSON 객체 줄이면 message(또는 msg) 키가 메시지이고 level(severity, lvl, levelname) 키가 level이다.
// 그 밖의 줄은 stderr이거나 error, fatal, panic이 들어 있으면 error, 아니면 info다.
func ParseLogLine(raw, stream string) (message, level string, attrs map[string]any) {
	message = raw
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		d := json.NewDecoder(strings.NewReader(trimmed))
		d.UseNumber()
		if d.Decode(&attrs) == nil && attrs != nil {
			for _, k := range []string{"message", "msg"} {
				if s, ok := attrs[k].(string); ok {
					message = s
					break
				}
			}
			for _, k := range []string{"level", "severity", "lvl", "levelname", "log.level"} {
				if l := normalizeLevel(attrs[k]); l != "" {
					return message, l, attrs
				}
			}
		} else {
			attrs = nil
		}
	}
	return message, plainLevel(raw, stream == "stderr"), attrs
}

// BuildLogLevel은 빌드 로그 한 줄의 level이다.
func BuildLogLevel(line string) string { return plainLevel(line, false) }

func plainLevel(line string, stderr bool) string {
	l := strings.ToLower(line)
	if stderr || strings.Contains(l, "error") || strings.Contains(l, "fatal") || strings.Contains(l, "panic") {
		return "error"
	}
	return "info"
}

// normalizeLevel은 구조화 로그의 level 값을 debug, info, warn, error 중 하나로 바꾼다(모르면 "").
// pino 같은 숫자 level(10 trace … 60 fatal)도 읽는다.
func normalizeLevel(v any) string {
	if n, ok := toNumber(v); ok {
		if _, isString := v.(string); !isString {
			switch {
			case n >= 50:
				return "error"
			case n >= 40:
				return "warn"
			case n >= 30:
				return "info"
			}
			return "debug"
		}
	}
	s, _ := v.(string)
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "trace", "debug", "verbose", "dbg":
		return "debug"
	case "info", "information", "notice", "log", "inf":
		return "info"
	case "warn", "warning", "wrn":
		return "warn"
	case "error", "err", "fatal", "critical", "crit", "panic", "alert", "emerg", "emergency", "dpanic":
		return "error"
	}
	return ""
}
