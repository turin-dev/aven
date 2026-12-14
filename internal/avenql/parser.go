package avenql

import (
	"strconv"
	"strings"
	"time"
)

// MaxQueryLength는 쿼리 길이 상한(바이트)이다.
const MaxQueryLength = 4096

type parser struct {
	src       string
	pos       int
	ambiguous []*ambiguity
}

// ambiguity는 한 단계에서 AND와 OR를 섞은 필터와 그 두 가지 해석이다.
type ambiguity struct {
	node         *OrFilter
	andFirst     FilterNode // (a b) OR c
	orFirst      FilterNode // a (b OR c)
	replacements map[FilterNode]FilterNode
}

type parseFailure struct{ d Diagnostic }

// Parse는 쿼리를 읽는다. 문법 오류는 *Error다.
func Parse(q string) (expr Expr, err error) {
	if len(q) > MaxQueryLength {
		return nil, &Error{[]Diagnostic{errorAt("E_QUERY_TOO_LONG", Span{MaxQueryLength, len(q)}, "the query is %d bytes long; the limit is %d", len(q), MaxQueryLength)}}
	}
	p := &parser{src: q}
	defer func() {
		if r := recover(); r != nil {
			f, ok := r.(parseFailure)
			if !ok {
				panic(r)
			}
			expr, err = nil, &Error{[]Diagnostic{f.d}}
		}
	}()
	p.skipSpace()
	if p.eof() {
		p.fail("E_SYNTAX", Span{0, len(q)}, "the query is empty")
	}
	expr = p.parseAdditive()
	p.skipSpace()
	if !p.eof() {
		p.failUnexpected()
	}
	if len(p.ambiguous) > 0 {
		return nil, &Error{p.ambiguityDiagnostics(expr)}
	}
	return expr, nil
}

func (p *parser) fail(code string, span Span, format string, args ...any) {
	panic(parseFailure{errorAt(code, span, format, args...)})
}

func (p *parser) failWith(d Diagnostic) { panic(parseFailure{d}) }

func (p *parser) failUnexpected() {
	if p.eof() {
		p.fail("E_SYNTAX", Span{len(p.src), len(p.src)}, "the query ends early")
	}
	end := p.pos + 1
	if w := p.peekWord(); w != "" {
		end = p.pos + len(w)
	}
	p.fail("E_SYNTAX", Span{p.pos, end}, "unexpected %q", p.src[p.pos:end])
}

func (p *parser) eof() bool { return p.pos >= len(p.src) }

func (p *parser) peek() byte {
	if p.eof() {
		return 0
	}
	return p.src[p.pos]
}

// skipSpace는 공백과 -- 주석을 건너뛴다.
func (p *parser) skipSpace() {
	for !p.eof() {
		c := p.src[p.pos]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			p.pos++
		case strings.HasPrefix(p.src[p.pos:], "--"):
			end := strings.IndexByte(p.src[p.pos:], '\n')
			if end < 0 {
				p.pos = len(p.src)
			} else {
				p.pos += end
			}
		default:
			return
		}
	}
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentChar(c byte) bool { return isIdentStart(c) || isDigit(c) || c == '.' }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// peekWord는 지금 위치의 식별자다(읽지 않는다).
func (p *parser) peekWord() string {
	if p.eof() || !isIdentStart(p.src[p.pos]) {
		return ""
	}
	end := p.pos
	for end < len(p.src) && isIdentChar(p.src[end]) {
		end++
	}
	return p.src[p.pos:end]
}

// ident는 식별자를 읽는다. 없으면 what을 기대했다는 오류다.
func (p *parser) ident(what string) (string, Span) {
	p.skipSpace()
	w := p.peekWord()
	if w == "" {
		if p.eof() {
			p.fail("E_SYNTAX", Span{p.pos, p.pos}, "expected %s, but the query ends", what)
		}
		p.fail("E_SYNTAX", Span{p.pos, p.pos + 1}, "expected %s", what)
	}
	start := p.pos
	p.pos += len(w)
	return w, Span{start, p.pos}
}

// keyword는 다음 단어가 kw면 읽는다.
func (p *parser) keyword(kw string) bool {
	save := p.pos
	p.skipSpace()
	if p.peekWord() == kw {
		p.pos += len(kw)
		return true
	}
	p.pos = save
	return false
}

// nextIs는 공백 다음 글자가 c인지 본다(읽지 않는다).
func (p *parser) nextIs(c byte) bool {
	save := p.pos
	p.skipSpace()
	ok := p.peek() == c
	p.pos = save
	return ok
}

func (p *parser) expect(c byte) {
	p.skipSpace()
	if p.peek() != c {
		if p.eof() {
			p.fail("E_SYNTAX", Span{p.pos, p.pos}, "expected %q, but the query ends", string(c))
		}
		p.fail("E_SYNTAX", Span{p.pos, p.pos + 1}, "expected %q", string(c))
	}
	p.pos++
}

// ---- 식 ----

func (p *parser) parseAdditive() Expr {
	left := p.parseMultiplicative()
	for {
		save := p.pos
		p.skipSpace()
		c := p.peek()
		if c != '+' && c != '-' {
			p.pos = save
			return left
		}
		left = p.binary(left, string(c), p.parseMultiplicative)
	}
}

func (p *parser) parseMultiplicative() Expr {
	left := p.parseOperand()
	for {
		save := p.pos
		p.skipSpace()
		c := p.peek()
		if c != '*' && c != '/' && c != '%' {
			p.pos = save
			return left
		}
		left = p.binary(left, string(c), p.parseOperand)
	}
}

// binary는 연산자를 읽고 오른쪽 피연산자를 읽는다. 쿼리 피연산자는 stage까지 괄호로 감싸야 한다.
func (p *parser) binary(left Expr, op string, next func() Expr) Expr {
	opSpan := Span{p.pos, p.pos + 1}
	p.pos++
	right := next()
	b := &Binary{Op: op, Left: left, Right: right, OpSpan: opSpan, Span: Span{left.span().Start, right.span().End}}
	for _, side := range []Expr{left, right} {
		switch n := side.(type) {
		case *Pipeline:
			fixed := *b
			if side == left {
				fixed.Left = &Paren{Inner: n}
			} else {
				fixed.Right = &Paren{Inner: n}
			}
			d := errorAt("E_PAREN_PIPELINE", n.Span, "a query used in arithmetic must be in parentheses, including its stages")
			d.Fix = &Fix{Label: "Add parentheses", Query: Format(&fixed)}
			p.failWith(d)
		case *Paren:
			if len(n.Stages) > 0 && side == right {
				fixed := &Paren{Inner: &Binary{Op: op, Left: left, Right: &Paren{Inner: n.Inner}}, Stages: n.Stages}
				d := errorAt("E_PAREN_PIPELINE", n.Span, "these stages apply only to the right operand; put the whole expression in parentheses to apply them to the result")
				d.Fix = &Fix{Label: "Apply the stages to the result", Query: Format(fixed)}
				p.failWith(d)
			}
			if len(n.Stages) > 0 {
				p.fail("E_PAREN_PIPELINE", n.Span, "a query with stages used in arithmetic must be in parentheses, including its stages")
			}
		}
	}
	return b
}

func (p *parser) parseOperand() Expr {
	p.skipSpace()
	start := p.pos
	c := p.peek()
	switch {
	case c == '(':
		p.pos++
		inner := p.parseAdditive()
		p.expect(')')
		n := &Paren{Inner: inner, Span: Span{start, p.pos}}
		n.Stages = p.parseStages()
		if len(n.Stages) > 0 {
			n.Span.End = n.Stages[len(n.Stages)-1].Span.End
		}
		return n
	case isDigit(c) || c == '.':
		return p.parseNumber(true)
	case isIdentStart(c):
		return p.parsePipeline()
	}
	p.failUnexpected()
	return nil
}

// parseNumber는 숫자와 붙거나 띄운 단위를 읽는다(2s, 8 GiB). spacedUnit이 false면 붙은 단위만 본다.
func (p *parser) parseNumber(spacedUnit bool) *NumberLit {
	p.skipSpace()
	start := p.pos
	for !p.eof() && (isDigit(p.peek()) || p.peek() == '.') {
		p.pos++
	}
	if p.pos < len(p.src) && (p.peek() == 'e' || p.peek() == 'E') && p.pos+1 < len(p.src) && (isDigit(p.src[p.pos+1]) || p.src[p.pos+1] == '-') {
		p.pos += 2
		for !p.eof() && isDigit(p.peek()) {
			p.pos++
		}
	}
	text := p.src[start:p.pos]
	v, err := strconv.ParseFloat(text, 64)
	if err != nil {
		p.fail("E_SYNTAX", Span{start, p.pos}, "%q is not a number", text)
	}
	n := &NumberLit{Value: v, Text: text, Unit: dimensionless, Span: Span{start, p.pos}}
	unitStart := p.pos
	if spacedUnit {
		p.skipSpace()
	}
	name := p.unitText()
	if name == "" || isKeyword(name) {
		p.pos = unitStart
		return n
	}
	u, ok := ParseUnit(name)
	if !ok {
		if p.pos == unitStart+len(name) || !spacedUnit {
			p.failWith(unknownUnit(name, Span{p.pos - len(name), p.pos}))
		}
		p.pos = unitStart
		return n
	}
	n.UnitName, n.Unit, n.Span.End = name, u, p.pos
	return n
}

// unitText는 단위 이름을 읽는다: 글자, %, {개수}, 그리고 / 하나로 나눈 단위.
func (p *parser) unitText() string {
	start := p.pos
	for !p.eof() {
		c := p.peek()
		if isIdentStart(c) || c == '%' || (c == '/' && p.pos > start) || (isDigit(c) && p.pos > start) {
			p.pos++
			continue
		}
		if c == '{' {
			end := strings.IndexByte(p.src[p.pos:], '}')
			if end < 0 {
				break
			}
			p.pos += end + 1
			continue
		}
		break
	}
	return p.src[start:p.pos]
}

var keywords = map[string]bool{"by": true, "without": true, "over": true, "rollup": true, "per": true, "to": true, "metric": true}

func isKeyword(w string) bool { return keywords[w] }

func unknownUnit(name string, span Span) Diagnostic {
	d := errorAt("E_UNKNOWN_UNIT", span, "unknown unit %q", name)
	switch name {
	case "m":
		d.Message += "; minutes are min"
	case "B", "b", "bytes":
		d.Message += "; bytes are By"
	case "sec", "secs", "seconds":
		d.Message += "; seconds are s"
	}
	return d
}

// parseDuration은 5min, 30s, 1h, 1d 같은 기간이다.
func (p *parser) parseDuration(what string) (time.Duration, string) {
	p.skipSpace()
	start := p.pos
	if !isDigit(p.peek()) {
		p.fail("E_SYNTAX", Span{p.pos, p.pos + 1}, "%s needs a duration such as 5min", what)
	}
	n := p.parseNumber(false)
	span := Span{start, p.pos}
	if n.UnitName == "" || n.Unit.Dims["s"] != 1 || len(n.Unit.Dims) != 1 {
		p.fail("E_SYNTAX", span, "%s needs a duration with a time unit (ms, s, min, h, d), such as 5min", what)
	}
	d := time.Duration(n.Value * n.Unit.Factor * float64(time.Second))
	if d <= 0 {
		p.fail("E_SYNTAX", span, "%s must be longer than zero", what)
	}
	return d, p.src[start:p.pos]
}

// ---- 파이프라인 ----

func (p *parser) parsePipeline() *Pipeline {
	name, span := p.ident("a source")
	pl := &Pipeline{Source: name, SourceSpan: span, Span: span}
	if name == "metric" {
		metric, mspan := p.ident("a metric name after metric")
		pl.Metric, pl.SourceSpan.End = metric, mspan.End
	}
	if p.nextIs('{') {
		p.skipSpace()
		pl.Filter = p.parseFilterBlock()
	}
	pl.Span.End = p.pos
	if p.keyword("rollup") {
		pl.Rollup = p.parseRollup(p.pos - len("rollup"))
		pl.Span.End = p.pos
	} else if p.keyword("over") {
		p.fail("E_SYNTAX", Span{p.pos - 4, p.pos}, "over belongs to a rollup, as in rollup count over 5min")
	}
	pl.Stages = p.parseStages()
	if len(pl.Stages) > 0 {
		pl.Span.End = pl.Stages[len(pl.Stages)-1].Span.End
	}
	return pl
}

func (p *parser) parseRollup(start int) *Rollup {
	r := &Rollup{}
	r.Func, _ = p.ident("a rollup function such as count")
	if p.nextIs('(') {
		p.skipSpace()
		p.pos++
		r.Field = p.parseRef()
		p.expect(')')
	}
	if p.keyword("by") {
		r.By = p.parseRefList()
	}
	if p.keyword("without") {
		p.fail("E_WITHOUT_ON_ROLLUP", Span{p.pos - 7, p.pos}, "a rollup groups with by; use a later stage such as | sum without replica to drop labels")
	}
	if p.keyword("over") {
		r.Over, r.OverText = p.parseDuration("over")
	}
	if p.keyword("by") {
		p.fail("E_SYNTAX", Span{p.pos - 2, p.pos}, "by comes before over: rollup count by service over 5min")
	}
	r.Span = Span{start, p.pos}
	return r
}

func (p *parser) parseRefList() []*Ref {
	refs := []*Ref{p.parseRef()}
	for p.nextIs(',') {
		p.skipSpace()
		p.pos++
		refs = append(refs, p.parseRef())
	}
	return refs
}

// parseRef는 내장 이름이나 @경로를 읽는다.
func (p *parser) parseRef() *Ref {
	p.skipSpace()
	start := p.pos
	if p.peek() != '@' {
		name, span := p.ident("a label or field name")
		return &Ref{Name: name, Span: span}
	}
	p.pos++
	ref := &Ref{Custom: true}
	if p.peek() == '*' {
		p.pos++
		ref.Any, ref.Name, ref.Span = true, "*", Span{start, p.pos}
		return ref
	}
	for {
		switch {
		case p.peek() == '"':
			key, _ := p.quoted()
			ref.Path = append(ref.Path, PathSeg{Key: key, Quoted: true})
		case isPathChar(p.peek()):
			s := p.pos
			for !p.eof() && isPathChar(p.peek()) {
				p.pos++
			}
			ref.Path = append(ref.Path, PathSeg{Key: p.src[s:p.pos]})
		default:
			p.fail("E_SYNTAX", Span{start, p.pos + 1}, "expected a field name after @")
		}
		for p.peek() == '[' {
			s := p.pos
			end := strings.IndexByte(p.src[p.pos:], ']')
			if end < 0 {
				p.fail("E_SYNTAX", Span{s, len(p.src)}, "unclosed [")
			}
			i, err := strconv.Atoi(p.src[p.pos+1 : p.pos+end])
			if err != nil {
				p.fail("E_SYNTAX", Span{s, p.pos + end + 1}, "an array index must be a whole number, such as [0] or [-1]")
			}
			ref.Path = append(ref.Path, PathSeg{IsIndex: true, Index: i})
			p.pos += end + 1
		}
		if p.peek() != '.' {
			break
		}
		p.pos++
	}
	ref.Span = Span{start, p.pos}
	ref.Name = formatPath(ref.Path)
	return ref
}

func isPathChar(c byte) bool { return isIdentStart(c) || isDigit(c) || c == '-' || c == '$' }

// ---- stage ----

func (p *parser) parseStages() []*Stage {
	var stages []*Stage
	for p.nextIs('|') {
		p.skipSpace()
		p.pos++
		stages = append(stages, p.parseStage())
	}
	if p.keyword("over") {
		p.fail("E_WINDOW_ON_STAGE", Span{p.pos - 4, p.pos}, "over belongs to the rollup, before any stage: rollup count over 5min | rate")
	}
	return stages
}

var groupingStages = map[string]bool{"sum": true, "avg": true, "min": true, "max": true, "merge": true, "count_series": true,
	"count": true, "p50": true, "p75": true, "p90": true, "p95": true, "p99": true}

func (p *parser) parseStage() *Stage {
	p.skipSpace()
	start := p.pos
	st := &Stage{}
	if c := p.peek(); c == '+' || c == '-' || c == '*' || c == '/' || c == '%' {
		p.pos++
		st.Name, st.Op = "arith", string(c)
		p.skipSpace()
		if !isDigit(p.peek()) && p.peek() != '.' {
			p.fail("E_SYNTAX", Span{start, p.pos + 1}, "arithmetic in a stage needs a number, as in | * 2; to combine two queries use (a) %s (b)", string(c))
		}
		st.Operand = p.parseNumber(true)
		st.Span = Span{start, p.pos}
		return st
	}
	name, span := p.ident("a stage such as sum, rate or p99")
	st.Name = name
	switch {
	case name == "over":
		p.fail("E_WINDOW_ON_STAGE", span, "over belongs to the rollup, before any stage: rollup count over 5min | rate")
	case groupingStages[name]:
		if p.keyword("by") {
			st.By = p.parseRefList()
		} else if p.keyword("without") {
			st.Without = p.parseRefList()
		}
	case name == "quantile":
		p.expect('(')
		p.skipSpace()
		qs := p.pos
		n := p.parseNumber(false)
		if n.Value < 0 || n.Value > 1 || n.UnitName != "" {
			p.fail("E_SYNTAX", Span{qs, p.pos}, "quantile takes a number from 0 to 1, such as quantile(0.999)")
		}
		st.Quantile, st.QText = n.Value, n.Text
		p.expect(')')
	case name == "rate":
		if p.keyword("per") {
			st.Per, st.PerText = p.parseDuration("rate per")
		}
	case name == "to":
		p.skipSpace()
		us := p.pos
		st.ToText = p.unitText()
		if st.ToText == "" {
			p.fail("E_SYNTAX", Span{us, us + 1}, "to needs a unit, such as to GiB or to %%")
		}
		u, ok := ParseUnit(st.ToText)
		if !ok {
			p.failWith(unknownUnit(st.ToText, Span{us, p.pos}))
		}
		st.ToUnit = u
	case name == "cumsum":
	default:
		p.fail("E_SYNTAX", span, "unknown stage %q; stages are sum, avg, min, max, merge, p50, p75, p90, p95, p99, quantile(q), count, count_series, rate, cumsum, to <unit> and arithmetic with a number", name)
	}
	st.Span = Span{start, p.pos}
	return st
}

// ---- 필터 ----

func (p *parser) parseFilterBlock() FilterNode {
	start := p.pos
	p.pos++ // {
	p.skipSpace()
	if p.peek() == '}' {
		p.pos++
		return nil
	}
	n := p.parseOr()
	p.skipSpace()
	if p.peek() != '}' {
		if p.eof() {
			p.fail("E_FILTER_SYNTAX", Span{start, len(p.src)}, "the filter is missing its closing }")
		}
		p.fail("E_FILTER_SYNTAX", Span{p.pos, p.pos + 1}, "unexpected %q in the filter", string(p.peek()))
	}
	p.pos++
	return n
}

func (p *parser) filterWord(w string) bool {
	save := p.pos
	p.skipSpace()
	if p.peekWord() == w {
		end := p.pos + len(w)
		if end == len(p.src) || !isIdentChar(p.src[end]) {
			p.pos = end
			return true
		}
	}
	p.pos = save
	return false
}

func (p *parser) parseOr() FilterNode {
	start := p.pos
	branches := []FilterNode{p.parseAnd()}
	for p.filterWord("OR") {
		branches = append(branches, p.parseAnd())
	}
	if len(branches) == 1 {
		return branches[0]
	}
	or := &OrFilter{Items: branches, Span: Span{start, p.pos}}
	for _, b := range branches {
		if _, ok := b.(*AndFilter); ok {
			p.ambiguous = append(p.ambiguous, newAmbiguity(or))
			break
		}
	}
	return or
}

func (p *parser) parseAnd() FilterNode {
	p.skipSpace()
	start := p.pos
	items := []FilterNode{p.parseUnary()}
	for {
		save := p.pos
		p.skipSpace()
		c := p.peek()
		if c == '}' || c == ')' || c == 0 || p.peekWord() == "OR" {
			p.pos = save
			break
		}
		p.filterWord("AND")
		items = append(items, p.parseUnary())
	}
	if len(items) == 1 {
		return items[0]
	}
	return &AndFilter{Items: items, Span: Span{start, p.pos}}
}

func (p *parser) parseUnary() FilterNode {
	p.skipSpace()
	start := p.pos
	if p.peek() == '-' {
		p.pos++
		item := p.parseUnary()
		return &NotFilter{Item: item, Span: Span{start, p.pos}}
	}
	switch w := p.peekWord(); w {
	case "NOT", "not":
		p.fail("E_FILTER_SYNTAX", Span{start, start + len(w)}, "avenQL has no NOT; put - before a term or group to negate it")
	case "and", "or":
		p.fail("E_FILTER_SYNTAX", Span{start, start + len(w)}, "AND and OR must be uppercase")
	}
	switch c := p.peek(); {
	case c == '(':
		p.pos++
		inner := p.parseOr()
		p.skipSpace()
		if p.peek() != ')' {
			p.fail("E_FILTER_SYNTAX", Span{start, p.pos}, "unclosed ( in the filter")
		}
		p.pos++
		return &GroupFilter{Inner: inner, Span: Span{start, p.pos}}
	case c == '"':
		s, _ := p.quoted()
		return &MessageFilter{Text: s, Span: Span{start, p.pos}}
	case c == '@' || isIdentStart(c):
		return p.parseCompare()
	case c == 0:
		p.fail("E_FILTER_SYNTAX", Span{start, start}, "the filter is missing its closing }")
	}
	p.fail("E_FILTER_SYNTAX", Span{start, start + 1}, "unexpected %q in the filter", string(p.peek()))
	return nil
}

var filterOps = []string{"!=", "!~", "=~", ":~", ">=", "<=", "=", ":", ">", "<"}

func (p *parser) parseCompare() FilterNode {
	start := p.pos
	ref := p.parseRef()
	p.skipSpace()
	op := ""
	for _, o := range filterOps {
		if strings.HasPrefix(p.src[p.pos:], o) {
			op = o
			break
		}
	}
	if op == "" {
		d := errorAt("E_FILTER_SYNTAX", ref.Span, "%q is not a comparison; to search log messages for this word, quote it", ref.Name)
		if !ref.Custom {
			d.Fix = &Fix{Label: "Quote the word", Query: p.src[:ref.Span.Start] + strconv.Quote(ref.Name) + p.src[ref.Span.End:]}
		}
		p.failWith(d)
	}
	p.pos += len(op)
	p.skipSpace()
	v := p.parseValue()
	return &Compare{Ref: ref, Op: op, Value: v, Span: Span{start, p.pos}}
}

func (p *parser) parseValue() Value {
	start := p.pos
	if p.peek() == '"' {
		text, parts := p.quoted()
		return Value{Text: text, Parts: parts, Quoted: true, Span: Span{start, p.pos}}
	}
	var b strings.Builder
	parts := []string{}
	for !p.eof() {
		c := p.peek()
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || strings.IndexByte("(){}\"", c) >= 0 {
			break
		}
		if c == '\\' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '*' {
			b.WriteByte('*')
			p.pos += 2
			continue
		}
		if c == '*' {
			parts = append(parts, b.String())
			b.Reset()
		} else {
			b.WriteByte(c)
		}
		p.pos++
	}
	raw := p.src[start:p.pos]
	if raw == "" {
		if p.eof() {
			p.fail("E_FILTER_SYNTAX", Span{start, start}, "the comparison has no value")
		}
		p.fail("E_FILTER_SYNTAX", Span{start, start + 1}, "the comparison has no value; quote values that contain spaces, parentheses, braces or quotes")
	}
	parts = append(parts, b.String())
	if raw == "*" {
		return Value{Text: "*", Exists: true, Parts: []string{"*"}, Span: Span{start, p.pos}}
	}
	return Value{Text: strings.Join(parts, "*"), Parts: parts, Span: Span{start, p.pos}}
}

// quoted는 "..." 문자열을 읽는다. \" \\ \* 를 푼다. parts는 따옴표 안의 와일드카드 *로 나눈 조각이다.
func (p *parser) quoted() (string, []string) {
	start := p.pos
	p.pos++
	var all, cur strings.Builder
	parts := []string{}
	for {
		if p.eof() {
			p.fail("E_FILTER_SYNTAX", Span{start, len(p.src)}, "unclosed quote")
		}
		c := p.src[p.pos]
		switch {
		case c == '"':
			p.pos++
			return all.String(), append(parts, cur.String())
		case c == '\\' && p.pos+1 < len(p.src):
			next := p.src[p.pos+1]
			all.WriteByte(next)
			cur.WriteByte(next)
			p.pos += 2
		case c == '*':
			all.WriteByte('*')
			parts = append(parts, cur.String())
			cur.Reset()
			p.pos++
		default:
			all.WriteByte(c)
			cur.WriteByte(c)
			p.pos++
		}
	}
}

// ---- 모호한 필터 ----

func newAmbiguity(or *OrFilter) *ambiguity {
	a := &ambiguity{node: or}
	// AND 먼저: 여러 항인 AND 가지를 괄호로 묶는다.
	andFirst := &OrFilter{Span: or.Span}
	for _, b := range or.Items {
		if and, ok := b.(*AndFilter); ok {
			andFirst.Items = append(andFirst.Items, &GroupFilter{Inner: and})
		} else {
			andFirst.Items = append(andFirst.Items, b)
		}
	}
	a.andFirst = andFirst
	// OR 먼저: OR 양쪽에 붙은 항끼리 묶고 나머지는 AND로 남긴다.
	var out []FilterNode
	group := []FilterNode{}
	flush := func() {
		if len(group) == 1 {
			out = append(out, group[0])
		} else {
			out = append(out, &GroupFilter{Inner: &OrFilter{Items: group}})
		}
		group = []FilterNode{}
	}
	for i, b := range or.Items {
		items := []FilterNode{b}
		if and, ok := b.(*AndFilter); ok {
			items = and.Items
		}
		if i == 0 {
			out = append(out, items[:len(items)-1]...)
			group = append(group, items[len(items)-1])
			continue
		}
		group = append(group, items[0])
		if len(items) > 1 {
			flush()
			out = append(out, items[1:len(items)-1]...)
			group = append(group, items[len(items)-1])
		}
	}
	flush()
	if len(out) == 1 {
		a.orFirst = out[0]
	} else {
		a.orFirst = &AndFilter{Items: out}
	}
	return a
}

func (p *parser) ambiguityDiagnostics(root Expr) []Diagnostic {
	a := p.ambiguous[0]
	d := errorAt("E_FILTER_AMBIGUOUS", a.node.Span, "this filter mixes AND and OR at one level; add parentheses to say which is meant")
	first := replaceFilter(root, a.node, a.andFirst)
	second := replaceFilter(root, a.node, a.orFirst)
	d.Fix = &Fix{Label: "Group the AND terms", Query: Format(first)}
	alt := errorAt("E_FILTER_AMBIGUOUS", a.node.Span, "or group the terms around OR")
	alt.Fix = &Fix{Label: "Group the OR terms", Query: Format(second)}
	return []Diagnostic{d, alt}
}

// replaceFilter는 root 안의 필터 노드 old를 new로 바꾼 새 식을 만든다(원래 식은 그대로 둔다).
func replaceFilter(root Expr, old, new FilterNode) Expr {
	switch n := root.(type) {
	case *Pipeline:
		c := *n
		c.Filter = replaceInFilter(n.Filter, old, new)
		return &c
	case *Paren:
		c := *n
		c.Inner = replaceFilter(n.Inner, old, new)
		return &c
	case *Binary:
		c := *n
		c.Left, c.Right = replaceFilter(n.Left, old, new), replaceFilter(n.Right, old, new)
		return &c
	}
	return root
}

func replaceInFilter(n, old, new FilterNode) FilterNode {
	if n == old {
		return new
	}
	switch f := n.(type) {
	case *AndFilter:
		c := &AndFilter{Span: f.Span}
		for _, it := range f.Items {
			c.Items = append(c.Items, replaceInFilter(it, old, new))
		}
		return c
	case *OrFilter:
		c := &OrFilter{Span: f.Span}
		for _, it := range f.Items {
			c.Items = append(c.Items, replaceInFilter(it, old, new))
		}
		return c
	case *NotFilter:
		return &NotFilter{Item: replaceInFilter(f.Item, old, new), Span: f.Span}
	case *GroupFilter:
		return &GroupFilter{Inner: replaceInFilter(f.Inner, old, new), Span: f.Span}
	}
	return n
}
