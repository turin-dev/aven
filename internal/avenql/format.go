package avenql

import (
	"strconv"
	"strings"
)

// Format은 식의 정규형이다. 같은 뜻의 쿼리는 같은 문자열이 된다(공백, 연산자 주위, 생략한 AND).
func Format(e Expr) string {
	var b strings.Builder
	formatExpr(&b, e)
	return b.String()
}

func formatExpr(b *strings.Builder, e Expr) {
	switch n := e.(type) {
	case *NumberLit:
		b.WriteString(formatNumber(n.Value))
		if n.UnitName != "" {
			b.WriteString(" " + n.UnitName)
		}
	case *Paren:
		b.WriteString("(")
		formatExpr(b, n.Inner)
		b.WriteString(")")
		formatStages(b, n.Stages)
	case *Binary:
		formatExpr(b, n.Left)
		b.WriteString(" " + n.Op + " ")
		formatExpr(b, n.Right)
	case *Pipeline:
		b.WriteString(n.Source)
		if n.Metric != "" {
			b.WriteString(" " + n.Metric)
		}
		if n.Filter != nil {
			b.WriteString("{")
			formatFilter(b, n.Filter)
			b.WriteString("}")
		}
		if r := n.Rollup; r != nil {
			b.WriteString(" rollup " + r.Func)
			if r.Field != nil {
				b.WriteString("(" + formatRef(r.Field) + ")")
			}
			if len(r.By) > 0 {
				b.WriteString(" by " + formatRefs(r.By))
			}
			if r.OverText != "" {
				b.WriteString(" over " + r.OverText)
			}
		}
		formatStages(b, n.Stages)
	}
}

func formatStages(b *strings.Builder, stages []*Stage) {
	for _, s := range stages {
		b.WriteString(" | ")
		switch s.Name {
		case "arith":
			b.WriteString(s.Op + " ")
			formatExpr(b, s.Operand)
		case "quantile":
			b.WriteString("quantile(" + s.QText + ")")
		case "rate":
			b.WriteString("rate")
			if s.PerText != "" {
				b.WriteString(" per " + s.PerText)
			}
		case "to":
			b.WriteString("to " + s.ToText)
		default:
			b.WriteString(s.Name)
			if s.By != nil {
				b.WriteString(" by " + formatRefs(s.By))
			}
			if s.Without != nil {
				b.WriteString(" without " + formatRefs(s.Without))
			}
		}
	}
}

func formatRefs(refs []*Ref) string {
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = formatRef(r)
	}
	return strings.Join(names, ", ")
}

func formatRef(r *Ref) string {
	if r.Custom {
		return "@" + r.Name
	}
	return r.Name
}

// formatPath는 @경로를 쓴다. 따옴표로 쓴 키와 점이 든 키는 따옴표로 남긴다.
func formatPath(path []PathSeg) string {
	var b strings.Builder
	for i, seg := range path {
		switch {
		case seg.IsIndex:
			b.WriteString("[" + strconv.Itoa(seg.Index) + "]")
			continue
		case i > 0:
			b.WriteString(".")
		}
		if seg.Quoted || !plainPathKey(seg.Key) {
			b.WriteString(strconv.Quote(seg.Key))
		} else {
			b.WriteString(seg.Key)
		}
	}
	return b.String()
}

func plainPathKey(k string) bool {
	if k == "" {
		return false
	}
	for i := 0; i < len(k); i++ {
		if !isPathChar(k[i]) {
			return false
		}
	}
	return true
}

func formatFilter(b *strings.Builder, n FilterNode) {
	switch f := n.(type) {
	case *AndFilter:
		for i, it := range f.Items {
			if i > 0 {
				b.WriteString(" ")
			}
			formatFilter(b, it)
		}
	case *OrFilter:
		for i, it := range f.Items {
			if i > 0 {
				b.WriteString(" OR ")
			}
			formatFilter(b, it)
		}
	case *NotFilter:
		b.WriteString("-")
		formatFilter(b, f.Item)
	case *GroupFilter:
		b.WriteString("(")
		formatFilter(b, f.Inner)
		b.WriteString(")")
	case *MessageFilter:
		b.WriteString(quoteLiteral(f.Text))
	case *Compare:
		b.WriteString(formatRef(f.Ref) + f.Op + formatValue(f.Value))
	}
}

// formatValue는 비교 값을 쓴다. 글자 *나 공백, 괄호, 중괄호, 따옴표가 있을 때만 따옴표로 감싼다.
func formatValue(v Value) string {
	if v.Exists {
		return "*"
	}
	plain := true
	for _, part := range v.Parts {
		if part == "" && len(v.Parts) == 1 || strings.ContainsAny(part, " \t\n\r(){}\"*\\") {
			plain = false
		}
	}
	if plain {
		return strings.Join(v.Parts, "*")
	}
	escaped := make([]string, len(v.Parts))
	for i, part := range v.Parts {
		escaped[i] = escapeQuoted(part, true)
	}
	return "\"" + strings.Join(escaped, "*") + "\""
}

// quoteLiteral은 메시지 검색 문자열이다(*는 늘 글자다).
func quoteLiteral(s string) string { return "\"" + escapeQuoted(s, false) + "\"" }

func escapeQuoted(s string, escapeStar bool) string {
	r := strings.NewReplacer("\\", "\\\\", "\"", "\\\"")
	s = r.Replace(s)
	if escapeStar {
		s = strings.ReplaceAll(s, "*", "\\*")
	}
	return s
}

func formatNumber(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
