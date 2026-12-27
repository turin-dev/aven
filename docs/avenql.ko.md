# avenQL

[문서 목록](overview.ko.md) · [English](avenql.md)

avenQL은 환경의 관측 데이터를 읽는 쿼리 언어입니다. 쿼리 하나로 메트릭, 런타임·빌드 로그, HTTP 요청, DNS 조회, 네트워크 연결, trace span, trace를 읽고 걸러서, 맞는 이벤트나 차트로 그릴 시계열을 돌려받습니다. 문법은 Railway의 RailQL을 따르므로 메트릭 이름만 aven 이름으로 바꾸면 RailQL 쿼리 대부분이 그대로 동작합니다.

쿼리는 세 곳에서 실행하고, 늘 환경 하나를 대상으로 합니다.

- 대시보드 왼쪽 레일의 **쿼리** 화면. Ctrl/⌘+Enter로 실행합니다. 쿼리, 기간, 점 간격은 URL에 남아서 링크를 열면 같은 결과가 나옵니다.
- CLI의 `aven observability query`(줄여서 `aven o11y q`). [CLI](#cli)를 보세요.
- REST API의 `POST /api/environments/{eid}/avenql/query`. [API](#api)를 보세요.

어느 소스든 프로젝트 viewer 권한으로 읽습니다. 로그, trace, 메트릭 화면과 같습니다.

## 시작하기

```avenql
http{service=api}                                              -- api 서비스의 요청, 최신 것부터
http{service=api http_status>=500}                             -- 실패한 요청만
http{service=api http_status>=500} rollup count                -- step마다 실패 수를 시계열로
http{service=api http_status>=500} rollup count by path        -- 경로마다 시계열 하나
http{service=api http_status>=500} rollup count by path | rate -- 초당 실패 수
```

다른 예:

```avenql
logs{service=api level=error -"health check"}
logs{@user.plan=pro @error.code=*} rollup count by @error.code
http rollup histogram(total_duration) by service | p99
metric aven.cpu.time | rate                                    -- 서비스별 사용 중인 코어 수
((metric aven.memory.usage) / (metric aven.memory.limit)) | to %
((http{http_status>=500} rollup count by service) / (http rollup count by service)) | to %
dns{status=failed} rollup count by qname
flows{dropped=true} rollup count by peer
spans{kind=server} rollup histogram(duration) by name | merge | p99
traces{service=db status=error}
```

## 쿼리 구조

쿼리는 소스와 중괄호 안의 필터(선택)로 시작합니다. rollup이 이벤트를 시계열로 바꾸고, `|` 뒤의 stage가 그 시계열을 왼쪽부터 차례로 바꿉니다.

```avenql
http{service=api} rollup count by http_status_class over 5min | rate
```

묶기가 창보다 앞에 옵니다(`rollup <함수> by <레이블> over <기간>`). 쿼리는 여러 줄에 걸쳐 써도 되고, `--`부터 줄 끝까지는 주석입니다.

rollup 없는 이벤트 소스는 이벤트(행)를 돌려줍니다. rollup이 있거나 메트릭을 읽으면 시계열을 돌려줍니다. `2 GiB / 512 MiB`처럼 숫자만으로 된 쿼리는 숫자 하나를 돌려줍니다.

## 소스

| 소스 | 담긴 것 | 레이블 | 숫자 필드 | `@` 필드 |
| --- | --- | --- | --- | --- |
| `logs` | 모든 replica의 런타임 로그 | `service`, `deployment`, `replica`, `level`, `stream` | | 구조화 로그의 키 |
| `build_logs` | 모든 배포의 빌드 로그 | `service`, `deployment`, `level` | | |
| `http` | aven edge proxy가 처리한 요청 | `service`, `method`, `host`, `path`, `http_status`, `http_status_class`, `src_ip`, `client_ua`, `trace_id` | `http_status`, `total_duration`(ms), `tx_bytes`(By) | |
| `dns` | replica가 보낸 DNS 질의 | `service`, `replica`, `qtype`, `rcode`, `qname`, `zone`, `domain`, `status`, `resolver` | `duration`(ms) | |
| `flows` | replica에서 본 TCP·UDP 연결 | `service`, `replica`, `protocol`, `direction`, `peer_kind`, `peer`, `flow_state`, `status`, `dropped`, `dst_port`, `src_port`, `src_addr`, `dst_addr` | `byte_count`, `bytes_sent`, `bytes_received`(By), `packet_count`, `l4_latency_ms`, `duration`(ms), `dst_port`, `src_port` | |
| `spans` | tracing을 켠 서비스와 edge proxy의 span | `service`, `deployment`, `replica`, `name`, `component`, `kind`, `status`, `trace_id`, `span_id` | `duration`(ms) | span 속성, 없으면 리소스 속성 |
| `traces` | trace 하나에 한 행, span으로 만든다 | `trace_id`, `root_service`, `root_name`, `root_component`, `root_host`, `root_path`, `status` | `duration`(ms), `span_count`, `error_count` | |

로그에는 텍스트 필드 `message`도 있습니다. `service`는 서비스 이름이나 ID로 고르고 결과에는 이름으로 나옵니다. 값이 정해진 레이블은 다른 값을 거부합니다.

- `level`: `debug`, `info`, `warn`, `error`. JSON 로그 줄은 `level`, `severity`, `lvl`, `levelname` 키에서 읽습니다(pino의 숫자 level도 읽습니다). 그 밖의 줄은 로그 화면과 같이 stderr이거나 error, fatal, panic이 들어 있으면 `error`, 아니면 `info`입니다.
- `kind`(spans): `server`, `client`, `producer`, `consumer`, `internal`. `status`(spans): `ok`, `error`, `unset`.
- `http_status_class`: `1xx`부터 `5xx`. `zone`(dns): `internal`, `external`. `status`(dns): `ok`, `failed`.
- `status`(flows): `ok`, `refused`, `timeout`, `reset`. `dropped`는 거절되거나 시간이 지난 연결이면 `true`입니다.

DNS 질의의 `domain`은 이름의 마지막 두 칸입니다(`api.stripe.com` → `stripe.com`). 두 서비스 사이의 연결은 캡처한 쪽 서비스 아래에 한 번만 기록됩니다. 어떤 서비스로 간 연결은 `peer`로 찾으세요.

`traces`의 필터는 `spans` 필터입니다. 기간 안의 span 하나라도 맞으면 그 trace가 맞으므로, `traces{service=db status=error}`는 `db`의 span이 실패한 trace를 보여 줍니다. trace의 `duration`은 첫 span 시작부터 마지막 span 끝까지입니다. `root_host`와 `root_path`는 루트 span의 `http.host`/`server.address`와 `http.route`/`url.path` 속성입니다.

### 메트릭

aven은 10초마다 서비스별로 replica를 합쳐 메트릭을 기록하므로 메트릭의 레이블은 `service`뿐입니다.

| 메트릭 | 종류 | 단위 | 재는 것 |
| --- | --- | --- | --- |
| `aven.cpu.time` | Counter | s | 쓴 CPU 시간. `rate`가 사용 중인 코어 수 |
| `aven.memory.usage` | UpDownCounter | By | 사용 중인 메모리 |
| `aven.memory.limit` | Gauge | By | replica 메모리 한도의 합(한도가 없으면 없음) |
| `aven.network.rx`, `aven.network.tx` | Counter | By | 받은 바이트, 보낸 바이트 |
| `aven.volume.usage` | UpDownCounter | By | 서비스 볼륨에 저장된 바이트 |
| `aven.replicas` | Gauge | {replica} | 도는 replica 수 |

### 소스마다 읽을 수 있는 기간

| 소스 | 남아 있는 데이터 |
| --- | --- |
| 메트릭 | 7일(하루는 10초 점, 그 뒤는 5분 점) |
| `logs` | 기간에 돌았던 배포마다 최신 10,000줄(서비스마다 배포 20개까지). 기간 안의 더 오래된 줄을 건너뛰면 경고가 나옵니다 |
| `build_logs` | 기간에 만들어진 배포의 빌드 로그 |
| `http` | 서버가 시작된 뒤 메모리에 남긴 서비스별 최신 500개. 기간 안의 더 오래된 요청이 없어졌으면 경고가 나옵니다 |
| `dns`, `flows` | 7일 |
| `spans`, `traces` | tracing 보관 기간(`AVEN_TRACE_RETENTION`, 기본 7일) |

## 필터

필터는 소스 바로 뒤 중괄호 안에 씁니다. 조건마다 이름, 연산자, 값이 있습니다.

```avenql
http{service=api http_status>=500 path=/checkout/*}
```

| 연산자 | 뜻 |
| --- | --- |
| `=` | 같다. 텍스트는 `*` 와일드카드를 쓸 수 있다 |
| `!=` | 다르다. 텍스트는 `*` 와일드카드를 쓸 수 있다 |
| `=~` | 대소문자를 무시하고 같거나 와일드카드와 맞는다 |
| `!~` | 대소문자를 무시하고 다르다 |
| `:` | 텍스트를 포함한다(대소문자 구분) |
| `:~` | 대소문자를 무시하고 텍스트를 포함한다 |
| `>`, `>=`, `<`, `<=` | 숫자 비교 |
| `= *` | 값이 있다 |
| `!= *` | 값이 없다 |

연산자 앞뒤 공백은 있어도 없어도 됩니다. `=`는 대소문자를 구분하지만 `level`, `kind`, `status`, `method`, `direction`처럼 aven이 대소문자를 맞춰 둔 레이블은 구분하지 않습니다.

**값.** 값은 따옴표로 감싸도 되고 안 감싸도 되며 뜻은 같습니다. 공백, 괄호, 중괄호, 따옴표가 든 값은 따옴표로 감싸세요. `=`, `!=`, `=~`, `!~`에서 `*`는 아무 텍스트와 맞고(`host=*.example.com`) 따옴표 안에서도 그렇습니다. 글자 별표는 `\*`로 씁니다. `:`와 `:~`에서 별표는 늘 글자입니다.

**숫자와 단위.** 단위 없는 숫자는 필드의 단위이고, 단위가 붙은 숫자는 필드의 단위로 바꿔 비교합니다. `total_duration>2s`와 `total_duration>2000`은 같은 요청을 고릅니다. 단위는 OpenTelemetry처럼 UCUM을 따릅니다. 시간은 `ms`, `s`, `min`, `h`, `d`, 크기는 `By`, `kB`, `MB`, `GB`, `KiB`, `MiB`, `GiB`입니다. 분은 `min`이고 `m`은 거부됩니다.

**메시지 검색.** `logs`와 `build_logs`에서 이름 없는 따옴표 문자열은 대소문자를 무시하고 로그 줄을 검색합니다. 앞에 `-`를 붙이면 그 줄을 뺍니다. 따옴표 없는 단어는 오류이고, 오류가 따옴표를 붙인 쿼리를 고침으로 제안합니다.

```avenql
logs{service=api "connection refused" -"health check"}
```

**조건 묶기.** 나란히 쓴 조건은 모두 맞아야 합니다(AND). `AND`를 써도 같습니다. `OR`는 어느 한쪽이 맞으면 맞습니다. 앞에 `-`를 붙이면 조건, 메시지 검색, 괄호 묶음을 부정합니다. `AND`와 `OR`는 대문자로 쓰고 `NOT`은 없습니다. 한 단계에서 AND와 OR를 섞으면 오류(`E_FILTER_AMBIGUOUS`)이고, 오류가 두 가지 묶음을 모두 제안합니다.

| 필터 | 뜻 |
| --- | --- |
| `(level=error service=api) OR service=worker` | api의 오류, 또는 worker의 모든 로그 |
| `level=error (service=api OR service=worker)` | api나 worker의 오류 |

**사용자 필드.** `@이름`은 애플리케이션 데이터를 읽습니다. `logs`에서는 JSON 로그 줄의 키이고, `spans`에서는 span 속성이며 그 이름의 속성이 없으면 리소스 속성을 봅니다. 다른 소스에는 사용자 필드가 없습니다.

| 경로 | 맞는 키 |
| --- | --- |
| `@error.code` | `{"error": {"code": …}}` 또는 평평한 키 `{"error.code": …}` |
| `@"error.code"` | 평평한 키만 |
| `@error."code"` | 중첩된 키만 |
| `@items[0].sku`, `@items[-1].sku` | 배열 원소(음수는 끝에서부터) |

span 속성은 평평한 키라서 `@http.route`와 `@"http.route"`는 같습니다. `@user_id=42`는 숫자 42와 문자열 `"42"` 모두와 맞습니다. `>` 같은 비교는 사용자 값을 단위 없는 숫자로 읽습니다. `@plan!=pro`는 `plan` 키가 없는 이벤트와도 맞고, `@plan=* @plan!=pro`는 키가 있어야 합니다. `@*`는 모든 사용자 값과 비교하며 느리다는 경고가 나옵니다. 로그에서 `level`은 정규화한 level이고 `@level`은 원래 값입니다.

**서비스.** `service`는 서비스 이름이나 ID와 맞고 와일드카드를 쓸 수 있습니다(`service=api-*`). 환경에 없는 서비스 이름은 오류이고 오류에 서비스 목록이 나옵니다. 최상위의 `service=` 조건은 읽을 서비스도 좁혀서 로그 쿼리가 빨라집니다.

## 이벤트 rollup

`rollup`은 step마다 맞는 이벤트를 모아 시계열마다 값 하나를 만듭니다.

| 함수 | step의 값 | 종류 |
| --- | --- | --- |
| `count` | 이벤트 수 | Counter |
| `sum(F)` | `F`의 합 | Counter |
| `avg(F)`, `min(F)`, `max(F)` | `F`의 평균, 최솟값, 최댓값 | Gauge |
| `first(F)`, `last(F)` | 가장 이르거나 늦은 이벤트의 `F` | Gauge |
| `count_distinct(F)` | `F`의 서로 다른 값 수 | Gauge |
| `histogram(F)` | `F`의 분포 | Histogram |

`F`는 숫자 필드이거나 숫자로 읽는 사용자 필드입니다(숫자가 아닌 값의 이벤트는 건너뜁니다). `count_distinct`는 레이블과 텍스트도 받습니다. `count`는 소스의 이벤트 단위(`{line}`, `{request}`, `{query}`, `{flow}`, `{span}`, `{trace}`)를 씁니다.

`by`는 레이블 값 조합마다 시계열을 하나 만들고, 사용자 필드도 묶는 키가 됩니다(`rollup count by service, @error.code`). rollup에는 `without`을 쓸 수 없으니 `| sum without replica` 같은 뒤 stage를 쓰세요. 묶지 않은 `count`와 `sum`은 맞는 이벤트가 없어도 0인 시계열을 돌려주고, 묶은 rollup은 나타난 묶음만 돌려줍니다.

## 메트릭 rollup

메트릭 rollup은 시계열마다 step 안의 샘플을 합칩니다. 종류마다 기본값이 있어서 쓰지 않아도 됩니다.

| 종류 | 기본 | 그 밖 |
| --- | --- | --- |
| Counter | `sum` | 없음 |
| UpDownCounter | `avg` | `min`, `max`, `last` |
| Gauge | `last` | `avg`, `min`, `max` |

`metric aven.memory.usage{service=api} rollup max`는 step마다 가장 높은 샘플을 남깁니다.

## 창

`over`는 점 하나가 덮는 기간입니다. `over 5min`은 step이 더 짧아도 각 점 앞의 5분을 모으므로 이웃한 창이 겹칩니다. step보다 짧은 창은 step으로 넓히고 경고(`W_WINDOW_WIDENED`)를 냅니다. `over`는 rollup에 붙이며 stage 뒤에 쓰면 `E_WINDOW_ON_STAGE`입니다. `count_distinct`에는 창을 쓸 수 없습니다.

창이 있으면 `| rate`는 step 대신 창 길이로 나눕니다. `rate` 없이 겹치는 Counter 창은 같은 이벤트를 여러 번 세므로 step별 합계가 아닙니다.

## Stage

| Stage | 입력 → 출력 | 하는 일 |
| --- | --- | --- |
| `sum` | Counter, UpDownCounter → 그대로 | step마다 시계열을 더한다(`by`/`without`) |
| `avg`, `min`, `max` | 숫자 → Gauge | step마다 시계열을 합친다(`by`/`without`) |
| `merge` | Histogram → Histogram | 분포를 합친다(`by`/`without`) |
| `p50`, `p75`, `p90`, `p95`, `p99`, `quantile(q)` | Histogram → Gauge | 분포마다 백분위수 |
| `avg`, `min`, `max` | Histogram → Gauge | 분포마다 평균, 최솟값, 최댓값 |
| `sum`, `count` | Histogram → Counter | 분포마다 값의 합, 값의 수 |
| `count_series` | 아무것 → Gauge | step마다 데이터가 있는 시계열 수(`by`/`without`) |
| `rate`, `rate per 1h` | Counter → UpDownCounter | 초당, 또는 준 기간당 값 |
| `cumsum` | Counter → UpDownCounter | 기간 시작부터의 누적 합 |
| `to <단위>` | 숫자 → 그대로 | 값과 단위를 바꾼다(`to GiB`, `to %`, `to min`) |
| `+ n`, `- n`, `* n`, `/ n`, `% n` | 숫자 → 그대로 | 숫자와 산술. 단위는 그대로다 |

`by`나 `without`이 없는 집계는 모든 시계열을 하나로 합칩니다. `by`는 적은 레이블만 남기고, 입력에 더는 없는 레이블은 `E_REGROUP_NOT_SUBSET`입니다. 분포에서 값을 꺼내는 stage는 레이블을 그대로 두고 묶을 수 없습니다(`E_EXTRACT_GROUPED`).

종류에 따라 할 수 있는 것이 다릅니다. Gauge(한도, 비율, 백분위수)의 `sum`은 `E_SUM_OF_GAUGE`이고 `max`로 바꾸는 고침이 붙습니다. `rate`와 `cumsum`은 Counter에만 씁니다. 백분위수의 평균은 경고(`W_AGGREGATE_OF_EXTRACTION`)가 나오니 `rollup histogram(duration) by name | merge | p99`처럼 먼저 합치고 나중에 꺼내세요. 1024나 1000으로 나누면 단위를 바꾸는 `to`를 쓰라는 경고가 나옵니다.

백분위수는 지수 히스토그램(OpenTelemetry 방식, 부호마다 버킷 160개까지)에서 추정합니다. 개수, 합, 평균, 최솟값, 최댓값은 정확합니다. 백분위수 오차는 버킷 하나의 폭 이내이고, 값이 1,000배 안에 퍼져 있으면 약 4%입니다.

## 산술

`+`, `-`, `*`, `/`, `%`(나머지)로 쿼리와 숫자를 계산합니다. 쿼리 피연산자는 stage까지 괄호로 감싸고, 결과에 붙일 stage는 괄호를 한 번 더 둘러 그 뒤에 씁니다.

```avenql
((metric aven.memory.usage) / (metric aven.memory.limit)) | to %
```

`*`, `/`, `%`가 `+`, `-`보다 먼저 계산됩니다. 시계열은 양쪽이 함께 가진 레이블 값으로 짝을 짓고, 한쪽의 레이블 이름은 다른 쪽 레이블 이름의 부분집합이어야 합니다(아니면 `E_LABELS_INCOMPATIBLE`). 레이블이 적은 쪽은 맞는 시계열마다 다시 쓰고, 짝이 없는 시계열은 빠집니다. 더하고 빼려면 단위가 맞아야 합니다(`MiB + By`는 바꿔서 더하고 `By + s`는 `E_UNIT_MISMATCH`). 곱하고 나누면 단위도 곱하고 나누므로 바이트를 바이트로 나누면 단위 없는 비율이 되고 `| to %`로 백분율이 됩니다. 0으로 나누면 그 점은 비어 있습니다.

## Step과 기간

기간은 쿼리 밖에서 정합니다(화면의 기간 선택, `--since`/`--until`, API의 `since`/`until`). aven은 점이 약 300개가 되도록 step을 고르고 30초, 1·2·5·10·15·30분, 1·2·3·4·6·8·12시간, 하루 단위로 맞춥니다. step은 딱 떨어지는 시각에 맞추므로 처음과 마지막 step은 일부만 기간 안에 있을 수 있습니다. 메트릭을 읽는 쿼리의 step은 1분 이상입니다. step `0`(화면의 **기간 전체**)은 기간 전체를 step 하나로 만들고, step이 하나인 결과는 값이 큰 시계열부터 나옵니다.

빈 점은 종류에 따라 다릅니다. 데이터가 없는 Counter step은 0, Histogram step은 백분위수가 없는 빈 분포, UpDownCounter와 Gauge step은 빈 점입니다.

## 오류와 한도

오류에는 코드, 메시지, 쿼리 안의 위치(글자 단위)가 있고, 고친 쿼리가 붙는 경우가 많습니다.

| 코드 | 뜻 |
| --- | --- |
| `E_SYNTAX`, `E_FILTER_SYNTAX` | 쿼리나 필터를 읽을 수 없다 |
| `E_FILTER_AMBIGUOUS` | 한 단계에서 AND와 OR를 섞었다 |
| `E_FILTER_OPERATOR` | 이름에 맞지 않는 연산자(텍스트 레이블에 `>` 등) |
| `E_FREETEXT_IN_FILTER` | 메시지가 없는 소스에서 메시지 검색 |
| `E_UNKNOWN_SOURCE`, `E_UNKNOWN_METRIC`, `E_UNKNOWN_LABEL`, `E_UNKNOWN_FIELD`, `E_LABEL_NOT_ON_METRIC` | 없는 이름 |
| `E_UNKNOWN_VALUE` | 레이블이 받지 않는 값, 또는 없는 서비스 |
| `E_UNKNOWN_UNIT`, `E_UNIT_MISMATCH`, `E_UNIT_NOT_CONVERTIBLE` | 없거나 서로 맞지 않는 단위 |
| `E_FIELD_REQUIRED`, `E_STAGE_TYPE` | 필드 없는 rollup 함수, 입력에 맞지 않는 rollup이나 stage |
| `E_ROLLUP_ON_COUNTER`, `E_ROLLUP_ON_LEVEL`, `E_SUM_OF_GAUGE`, `E_RATE_ON_NON_COUNTER`, `E_CUMSUM_ON_NON_COUNTER`, `E_MERGE_ON_SCALAR` | 종류에 맞지 않는 집계 |
| `E_EXTRACT_GROUPED`, `E_REGROUP_NOT_SUBSET`, `E_WINDOW_ON_STAGE`, `E_WITHOUT_ON_ROLLUP` | 잘못된 자리의 묶기나 창 |
| `E_LABELS_INCOMPATIBLE`, `E_ROWS_IN_ARITH`, `E_HIST_IN_ARITH`, `E_PAREN_PIPELINE` | 산술 문제 |
| `E_QUERY_TOO_LONG`, `E_TOO_MANY_SOURCES`, `E_SERIES_LIMIT`, `E_QUERY_TOO_LARGE`, `E_QUERY_TIMEOUT` | 한도에 닿았다 |
| `E_RANGE`, `E_CURSOR` | 기간 끝이 시작보다 앞이거나, 앞 결과의 cursor가 아니다 |
| `E_SOURCE_UNAVAILABLE` | 저장된 데이터를 읽지 못했다(HTTP 503) |

경고(`W_…`)는 결과와 함께 옵니다. `W_WINDOW_WIDENED`, `W_EXPENSIVE_FILTER`, `W_AGGREGATE_OF_EXTRACTION`, `W_ARITHMETIC_UNIT`, `W_LITERAL_ASTERISK`, `W_SCAN_LIMIT`(소스가 이벤트 200,000개를 읽고 멈췄다), `W_PARTIAL_DATA`(기간 일부의 데이터가 없다, [소스마다 읽을 수 있는 기간](#소스마다-읽을-수-있는-기간) 참고)가 있습니다.

| 한도 | 값 |
| --- | --- |
| 쿼리 길이 | 4,096바이트 |
| 쿼리 하나의 소스 | 8개 |
| 소스 하나의 시계열 | 50개 |
| 소스 하나가 읽는 이벤트 | 200,000개 |
| 시계열 하나의 점 | 5,000개 |
| 페이지 하나의 이벤트 | 1~5,000개(기본 100) |
| 쿼리 시간 | 30초 |

## CLI

`aven observability`(줄여서 `o11y`)는 연결된 환경에서 쿼리를 실행합니다. `-e`로 다른 환경을, `-p <프로젝트 ID>`로 다른 프로젝트를 고릅니다.

```sh
aven o11y query 'http{service=api http_status>=500} rollup count by path | rate' --since 6h
aven o11y query 'logs{service=api level=error}' --follow
aven o11y query 'http{http_status>=500} rollup count by service' --step 0
aven o11y query --file slow-routes.avenql
aven o11y check 'metric aven.memory.limit | sum'
aven o11y schema
```

`query`는 시계열마다 레이블과 마지막·최소·평균·최대 값을 한 줄로 찍습니다(분포는 개수를 찍습니다). 이벤트는 소스의 열로 된 표로 찍고, 더 오래된 이벤트가 있으면 다음 페이지를 읽을 `--before`와 `--since` 플래그를 알려 줍니다. `--follow`는 지금까지의 이벤트를 찍은 뒤 Ctrl+C까지 2초마다 새 이벤트를 찍습니다. 거부된 쿼리는 문제마다 그 자리 아래에 ^ 표시와 고침을 찍고 상태 1로 끝납니다. `check`는 실행하지 않고 확인해서 결과 형태와 정규형을 찍습니다. `schema`는 메트릭, 소스, 서비스를 보여 줍니다.

| 플래그 | 뜻 |
| --- | --- |
| `[QUERY]`, `-`, `--file <경로>` | 인자, 표준 입력, 파일의 쿼리 |
| `-S, --since`, `-U, --until` | 기간: `30m`, `6h`, `7d` 또는 RFC 3339(기본 최근 1시간) |
| `--step` | `30s`, `5m`, `1h`, `1d`, 초, 또는 기간 전체인 `0` |
| `-n, --limit` | 페이지의 이벤트 수(1~5000) |
| `--before`, `--after` | 앞 결과의 cursor |
| `--columns a,b` | 돌려받을 열. JSON 열(`attributes`, `resource_attributes`, `events`, `answers`)은 이름을 댈 때만 나온다 |
| `-f, --follow` | 새 이벤트를 계속 찍는다(`--until`, `--before`, `--step`과 같이 쓸 수 없다) |
| `--json` | API 응답을 그대로 찍는다. `--follow`와 쓰면 이벤트마다 JSON 객체 하나 |

## API

| 메서드 | 경로 | 본문, 결과 |
| --- | --- | --- |
| POST | `/api/environments/{eid}/avenql/query` | `{query, since?, until?, step?, limit?, before?, after?, columns?}` → 결과 |
| POST | `/api/environments/{eid}/avenql/check` | `{query}` → `{resultType, kind?, unit?, labels?, source?, columns?, canonical, warnings}` |
| GET | `/api/environments/{eid}/avenql/schema` | `{sources, metrics, services}` |

셋 모두 viewer 권한이 필요합니다. `since`/`until`은 `30m`, `6h`, `7d` 또는 RFC 3339이고 기본은 최근 1시간입니다. `step`은 `30s`, `5m`, `1h`, `1d`, 초 수, 또는 기간 전체인 `"0"`입니다.

결과에는 늘 `resultType`, `canonical`(정규형 쿼리), `from`, `until`, `warnings`가 있습니다.

- `"series"`는 `kind`, `unit`, `labels`, `step`과 `window`(초), `timestamps`(step 시작 시각), `series: [{labels, values}]`를 더합니다. 값은 숫자, 빈 점이면 `null`, Histogram이면 `{count, sum, min, max, mean, p50, p90, p99}`입니다.
- `"rows"`는 `source`, `columns`, `rows`(최신 것부터), 더 오래된 이벤트가 있을 때의 `olderCursor`, 그리고 `newerCursor`를 더합니다. 같은 기간에 `before: olderCursor`를 주면 다음 페이지입니다. `after: newerCursor`는 그 뒤의 이벤트를 오래된 것부터 돌려주며 `--follow`가 이 방식으로 동작합니다.
- `"scalar"`는 `value`와 `unit`을 더합니다.

거부된 쿼리는 HTTP 400과 `{error, code, diagnostics: [{code, severity, message, start, end, fix?: {label, query}}]}`를 돌려줍니다. `start`와 `end`는 쿼리의 글자(Unicode code point) 위치입니다. 시간을 넘기면 504와 `E_QUERY_TIMEOUT`입니다.

## RailQL과 다른 점

- 메트릭 이름은 `aven.`으로 시작하고, aven이 서비스별로 기록하므로 레이블은 `service`뿐입니다. CPU 한도와 과금 메트릭은 없고, `aven.replicas`와 `aven.volume.usage`는 aven에만 있습니다.
- aven의 access log가 기록하지 않으므로 `http` 이벤트에는 `deployment`, `replica`, upstream, `rx_bytes` 필드가 없습니다. `build_logs`에는 `snapshot` 레이블이 없습니다. `dns`에는 `duration` 필드가 있고, `flows`에는 `bytes_sent`, `bytes_received`, `src_port`, `duration`이 있지만 `drop_cause`는 없습니다.
- 보관 기간은 aven 저장소를 따릅니다. [소스마다 읽을 수 있는 기간](#소스마다-읽을-수-있는-기간)을 보세요.
- CLI의 탐색 TUI(`-i`), GraphQL과 MCP 진입점, 대시보드 패널 종류는 아직 없습니다.
