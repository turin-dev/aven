package avenql

import "slices"

// Kind는 시계열의 종류다(OpenTelemetry 이름). 종류가 어떤 집계가 맞는지 정한다.
type Kind string

const (
	Counter       Kind = "Counter"       // 구간 동안 더해진 양(요청 수, 보낸 바이트, CPU 시간)
	UpDownCounter Kind = "UpDownCounter" // 오르내리는 양(메모리 사용량, 초당 비율)
	Gauge         Kind = "Gauge"         // 더할 수 없는 값(한도, 비율, 백분위수)
	Histogram     Kind = "Histogram"     // 값의 분포
)

// Field는 이벤트 소스의 내장 이름이다. Label이면 by로 묶을 수 있고, Number면 숫자로 비교하고 집계할 수 있다.
type Field struct {
	Name   string
	Label  bool
	Number bool
	Unit   string   // 숫자 필드의 단위(없으면 단위 없음)
	Fold   bool     // aven이 대소문자를 맞춰 둔 값이라 =도 대소문자를 무시한다
	Values []string // 값이 정해진 레이블의 허용 값
}

// SourceDef는 이벤트 소스 하나의 스키마다.
type SourceDef struct {
	Name        string
	EventUnit   string // count의 단위
	Fields      []Field
	Custom      bool     // @이름으로 애플리케이션 데이터를 읽을 수 있다
	Message     bool     // 따옴표 문자열로 메시지를 검색할 수 있다
	Columns     []string // 행 결과의 기본 열
	JSONColumns []string // 이름을 댔을 때만 돌려주는 JSON 열
	FilterOn    string   // 필터를 이 소스의 이벤트에 적용한다(traces는 spans)
	Description string
}

func (s *SourceDef) field(name string) *Field {
	for i := range s.Fields {
		if s.Fields[i].Name == name {
			return &s.Fields[i]
		}
	}
	return nil
}

// MetricDef는 내장 메트릭이다. aven은 서비스(인스턴스)별로 replica를 합쳐 기록하므로 레이블은 service뿐이다.
type MetricDef struct {
	Name        string
	Kind        Kind
	Unit        string
	Labels      []string
	Description string
}

var (
	levels      = []string{"debug", "info", "warn", "error"}
	spanKinds   = []string{"server", "client", "producer", "consumer", "internal"}
	spanStatus  = []string{"ok", "error", "unset"}
	statusClass = []string{"1xx", "2xx", "3xx", "4xx", "5xx"}
)

func label(name string) Field { return Field{Name: name, Label: true} }
func folded(name string, values ...string) Field {
	return Field{Name: name, Label: true, Fold: true, Values: values}
}
func numberField(name, unit string) Field { return Field{Name: name, Number: true, Unit: unit} }
func numberLabel(name string) Field       { return Field{Name: name, Label: true, Number: true} }
func textField(name string) Field         { return Field{Name: name} }

// Sources는 이벤트 소스다. 모든 이벤트에는 timestamp 열이 있다.
var Sources = []*SourceDef{
	{
		Name: "logs", EventUnit: "{line}", Custom: true, Message: true,
		Description: "Runtime logs of every replica",
		Fields: []Field{label("service"), label("deployment"), label("replica"), folded("level", levels...),
			folded("stream", "stdout", "stderr"), textField("message")},
		Columns:     []string{"timestamp", "service", "deployment", "replica", "level", "message"},
		JSONColumns: []string{"attributes"},
	},
	{
		Name: "build_logs", EventUnit: "{line}", Message: true,
		Description: "Build logs of every deployment",
		Fields:      []Field{label("service"), label("deployment"), folded("level", levels...), textField("message")},
		Columns:     []string{"timestamp", "service", "deployment", "level", "message"},
	},
	{
		Name: "http", EventUnit: "{request}",
		Description: "HTTP requests served through aven's edge proxy (the newest 500 per service)",
		Fields: []Field{label("service"), folded("method"), label("host"), label("path"), numberLabel("http_status"),
			folded("http_status_class", statusClass...), label("src_ip"), label("client_ua"), label("trace_id"),
			numberField("total_duration", "ms"), numberField("tx_bytes", "By")},
		Columns: []string{"timestamp", "service", "method", "host", "path", "http_status", "total_duration", "tx_bytes", "src_ip", "client_ua", "trace_id"},
	},
	{
		Name: "dns", EventUnit: "{query}",
		Description: "DNS queries made by replicas",
		Fields: []Field{label("service"), label("replica"), folded("qtype"), folded("rcode"), label("qname"),
			folded("zone", "internal", "external"), label("domain"), folded("status", "ok", "failed"), label("resolver"),
			numberField("duration", "ms")},
		Columns:     []string{"timestamp", "service", "replica", "qname", "qtype", "rcode", "zone", "status", "duration", "resolver"},
		JSONColumns: []string{"answers"},
	},
	{
		Name: "flows", EventUnit: "{flow}",
		Description: "Network connections observed on replicas",
		Fields: []Field{label("service"), label("replica"), folded("protocol", "tcp", "udp"), folded("direction", "egress", "ingress"),
			folded("peer_kind", "service", "internet", "edge_proxy", "host", "private", "unknown"), label("peer"),
			folded("flow_state", "complete", "active"), folded("status", "ok", "refused", "timeout", "reset"),
			folded("dropped", "true", "false"), numberLabel("dst_port"), numberLabel("src_port"), label("src_addr"), label("dst_addr"),
			numberField("byte_count", "By"), numberField("bytes_sent", "By"), numberField("bytes_received", "By"), numberField("packet_count", "{packet}"),
			numberField("l4_latency_ms", "ms"), numberField("duration", "ms")},
		Columns: []string{"timestamp", "service", "replica", "direction", "protocol", "src_addr", "src_port", "dst_addr", "dst_port",
			"peer_kind", "peer", "flow_state", "status", "bytes_sent", "bytes_received", "packet_count", "l4_latency_ms", "duration"},
	},
	{
		Name: "spans", EventUnit: "{span}", Custom: true,
		Description: "Spans exported by services with tracing on, and spans of the edge proxy",
		Fields: []Field{label("service"), label("deployment"), label("replica"), label("name"), folded("component", "edge", "service"),
			folded("kind", spanKinds...), folded("status", spanStatus...), label("trace_id"), label("span_id"), numberField("duration", "ms")},
		Columns:     []string{"timestamp", "service", "name", "kind", "status", "duration", "trace_id", "span_id", "parent_span_id", "component"},
		JSONColumns: []string{"attributes", "resource_attributes", "events"},
	},
	{
		Name: "traces", EventUnit: "{trace}", FilterOn: "spans",
		Description: "Traces, one row per trace, built from their spans. The filter is a spans filter",
		Fields: []Field{label("trace_id"), label("root_service"), label("root_name"), folded("root_component", "edge", "service"),
			label("root_host"), label("root_path"), folded("status", "ok", "error"),
			numberField("duration", "ms"), numberField("span_count", "{span}"), numberField("error_count", "{span}")},
		Columns: []string{"timestamp", "trace_id", "root_service", "root_name", "status", "duration", "span_count", "error_count", "root_host", "root_path"},
	},
}

// Metrics는 내장 메트릭이다. aven이 10초마다 서비스별로 기록하고 7일 보관한다(하루가 지나면 5분 해상도).
var Metrics = []*MetricDef{
	{"aven.cpu.time", Counter, "s", []string{"service"}, "CPU time used by the service's replicas. Its rate is the number of cores in use"},
	{"aven.memory.usage", UpDownCounter, "By", []string{"service"}, "Memory in use by the service's replicas"},
	{"aven.memory.limit", Gauge, "By", []string{"service"}, "Memory limit of the service's replicas added up (absent when unlimited)"},
	{"aven.network.rx", Counter, "By", []string{"service"}, "Bytes received by the service's replicas"},
	{"aven.network.tx", Counter, "By", []string{"service"}, "Bytes sent by the service's replicas"},
	{"aven.volume.usage", UpDownCounter, "By", []string{"service"}, "Bytes stored on the service's volumes"},
	{"aven.replicas", Gauge, "{replica}", []string{"service"}, "Number of running replicas"},
}

// SourceByName은 이벤트 소스 정의다.
func SourceByName(name string) *SourceDef {
	i := slices.IndexFunc(Sources, func(s *SourceDef) bool { return s.Name == name })
	if i < 0 {
		return nil
	}
	return Sources[i]
}

// MetricByName은 메트릭 정의다.
func MetricByName(name string) *MetricDef {
	i := slices.IndexFunc(Metrics, func(m *MetricDef) bool { return m.Name == name })
	if i < 0 {
		return nil
	}
	return Metrics[i]
}
