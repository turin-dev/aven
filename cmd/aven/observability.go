package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"
)

// aven observability (o11y): avenQL 쿼리를 연결된 환경에서 실행한다(docs/avenql.md).

type o11yOpts struct {
	sub, query, file       string
	env, project           string
	since, until, step     string
	before, after, columns string
	limit                  int
	jsonOut, follow        bool
}

var o11yValueFlags = map[string]bool{"e": true, "environment": true, "p": true, "project": true, "file": true, "S": true, "since": true,
	"from": true, "U": true, "until": true, "to": true, "step": true, "n": true, "limit": true, "before": true, "after": true, "columns": true}

func parseO11yArgs(args []string) (*o11yOpts, error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return nil, fmt.Errorf("usage: aven observability query|check|schema (aven help observability)")
	}
	o := &o11yOpts{sub: args[0]}
	switch o.sub {
	case "q":
		o.sub = "query"
	case "query", "check", "schema":
	default:
		return nil, fmt.Errorf("unknown subcommand %q (query|check|schema)", o.sub)
	}
	var flags, pos []string
	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if a == "--" {
			pos = append(pos, rest[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && o11yValueFlags[strings.TrimLeft(a, "-")] && i+1 < len(rest) {
				i++
				flags = append(flags, rest[i])
			}
			continue
		}
		pos = append(pos, a)
	}
	fl := flag.NewFlagSet("observability "+o.sub, flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	str := func(p *string, def, usage string, names ...string) {
		for _, n := range names {
			fl.StringVar(p, n, def, usage)
		}
	}
	str(&o.env, "", "environment name or id (default: linked)", "e", "environment")
	str(&o.project, "", "project id or name (requires --environment)", "p", "project")
	str(&o.file, "", "read the query from a file", "file")
	str(&o.since, "1h", "start of the range: 30m, 6h, 7d or RFC 3339", "S", "since", "from")
	str(&o.until, "", "end of the range (default: now)", "U", "until", "to")
	str(&o.step, "", "step between points: 30s, 5m, 1h, 1d, seconds, or 0 for the whole range", "step")
	str(&o.before, "", "events before a previous result's olderCursor", "before")
	str(&o.after, "", "events after a previous result's newerCursor", "after")
	str(&o.columns, "", "columns to return, comma-separated", "columns")
	fl.IntVar(&o.limit, "n", 0, "events per page (1-5000, default 100)")
	fl.IntVar(&o.limit, "limit", 0, "events per page (1-5000, default 100)")
	fl.BoolVar(&o.jsonOut, "json", false, "JSON output")
	fl.BoolVar(&o.follow, "f", false, "keep printing new events")
	fl.BoolVar(&o.follow, "follow", false, "keep printing new events")
	if err := fl.Parse(flags); err != nil {
		return nil, err
	}
	pos = append(pos, fl.Args()...)
	if o.project != "" && o.env == "" {
		return nil, fmt.Errorf("--project requires --environment")
	}
	if o.limit < 0 || o.limit > 5000 {
		return nil, fmt.Errorf("--limit must be between 1 and 5000")
	}
	if o.follow && (o.until != "" || o.before != "" || o.step != "") {
		return nil, fmt.Errorf("--follow conflicts with --until, --before and --step")
	}
	if o.sub == "schema" {
		return o, nil
	}
	switch {
	case len(pos) > 1:
		return nil, fmt.Errorf("pass the query as one argument; quote it: aven o11y %s 'logs{level=error}'", o.sub)
	case o.file != "" && len(pos) == 1 && pos[0] != "-":
		return nil, fmt.Errorf("pass the query either as an argument or with --file")
	case len(pos) == 1 && pos[0] != "-":
		o.query = pos[0]
	}
	return o, nil
}

// readQuery는 인자, --file, 또는 표준 입력의 쿼리다.
func (o *o11yOpts) readQuery(stdin io.Reader) (string, error) {
	switch {
	case o.query != "":
		return o.query, nil
	case o.file != "":
		b, err := os.ReadFile(o.file)
		return string(b), err
	}
	b, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
	if err == nil && strings.TrimSpace(string(b)) == "" {
		err = fmt.Errorf("no query: pass one as an argument, with --file, or on stdin")
	}
	return string(b), err
}

func (o *o11yOpts) target(c *config) *link {
	if o.project == "" {
		return (&targetFlags{env: &o.env}).resolve(c)
	}
	p := c.project(o.project)
	e := findEnv(p, o.env)
	if e == nil {
		die("environment %q not found (%s)", o.env, names(p.Environments, func(e envRef) string { return e.Name }))
	}
	return &link{ProjectID: p.ID, Project: p.Name, EnvironmentID: e.ID, Environment: e.Name}
}

type o11yDiagnostic struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Start    int    `json:"start"`
	End      int    `json:"end"`
	Fix      *struct {
		Label string `json:"label"`
		Query string `json:"query"`
	} `json:"fix"`
}

type o11yResult struct {
	ResultType  string           `json:"resultType"`
	Canonical   string           `json:"canonical"`
	From        time.Time        `json:"from"`
	Until       time.Time        `json:"until"`
	Warnings    []o11yDiagnostic `json:"warnings"`
	Kind        string           `json:"kind"`
	Unit        string           `json:"unit"`
	Labels      []string         `json:"labels"`
	Step        float64          `json:"step"`
	Timestamps  []time.Time      `json:"timestamps"`
	Series      []o11ySeries     `json:"series"`
	Source      string           `json:"source"`
	Columns     []string         `json:"columns"`
	Rows        []map[string]any `json:"rows"`
	OlderCursor string           `json:"olderCursor"`
	NewerCursor string           `json:"newerCursor"`
	Value       *float64         `json:"value"`
}

type o11ySeries struct {
	Labels map[string]string `json:"labels"`
	Values []json.RawMessage `json:"values"`
}

// o11yPost는 avenQL 라우트를 부른다. 쿼리 오류(400)는 진단을 그대로 돌려준다.
func o11yPost(c *config, path string, body any) (raw []byte, diags []o11yDiagnostic, err error) {
	b, _ := json.Marshal(body)
	resp, err := c.req("POST", path, bytes.NewReader(b), "application/json")
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	raw, _ = io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Error       string           `json:"error"`
			Diagnostics []o11yDiagnostic `json:"diagnostics"`
		}
		if json.Unmarshal(raw, &e) == nil && len(e.Diagnostics) > 0 {
			return raw, e.Diagnostics, nil
		}
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		return nil, nil, responseError("POST", path, resp)
	}
	return raw, nil, nil
}

func cmdObservability(c *config, args []string) {
	o, err := parseO11yArgs(args)
	if err != nil {
		dieUsage("%v", err)
	}
	l := o.target(c)
	base := "/environments/" + url.PathEscape(l.EnvironmentID) + "/avenql/"
	if o.sub == "schema" {
		o11ySchema(c, base, o.jsonOut)
		return
	}
	query, err := o.readQuery(os.Stdin)
	if err != nil {
		die("%v", err)
	}
	body := map[string]any{"query": query, "since": o.since, "until": o.until, "step": o.step, "limit": o.limit,
		"before": o.before, "after": o.after}
	if o.columns != "" {
		body["columns"] = strings.Split(o.columns, ",")
	}
	path := base + o.sub
	raw, diags, err := o11yPost(c, path, body)
	if err != nil {
		die("%v", err)
	}
	if diags != nil {
		if o.jsonOut {
			os.Stdout.Write(raw)
		} else {
			printDiagnostics(os.Stderr, query, diags)
		}
		os.Exit(1)
	}
	if o.jsonOut && !o.follow {
		os.Stdout.Write(raw)
		return
	}
	if o.sub == "check" {
		printCheck(os.Stdout, raw)
		return
	}
	var res o11yResult
	if err := json.Unmarshal(raw, &res); err != nil {
		die("unexpected response: %v", err)
	}
	printDiagnostics(os.Stderr, query, res.Warnings)
	if o.follow {
		if res.ResultType != "rows" {
			dieUsage("--follow works on event queries (a source without a rollup)")
		}
		o11yFollow(c, path, body, res, o.jsonOut)
		return
	}
	printO11yResult(os.Stdout, res)
	if res.OlderCursor != "" {
		fmt.Fprintf(os.Stderr, "older events: --before %s --since %s\n", res.OlderCursor, res.From.Format(time.RFC3339))
	}
}

// o11yFollow는 지금까지의 이벤트를 오래된 것부터 찍고, 2초마다 그 뒤의 새 이벤트를 찍는다(Ctrl+C까지).
func o11yFollow(c *config, path string, body map[string]any, first o11yResult, jsonOut bool) {
	rows := first.Rows
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	emit := func(rows []map[string]any) {
		for _, r := range rows {
			if jsonOut {
				b, _ := json.Marshal(r)
				fmt.Println(string(b))
				continue
			}
			fmt.Fprintln(w, rowLine(first.Columns, r))
		}
		w.Flush()
	}
	if !jsonOut {
		fmt.Fprintln(w, strings.ToUpper(strings.Join(first.Columns, "\t")))
	}
	emit(rows)
	cursor := first.NewerCursor
	body["since"] = first.From.Format(time.RFC3339Nano)
	for {
		time.Sleep(2 * time.Second)
		body["after"], body["until"] = cursor, ""
		raw, diags, err := o11yPost(c, path, body)
		if err == nil && diags != nil {
			err = fmt.Errorf("%s: %s", diags[0].Code, diags[0].Message)
		}
		if err != nil {
			die("%v\nresume with: --after %s --since %s", err, cursor, first.From.Format(time.RFC3339))
		}
		var page o11yResult
		if err := json.Unmarshal(raw, &page); err != nil {
			die("unexpected response: %v", err)
		}
		emit(page.Rows)
		cursor = page.NewerCursor
	}
}

// printDiagnostics는 문제마다 메시지와 쿼리의 해당 줄, 그 아래 ^ 표시, 고친 쿼리를 찍는다. 위치는 글자 단위다.
func printDiagnostics(w io.Writer, query string, diags []o11yDiagnostic) {
	runes := []rune(query)
	for _, d := range diags {
		fmt.Fprintf(w, "%s[%s]: %s\n", d.Severity, d.Code, d.Message)
		start, end := min(max(d.Start, 0), len(runes)), min(max(d.End, d.Start), len(runes))
		lineStart := start
		for lineStart > 0 && runes[lineStart-1] != '\n' {
			lineStart--
		}
		lineEnd := start
		for lineEnd < len(runes) && runes[lineEnd] != '\n' {
			lineEnd++
		}
		if lineEnd > lineStart {
			width := max(1, min(end, lineEnd)-start)
			fmt.Fprintf(w, "  │ %s\n  │ %s%s\n", string(runes[lineStart:lineEnd]), strings.Repeat(" ", start-lineStart), strings.Repeat("^", width))
		}
		if d.Fix != nil {
			fmt.Fprintf(w, "  = fix (%s): %s\n", d.Fix.Label, d.Fix.Query)
		}
	}
}

func printCheck(w io.Writer, raw []byte) {
	var v struct {
		ResultType string           `json:"resultType"`
		Kind       string           `json:"kind"`
		Unit       string           `json:"unit"`
		Labels     []string         `json:"labels"`
		Source     string           `json:"source"`
		Columns    []string         `json:"columns"`
		Canonical  string           `json:"canonical"`
		Warnings   []o11yDiagnostic `json:"warnings"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		die("unexpected response: %v", err)
	}
	switch v.ResultType {
	case "rows":
		fmt.Fprintf(w, "returns: %s events (columns %s)\n", v.Source, strings.Join(v.Columns, ", "))
	case "scalar":
		fmt.Fprintf(w, "returns: a number %s\n", v.Unit)
	default:
		labels := "no labels"
		if len(v.Labels) > 0 {
			labels = "labels " + strings.Join(v.Labels, ", ")
		}
		fmt.Fprintf(w, "returns: %s series, unit %s, %s\n", v.Kind, unitOrNone(v.Unit), labels)
	}
	fmt.Fprintf(w, "canonical: %s\n", v.Canonical)
	printDiagnostics(w, v.Canonical, v.Warnings)
}

func unitOrNone(u string) string {
	if u == "" {
		return "none"
	}
	return u
}

func printO11yResult(out io.Writer, res o11yResult) {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	defer w.Flush()
	switch res.ResultType {
	case "scalar":
		if res.Value != nil {
			fmt.Fprintln(w, strings.TrimSpace(fmtO11y(*res.Value)+" "+res.Unit))
		}
		return
	case "rows":
		if len(res.Rows) == 0 {
			fmt.Fprintf(out, "no %s events from %s to %s\n", res.Source, res.From.Local().Format("2006-01-02 15:04"), res.Until.Local().Format("15:04"))
			return
		}
		fmt.Fprintln(w, strings.ToUpper(strings.Join(res.Columns, "\t")))
		for _, r := range res.Rows {
			fmt.Fprintln(w, rowLine(res.Columns, r))
		}
		return
	}
	fmt.Fprintf(out, "%s · %s · step %s · %s – %s\n", res.Kind, unitOrNone(res.Unit), fmtStep(res.Step),
		res.From.Local().Format("2006-01-02 15:04"), res.Until.Local().Format("2006-01-02 15:04"))
	if len(res.Series) == 0 {
		fmt.Fprintln(out, "no series")
		return
	}
	header := append([]string{}, res.Labels...)
	hist := res.Kind == "Histogram"
	single := len(res.Timestamps) == 1
	switch {
	case hist:
		header = append(header, "COUNT")
	case single:
		header = append(header, "VALUE")
	default:
		header = append(header, "LAST", "MIN", "AVG", "MAX")
	}
	fmt.Fprintln(w, strings.ToUpper(strings.Join(header, "\t")))
	for _, s := range res.Series {
		cells := []string{}
		for _, l := range res.Labels {
			cells = append(cells, dashIfEmpty(s.Labels[l]))
		}
		if hist {
			total := 0.0
			for _, v := range s.Values {
				var h struct{ Count float64 }
				if json.Unmarshal(v, &h) == nil {
					total += h.Count
				}
			}
			cells = append(cells, fmtO11y(total))
		} else {
			cells = append(cells, seriesStats(s.Values, single)...)
		}
		fmt.Fprintln(w, strings.Join(cells, "\t"))
	}
}

// seriesStats는 시계열의 마지막, 최소, 평균, 최대 값이다(없는 점은 건너뛴다).
func seriesStats(values []json.RawMessage, single bool) []string {
	var nums []float64
	for _, v := range values {
		var f *float64
		if json.Unmarshal(v, &f) == nil && f != nil {
			nums = append(nums, *f)
		}
	}
	if len(nums) == 0 {
		if single {
			return []string{"-"}
		}
		return []string{"-", "-", "-", "-"}
	}
	if single {
		return []string{fmtO11y(nums[0])}
	}
	lo, hi, sum := math.Inf(1), math.Inf(-1), 0.0
	for _, n := range nums {
		lo, hi, sum = math.Min(lo, n), math.Max(hi, n), sum+n
	}
	return []string{fmtO11y(nums[len(nums)-1]), fmtO11y(lo), fmtO11y(sum / float64(len(nums))), fmtO11y(hi)}
}

// fmtStep은 step을 짧게 쓴다(30s, 5m, 1h, 1h30m).
func fmtStep(seconds float64) string {
	out := time.Duration(seconds * float64(time.Second)).String()
	for _, zero := range []string{"0s", "0m"} {
		if strings.HasSuffix(out, zero) && out != zero {
			out = strings.TrimSuffix(out, zero)
		}
	}
	return out
}

func fmtO11y(v float64) string {
	if math.Abs(v) >= 1000 || v == math.Trunc(v) {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return strconv.FormatFloat(v, 'g', 4, 64)
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// rowLine은 이벤트 한 줄이다. 시각은 지역 시간, 여러 줄 값은 한 줄로 바꾼다.
func rowLine(columns []string, row map[string]any) string {
	cells := make([]string, len(columns))
	for i, c := range columns {
		v := row[c]
		switch x := v.(type) {
		case nil:
			cells[i] = "-"
		case string:
			if c == "timestamp" {
				if t, err := time.Parse(time.RFC3339Nano, x); err == nil {
					x = t.Local().Format("2006-01-02 15:04:05.000")
				}
			}
			cells[i] = dashIfEmpty(strings.NewReplacer("\n", " ", "\t", " ").Replace(x))
		case float64:
			cells[i] = fmtO11y(x)
		default:
			b, _ := json.Marshal(x)
			cells[i] = string(b)
		}
		if utf8.RuneCountInString(cells[i]) > 200 {
			cells[i] = string([]rune(cells[i])[:199]) + "…"
		}
	}
	return strings.Join(cells, "\t")
}

func o11ySchema(c *config, base string, jsonOut bool) {
	var schema struct {
		Metrics []struct {
			Name, Kind, Unit, Description string
			Labels                        []string
		} `json:"metrics"`
		Sources []struct {
			Name, Description string
			Fields            []struct {
				Name   string
				Label  bool
				Number bool
				Unit   string
			}
			CustomFields bool `json:"custom_fields"`
		} `json:"sources"`
		Services []string `json:"services"`
	}
	if jsonOut {
		var raw json.RawMessage
		if err := c.call("GET", base+"schema", nil, &raw); err != nil {
			die("%v", err)
		}
		os.Stdout.Write(append(raw, '\n'))
		return
	}
	if err := c.call("GET", base+"schema", nil, &schema); err != nil {
		die("%v", err)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "METRIC\tKIND\tUNIT\tLABELS")
	for _, m := range schema.Metrics {
		fmt.Fprintf(w, "metric %s\t%s\t%s\t%s\n", m.Name, m.Kind, m.Unit, strings.Join(m.Labels, ", "))
	}
	w.Flush()
	fmt.Println()
	w = tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "SOURCE\tLABELS\tNUMERIC FIELDS")
	for _, s := range schema.Sources {
		var labels, fields []string
		for _, f := range s.Fields {
			if f.Label {
				labels = append(labels, f.Name)
			}
			if f.Number {
				fields = append(fields, strings.TrimSpace(f.Name+" "+unitSuffix(f.Unit)))
			}
		}
		if s.CustomFields {
			labels = append(labels, "@custom")
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", s.Name, strings.Join(labels, ", "), strings.Join(fields, ", "))
	}
	w.Flush()
	sort.Strings(schema.Services)
	fmt.Printf("\nservices: %s\n", strings.Join(schema.Services, ", "))
}

func unitSuffix(u string) string {
	if u == "" {
		return ""
	}
	return "(" + u + ")"
}
