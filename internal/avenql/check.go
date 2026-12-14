package avenql

import (
	"slices"
	"strconv"
	"strings"
)

// Service는 환경의 서비스다. 필터의 service 값은 이름이나 ID로 고른다.
type Service struct {
	ID   string
	Name string
}

// Type은 식이 돌려주는 것이다: 이벤트 행, 시계열, 또는 숫자 하나.
type Type struct {
	Rows      bool
	Source    *SourceDef // Rows의 소스
	Scalar    bool
	Kind      Kind
	Unit      Unit
	Labels    []string
	extracted bool // 분포에서 꺼낸 평균이나 백분위수
}

// MaxSources는 쿼리 하나가 읽을 수 있는 소스 수다.
const MaxSources = 8

type checker struct {
	root      Expr
	services  []Service
	warnings  []Diagnostic
	sources   int
	hasMetric bool
}

type checkFailure struct{ d Diagnostic }

func (c *checker) fail(d Diagnostic) { panic(checkFailure{d}) }

func (c *checker) failAt(code string, span Span, format string, args ...any) {
	c.fail(errorAt(code, span, format, args...))
}

// Check는 식의 이름, 연산자, 단위, 종류, 레이블을 확인하고 결과 형태와 경고를 돌려준다.
// services가 nil이면 서비스 이름은 확인하지 않는다.
func Check(e Expr, services []Service) (t Type, warnings []Diagnostic, err error) {
	c := &checker{root: e, services: services}
	defer func() {
		if r := recover(); r != nil {
			f, ok := r.(checkFailure)
			if !ok {
				panic(r)
			}
			err = &Error{[]Diagnostic{f.d}}
		}
	}()
	t = c.expr(e)
	return t, c.warnings, nil
}

func (c *checker) expr(e Expr) Type {
	switch n := e.(type) {
	case *NumberLit:
		return Type{Scalar: true, Unit: n.Unit}
	case *Paren:
		return c.stages(c.expr(n.Inner), n.Stages)
	case *Binary:
		return c.arith(n, c.expr(n.Left), c.expr(n.Right))
	case *Pipeline:
		return c.pipeline(n)
	}
	panic("avenql: unknown expression")
}

func (c *checker) pipeline(pl *Pipeline) Type {
	c.sources++
	if c.sources > MaxSources {
		c.failAt("E_TOO_MANY_SOURCES", pl.SourceSpan, "the query reads more than %d sources", MaxSources)
	}
	if pl.Source == "metric" {
		return c.stages(c.metric(pl), pl.Stages)
	}
	sd := SourceByName(pl.Source)
	if sd == nil {
		d := errorAt("E_UNKNOWN_SOURCE", pl.SourceSpan, "unknown source %q; sources are %s and metric <name>", pl.Source, strings.Join(sourceNames(), ", "))
		if MetricByName(pl.Source) != nil {
			d.Message = "metrics are read with metric <name>"
			d.Fix = &Fix{Label: "Read the metric", Query: c.withSource(pl, "metric", pl.Source)}
		}
		c.fail(d)
	}
	filterSource := sd
	if sd.FilterOn != "" {
		filterSource = SourceByName(sd.FilterOn)
	}
	c.filter(pl.Filter, filterSource, nil)
	if pl.Rollup == nil {
		if len(pl.Stages) > 0 {
			c.failAt("E_STAGE_TYPE", pl.Stages[0].Span, "%s without a rollup returns events, not series; add a rollup such as rollup count before the stages", sd.Name)
		}
		return Type{Rows: true, Source: sd}
	}
	return c.stages(c.eventRollup(pl.Rollup, sd), pl.Stages)
}

func (c *checker) withSource(pl *Pipeline, source, metric string) string {
	old, oldMetric := pl.Source, pl.Metric
	pl.Source, pl.Metric = source, metric
	defer func() { pl.Source, pl.Metric = old, oldMetric }()
	return Format(c.root)
}

func sourceNames() []string {
	names := make([]string, len(Sources))
	for i, s := range Sources {
		names[i] = s.Name
	}
	return names
}

func metricNames() []string {
	names := make([]string, len(Metrics))
	for i, m := range Metrics {
		names[i] = m.Name
	}
	return names
}

func (c *checker) metric(pl *Pipeline) Type {
	c.hasMetric = true
	md := MetricByName(pl.Metric)
	if md == nil {
		c.failAt("E_UNKNOWN_METRIC", pl.SourceSpan, "unknown metric %q; metrics are %s", pl.Metric, strings.Join(metricNames(), ", "))
	}
	c.filter(pl.Filter, nil, md)
	unit, _ := ParseUnit(md.Unit)
	t := Type{Kind: md.Kind, Unit: unit, Labels: slices.Clone(md.Labels)}
	r := pl.Rollup
	if r == nil {
		return t
	}
	if r.Field != nil || len(r.By) > 0 {
		c.failAt("E_STAGE_TYPE", r.Span, "a metric rollup combines each series' samples over time and takes no field or by; group series with a stage such as | sum by service")
	}
	allowed := map[Kind][]string{Counter: {"sum"}, UpDownCounter: {"avg", "min", "max", "last"}, Gauge: {"last", "avg", "min", "max"}}[md.Kind]
	if !slices.Contains(allowed, r.Func) {
		code := "E_ROLLUP_ON_LEVEL"
		if md.Kind == Counter {
			code = "E_ROLLUP_ON_COUNTER"
		}
		c.failAt(code, r.Span, "%s is a %s; its rollup is %s", md.Name, md.Kind, strings.Join(allowed, ", "))
	}
	return t
}

var rollupFuncs = []string{"count", "sum", "avg", "min", "max", "first", "last", "count_distinct", "histogram"}

func (c *checker) eventRollup(r *Rollup, sd *SourceDef) Type {
	if !slices.Contains(rollupFuncs, r.Func) {
		c.failAt("E_SYNTAX", r.Span, "unknown rollup function %q; functions are %s", r.Func, strings.Join(rollupFuncs, ", "))
	}
	t := Type{Kind: Gauge, Unit: dimensionless}
	switch r.Func {
	case "count":
		if r.Field != nil {
			c.failAt("E_SYNTAX", r.Field.Span, "count takes no field; it counts events")
		}
		t.Kind, t.Unit = Counter, countUnit(sd.EventUnit)
	case "count_distinct":
		if r.Field == nil {
			c.failAt("E_FIELD_REQUIRED", r.Span, "count_distinct needs a field, as in count_distinct(path)")
		}
		c.ref(r.Field, sd, false)
		if r.Over > 0 {
			c.failAt("E_STAGE_TYPE", r.Span, "count_distinct does not support over: distinct counts of separate steps cannot be added up")
		}
	default:
		if r.Field == nil {
			c.failAt("E_FIELD_REQUIRED", r.Span, "%s needs a numeric field, as in %s(duration)", r.Func, r.Func)
		}
		f := c.ref(r.Field, sd, false)
		if f != nil {
			if !f.Number {
				c.failAt("E_STAGE_TYPE", r.Field.Span, "%s is not numeric", f.Name)
			}
			if f.Unit != "" {
				t.Unit, _ = ParseUnit(f.Unit)
			}
		}
		switch r.Func {
		case "sum":
			t.Kind = Counter
		case "histogram":
			t.Kind = Histogram
		}
	}
	for _, by := range r.By {
		f := c.ref(by, sd, true)
		if f != nil && !f.Label {
			c.failAt("E_UNKNOWN_LABEL", by.Span, "%s is a field of %s, not a label; it cannot group events", f.Name, sd.Name)
		}
		if name := formatRef(by); !slices.Contains(t.Labels, name) {
			t.Labels = append(t.Labels, name)
		}
	}
	return t
}

// ref는 소스의 이름을 찾는다. 사용자 필드(@)면 nil이다.
func (c *checker) ref(r *Ref, sd *SourceDef, grouping bool) *Field {
	if r.Custom {
		if !sd.Custom {
			c.failAt("E_UNKNOWN_FIELD", r.Span, "%s has no custom fields; @names read structured log keys and span attributes", sd.Name)
		}
		if r.Any && grouping {
			c.failAt("E_UNKNOWN_FIELD", r.Span, "@* cannot group events")
		}
		return nil
	}
	f := sd.field(r.Name)
	if f == nil {
		code := "E_UNKNOWN_LABEL"
		if !grouping {
			code = "E_UNKNOWN_FIELD"
		}
		d := errorAt(code, r.Span, "%s has no %q; its names are %s", sd.Name, r.Name, strings.Join(fieldNames(sd), ", "))
		if sd.Custom {
			d.Message += ". Custom fields start with @"
			d.Fix = &Fix{Label: "Use the custom field @" + r.Name, Query: c.renamed(r, "@"+r.Name)}
		}
		c.fail(d)
	}
	return f
}

func (c *checker) renamed(r *Ref, name string) string {
	old, oldCustom, oldPath := r.Name, r.Custom, r.Path
	r.Custom, r.Name, r.Path = true, strings.TrimPrefix(name, "@"), []PathSeg{{Key: strings.TrimPrefix(name, "@")}}
	defer func() { r.Name, r.Custom, r.Path = old, oldCustom, oldPath }()
	return Format(c.root)
}

func fieldNames(sd *SourceDef) []string {
	names := make([]string, len(sd.Fields))
	for i, f := range sd.Fields {
		names[i] = f.Name
	}
	return names
}

// ---- 필터 ----

// filter는 필터를 확인하고 비교를 준비한다. 메트릭이면 sd 대신 md의 레이블을 본다.
func (c *checker) filter(n FilterNode, sd *SourceDef, md *MetricDef) {
	switch f := n.(type) {
	case nil:
	case *AndFilter:
		for _, it := range f.Items {
			c.filter(it, sd, md)
		}
	case *OrFilter:
		for _, it := range f.Items {
			c.filter(it, sd, md)
		}
	case *NotFilter:
		c.filter(f.Item, sd, md)
	case *GroupFilter:
		c.filter(f.Inner, sd, md)
	case *MessageFilter:
		if md != nil || !sd.Message {
			c.failAt("E_FREETEXT_IN_FILTER", f.Span, "a quoted string searches log messages and works only on logs and build_logs; for span names use name:~%q", f.Text)
		}
	case *Compare:
		c.compare(f, sd, md)
	}
}

func (c *checker) compare(cmp *Compare, sd *SourceDef, md *MetricDef) {
	if md != nil {
		if cmp.Ref.Custom || !slices.Contains(md.Labels, cmp.Ref.Name) {
			c.failAt("E_LABEL_NOT_ON_METRIC", cmp.Ref.Span, "%s has no label %s; its labels are %s", md.Name, formatRef(cmp.Ref), strings.Join(md.Labels, ", "))
		}
		f := label(cmp.Ref.Name)
		cmp.field = &f
	} else if !cmp.Ref.Custom {
		cmp.field = c.ref(cmp.Ref, sd, false)
	} else {
		c.ref(cmp.Ref, sd, false)
		if cmp.Ref.Any {
			c.warnings = append(c.warnings, warningAt("W_EXPENSIVE_FILTER", cmp.Ref.Span, "@* compares every custom key of every event"))
		}
	}
	f, v := cmp.field, cmp.Value
	if v.Exists && (cmp.Op == "=" || cmp.Op == "!=") {
		return
	}
	switch cmp.Op {
	case ">", ">=", "<", "<=":
		if f != nil && !f.Number {
			c.failAt("E_FILTER_OPERATOR", cmp.Span, "%s is text; %s compares numbers", f.Name, cmp.Op)
		}
		cmp.number = c.numberValue(cmp, f)
	case "=", "!=":
		if f != nil && f.Number {
			if n, ok := splitNumber(v.Text); ok && !v.Wild() && n != "" {
				cmp.number, cmp.numeric = c.numberValue(cmp, f), true
				return
			}
			if !f.Label {
				c.failAt("E_FILTER_OPERATOR", v.Span, "%s is numeric; compare it with a number", f.Name)
			}
		}
		c.checkValue(cmp, f)
		cmp.matcher = textMatcher(v, f != nil && f.Fold)
	case "=~", "!~":
		if f != nil && f.Number && !f.Label {
			c.failAt("E_FILTER_OPERATOR", cmp.Span, "%s is numeric; compare it with =, >, >=, < or <=", f.Name)
		}
		c.checkValue(cmp, f)
		cmp.matcher = textMatcher(v, true)
	case ":", ":~":
		if f != nil && f.Number && !f.Label {
			c.failAt("E_FILTER_OPERATOR", cmp.Span, "%s is numeric; compare it with =, >, >=, < or <=", f.Name)
		}
		if v.Wild() {
			c.warnings = append(c.warnings, warningAt("W_LITERAL_ASTERISK", v.Span, "* is a literal character in a substring comparison; use = for wildcards"))
		}
		needle := v.Text
		if cmp.Op == ":~" {
			needle = strings.ToLower(needle)
			cmp.matcher = func(s string) bool { return strings.Contains(strings.ToLower(s), needle) }
		} else {
			cmp.matcher = func(s string) bool { return strings.Contains(s, needle) }
		}
	}
}

// numberValue는 비교 값을 숫자로 읽는다. 내장 필드면 단위를 필드 단위로 바꾼다.
func (c *checker) numberValue(cmp *Compare, f *Field) float64 {
	v := cmp.Value
	num, unitName := splitNumberUnit(v.Text)
	n, err := strconv.ParseFloat(num, 64)
	if err != nil || v.Wild() {
		c.failAt("E_FILTER_OPERATOR", v.Span, "%q is not a number", v.Text)
	}
	if unitName == "" {
		return n
	}
	u, ok := ParseUnit(unitName)
	if !ok {
		c.fail(unknownUnit(unitName, v.Span))
	}
	if f == nil {
		c.failAt("E_UNIT_NOT_CONVERTIBLE", v.Span, "custom fields are compared as plain numbers without units")
	}
	fu, _ := ParseUnit(f.Unit)
	if f.Unit == "" || !u.SameDimension(fu) {
		c.failAt("E_UNIT_NOT_CONVERTIBLE", v.Span, "%s is in %s; %s cannot be converted to it", f.Name, unitLabel(fu), unitName)
	}
	return u.Convert(n, fu)
}

func unitLabel(u Unit) string {
	if u.Name == "" {
		return "plain numbers"
	}
	return u.Name
}

// splitNumber는 값이 숫자로 시작하면 숫자 부분을 돌려준다.
func splitNumber(s string) (string, bool) {
	num, _ := splitNumberUnit(s)
	_, err := strconv.ParseFloat(num, 64)
	return num, err == nil
}

func splitNumberUnit(s string) (string, string) {
	i := 0
	for i < len(s) && (isDigit(s[i]) || s[i] == '.' || (i == 0 && (s[i] == '-' || s[i] == '+'))) {
		i++
	}
	return s[:i], strings.TrimSpace(s[i:])
}

// checkValue는 값이 정해진 레이블(level, kind …)과 서비스 이름을 확인한다.
func (c *checker) checkValue(cmp *Compare, f *Field) {
	v := cmp.Value
	if f == nil || v.Wild() {
		return
	}
	if len(f.Values) > 0 && !slices.Contains(f.Values, strings.ToLower(v.Text)) {
		c.failAt("E_UNKNOWN_VALUE", v.Span, "%s takes %s", f.Name, strings.Join(f.Values, ", "))
	}
	if f.Name == "service" && c.services != nil && cmp.Op != ":" && cmp.Op != ":~" {
		for _, s := range c.services {
			if strings.EqualFold(s.Name, v.Text) || s.ID == v.Text {
				return
			}
		}
		names := make([]string, len(c.services))
		for i, s := range c.services {
			names[i] = s.Name
		}
		c.failAt("E_UNKNOWN_VALUE", v.Span, "no service is named %q; services in this environment are %s", v.Text, strings.Join(names, ", "))
	}
}

// ---- stage ----

func (c *checker) stages(t Type, stages []*Stage) Type {
	for _, s := range stages {
		t = c.stage(t, s)
	}
	return t
}

var percentiles = map[string]float64{"p50": 0.5, "p75": 0.75, "p90": 0.9, "p95": 0.95, "p99": 0.99}

func (c *checker) stage(t Type, s *Stage) Type {
	if t.Rows {
		c.failAt("E_STAGE_TYPE", s.Span, "stages work on series; add a rollup first")
	}
	if t.Scalar {
		c.failAt("E_STAGE_TYPE", s.Span, "stages work on series, not on a plain number")
	}
	hist := t.Kind == Histogram
	_, isPercentile := percentiles[s.Name]
	extract := func(kind Kind) Type {
		if s.Grouped() {
			c.failAt("E_EXTRACT_GROUPED", s.Span, "%s takes a value out of each distribution and keeps its labels; it cannot group. Use | merge by … first", s.Name)
		}
		t.Kind = kind
		return t
	}
	switch {
	case s.Name == "sum" && hist:
		return extract(Counter)
	case s.Name == "count" && hist:
		t = extract(Counter)
		t.Unit = dimensionless
		return t
	case (s.Name == "avg" || s.Name == "min" || s.Name == "max") && hist,
		(isPercentile || s.Name == "quantile") && hist:
		t = extract(Gauge)
		t.extracted = true
		return t
	case isPercentile || s.Name == "quantile":
		c.failAt("E_STAGE_TYPE", s.Span, "%s takes a percentile out of a distribution; build one with rollup histogram(field)", s.Name)
	case s.Name == "count":
		c.failAt("E_STAGE_TYPE", s.Span, "count counts the values in a distribution; to count series use count_series")
	case s.Name == "sum" && t.Kind == Gauge:
		d := errorAt("E_SUM_OF_GAUGE", s.Span, "sum of a Gauge adds values that are not additive (the limits of three services are not one limit); use max, avg or min")
		s.Name = "max"
		d.Fix = &Fix{Label: "Use max", Query: Format(c.root)}
		s.Name = "sum"
		c.fail(d)
	case s.Name == "sum" || s.Name == "avg" || s.Name == "min" || s.Name == "max":
		if t.extracted {
			c.warnings = append(c.warnings, warningAt("W_AGGREGATE_OF_EXTRACTION", s.Span, "%s of percentiles or means is not the percentile or mean of all values; merge the distributions with | merge before extracting", s.Name))
		}
		t.Labels = c.regroup(t, s)
		if s.Name != "sum" {
			t.Kind = Gauge
		}
		return t
	case s.Name == "merge":
		if !hist {
			c.failAt("E_MERGE_ON_SCALAR", s.Span, "merge combines distributions; use sum, avg, min or max for numbers")
		}
		t.Labels = c.regroup(t, s)
		return t
	case s.Name == "count_series":
		t.Labels = c.regroup(t, s)
		t.Kind, t.Unit, t.extracted = Gauge, countUnit("{series}"), false
		return t
	case s.Name == "rate":
		if t.Kind != Counter {
			c.failAt("E_RATE_ON_NON_COUNTER", s.Span, "rate divides a Counter's total by time; this is a %s", t.Kind)
		}
		t.Kind, t.Unit = UpDownCounter, rateUnit(t.Unit, s)
		return t
	case s.Name == "cumsum":
		if t.Kind != Counter {
			c.failAt("E_CUMSUM_ON_NON_COUNTER", s.Span, "cumsum adds up a Counter over the range; this is a %s", t.Kind)
		}
		t.Kind = UpDownCounter
		return t
	case s.Name == "to":
		if hist {
			c.failAt("E_STAGE_TYPE", s.Span, "to converts numbers; take a value out of the distribution first, as in | p99 | to s")
		}
		if !t.Unit.SameDimension(s.ToUnit) {
			c.failAt("E_UNIT_NOT_CONVERTIBLE", s.Span, "%s cannot be converted to %s", unitLabel(t.Unit), s.ToText)
		}
		t.Unit = s.ToUnit
		return t
	case s.Name == "arith":
		if hist {
			c.failAt("E_HIST_IN_ARITH", s.Span, "arithmetic needs numbers; take a value out of the distribution first, as in | p99")
		}
		return c.stageArith(t, s)
	}
	c.failAt("E_STAGE_TYPE", s.Span, "%s does not apply to a %s", s.Name, t.Kind)
	return t
}

func (c *checker) stageArith(t Type, s *Stage) Type {
	u := s.Operand.Unit
	switch s.Op {
	case "+", "-":
		if s.Operand.UnitName != "" && !u.SameDimension(t.Unit) {
			c.failAt("E_UNIT_MISMATCH", s.Span, "%s and %s cannot be added or subtracted", unitLabel(t.Unit), s.Operand.UnitName)
		}
	case "*", "/":
		if s.Operand.UnitName != "" {
			if s.Op == "*" {
				t.Unit = multiplyUnits(t.Unit, u)
			} else {
				t.Unit = divideUnits(t.Unit, u)
			}
			t.Unit = simplifyUnit(t.Unit)
			t.Kind = Gauge
		} else if looksLikeConversion(s.Operand.Value) && !t.Unit.IsDimensionless() {
			c.warnings = append(c.warnings, warningAt("W_ARITHMETIC_UNIT", s.Span, "arithmetic with a plain number keeps the unit (%s); convert units with | to, as in | to MiB", unitLabel(t.Unit)))
		}
	case "%":
		if s.Operand.UnitName != "" && !u.SameDimension(t.Unit) && !u.IsDimensionless() {
			c.failAt("E_UNIT_MISMATCH", s.Span, "the remainder of %s by %s is undefined", unitLabel(t.Unit), s.Operand.UnitName)
		}
	}
	return t
}

func looksLikeConversion(v float64) bool {
	return slices.Contains([]float64{60, 1000, 1024, 3600, 1e6, 1 << 20, 1e9, 1 << 30}, v)
}

// regroup은 공간 집계 뒤에 남는 레이블이다.
func (c *checker) regroup(t Type, s *Stage) []string {
	switch {
	case s.By != nil:
		out := []string{}
		for _, r := range s.By {
			name := formatRef(r)
			if !slices.Contains(t.Labels, name) {
				have := "no labels"
				if len(t.Labels) > 0 {
					have = "only " + strings.Join(t.Labels, ", ")
				}
				c.failAt("E_REGROUP_NOT_SUBSET", r.Span, "the input has %s, so it cannot be grouped by %s. Add it to the rollup's by", have, name)
			}
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
		return out
	case s.Without != nil:
		out := []string{}
		for _, l := range t.Labels {
			if !slices.ContainsFunc(s.Without, func(r *Ref) bool { return formatRef(r) == l }) {
				out = append(out, l)
			}
		}
		return out
	}
	return []string{}
}

// ---- 산술 ----

func (c *checker) arith(b *Binary, l, r Type) Type {
	for _, t := range []Type{l, r} {
		if t.Rows {
			c.failAt("E_ROWS_IN_ARITH", b.Span, "arithmetic needs series; add a rollup to the event query")
		}
		if t.Kind == Histogram && !t.Scalar {
			c.failAt("E_HIST_IN_ARITH", b.Span, "arithmetic needs numbers; take a value out of the distribution first, as in | p99")
		}
	}
	out := l
	if l.Scalar {
		out = r
	}
	if !l.Scalar && !r.Scalar {
		small, large := l.Labels, r.Labels
		if len(small) > len(large) {
			small, large = large, small
		}
		for _, name := range small {
			if !slices.Contains(large, name) {
				c.failAt("E_LABELS_INCOMPATIBLE", b.OpSpan, "the left side has labels {%s} and the right side {%s}; one side's labels must be a subset of the other's",
					strings.Join(l.Labels, ", "), strings.Join(r.Labels, ", "))
			}
		}
		out.Labels = slices.Clone(large)
	}
	out.extracted = false
	switch b.Op {
	case "+", "-":
		if !unitsAddable(l, r) {
			c.failAt("E_UNIT_MISMATCH", b.OpSpan, "%s and %s cannot be added or subtracted", unitLabel(l.Unit), unitLabel(r.Unit))
		}
		out.Unit = l.Unit
		if isPlain(l.Unit) {
			out.Unit = r.Unit
		}
		if !l.Scalar && !r.Scalar && l.Kind != r.Kind {
			out.Kind = Gauge
		}
	case "*", "/":
		if b.Op == "*" {
			out.Unit = simplifyUnit(multiplyUnits(l.Unit, r.Unit))
		} else {
			out.Unit = simplifyUnit(divideUnits(l.Unit, r.Unit))
		}
		plainNumber := (r.Scalar && r.Unit.IsDimensionless()) || (l.Scalar && l.Unit.IsDimensionless() && b.Op == "*")
		if !plainNumber {
			out.Kind = Gauge
		}
	case "%":
		if !r.Unit.IsDimensionless() && !r.Unit.SameDimension(l.Unit) {
			c.failAt("E_UNIT_MISMATCH", b.OpSpan, "the remainder of %s by %s is undefined", unitLabel(l.Unit), unitLabel(r.Unit))
		}
		out.Unit = l.Unit
		if !r.Scalar {
			out.Kind = Gauge
		}
	}
	out.Scalar = l.Scalar && r.Scalar
	return out
}

func unitsAddable(l, r Type) bool {
	if l.Unit.SameDimension(r.Unit) {
		return true
	}
	// 단위 없는 숫자는 어느 시계열에나 더할 수 있다.
	return (l.Scalar && isPlain(l.Unit)) || (r.Scalar && isPlain(r.Unit))
}

// Validation은 쿼리를 실행하지 않고 확인한 결과다: 돌려줄 것의 형태, 정규형, 경고.
type Validation struct {
	ResultType string       `json:"resultType"`
	Kind       Kind         `json:"kind,omitempty"`
	Unit       string       `json:"unit,omitempty"`
	Labels     []string     `json:"labels,omitempty"`
	Source     string       `json:"source,omitempty"`
	Columns    []string     `json:"columns,omitempty"`
	Canonical  string       `json:"canonical"`
	Warnings   []Diagnostic `json:"warnings"`
}

// Validate는 쿼리를 읽고 확인한다. 문제가 있으면 *Error다.
func Validate(query string, services []Service) (*Validation, error) {
	expr, err := Parse(query)
	if err != nil {
		return nil, err
	}
	t, warnings, err := Check(expr, services)
	if err != nil {
		return nil, err
	}
	v := &Validation{Canonical: Format(expr), Warnings: warnings}
	if v.Warnings == nil {
		v.Warnings = []Diagnostic{}
	}
	switch {
	case t.Rows:
		v.ResultType, v.Source, v.Columns = "rows", t.Source.Name, t.Source.Columns
	case t.Scalar:
		v.ResultType, v.Unit = "scalar", t.Unit.Name
	default:
		v.ResultType, v.Kind, v.Unit, v.Labels = "series", t.Kind, t.Unit.Name, t.Labels
		if v.Labels == nil {
			v.Labels = []string{}
		}
	}
	return v, nil
}
