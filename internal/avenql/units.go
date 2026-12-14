package avenql

import (
	"maps"
	"strings"
)

// Unit은 값의 단위다. 값은 Name 단위로 들고 있고, 기본 단위로 바꾼 값은 값 × Factor다.
// Dims는 기본 단위(s, By, {request} …)별 지수다. 차원이 같은 단위끼리만 더하거나 바꿀 수 있다.
type Unit struct {
	Name   string
	Factor float64
	Dims   map[string]int
}

// dimensionless는 단위 없는 값(비율, 배율)이다.
var dimensionless = Unit{Factor: 1}

// namedUnits는 UCUM 표기를 따른 단위 이름이다(OpenTelemetry와 같다). 분은 min, 바이트는 By다.
var namedUnits = map[string]Unit{
	"ns":  {"ns", 1e-9, map[string]int{"s": 1}},
	"us":  {"us", 1e-6, map[string]int{"s": 1}},
	"ms":  {"ms", 1e-3, map[string]int{"s": 1}},
	"s":   {"s", 1, map[string]int{"s": 1}},
	"min": {"min", 60, map[string]int{"s": 1}},
	"h":   {"h", 3600, map[string]int{"s": 1}},
	"d":   {"d", 86400, map[string]int{"s": 1}},
	"By":  {"By", 1, map[string]int{"By": 1}},
	"kB":  {"kB", 1e3, map[string]int{"By": 1}},
	"MB":  {"MB", 1e6, map[string]int{"By": 1}},
	"GB":  {"GB", 1e9, map[string]int{"By": 1}},
	"TB":  {"TB", 1e12, map[string]int{"By": 1}},
	"KiB": {"KiB", 1 << 10, map[string]int{"By": 1}},
	"MiB": {"MiB", 1 << 20, map[string]int{"By": 1}},
	"GiB": {"GiB", 1 << 30, map[string]int{"By": 1}},
	"TiB": {"TiB", 1 << 40, map[string]int{"By": 1}},
	"%":   {"%", 0.01, nil},
	"1":   {"", 1, nil},
}

// ParseUnit은 "ms", "GiB", "%", "{request}", "MiB/s" 같은 단위 이름을 읽는다.
// 중괄호로 감싼 이름({core}, {request})은 그 자체가 하나의 차원인 개수 단위다.
func ParseUnit(name string) (Unit, bool) {
	if num, den, ok := strings.Cut(name, "/"); ok {
		a, okA := ParseUnit(num)
		b, okB := ParseUnit(den)
		if !okA || !okB || strings.Contains(den, "/") {
			return Unit{}, false
		}
		return divideUnits(a, b), true
	}
	if u, ok := namedUnits[name]; ok {
		return u, true
	}
	if len(name) > 2 && strings.HasPrefix(name, "{") && strings.HasSuffix(name, "}") && !strings.ContainsAny(name[1:len(name)-1], "{}/ ") {
		return countUnit(name), true
	}
	return Unit{}, false
}

// countUnit은 {request} 같은 개수 단위다.
func countUnit(name string) Unit {
	return Unit{Name: name, Factor: 1, Dims: map[string]int{name: 1}}
}

// IsDimensionless는 차원이 없는 단위인지다(%, 비율).
func (u Unit) IsDimensionless() bool { return len(u.Dims) == 0 }

// SameDimension은 두 단위를 서로 바꿀 수 있는지다.
func (u Unit) SameDimension(o Unit) bool { return maps.Equal(u.Dims, o.Dims) }

// Convert는 u 단위 값 v를 to 단위로 바꾼다. 차원이 같은지는 호출자가 본다.
func (u Unit) Convert(v float64, to Unit) float64 {
	if u.Factor == to.Factor {
		return v
	}
	return v * u.Factor / to.Factor
}

func combineDims(a, b map[string]int, sign int) map[string]int {
	out := map[string]int{}
	maps.Copy(out, a)
	for k, n := range b {
		out[k] += sign * n
		if out[k] == 0 {
			delete(out, k)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func multiplyUnits(a, b Unit) Unit {
	return Unit{Name: joinUnitNames(a.Name, "*", b.Name), Factor: a.Factor * b.Factor, Dims: combineDims(a.Dims, b.Dims, 1)}
}

func divideUnits(a, b Unit) Unit {
	return Unit{Name: joinUnitNames(a.Name, "/", b.Name), Factor: a.Factor / b.Factor, Dims: combineDims(a.Dims, b.Dims, -1)}
}

func joinUnitNames(a, op, b string) string {
	switch {
	case b == "":
		return a
	case a == "" && op == "*":
		return b
	case a == "":
		return "1" + op + b
	}
	return a + op + b
}

// isPlain은 단위 없는 숫자인지다(% 같은 이름 있는 단위는 아니다).
func isPlain(u Unit) bool { return u.Name == "" && u.IsDimensionless() }

// simplifyUnit은 곱하고 나눠서 차원이 없어진 단위를 단위 없음으로 바꾼다(%는 남긴다).
// 값은 원래 단위의 Factor / 결과 단위의 Factor 배가 된다.
func simplifyUnit(u Unit) Unit {
	if u.IsDimensionless() && u.Name != "%" {
		return dimensionless
	}
	return u
}

// rateUnit은 rate stage 뒤의 단위다: 단위/s, 또는 rate per 1h면 단위/h.
func rateUnit(u Unit, s *Stage) Unit {
	per := namedUnits["s"]
	if s.Per > 0 {
		per = Unit{Name: "(" + s.PerText + ")", Factor: s.Per.Seconds(), Dims: map[string]int{"s": 1}}
		if rest, ok := strings.CutPrefix(s.PerText, "1"); ok && rest != "" && !isDigit(rest[0]) && rest[0] != '.' {
			per.Name = rest
		}
	}
	return divideUnits(u, per)
}
