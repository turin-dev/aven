package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseO11yArgs(t *testing.T) {
	o, err := parseO11yArgs([]string{"q", "logs{level=error}", "-S", "6h", "--json", "-n", "20"})
	if err != nil || o.sub != "query" || o.query != "logs{level=error}" || o.since != "6h" || !o.jsonOut || o.limit != 20 {
		t.Fatalf("parse = %+v, %v", o, err)
	}
	for _, bad := range [][]string{
		{"query", "a", "b"},
		{"query", "http", "--follow", "--until", "1h"},
		{"run", "http"},
		{"query", "http", "-p", "shop"},
	} {
		if _, err := parseO11yArgs(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	o, _ = parseO11yArgs([]string{"check", "-"})
	if q, err := o.readQuery(strings.NewReader("metric aven.cpu.time\n")); err != nil || q != "metric aven.cpu.time\n" {
		t.Errorf("stdin query = %q, %v", q, err)
	}
}

func TestPrintDiagnostics(t *testing.T) {
	var b bytes.Buffer
	d := o11yDiagnostic{Code: "E_SUM_OF_GAUGE", Severity: "error", Message: "sum of a Gauge", Start: 34, End: 37}
	d.Fix = &struct {
		Label string `json:"label"`
		Query string `json:"query"`
	}{"Use max", "metric aven.memory.limit | max"}
	printDiagnostics(&b, "-- 메모리\nmetric aven.memory.limit | sum", []o11yDiagnostic{d})
	want := "error[E_SUM_OF_GAUGE]: sum of a Gauge\n" +
		"  │ metric aven.memory.limit | sum\n" +
		"  │                            ^^^\n" +
		"  = fix (Use max): metric aven.memory.limit | max\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}
