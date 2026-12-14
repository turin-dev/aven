package avenql

import (
	"context"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/store"
)

// Reader는 쿼리가 읽는 데이터다. api 패키지가 저장소와 로그 허브로 구현한다.
type Reader interface {
	// Scan은 소스(logs, build_logs, http, dns, flows, spans)의 이벤트를 fn에 넘긴다(순서는 상관없다).
	// fn이 false를 내면 멈춘다. 보관 한도나 로그 tail 한도로 기간 일부를 읽지 못했으면 그 사유를 돌려준다.
	Scan(ctx context.Context, req ScanRequest, fn func(*Event) bool) (partial string, err error)
	// MetricRows는 서비스별 메트릭 기록이다(from 이후, 시간순).
	MetricRows(ctx context.Context, serviceIDs []string, from time.Time) (map[string][]store.MetricRow, error)
}

// ScanRequest는 읽을 소스와 기간이다. ServiceIDs가 비었으면 모든 서비스다.
type ScanRequest struct {
	Source      string
	From, Until time.Time
	ServiceIDs  []string
}

// Options는 쿼리 밖에서 정하는 실행 조건이다.
type Options struct {
	From, Until time.Time
	// Step은 점 사이 간격이다. 0이면 기간에서 고른다(약 300점). WholeRange면 기간 전체가 한 step이다.
	Step       time.Duration
	WholeRange bool
	// Limit, Before, After, Columns는 이벤트 행 결과에만 쓴다.
	Limit         int
	Before, After string
	Columns       []string
	Services      []Service
}

const (
	DefaultLimit  = 100
	MaxLimit      = 5000
	MaxSeries     = 50
	MaxScanEvents = 200_000
	MaxSteps      = 5000
	QueryTimeout  = 30 * time.Second
	targetPoints  = 300
)

var stepChoices = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute,
	15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 3 * time.Hour, 4 * time.Hour, 6 * time.Hour,
	8 * time.Hour, 12 * time.Hour, 24 * time.Hour}

// Result는 쿼리 결과다. ResultType이 series면 시계열, rows면 이벤트, scalar면 숫자 하나다.
type Result struct {
	ResultType string       `json:"resultType"`
	Canonical  string       `json:"canonical"`
	From       time.Time    `json:"from"`
	Until      time.Time    `json:"until"`
	Warnings   []Diagnostic `json:"warnings"`

	// series
	Kind          Kind        `json:"kind,omitempty"`
	Unit          string      `json:"unit,omitempty"`
	Labels        []string    `json:"labels,omitempty"`
	StepSeconds   float64     `json:"step,omitempty"`
	WindowSeconds float64     `json:"window,omitempty"`
	Timestamps    []time.Time `json:"timestamps,omitempty"`
	Series        []SeriesOut `json:"series,omitempty"`

	// rows
	Source      string           `json:"source,omitempty"`
	Columns     []string         `json:"columns,omitempty"`
	Rows        []map[string]any `json:"rows,omitempty"`
	OlderCursor string           `json:"olderCursor,omitempty"`
	NewerCursor string           `json:"newerCursor,omitempty"`

	// scalar
	Value *float64 `json:"value,omitempty"`
}

// SeriesOut은 시계열 하나다. Values의 값은 숫자, 없는 점은 null, 분포는 HistOut이다.
type SeriesOut struct {
	Labels map[string]string `json:"labels"`
	Values []any             `json:"values"`
}

// HistOut은 step 하나의 분포 요약이다. 빈 분포의 평균과 백분위수는 null이다.
type HistOut struct {
	Count uint64   `json:"count"`
	Sum   float64  `json:"sum"`
	Min   *float64 `json:"min"`
	Max   *float64 `json:"max"`
	Mean  *float64 `json:"mean"`
	P50   *float64 `json:"p50"`
	P90   *float64 `json:"p90"`
	P99   *float64 `json:"p99"`
}

type grid struct {
	start time.Time
	step  time.Duration
	n     int
}

func (g grid) end() time.Time { return g.start.Add(time.Duration(g.n) * g.step) }

// covering은 창 [끝-w, 끝)에 t가 드는 step의 범위다. lo > hi면 없다.
func (g grid) covering(t time.Time, w time.Duration) (int, int) {
	d := t.Sub(g.start)
	lo := floorDiv(d, g.step)
	hi := floorDiv(d+w, g.step) - 1
	return max(lo, 0), min(hi, g.n-1)
}

func floorDiv(a, b time.Duration) int {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return int(q)
}

type series struct {
	labels map[string]string
	values []float64 // NaN이면 그 step에 값이 없다
	hists  []*Hist
}

type seriesSet struct {
	kind   Kind
	unit   Unit
	labels []string
	window time.Duration
	series []*series
}

type val struct {
	scalar bool
	num    float64
	unit   Unit
	set    *seriesSet
	rows   *Result
}

type executor struct {
	ctx      context.Context
	r        Reader
	opt      Options
	grid     grid
	warnings []Diagnostic
	failure  *Diagnostic
}

type execFailure struct{ d Diagnostic }

func (x *executor) fail(d Diagnostic) { panic(execFailure{d}) }

func (x *executor) warn(d Diagnostic) {
	for _, w := range x.warnings {
		if w.Code == d.Code && w.Start == d.Start && w.Message == d.Message {
			return
		}
	}
	x.warnings = append(x.warnings, d)
}

// Run은 쿼리를 읽고 확인하고 실행한다. 쿼리 문제는 *Error, 데이터를 읽지 못한 것은 그 밖의 오류다.
func Run(ctx context.Context, r Reader, query string, opt Options) (res *Result, err error) {
	expr, err := Parse(query)
	if err != nil {
		return nil, err
	}
	_, warnings, err := Check(expr, opt.Services)
	if err != nil {
		return nil, err
	}
	if !opt.Until.After(opt.From) {
		return nil, &Error{[]Diagnostic{errorAt("E_RANGE", Span{0, 0}, "the range must end after it starts")}}
	}
	g, err := chooseGrid(opt, usesMetric(expr))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, QueryTimeout)
	defer cancel()
	x := &executor{ctx: ctx, r: r, opt: opt, grid: g, warnings: warnings}
	defer func() {
		if rec := recover(); rec != nil {
			f, ok := rec.(execFailure)
			if !ok {
				panic(rec)
			}
			res, err = nil, &Error{[]Diagnostic{f.d}}
		}
	}()
	v := x.eval(expr)
	if ctx.Err() != nil {
		return nil, &Error{[]Diagnostic{errorAt("E_QUERY_TIMEOUT", Span{0, len(query)}, "the query took longer than %s; narrow the filter or the range", QueryTimeout)}}
	}
	res = x.result(v)
	res.Canonical, res.From, res.Until = Format(expr), opt.From.UTC(), opt.Until.UTC()
	res.Warnings = x.warnings
	if res.Warnings == nil {
		res.Warnings = []Diagnostic{}
	}
	return res, nil
}

func usesMetric(e Expr) bool {
	switch n := e.(type) {
	case *Pipeline:
		return n.Source == "metric"
	case *Paren:
		return usesMetric(n.Inner)
	case *Binary:
		return usesMetric(n.Left) || usesMetric(n.Right)
	}
	return false
}

// chooseGrid는 step을 정한다. 자동 step은 약 300점이 되는 반올림한 간격이고, 메트릭을 읽으면 최소 1분이다.
func chooseGrid(opt Options, metric bool) (grid, error) {
	span := opt.Until.Sub(opt.From)
	if opt.WholeRange {
		return grid{start: opt.From, step: span, n: 1}, nil
	}
	step := opt.Step
	if step <= 0 {
		target := span / targetPoints
		i := slices.IndexFunc(stepChoices, func(s time.Duration) bool { return s >= target })
		if i >= 0 {
			step = stepChoices[i]
		} else {
			step = (target + 24*time.Hour - 1) / (24 * time.Hour) * 24 * time.Hour
		}
	}
	if metric && step < time.Minute {
		step = time.Minute
	}
	start := opt.From.Truncate(step)
	n := int((opt.Until.Sub(start) + step - 1) / step)
	if n > MaxSteps {
		return grid{}, &Error{[]Diagnostic{errorAt("E_QUERY_TOO_LARGE", Span{0, 0}, "a step of %s makes %d points over this range; the limit is %d. Use a longer step", step, n, MaxSteps)}}
	}
	return grid{start: start, step: step, n: n}, nil
}

func (x *executor) eval(e Expr) *val {
	switch n := e.(type) {
	case *NumberLit:
		return &val{scalar: true, num: n.Value, unit: n.Unit}
	case *Paren:
		v := x.eval(n.Inner)
		if len(n.Stages) > 0 {
			v = &val{set: x.stages(v.set, n.Stages)}
		}
		return v
	case *Binary:
		return x.arith(n.Op, x.eval(n.Left), x.eval(n.Right))
	case *Pipeline:
		if n.Source == "metric" {
			return &val{set: x.stages(x.metricSeries(n), n.Stages)}
		}
		sd := SourceByName(n.Source)
		if n.Rollup == nil {
			return &val{rows: x.rows(n, sd)}
		}
		return &val{set: x.stages(x.eventRollup(n, sd), n.Stages)}
	}
	panic("avenql: unknown expression")
}

// window는 rollup 창의 길이다. step보다 짧으면 step으로 넓히고 알린다.
func (x *executor) window(r *Rollup) time.Duration {
	w := x.grid.step
	if r != nil && r.Over > 0 {
		if r.Over < w {
			x.warn(warningAt("W_WINDOW_WIDENED", r.Span, "the window %s is shorter than the step %s and was widened to the step", r.OverText, x.grid.step))
		} else {
			w = r.Over
		}
	}
	return w
}

// ---- 이벤트 읽기 ----

// scan은 소스에서 [from, until) 안의 필터에 맞는 이벤트를 fn에 넘긴다. fn이 false를 내면 멈춘다.
func (x *executor) scan(pl *Pipeline, sd *SourceDef, from, until time.Time, fn func(*Event) bool) {
	if sd.Name == "traces" {
		x.scanTraces(pl, from, until, fn)
		return
	}
	req := ScanRequest{Source: sd.Name, From: from, Until: until}
	if ids, narrowed := x.pushdownServices(pl.Filter); narrowed {
		if len(ids) == 0 {
			return
		}
		req.ServiceIDs = ids
	}
	x.scanRaw(req, pl, func(ev *Event) bool {
		if !matchFilter(pl.Filter, ev) {
			return true
		}
		return fn(ev)
	})
}

func (x *executor) scanRaw(req ScanRequest, pl *Pipeline, fn func(*Event) bool) {
	scanned := 0
	limited := false
	partial, err := x.r.Scan(x.ctx, req, func(ev *Event) bool {
		if x.ctx.Err() != nil || x.failure != nil {
			return false
		}
		if ev.Time.Before(req.From) || !ev.Time.Before(req.Until) {
			return true
		}
		scanned++
		if scanned > MaxScanEvents {
			limited = true
			return false
		}
		return fn(ev)
	})
	if x.failure != nil {
		x.fail(*x.failure)
	}
	if err != nil && x.ctx.Err() == nil {
		x.fail(errorAt("E_SOURCE_UNAVAILABLE", pl.SourceSpan, "%s could not be read: %v", req.Source, err))
	}
	if limited {
		x.warn(warningAt("W_SCAN_LIMIT", pl.SourceSpan, "%s read only %d events; narrow the filter or the range for complete results", req.Source, MaxScanEvents))
	}
	if partial != "" {
		x.warn(warningAt("W_PARTIAL_DATA", pl.SourceSpan, "%s", partial))
	}
}

// pushdownServices는 필터 최상위의 service=값 조건으로 읽을 서비스를 좁힌다. narrowed가 false면 모두 읽는다.
func (x *executor) pushdownServices(f FilterNode) (ids []string, narrowed bool) {
	items := []FilterNode{f}
	if and, ok := f.(*AndFilter); ok {
		items = and.Items
	}
	for _, it := range items {
		cmp, ok := it.(*Compare)
		if !ok || cmp.Ref.Custom || cmp.Ref.Name != "service" || cmp.Value.Exists || (cmp.Op != "=" && cmp.Op != "=~") {
			continue
		}
		var matched []string
		for _, s := range x.opt.Services {
			if cmp.matcher(s.Name) || cmp.matcher(s.ID) {
				if !narrowed || slices.Contains(ids, s.ID) {
					matched = append(matched, s.ID)
				}
			}
		}
		ids, narrowed = matched, true
	}
	return ids, narrowed
}

// scanTraces는 span을 trace로 묶는다. trace의 span 하나라도 필터와 맞으면 그 trace가 맞는다.
func (x *executor) scanTraces(pl *Pipeline, from, until time.Time, fn func(*Event) bool) {
	spans := map[string][]*Event{}
	matched := map[string]bool{}
	x.scanRaw(ScanRequest{Source: "spans", From: from, Until: until}, pl, func(ev *Event) bool {
		id := toText(ev.Values["trace_id"])
		spans[id] = append(spans[id], ev)
		if !matched[id] && matchFilter(pl.Filter, ev) {
			matched[id] = true
		}
		return true
	})
	for id := range matched {
		if !fn(buildTrace(id, spans[id])) {
			return
		}
	}
}

func buildTrace(id string, spans []*Event) *Event {
	sort.Slice(spans, func(i, j int) bool { return spans[i].Time.Before(spans[j].Time) })
	root := spans[0]
	for _, s := range spans {
		if toText(s.Values["parent_span_id"]) == "" {
			root = s
			break
		}
	}
	start, end := spans[0].Time, spans[0].Time
	errorCount := 0
	for _, s := range spans {
		d, _ := toNumber(s.Values["duration"])
		end = maxTime(end, s.Time.Add(time.Duration(d*float64(time.Millisecond))))
		if s.Values["status"] == "error" {
			errorCount++
		}
	}
	status := "ok"
	if errorCount > 0 {
		status = "error"
	}
	host := firstAttr(root, "http.host", "server.address", "net.host.name", "url.host")
	path := firstAttr(root, "http.route", "url.path", "http.target")
	path, _, _ = strings.Cut(path, "?")
	return &Event{Time: start, Key: id, Values: map[string]any{
		"trace_id": id, "root_service": root.Values["service"], "root_name": root.Values["name"],
		"root_component": root.Values["component"], "root_host": host, "root_path": path, "status": status,
		"duration": float64(end.Sub(start)) / float64(time.Millisecond), "span_count": float64(len(spans)),
		"error_count": float64(errorCount),
	}}
}

func firstAttr(ev *Event, keys ...string) string {
	for _, k := range keys {
		if v, ok := customValue(ev, []PathSeg{{Key: k}}); ok {
			if s := toText(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// ---- 이벤트 행 ----

func (x *executor) rows(pl *Pipeline, sd *SourceDef) *Result {
	limit := x.opt.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit = min(limit, MaxLimit)
	columns := x.columns(sd)
	var events []*Event
	x.scan(pl, sd, x.opt.From, x.opt.Until, func(ev *Event) bool {
		events = append(events, ev)
		return true
	})
	sort.SliceStable(events, func(i, j int) bool {
		if !events[i].Time.Equal(events[j].Time) {
			return events[i].Time.Before(events[j].Time)
		}
		return events[i].Key < events[j].Key
	})
	// equalRange는 시각이 ns인 이벤트의 [lo, hi) 위치다(오래된 것부터 정렬).
	equalRange := func(ns int64) (int, int) {
		lo := sort.Search(len(events), func(i int) bool { return events[i].Time.UnixNano() >= ns })
		hi := sort.Search(len(events), func(i int) bool { return events[i].Time.UnixNano() > ns })
		return lo, hi
	}
	res := &Result{ResultType: "rows", Source: sd.Name, Columns: columns, Rows: []map[string]any{}}
	var page []*Event
	if x.opt.After != "" {
		ns, seen := x.cursor(x.opt.After)
		lo, hi := equalRange(ns)
		first := min(lo+seen, hi)
		page = events[first:min(first+limit, len(events))]
		res.NewerCursor = x.opt.After
		if len(page) > 0 {
			last := page[len(page)-1].Time.UnixNano()
			lastLo, _ := equalRange(last)
			res.NewerCursor = makeCursor(last, first+len(page)-lastLo)
		}
	} else {
		end := len(events)
		if x.opt.Before != "" {
			ns, seen := x.cursor(x.opt.Before)
			lo, hi := equalRange(ns)
			end = max(hi-seen, lo)
		}
		first := max(0, end-limit)
		page = slices.Clone(events[first:end])
		slices.Reverse(page)
		if first > 0 {
			oldest := events[first].Time.UnixNano()
			_, hi := equalRange(oldest)
			res.OlderCursor = makeCursor(oldest, hi-first)
		}
		res.NewerCursor = makeCursor(x.opt.Until.UnixNano(), 0)
		if len(events) > 0 {
			newest := events[len(events)-1].Time.UnixNano()
			lo, _ := equalRange(newest)
			res.NewerCursor = makeCursor(newest, len(events)-lo)
		}
	}
	for _, ev := range page {
		res.Rows = append(res.Rows, rowOf(ev, columns))
	}
	return res
}

func makeCursor(ns int64, seen int) string {
	return strconv.FormatInt(ns, 10) + "." + strconv.Itoa(seen)
}

func (x *executor) cursor(c string) (int64, int) {
	a, b, ok := strings.Cut(c, ".")
	ns, err1 := strconv.ParseInt(a, 10, 64)
	seen, err2 := strconv.Atoi(b)
	if !ok || err1 != nil || err2 != nil || seen < 0 {
		x.fail(errorAt("E_CURSOR", Span{0, 0}, "%q is not a cursor from a previous result", c))
	}
	return ns, seen
}

// columns는 행 결과의 열이다. JSON 열은 이름을 댔을 때만 돌려준다.
func (x *executor) columns(sd *SourceDef) []string {
	if len(x.opt.Columns) == 0 {
		return sd.Columns
	}
	allowed := append(append([]string{"timestamp", "service_id"}, sd.Columns...), sd.JSONColumns...)
	for _, f := range sd.Fields {
		allowed = append(allowed, f.Name)
	}
	for _, c := range x.opt.Columns {
		if !slices.Contains(allowed, c) {
			x.fail(errorAt("E_UNKNOWN_FIELD", Span{0, 0}, "%s has no column %q; columns are %s", sd.Name, c, strings.Join(slices.Compact(slices.Sorted(slices.Values(allowed))), ", ")))
		}
	}
	return x.opt.Columns
}

func rowOf(ev *Event, columns []string) map[string]any {
	row := make(map[string]any, len(columns))
	for _, c := range columns {
		switch c {
		case "timestamp":
			row[c] = ev.Time.UTC().Format(time.RFC3339Nano)
		case "attributes":
			if v, ok := ev.Values[c]; ok {
				row[c] = v
			} else {
				row[c] = ev.Custom
			}
		default:
			row[c] = ev.Values[c]
		}
	}
	return row
}

// ---- rollup ----

type stepAcc struct {
	n, sum, min, max float64
	firstT, lastT    time.Time
	first, last      float64
	distinct         map[string]struct{}
	hist             *Hist
}

func (a *stepAcc) add(v float64, t time.Time) {
	if a.n == 0 || v < a.min {
		a.min = v
	}
	if a.n == 0 || v > a.max {
		a.max = v
	}
	if a.n == 0 || t.Before(a.firstT) {
		a.first, a.firstT = v, t
	}
	if a.n == 0 || !t.Before(a.lastT) {
		a.last, a.lastT = v, t
	}
	a.n++
	a.sum += v
}

type rollupGroup struct {
	labels map[string]string
	steps  []*stepAcc
}

func (g *rollupGroup) at(i int) *stepAcc {
	if g.steps[i] == nil {
		g.steps[i] = &stepAcc{}
	}
	return g.steps[i]
}

// finish는 rollup 함수의 step 값이다. Counter의 빈 step은 0, 나머지는 NaN(없음)이다.
func finishStep(fn string, a *stepAcc) float64 {
	if a == nil || (a.n == 0 && a.distinct == nil) {
		if fn == "count" || fn == "sum" {
			return 0
		}
		return math.NaN()
	}
	switch fn {
	case "count":
		return a.n
	case "sum":
		return a.sum
	case "avg":
		return a.sum / a.n
	case "min":
		return a.min
	case "max":
		return a.max
	case "first":
		return a.first
	case "last":
		return a.last
	case "count_distinct":
		return float64(len(a.distinct))
	}
	return math.NaN()
}

func (x *executor) eventRollup(pl *Pipeline, sd *SourceDef) *seriesSet {
	r := pl.Rollup
	w := x.window(r)
	from := x.grid.start.Add(x.grid.step - w)
	until := minTime(x.grid.end(), x.opt.Until)
	set := &seriesSet{kind: Gauge, unit: dimensionless, window: w, labels: []string{}}
	for _, by := range r.By {
		if name := formatRef(by); !slices.Contains(set.labels, name) {
			set.labels = append(set.labels, name)
		}
	}
	switch r.Func {
	case "count":
		set.kind, set.unit = Counter, countUnit(sd.EventUnit)
	case "sum":
		set.kind = Counter
	case "histogram":
		set.kind = Histogram
	}
	if r.Field != nil && !r.Field.Custom && r.Func != "count_distinct" {
		if f := sd.field(r.Field.Name); f != nil && f.Unit != "" {
			set.unit, _ = ParseUnit(f.Unit)
		}
	}
	groups := map[string]*rollupGroup{}
	var order []*rollupGroup
	x.scan(pl, sd, from, until, func(ev *Event) bool {
		lo, hi := x.grid.covering(ev.Time, w)
		if lo > hi {
			return true
		}
		labels := map[string]string{}
		for _, by := range r.By {
			v, _ := refValue(ev, by)
			labels[formatRef(by)] = toText(v)
		}
		key := labelKey(labels)
		g := groups[key]
		if g == nil {
			if len(groups) >= MaxSeries {
				d := seriesLimit(pl.SourceSpan, set.labels)
				x.failure = &d
				return false
			}
			g = &rollupGroup{labels: labels, steps: make([]*stepAcc, x.grid.n)}
			groups[key] = g
			order = append(order, g)
		}
		switch r.Func {
		case "count":
			for i := lo; i <= hi; i++ {
				g.at(i).add(1, ev.Time)
			}
		case "count_distinct":
			v, ok := refValue(ev, r.Field)
			if !ok || v == nil {
				return true
			}
			s := toText(v)
			for i := lo; i <= hi; i++ {
				a := g.at(i)
				if a.distinct == nil {
					a.distinct = map[string]struct{}{}
				}
				a.distinct[s] = struct{}{}
			}
		case "histogram":
			v, _ := refValue(ev, r.Field)
			n, ok := toNumber(v)
			if !ok {
				return true
			}
			for i := lo; i <= hi; i++ {
				a := g.at(i)
				if a.hist == nil {
					a.hist = newHist()
				}
				a.hist.Add(n)
			}
		default:
			v, _ := refValue(ev, r.Field)
			n, ok := toNumber(v)
			if !ok {
				return true
			}
			for i := lo; i <= hi; i++ {
				g.at(i).add(n, ev.Time)
			}
		}
		return true
	})
	if len(order) == 0 && len(r.By) == 0 && (r.Func == "count" || r.Func == "sum") {
		order = append(order, &rollupGroup{labels: map[string]string{}, steps: make([]*stepAcc, x.grid.n)})
	}
	for _, g := range order {
		s := &series{labels: g.labels}
		if set.kind == Histogram {
			s.hists = make([]*Hist, x.grid.n)
			for i, a := range g.steps {
				if a != nil && a.hist != nil {
					s.hists[i] = a.hist
				} else {
					s.hists[i] = newHist()
				}
			}
		} else {
			s.values = make([]float64, x.grid.n)
			for i, a := range g.steps {
				s.values[i] = finishStep(r.Func, a)
			}
		}
		set.series = append(set.series, s)
	}
	return set
}

func seriesLimit(span Span, labels []string) Diagnostic {
	if len(labels) == 0 {
		return errorAt("E_SERIES_LIMIT", span, "this source would return more than %d series", MaxSeries)
	}
	return errorAt("E_SERIES_LIMIT", span, "this source would return more than %d series, grouped by %s; group by fewer labels or narrow the filter", MaxSeries, strings.Join(labels, ", "))
}

func refValue(ev *Event, r *Ref) (any, bool) {
	if r.Custom {
		return customValue(ev, r.Path)
	}
	v, ok := ev.Values[r.Name]
	return v, ok
}

func labelKey(labels map[string]string) string {
	keys := slices.Sorted(func(yield func(string) bool) {
		for k := range labels {
			if !yield(k) {
				return
			}
		}
	})
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k + "=" + labels[k] + "\x00")
	}
	return b.String()
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// ---- 메트릭 ----

type sample struct {
	t time.Time
	v float64
}

func (x *executor) metricSeries(pl *Pipeline) *seriesSet {
	md := MetricByName(pl.Metric)
	unit, _ := ParseUnit(md.Unit)
	w := x.window(pl.Rollup)
	from := x.grid.start.Add(x.grid.step - w)
	until := minTime(x.grid.end(), x.opt.Until)
	fn := map[Kind]string{Counter: "sum", UpDownCounter: "avg", Gauge: "last"}[md.Kind]
	if pl.Rollup != nil {
		fn = pl.Rollup.Func
	}
	var services []Service
	for _, s := range x.opt.Services {
		ev := &Event{Values: map[string]any{"service": s.Name, "service_id": s.ID}}
		if matchFilter(pl.Filter, ev) {
			services = append(services, s)
		}
	}
	set := &seriesSet{kind: md.Kind, unit: unit, labels: slices.Clone(md.Labels), window: w}
	if len(services) == 0 {
		return set
	}
	ids := make([]string, len(services))
	for i, s := range services {
		ids[i] = s.ID
	}
	// 네트워크 바이트는 누적값이라 기간 앞의 기록 하나가 더 있어야 첫 차이를 구한다.
	rowsBy, err := x.r.MetricRows(x.ctx, ids, from.Add(-15*time.Minute))
	if err != nil {
		x.fail(errorAt("E_SOURCE_UNAVAILABLE", pl.SourceSpan, "metrics could not be read: %v", err))
	}
	slices.SortFunc(services, func(a, b Service) int { return strings.Compare(a.Name, b.Name) })
	for _, svc := range services {
		samples := metricSamples(md.Name, rowsBy[svc.ID])
		steps := make([]*stepAcc, x.grid.n)
		found := false
		for _, s := range samples {
			if s.t.Before(from) || !s.t.Before(until) {
				continue
			}
			lo, hi := x.grid.covering(s.t, w)
			for i := lo; i <= hi; i++ {
				if steps[i] == nil {
					steps[i] = &stepAcc{}
				}
				steps[i].add(s.v, s.t)
				found = true
			}
		}
		if !found {
			continue
		}
		if len(set.series) >= MaxSeries {
			x.fail(seriesLimit(pl.SourceSpan, set.labels))
		}
		values := make([]float64, x.grid.n)
		for i, a := range steps {
			values[i] = finishStep(fn, a)
		}
		set.series = append(set.series, &series{labels: map[string]string{"service": svc.Name}, values: values})
	}
	return set
}

// metricSamples는 서비스의 메트릭 기록을 메트릭 하나의 샘플로 바꾼다.
func metricSamples(name string, rows []store.MetricRow) []sample {
	var out []sample
	for i, r := range rows {
		t := time.Unix(r.T, 0)
		switch name {
		case "aven.cpu.time":
			// CPU는 replica 합계 사용률(100 = 코어 하나)이고 Resolution초 동안의 평균이다.
			out = append(out, sample{t, r.CPU / 100 * float64(r.Resolution)})
		case "aven.memory.usage":
			out = append(out, sample{t, float64(r.Mem)})
		case "aven.memory.limit":
			if r.MemLimit > 0 {
				out = append(out, sample{t, float64(r.MemLimit)})
			}
		case "aven.network.rx", "aven.network.tx":
			if i == 0 {
				continue
			}
			cur, prev := r.Rx, rows[i-1].Rx
			if name == "aven.network.tx" {
				cur, prev = r.Tx, rows[i-1].Tx
			}
			delta := cur - prev
			if delta < 0 { // 컨테이너가 다시 떠서 누적값이 처음부터 시작했다
				delta = cur
			}
			out = append(out, sample{t, float64(delta)})
		case "aven.volume.usage":
			if r.Disk != nil {
				out = append(out, sample{t, float64(*r.Disk)})
			}
		case "aven.replicas":
			out = append(out, sample{t, float64(r.Replicas)})
		}
	}
	return out
}

// ---- stage ----

func (x *executor) stages(set *seriesSet, stages []*Stage) *seriesSet {
	for _, s := range stages {
		set = x.stage(set, s)
	}
	return set
}

func (x *executor) stage(set *seriesSet, s *Stage) *seriesSet {
	hist := set.kind == Histogram
	q, isPercentile := percentiles[s.Name]
	if s.Name == "quantile" {
		q, isPercentile = s.Quantile, true
	}
	switch {
	case hist && (isPercentile || s.Name == "sum" || s.Name == "count" || s.Name == "avg" || s.Name == "min" || s.Name == "max"):
		out := &seriesSet{kind: Gauge, unit: set.unit, labels: set.labels, window: set.window}
		switch s.Name {
		case "sum":
			out.kind = Counter
		case "count":
			out.kind, out.unit = Counter, dimensionless
		}
		for _, sr := range set.series {
			values := make([]float64, len(sr.hists))
			for i, h := range sr.hists {
				values[i] = extract(h, s.Name, q, isPercentile)
			}
			out.series = append(out.series, &series{labels: sr.labels, values: values})
		}
		return out
	case s.Name == "sum" || s.Name == "avg" || s.Name == "min" || s.Name == "max" || s.Name == "merge" || s.Name == "count_series":
		return x.aggregate(set, s)
	case s.Name == "rate":
		per := time.Second
		if s.Per > 0 {
			per = s.Per
		}
		scale := per.Seconds() / set.window.Seconds()
		return mapValues(set, UpDownCounter, rateUnit(set.unit, s), func(v float64) float64 { return v * scale })
	case s.Name == "cumsum":
		out := mapValues(set, UpDownCounter, set.unit, func(v float64) float64 { return v })
		for _, sr := range out.series {
			total := 0.0
			for i, v := range sr.values {
				if !math.IsNaN(v) {
					total += v
				}
				sr.values[i] = total
			}
		}
		return out
	case s.Name == "to":
		from := set.unit
		return mapValues(set, set.kind, s.ToUnit, func(v float64) float64 { return from.Convert(v, s.ToUnit) })
	case s.Name == "arith":
		operand := &val{scalar: true, num: s.Operand.Value, unit: s.Operand.Unit}
		return x.arith(s.Op, &val{set: set}, operand).set
	}
	panic("avenql: unchecked stage " + s.Name)
}

func extract(h *Hist, name string, q float64, percentile bool) float64 {
	switch {
	case percentile:
		return h.Quantile(q)
	case name == "sum":
		return h.Sum
	case name == "count":
		return float64(h.Count)
	case name == "avg":
		return h.Mean()
	case h.Count == 0:
		return math.NaN()
	case name == "min":
		return h.Min
	}
	return h.Max
}

func mapValues(set *seriesSet, kind Kind, unit Unit, f func(float64) float64) *seriesSet {
	out := &seriesSet{kind: kind, unit: unit, labels: set.labels, window: set.window}
	for _, sr := range set.series {
		values := make([]float64, len(sr.values))
		for i, v := range sr.values {
			values[i] = f(v)
		}
		out.series = append(out.series, &series{labels: sr.labels, values: values})
	}
	return out
}

// aggregate는 같은 step의 여러 시계열을 묶는다(by, without, 또는 전부 하나로).
func (x *executor) aggregate(set *seriesSet, s *Stage) *seriesSet {
	names := []string{}
	switch {
	case s.By != nil:
		for _, r := range s.By {
			if n := formatRef(r); !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	case s.Without != nil:
		for _, l := range set.labels {
			if !slices.ContainsFunc(s.Without, func(r *Ref) bool { return formatRef(r) == l }) {
				names = append(names, l)
			}
		}
	}
	out := &seriesSet{kind: set.kind, unit: set.unit, labels: names, window: set.window}
	switch s.Name {
	case "avg", "min", "max":
		out.kind = Gauge
	case "count_series":
		out.kind, out.unit = Gauge, countUnit("{series}")
	}
	groups := map[string][]*series{}
	var keys []string
	for _, sr := range set.series {
		labels := map[string]string{}
		for _, n := range names {
			labels[n] = sr.labels[n]
		}
		key := labelKey(labels)
		if groups[key] == nil {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], sr)
	}
	for _, key := range keys {
		members := groups[key]
		labels := map[string]string{}
		for _, n := range names {
			labels[n] = members[0].labels[n]
		}
		res := &series{labels: labels}
		if s.Name == "merge" {
			res.hists = make([]*Hist, x.grid.n)
			for i := range res.hists {
				h := newHist()
				for _, m := range members {
					h.Merge(m.hists[i])
				}
				res.hists[i] = h
			}
		} else {
			res.values = make([]float64, x.grid.n)
			for i := range res.values {
				res.values[i] = combine(s.Name, members, i)
			}
		}
		out.series = append(out.series, res)
	}
	return out
}

func combine(op string, members []*series, i int) float64 {
	count, total := 0.0, 0.0
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, m := range members {
		var v float64
		if m.hists != nil {
			if m.hists[i] == nil || m.hists[i].Count == 0 {
				continue
			}
			v = 1
		} else {
			v = m.values[i]
		}
		if math.IsNaN(v) {
			continue
		}
		count++
		total += v
		lo, hi = math.Min(lo, v), math.Max(hi, v)
	}
	switch {
	case op == "count_series":
		return count
	case count == 0:
		return math.NaN()
	case op == "sum":
		return total
	case op == "avg":
		return total / count
	case op == "min":
		return lo
	}
	return hi
}

// ---- 산술 ----

// arith는 두 값의 산술이다. 시계열끼리는 공통 레이블 값이 같은 시계열끼리 짝짓고, 레이블이 적은 쪽은 여러 번 쓴다.
func (x *executor) arith(op string, l, r *val) *val {
	if l.scalar && r.scalar {
		v, unit := applyOp(op, l.num, l.unit, r.num, r.unit)
		return &val{scalar: true, num: v, unit: unit}
	}
	var lu, ru Unit
	var lWindow time.Duration
	if l.set != nil {
		lu, lWindow = l.set.unit, l.set.window
	} else {
		lu = l.unit
	}
	if r.set != nil {
		ru = r.set.unit
		if l.set == nil {
			lWindow = r.set.window
		}
	} else {
		ru = r.unit
	}
	_, unit := applyOp(op, 1, lu, 1, ru)
	out := &seriesSet{kind: arithKind(op, l, r), unit: unit, window: lWindow}
	valueAt := func(v *val, s *series, i int) float64 {
		if s == nil {
			return v.num
		}
		return s.values[i]
	}
	emit := func(ls, rs *series, labels map[string]string) {
		values := make([]float64, x.grid.n)
		for i := range values {
			values[i], _ = applyOp(op, valueAt(l, ls, i), lu, valueAt(r, rs, i), ru)
		}
		out.series = append(out.series, &series{labels: labels, values: values})
	}
	switch {
	case l.scalar:
		out.labels = r.set.labels
		for _, rs := range r.set.series {
			emit(nil, rs, rs.labels)
		}
	case r.scalar:
		out.labels = l.set.labels
		for _, ls := range l.set.series {
			emit(ls, nil, ls.labels)
		}
	default:
		small, large, smallIsLeft := l.set, r.set, true
		if len(small.labels) > len(large.labels) {
			small, large, smallIsLeft = large, small, false
		}
		out.labels = large.labels
		index := map[string]*series{}
		for _, s := range small.series {
			index[labelKey(s.labels)] = s
		}
		for _, big := range large.series {
			sub := map[string]string{}
			for _, n := range small.labels {
				sub[n] = big.labels[n]
			}
			match := index[labelKey(sub)]
			if match == nil {
				continue
			}
			if smallIsLeft {
				emit(match, big, big.labels)
			} else {
				emit(big, match, big.labels)
			}
		}
	}
	return &val{set: out}
}

func arithKind(op string, l, r *val) Kind {
	switch {
	case l.scalar:
		if op == "*" && r.set != nil && l.unit.IsDimensionless() {
			return r.set.kind
		}
		if op == "+" || op == "-" {
			return r.set.kind
		}
		return Gauge
	case r.scalar:
		if op == "%" || op == "+" || op == "-" || r.unit.IsDimensionless() {
			return l.set.kind
		}
		return Gauge
	case op == "+" || op == "-":
		if l.set.kind == r.set.kind {
			return l.set.kind
		}
	}
	return Gauge
}

// applyOp은 값 둘의 산술과 결과 단위다. 더하고 뺄 때는 오른쪽을 왼쪽 단위로 바꾸고,
// 곱하고 나눠서 차원이 없어지면 배율을 값에 반영해 단위 없는 값으로 만든다. 0으로 나누면 NaN이다.
func applyOp(op string, a float64, au Unit, b float64, bu Unit) (float64, Unit) {
	switch op {
	case "+", "-":
		// 단위 없는 숫자는 그대로 더하고, 단위가 있으면 왼쪽 단위로 바꿔 더한다.
		unit := au
		switch {
		case isPlain(au):
			unit = bu
		case !isPlain(bu):
			b = bu.Convert(b, au)
		}
		if op == "+" {
			return a + b, unit
		}
		return a - b, unit
	case "*", "/":
		var u Unit
		var v float64
		if op == "*" {
			u, v = multiplyUnits(au, bu), a*b
		} else {
			u = divideUnits(au, bu)
			v = math.NaN()
			if b != 0 {
				v = a / b
			}
		}
		simple := simplifyUnit(u)
		return v * u.Factor / simple.Factor, simple
	case "%":
		if !bu.IsDimensionless() {
			b = bu.Convert(b, au)
		}
		if b == 0 {
			return math.NaN(), au
		}
		return math.Mod(a, b), au
	}
	return math.NaN(), au
}

// ---- 결과 ----

func (x *executor) result(v *val) *Result {
	switch {
	case v.rows != nil:
		return v.rows
	case v.scalar:
		n := v.num
		return &Result{ResultType: "scalar", Unit: v.unit.Name, Value: &n}
	}
	set := v.set
	res := &Result{ResultType: "series", Kind: set.kind, Unit: set.unit.Name, Labels: set.labels,
		StepSeconds: x.grid.step.Seconds(), WindowSeconds: set.window.Seconds(), Series: []SeriesOut{}}
	if res.Labels == nil {
		res.Labels = []string{}
	}
	for i := range x.grid.n {
		res.Timestamps = append(res.Timestamps, x.grid.start.Add(time.Duration(i)*x.grid.step).UTC())
	}
	for _, s := range set.series {
		out := SeriesOut{Labels: s.labels, Values: make([]any, x.grid.n)}
		for i := range x.grid.n {
			if s.hists != nil {
				out.Values[i] = histOut(s.hists[i])
			} else {
				out.Values[i] = number(s.values[i])
			}
		}
		res.Series = append(res.Series, out)
	}
	if x.grid.n == 1 {
		// 기간 전체가 한 step이면 값이 큰 시계열부터 보인다.
		sort.SliceStable(res.Series, func(i, j int) bool { return seriesRank(res.Series[i]) > seriesRank(res.Series[j]) })
	} else {
		sort.SliceStable(res.Series, func(i, j int) bool { return labelKey(res.Series[i].Labels) < labelKey(res.Series[j].Labels) })
	}
	return res
}

func seriesRank(s SeriesOut) float64 {
	switch v := s.Values[0].(type) {
	case *float64:
		if v != nil {
			return *v
		}
	case HistOut:
		return float64(v.Count)
	}
	return math.Inf(-1)
}

func number(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

func histOut(h *Hist) HistOut {
	out := HistOut{Count: h.Count, Sum: h.Sum, Mean: number(h.Mean()), P50: number(h.Quantile(0.5)),
		P90: number(h.Quantile(0.9)), P99: number(h.Quantile(0.99))}
	if h.Count > 0 {
		out.Min, out.Max = number(h.Min), number(h.Max)
	}
	return out
}
