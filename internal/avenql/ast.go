package avenql

import (
	"fmt"
	"time"
)

// Span은 쿼리 문자열 안의 바이트 구간 [Start, End)다.
type Span struct{ Start, End int }

// Diagnostic은 쿼리 문제 하나다. 오류(Severity "error")는 쿼리를 막고 경고는 결과와 함께 돌려준다.
type Diagnostic struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Start    int    `json:"start"`
	End      int    `json:"end"`
	Fix      *Fix   `json:"fix,omitempty"`
}

// Fix는 문제를 고친 쿼리다.
type Fix struct {
	Label string `json:"label"`
	Query string `json:"query"`
}

// Error는 쿼리를 실행하지 못한 이유다. 첫 진단의 코드가 오류 코드다.
type Error struct {
	Diagnostics []Diagnostic
}

func (e *Error) Error() string {
	d := e.Diagnostics[0]
	return d.Code + ": " + d.Message
}

// Code는 첫 진단의 코드다.
func (e *Error) Code() string { return e.Diagnostics[0].Code }

func errorAt(code string, span Span, format string, args ...any) Diagnostic {
	return Diagnostic{Code: code, Severity: "error", Message: fmt.Sprintf(format, args...), Start: span.Start, End: span.End}
}

func warningAt(code string, span Span, format string, args ...any) Diagnostic {
	return Diagnostic{Code: code, Severity: "warning", Message: fmt.Sprintf(format, args...), Start: span.Start, End: span.End}
}

// Expr은 쿼리 식이다: *Pipeline, *Paren, *Binary, *NumberLit.
type Expr interface{ span() Span }

// Pipeline은 소스, 필터, rollup, stage로 된 쿼리 하나다.
type Pipeline struct {
	Source     string // "metric"이면 Metric이 메트릭 이름
	Metric     string
	SourceSpan Span
	Filter     FilterNode // 없으면 nil
	Rollup     *Rollup
	Stages     []*Stage
	Span       Span
}

// Paren은 괄호로 묶은 식과 그 뒤의 stage다.
type Paren struct {
	Inner  Expr
	Stages []*Stage
	Span   Span
}

// Binary는 두 식의 산술이다(+, -, *, /, %).
type Binary struct {
	Op          string
	Left, Right Expr
	OpSpan      Span
	Span        Span
}

// NumberLit은 숫자다. 단위가 붙을 수 있다(8 GiB).
type NumberLit struct {
	Value    float64
	Text     string
	UnitName string
	Unit     Unit
	Span     Span
}

// Rollup은 이벤트나 메트릭 샘플을 step마다 한 값으로 모은다.
type Rollup struct {
	Func     string
	Field    *Ref
	By       []*Ref
	Over     time.Duration
	OverText string
	Span     Span
}

// Stage는 | 뒤의 변환 하나다. Name이 "arith"면 Op와 Operand로 각 값을 계산한다.
type Stage struct {
	Name     string
	By       []*Ref
	Without  []*Ref
	Quantile float64
	QText    string
	Per      time.Duration
	PerText  string
	ToUnit   Unit
	ToText   string
	Op       string
	Operand  *NumberLit
	Span     Span
}

// Grouped는 by나 without이 붙었는지다.
func (s *Stage) Grouped() bool { return s.By != nil || s.Without != nil }

// Ref는 레이블, 필드 또는 @사용자 필드 이름이다.
type Ref struct {
	Name   string    // 내장 이름, 또는 사용자 필드의 표시용 경로(@ 제외)
	Custom bool      // @로 시작
	Any    bool      // @*
	Path   []PathSeg // 사용자 필드 경로
	Span   Span
}

// PathSeg는 @경로의 한 칸이다: 키 또는 [n] 인덱스.
type PathSeg struct {
	Key     string
	Quoted  bool
	IsIndex bool
	Index   int
}

// FilterNode는 필터 식이다: *AndFilter, *OrFilter, *NotFilter, *GroupFilter, *MessageFilter, *Compare.
type FilterNode interface{ span() Span }

type AndFilter struct {
	Items []FilterNode
	Span  Span
}

type OrFilter struct {
	Items []FilterNode
	Span  Span
}

type NotFilter struct {
	Item FilterNode
	Span Span
}

// GroupFilter는 괄호로 묶은 필터다.
type GroupFilter struct {
	Inner FilterNode
	Span  Span
}

// MessageFilter는 따옴표 문자열로 하는 로그 메시지 검색이다(대소문자 무시).
type MessageFilter struct {
	Text string
	Span Span
}

// Compare는 "이름 연산자 값" 조건이다.
type Compare struct {
	Ref   *Ref
	Op    string
	Value Value
	Span  Span

	// check가 채운다.
	field   *Field
	matcher func(string) bool // 텍스트 비교
	number  float64           // 숫자 비교 값(필드 단위로 바꾼 값)
	numeric bool              // =, != 를 숫자로 비교한다
}

// Value는 비교 값이다. Parts는 와일드카드 *로 나눈 조각이고, Text는 *를 글자로 본 값이다.
type Value struct {
	Text   string
	Parts  []string
	Quoted bool
	Exists bool // 따옴표 없는 * 하나: 값이 있다/없다
	Span   Span
}

// Wild는 값에 와일드카드가 있는지다.
func (v Value) Wild() bool { return len(v.Parts) > 1 }

func (n *Pipeline) span() Span      { return n.Span }
func (n *Paren) span() Span         { return n.Span }
func (n *Binary) span() Span        { return n.Span }
func (n *NumberLit) span() Span     { return n.Span }
func (n *AndFilter) span() Span     { return n.Span }
func (n *OrFilter) span() Span      { return n.Span }
func (n *NotFilter) span() Span     { return n.Span }
func (n *GroupFilter) span() Span   { return n.Span }
func (n *MessageFilter) span() Span { return n.Span }
func (n *Compare) span() Span       { return n.Span }
