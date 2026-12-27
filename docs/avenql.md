# avenQL

[Documentation index](overview.md) · [한국어](avenql.ko.md)

avenQL is the query language for an environment's observability data. One query reads metrics, runtime and build logs, HTTP requests, DNS lookups, network connections, trace spans or traces, filters them, and returns either the matching events or time series you can chart. The language follows Railway's RailQL, so most RailQL queries work once the metric names are changed to aven's.

You can run queries in three places, and each runs against one environment:

- The **쿼리 (Query)** page in the dashboard's side rail. Press Ctrl/⌘+Enter to run. The query, range and step are kept in the URL, so a link opens the same result.
- The CLI: `aven observability query` (alias `aven o11y q`). See [CLI](#cli).
- The REST API: `POST /api/environments/{eid}/avenql/query`. See [API](#api).

Reading any source needs the viewer role in the project, the same as the log, trace and metric pages.

## Quick start

```avenql
http{service=api}                                              -- the api service's requests, newest first
http{service=api http_status>=500}                             -- only failed requests
http{service=api http_status>=500} rollup count                -- failures per step, as a series
http{service=api http_status>=500} rollup count by path        -- one series per path
http{service=api http_status>=500} rollup count by path | rate -- failures per second
```

More examples:

```avenql
logs{service=api level=error -"health check"}
logs{@user.plan=pro @error.code=*} rollup count by @error.code
http rollup histogram(total_duration) by service | p99
metric aven.cpu.time | rate                                    -- cores in use per service
((metric aven.memory.usage) / (metric aven.memory.limit)) | to %
((http{http_status>=500} rollup count by service) / (http rollup count by service)) | to %
dns{status=failed} rollup count by qname
flows{dropped=true} rollup count by peer
spans{kind=server} rollup histogram(duration) by name | merge | p99
traces{service=db status=error}
```

## Query structure

A query starts with a source and an optional filter in braces. A rollup turns events into time series, and stages after `|` transform those series from left to right.

```avenql
http{service=api} rollup count by http_status_class over 5min | rate
```

The grouping comes before the window: `rollup <function> by <labels> over <duration>`. A query may span several lines. Comments start with `--` and run to the end of the line.

An event source without a rollup returns events (rows). A rollup, or any metric, returns series. A query made only of numbers, such as `2 GiB / 512 MiB`, returns one number.

## Sources

| Source | Holds | Labels | Numeric fields | `@` fields |
| --- | --- | --- | --- | --- |
| `logs` | Runtime logs of every replica | `service`, `deployment`, `replica`, `level`, `stream` | | Structured log keys |
| `build_logs` | Build logs of every deployment | `service`, `deployment`, `level` | | |
| `http` | Requests served by aven's edge proxy | `service`, `method`, `host`, `path`, `http_status`, `http_status_class`, `src_ip`, `client_ua`, `trace_id` | `http_status`, `total_duration` (ms), `tx_bytes` (By) | |
| `dns` | DNS queries made by replicas | `service`, `replica`, `qtype`, `rcode`, `qname`, `zone`, `domain`, `status`, `resolver` | `duration` (ms) | |
| `flows` | TCP and UDP connections seen on replicas | `service`, `replica`, `protocol`, `direction`, `peer_kind`, `peer`, `flow_state`, `status`, `dropped`, `dst_port`, `src_port`, `src_addr`, `dst_addr` | `byte_count`, `bytes_sent`, `bytes_received` (By), `packet_count`, `l4_latency_ms`, `duration` (ms), `dst_port`, `src_port` | |
| `spans` | Spans of services with tracing on, and of the edge proxy | `service`, `deployment`, `replica`, `name`, `component`, `kind`, `status`, `trace_id`, `span_id` | `duration` (ms) | Span attributes, then resource attributes |
| `traces` | One row per trace, built from its spans | `trace_id`, `root_service`, `root_name`, `root_component`, `root_host`, `root_path`, `status` | `duration` (ms), `span_count`, `error_count` | |

Logs also have a `message` text field. `service` takes a service name or ID and is shown as the name. Labels with a fixed set of values reject other values:

- `level`: `debug`, `info`, `warn`, `error`. For a JSON log line it comes from the `level`, `severity`, `lvl` or `levelname` key (pino's numeric levels too). Other lines are `error` when they go to stderr or contain error, fatal or panic, and `info` otherwise, as on the Logs page.
- `kind` (spans): `server`, `client`, `producer`, `consumer`, `internal`. `status` (spans): `ok`, `error`, `unset`.
- `http_status_class`: `1xx` to `5xx`. `zone` (dns): `internal`, `external`. `status` (dns): `ok`, `failed`.
- `status` (flows): `ok`, `refused`, `timeout`, `reset`. `dropped` is `true` for refused and timed-out connections.

`domain` on DNS queries is the last two labels of the name (`api.stripe.com` → `stripe.com`). A connection between two services is recorded once, under the service it was captured for. Filter on `peer` to find connections to a service.

A `traces` filter is a `spans` filter. A trace matches when any of its spans in the range matches, so `traces{service=db status=error}` lists traces in which a span of `db` failed. A trace's `duration` runs from its first span's start to its last span's end. `root_host` and `root_path` come from the root span's `http.host`/`server.address` and `http.route`/`url.path` attributes.

### Metrics

aven records metrics every 10 seconds per service, with the replicas added up, so metrics carry only the `service` label.

| Metric | Kind | Unit | Measures |
| --- | --- | --- | --- |
| `aven.cpu.time` | Counter | s | CPU time used. Its `rate` is the number of cores in use |
| `aven.memory.usage` | UpDownCounter | By | Memory in use |
| `aven.memory.limit` | Gauge | By | Memory limit of the replicas added up (absent when unlimited) |
| `aven.network.rx`, `aven.network.tx` | Counter | By | Bytes received and sent |
| `aven.volume.usage` | UpDownCounter | By | Bytes stored on the service's volumes |
| `aven.replicas` | Gauge | {replica} | Running replicas |

### How far back each source reads

| Source | Data available |
| --- | --- |
| Metrics | 7 days (10-second points for a day, then 5-minute points) |
| `logs` | The newest 10,000 lines of each deployment that ran during the range (up to 20 deployments per service). A warning says when older lines in the range were skipped |
| `build_logs` | Build logs of the deployments created during the range |
| `http` | The newest 500 requests per service, kept in memory since the server started. A warning says when older requests in the range are gone |
| `dns`, `flows` | 7 days |
| `spans`, `traces` | The tracing retention (`AVEN_TRACE_RETENTION`, default 7 days) |

## Filters

A filter is in braces right after the source. Each term is a name, an operator and a value:

```avenql
http{service=api http_status>=500 path=/checkout/*}
```

| Operator | Meaning |
| --- | --- |
| `=` | Equal, with `*` wildcards for text |
| `!=` | Not equal, with `*` wildcards for text |
| `=~` | Equal or wildcard match, ignoring case |
| `!~` | Not equal, ignoring case |
| `:` | Contains the text (case-sensitive) |
| `:~` | Contains the text, ignoring case |
| `>`, `>=`, `<`, `<=` | Number comparison |
| `= *` | A value exists |
| `!= *` | No value |

Spaces around operators are optional. `=` is case-sensitive except for labels aven normalizes, such as `level`, `kind`, `status`, `method` and `direction`.

**Values.** Values may be quoted or not, with the same meaning. Quote values that contain spaces, parentheses, braces or quotes. With `=`, `!=`, `=~` and `!~`, `*` matches any text (`host=*.example.com`), also inside quotes. Write `\*` for a literal asterisk. With `:` and `:~` the asterisk is always literal.

**Numbers and units.** A number without a unit is in the field's unit, and a number with a unit is converted to it. `total_duration>2s` and `total_duration>2000` select the same requests. Units follow UCUM, as in OpenTelemetry: `ms`, `s`, `min`, `h`, `d` for time and `By`, `kB`, `MB`, `GB`, `KiB`, `MiB`, `GiB` for sizes. Minutes are `min` (`m` is rejected).

**Message search.** On `logs` and `build_logs`, a quoted string without a name searches the log line, ignoring case. A leading `-` excludes lines. An unquoted word is an error, and the error offers the quoted form.

```avenql
logs{service=api "connection refused" -"health check"}
```

**Combining terms.** Terms next to each other must all match (AND). `AND` may be written out. `OR` matches when either side does. A leading `-` negates a term, a message search or a group. `AND` and `OR` are uppercase, and there is no `NOT`. Mixing AND and OR at one level is an error (`E_FILTER_AMBIGUOUS`), and the error offers both groupings:

| Filter | Meaning |
| --- | --- |
| `(level=error service=api) OR service=worker` | Errors from api, or anything from worker |
| `level=error (service=api OR service=worker)` | Errors from api or worker |

**Custom fields.** `@name` reads application data. On `logs` it reads a key of a JSON log line, and on `spans` a span attribute, falling back to the resource attribute of that name. Other sources have no custom fields.

| Path | Matches |
| --- | --- |
| `@error.code` | `{"error": {"code": …}}` or the flat key `{"error.code": …}` |
| `@"error.code"` | Only the flat key |
| `@error."code"` | Only the nested key |
| `@items[0].sku`, `@items[-1].sku` | Array elements (from the end with a negative index) |

Span attributes are flat, so `@http.route` and `@"http.route"` are the same. `@user_id=42` matches the number 42 and the string `"42"`. `>` and the other comparisons read custom values as plain numbers. `@plan!=pro` also matches events without a `plan` key, while `@plan=* @plan!=pro` needs the key. `@*` compares against every custom value and warns that it is slow. For logs, `level` is the normalized level and `@level` the original value.

**Services.** `service` matches the service name or ID, and wildcards apply (`service=api-*`). A `service` value that names no service in the environment is an error that lists the services. Top-level `service=` terms also narrow what is read, which makes log queries faster.

## Event rollups

`rollup` collects the matching events of each step into one value per series.

| Function | Value per step | Kind |
| --- | --- | --- |
| `count` | Number of events | Counter |
| `sum(F)` | Sum of `F` | Counter |
| `avg(F)`, `min(F)`, `max(F)` | Average, smallest or largest `F` | Gauge |
| `first(F)`, `last(F)` | `F` of the earliest or latest event | Gauge |
| `count_distinct(F)` | Number of distinct values of `F` | Gauge |
| `histogram(F)` | Distribution of `F` | Histogram |

`F` is a numeric field or a custom field read as a number (events whose value is not a number are skipped). `count_distinct` also takes labels and text. `count` uses the source's event unit (`{line}`, `{request}`, `{query}`, `{flow}`, `{span}`, `{trace}`).

`by` makes one series per combination of label values, and custom fields can be grouping keys (`rollup count by service, @error.code`). A rollup cannot use `without`. Use a later stage such as `| sum without replica`. An ungrouped `count` or `sum` returns a zero series when nothing matches. A grouped one returns only the groups that occurred.

## Metric rollups

A metric rollup combines each series' samples within a step. It is optional, because each kind has a default.

| Kind | Default | Others |
| --- | --- | --- |
| Counter | `sum` | none |
| UpDownCounter | `avg` | `min`, `max`, `last` |
| Gauge | `last` | `avg`, `min`, `max` |

`metric aven.memory.usage{service=api} rollup max` keeps the highest sample of each step.

## Windows

`over` sets how much data each point covers. `over 5min` aggregates the five minutes before each point even when the step is shorter, so adjacent windows overlap. A window shorter than the step is widened to the step with a warning (`W_WINDOW_WIDENED`). `over` belongs to the rollup, and placing it after a stage is `E_WINDOW_ON_STAGE`. `count_distinct` takes no window.

With a window, `| rate` divides by the window instead of the step. Without `rate`, overlapping Counter windows repeat the same events, so their values are not per-step totals.

## Stages

| Stage | Input → output | Does |
| --- | --- | --- |
| `sum` | Counter or UpDownCounter → same | Adds series at each step (`by`/`without`) |
| `avg`, `min`, `max` | Numeric → Gauge | Combines series at each step (`by`/`without`) |
| `merge` | Histogram → Histogram | Merges distributions (`by`/`without`) |
| `p50`, `p75`, `p90`, `p95`, `p99`, `quantile(q)` | Histogram → Gauge | Percentile of each distribution |
| `avg`, `min`, `max` | Histogram → Gauge | Mean, minimum or maximum of each distribution |
| `sum`, `count` | Histogram → Counter | Sum or number of values of each distribution |
| `count_series` | Any → Gauge | Series with data at each step (`by`/`without`) |
| `rate`, `rate per 1h` | Counter → UpDownCounter | Per second, or per the given duration |
| `cumsum` | Counter → UpDownCounter | Running total from the start of the range |
| `to <unit>` | Numeric → same | Converts values and unit (`to GiB`, `to %`, `to min`) |
| `+ n`, `- n`, `* n`, `/ n`, `% n` | Numeric → same | Arithmetic with a number. The unit stays |

Without `by` or `without` an aggregation combines all series into one. `by` keeps only the named labels, and a label the input no longer has is `E_REGROUP_NOT_SUBSET`. Extraction stages keep the labels and cannot group (`E_EXTRACT_GROUPED`).

The kind decides what is allowed. `sum` of a Gauge (limits, ratios, percentiles) is `E_SUM_OF_GAUGE` with a fix to `max`. `rate` and `cumsum` need a Counter. The average of percentiles warns (`W_AGGREGATE_OF_EXTRACTION`). Merge first and extract after: `rollup histogram(duration) by name | merge | p99`. Dividing by 1024 or 1000 also warns and points to `to`, which changes the unit.

Percentiles are estimated from an exponential histogram (OpenTelemetry's form, up to 160 buckets per sign). Count, sum, mean, minimum and maximum are exact. A percentile is off by at most one bucket width, about 4% for values within a factor of 1,000 of each other.

## Arithmetic

`+`, `-`, `*`, `/` and `%` (remainder) combine queries and numbers. Each query operand is in parentheses together with its stages, and stages for the result go after another pair of parentheses:

```avenql
((metric aven.memory.usage) / (metric aven.memory.limit)) | to %
```

`*`, `/` and `%` bind tighter than `+` and `-`. Series are paired by the labels the two sides share, and one side's label names must be a subset of the other's (`E_LABELS_INCOMPATIBLE` otherwise). The side with fewer labels is reused for every matching series, and unmatched series are dropped. Adding and subtracting need compatible units (`MiB + By` converts, `By + s` is `E_UNIT_MISMATCH`). Multiplying and dividing combine units, so bytes divided by bytes is a plain ratio that `| to %` shows as a percentage. Division by zero gives a missing point.

## Steps and the range

The range comes from outside the query (the page's range picker, `--since`/`--until`, or the API's `since`/`until`). aven picks a step that gives about 300 points, rounded to 30s, 1, 2, 5, 10, 15 or 30 minutes, 1, 2, 3, 4, 6, 8 or 12 hours, or whole days. Steps align to round times, so the first and last steps can be partial. Queries that read metrics use at least one minute. A step of `0` (the page's **기간 전체**) makes the whole range one step. Results with one step list series by value, largest first.

Missing points depend on the kind. A Counter step without data is 0, a Histogram step is an empty distribution with no percentile, and UpDownCounter and Gauge steps are missing.

## Errors and limits

Errors carry a code, a message, the position in the query (in characters) and often a fix with the rewritten query.

| Code | Meaning |
| --- | --- |
| `E_SYNTAX`, `E_FILTER_SYNTAX` | The query or filter does not parse |
| `E_FILTER_AMBIGUOUS` | AND and OR mixed at one level |
| `E_FILTER_OPERATOR` | The operator does not fit the name, such as `>` on a text label |
| `E_FREETEXT_IN_FILTER` | A message search on a source without messages |
| `E_UNKNOWN_SOURCE`, `E_UNKNOWN_METRIC`, `E_UNKNOWN_LABEL`, `E_UNKNOWN_FIELD`, `E_LABEL_NOT_ON_METRIC` | A name that does not exist |
| `E_UNKNOWN_VALUE` | A value the label does not take, or a service that does not exist |
| `E_UNKNOWN_UNIT`, `E_UNIT_MISMATCH`, `E_UNIT_NOT_CONVERTIBLE` | Units that do not exist or do not fit together |
| `E_FIELD_REQUIRED`, `E_STAGE_TYPE` | A rollup function without a field, or a rollup or stage that does not fit its input |
| `E_ROLLUP_ON_COUNTER`, `E_ROLLUP_ON_LEVEL`, `E_SUM_OF_GAUGE`, `E_RATE_ON_NON_COUNTER`, `E_CUMSUM_ON_NON_COUNTER`, `E_MERGE_ON_SCALAR` | An aggregation that does not fit the kind |
| `E_EXTRACT_GROUPED`, `E_REGROUP_NOT_SUBSET`, `E_WINDOW_ON_STAGE`, `E_WITHOUT_ON_ROLLUP` | Grouping or window in the wrong place |
| `E_LABELS_INCOMPATIBLE`, `E_ROWS_IN_ARITH`, `E_HIST_IN_ARITH`, `E_PAREN_PIPELINE` | Arithmetic problems |
| `E_QUERY_TOO_LONG`, `E_TOO_MANY_SOURCES`, `E_SERIES_LIMIT`, `E_QUERY_TOO_LARGE`, `E_QUERY_TIMEOUT` | A limit was reached |
| `E_RANGE`, `E_CURSOR` | The range ends before it starts, or a cursor is not from a previous result |
| `E_SOURCE_UNAVAILABLE` | Stored data could not be read (HTTP 503) |

Warnings (`W_…`) come with the result: `W_WINDOW_WIDENED`, `W_EXPENSIVE_FILTER`, `W_AGGREGATE_OF_EXTRACTION`, `W_ARITHMETIC_UNIT`, `W_LITERAL_ASTERISK`, `W_SCAN_LIMIT` (a source read 200,000 events and stopped) and `W_PARTIAL_DATA` (part of the range was not available, see [How far back each source reads](#how-far-back-each-source-reads)).

| Limit | Value |
| --- | --- |
| Query length | 4,096 bytes |
| Sources per query | 8 |
| Series per source | 50 |
| Events read per source | 200,000 |
| Points per series | 5,000 |
| Events per page | 1–5,000 (default 100) |
| Time per query | 30 seconds |

## CLI

`aven observability` (alias `o11y`) runs queries against the linked environment. `-e` picks another environment and `-p <project id>` another project.

```sh
aven o11y query 'http{service=api http_status>=500} rollup count by path | rate' --since 6h
aven o11y query 'logs{service=api level=error}' --follow
aven o11y query 'http{http_status>=500} rollup count by service' --step 0
aven o11y query --file slow-routes.avenql
aven o11y check 'metric aven.memory.limit | sum'
aven o11y schema
```

`query` prints series as one row each, with the labels and the last, minimum, average and maximum values (a distribution prints its count). Events print as a table with the source's columns. When older events exist, it prints the `--before` and `--since` flags for the next page. `--follow` prints the events found so far and then new ones every two seconds until Ctrl+C. A refused query prints each problem with a caret under it and the fix, and exits with status 1. `check` validates without running and prints the result shape and the canonical form. `schema` lists metrics, sources and services.

| Flag | Meaning |
| --- | --- |
| `[QUERY]`, `-`, `--file <path>` | The query as an argument, from stdin, or from a file |
| `-S, --since`, `-U, --until` | Range: `30m`, `6h`, `7d` or RFC 3339 (default the last hour) |
| `--step` | `30s`, `5m`, `1h`, `1d`, seconds, or `0` for the whole range |
| `-n, --limit` | Events per page (1–5000) |
| `--before`, `--after` | Cursors from a previous result |
| `--columns a,b` | Columns to return. JSON columns (`attributes`, `resource_attributes`, `events`, `answers`) only appear when named |
| `-f, --follow` | Keep printing new events (conflicts with `--until`, `--before`, `--step`) |
| `--json` | Print the API response. With `--follow`, one JSON object per event |

## API

| Method | Path | Body or result |
| --- | --- | --- |
| POST | `/api/environments/{eid}/avenql/query` | `{query, since?, until?, step?, limit?, before?, after?, columns?}` → result |
| POST | `/api/environments/{eid}/avenql/check` | `{query}` → `{resultType, kind?, unit?, labels?, source?, columns?, canonical, warnings}` |
| GET | `/api/environments/{eid}/avenql/schema` | `{sources, metrics, services}` |

All three need the viewer role. `since`/`until` take `30m`, `6h`, `7d` or RFC 3339 (default the last hour). `step` takes `30s`, `5m`, `1h`, `1d`, a number of seconds, or `"0"` for the whole range.

The result always has `resultType`, `canonical` (the query in its normal form), `from`, `until` and `warnings`.

- `"series"` adds `kind`, `unit`, `labels`, `step` and `window` (seconds), `timestamps` (step starts) and `series: [{labels, values}]`. A value is a number, `null` for a missing point, or for a Histogram `{count, sum, min, max, mean, p50, p90, p99}`.
- `"rows"` adds `source`, `columns`, `rows` (newest first), `olderCursor` when older events exist and `newerCursor`. Pass `before: olderCursor` with the same range for the next page. `after: newerCursor` returns the events after it, oldest first, which is how `--follow` works.
- `"scalar"` adds `value` and `unit`.

A refused query answers HTTP 400 with `{error, code, diagnostics: [{code, severity, message, start, end, fix?: {label, query}}]}`. `start` and `end` count characters (Unicode code points) of the query. A timeout answers 504 with `E_QUERY_TIMEOUT`.

## Differences from RailQL

- Metric names start with `aven.` and carry only the `service` label, because aven records metrics per service. There is no CPU limit or billing metric. `aven.replicas` and `aven.volume.usage` are aven additions.
- `http` events have no `deployment`, `replica`, upstream or `rx_bytes` fields, because aven's access log does not record them. `build_logs` has no `snapshot` label. `dns` has a `duration` field, and `flows` has `bytes_sent`, `bytes_received`, `src_port` and `duration`, but no `drop_cause`.
- Retention follows aven's stores, as listed in [How far back each source reads](#how-far-back-each-source-reads).
- There is no explorer TUI (`-i`) in the CLI, no GraphQL or MCP entry point, and no dashboard panel type yet.
