package deploy

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

// 복원 검증에 쓰는 임시 컨테이너. 컨테이너 하나가 모든 일을 한다: DB 이미지로 빈 데이터베이스를 띄우고, stdin으로 받은
// 백업을 실제 복원과 같은 명령으로 넣고, 테이블(키, 문서)을 읽어 센 결과를 stdout에 "AVENVERIFY <이름> <값>"으로 쓴다.
// 네트워크는 none이고 볼륨은 이 검증만의 것이며, 운영 데이터베이스의 비밀번호는 넘기지 않는다.

const (
	verifyDir  = "/aven-verify"
	verifyMark = "AVENVERIFY "

	// verifyReserveKB는 시작할 때 예상 크기 위에 더 있어야 하는 디스크 여유다. 진행 중에 여유가 verifyFloorKB보다 줄면
	// 스크립트가 스스로 멈춘다.
	verifyReserveKB = 2 << 20
	verifyFloorKB   = 1 << 20
	// verifyMemHeadroomMB는 컨테이너 한도 밖에 남아 있어야 하는 호스트 메모리다.
	verifyMemHeadroomMB = 256

	// 스크립트의 종료 코드(그 밖의 0이 아닌 코드는 검증 실패다).
	verifyExitResources   = 75
	verifyExitOOM         = 76
	verifyExitUnsupported = 78
	verifyExitKilled      = 137
)

// verifyName은 검증의 임시 컨테이너와 볼륨 이름이다. 서비스의 컨테이너(aven-<서비스>-...)나 볼륨(aven-vol-...)과 겹치지 않는다.
func verifyName(id string) string { return "aven-verify-" + strings.TrimPrefix(id, "dbv_") }

const verifyPrelude = `set -u
V="$VERIFY_DIR"
SRV=
JOB=
WATCH=
exec 3<&0 </dev/null
trap 'kill -9 $SRV $JOB $WATCH 2>/dev/null' EXIT
say() { echo "AVENVERIFY $1 $2"; }
oom_count() { cat /sys/fs/cgroup/memory.events /sys/fs/cgroup/memory/memory.oom_control 2>/dev/null | while read -r k v; do [ "$k" = oom_kill ] && echo "$v"; done; }
OOM0=$(oom_count)
fail() {
  if [ "$(oom_count)" != "$OOM0" ]; then echo "the temporary database ran out of its memory limit" >&2; exit 76; fi
  echo "$1" >&2
  exit 1
}
free_kb() { set -- $(df -Pk "$V" 2>/dev/null | tail -n 1); echo "${4:-}"; }
mem_kb() { while read -r k v _; do [ "$k" = MemAvailable: ] && echo "$v"; done < "$VERIFY_MEMINFO"; }
below() { case "$1" in ''|*[!0-9]*) return 0 ;; esac; [ "$1" -lt "$2" ]; }
F=$(free_kb)
if below "$F" "$VERIFY_NEED_KB"; then echo "not enough free disk space: ${F:-unknown} KiB free, $VERIFY_NEED_KB KiB needed" >&2; exit 75; fi
M=$(mem_kb)
if below "$M" "$VERIFY_NEED_MEM_KB"; then echo "not enough free memory: ${M:-unknown} KiB available, $VERIFY_NEED_MEM_KB KiB needed" >&2; exit 75; fi
trap 'echo "stopped: free disk space fell below $VERIFY_RESERVE_KB KiB" >&2; exit 75' USR1
( while sleep 5; do if below "$(free_kb)" "$VERIFY_RESERVE_KB"; then kill -USR1 $$; exit; fi; done ) >/dev/null 2>&1 &
WATCH=$!
alive() { kill -0 "$SRV" 2>/dev/null && ! grep -qs '^State:[[:space:]]*Z' "/proc/$SRV/status"; }
wait_ready() {
  i=0
  until ready >/dev/null 2>&1; do
    alive || { tail -n 5 "$V/server.log" >&2; fail "$1"; }
    i=$((i+1))
    [ "$i" -lt 600 ] || { tail -n 5 "$V/server.log" >&2; fail "the temporary database did not start in time"; }
    sleep 1
  done
}
run_restore() {
  say step restore
  ( restore ) <&3 >/dev/null &
  JOB=$!
  wait "$JOB" || fail "restore failed"
  JOB=
  cat <&3 >/dev/null
}
run_check() {
  say step check
  check > "$V/result" &
  JOB=$!
  wait "$JOB" || fail "the restored data could not be read"
  JOB=
  cat "$V/result"
}
sum() { n=0; while read -r x; do case "$x" in ''|*[!0-9]*) ;; *) n=$((n+x)) ;; esac; done < "$1"; echo "$n"; }
lines() { n=0; while read -r x; do n=$((n+1)); done < "$1"; echo "$n"; }
entrypoint() { command -v docker-entrypoint.sh >/dev/null || { echo "the database image has no docker-entrypoint.sh, so a temporary database cannot be created from it" >&2; exit 78; }; }
say step start
`

const verifyPostgres = `entrypoint
docker-entrypoint.sh postgres -c listen_addresses=127.0.0.1 -c port=5432 -c shared_buffers=64MB -c fsync=off -c synchronous_commit=off -c full_page_writes=off -c autovacuum=off -c max_parallel_workers_per_gather=0 -c max_parallel_maintenance_workers=0 > "$V/server.log" 2>&1 &
SRV=$!
q() { psql -X -q -A -t -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5432 -U "$DBUSER" -d "$DBNAME" "$@"; }
ready() { q -c 'SELECT 1'; }
check() {
  q > "$V/count.sql" <<'SQL' || return 1
SELECT format('SELECT count(*) FROM ONLY %I.%I;', n.nspname, c.relname) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind = 'r' AND c.relpersistence <> 't' AND n.nspname NOT IN ('pg_catalog', 'information_schema') ORDER BY 1;
SQL
  q -f "$V/count.sql" > "$V/counts" || return 1
  say tables "$(lines "$V/counts")"
  say rows "$(sum "$V/counts")"
}
wait_ready "the temporary database stopped while starting"
run_restore
run_check
say step done
`

// mysql의 임시 서버는 초기화하는 동안 TCP를 받지 않으므로 127.0.0.1로 접속되면 초기화가 끝난 것이다. entrypoint가 비밀번호 없는
// root로 초기화하므로 MYSQL_PWD는 서버를 띄운 뒤에만 내보낸다.
const verifyMySQL = `entrypoint
if command -v mariadbd >/dev/null; then S=mariadbd; else S=mysqld; fi
docker-entrypoint.sh "$S" --datadir="$V/data" --bind-address=127.0.0.1 --port=3306 --skip-log-bin --event-scheduler=OFF --performance-schema=OFF --innodb-flush-log-at-trx-commit=0 > "$V/server.log" 2>&1 &
SRV=$!
export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"
MYSQL=$(command -v mariadb || command -v mysql) || { echo "mysql client not found in image" >&2; exit 78; }
q() { "$MYSQL" -h 127.0.0.1 -P 3306 -u root --default-character-set=utf8mb4 -N -B -r "$@"; }
ready() { q -e 'SELECT 1'; }
check() {
  q > "$V/count.sql" <<'SQL' || return 1
SELECT CONCAT('SELECT COUNT(*) FROM ', CHAR(96 USING utf8mb4), REPLACE(table_schema, CHAR(96 USING utf8mb4), REPEAT(CHAR(96 USING utf8mb4), 2)), CHAR(96 USING utf8mb4), '.',
  CHAR(96 USING utf8mb4), REPLACE(table_name, CHAR(96 USING utf8mb4), REPEAT(CHAR(96 USING utf8mb4), 2)), CHAR(96 USING utf8mb4), ';')
FROM information_schema.tables WHERE table_type IN ('BASE TABLE', 'SYSTEM VERSIONED') AND table_schema NOT IN ('information_schema', 'performance_schema', 'mysql', 'sys');
SQL
  q < "$V/count.sql" > "$V/counts" || return 1
  q -e "SELECT schema_name FROM information_schema.schemata WHERE schema_name NOT IN ('information_schema', 'performance_schema', 'mysql', 'sys')" > "$V/dbs" || return 1
  say databases "$(lines "$V/dbs")"
  say tables "$(lines "$V/counts")"
  say rows "$(sum "$V/counts")"
}
wait_ready "the temporary database stopped while starting"
run_restore
run_check
say step done
`

// redis는 RDB를 서버가 시작할 때 읽는다(CRC도 이때 확인한다).
const verifyRedis = `command -v redis-server >/dev/null || { echo "redis-server not found in image" >&2; exit 78; }
restore() { cat > "$V/dump.rdb" && [ -s "$V/dump.rdb" ]; }
run_restore
redis-server --port 6379 --bind 127.0.0.1 --dir "$V" --dbfilename dump.rdb --appendonly no --save "" > "$V/server.log" 2>&1 &
SRV=$!
ready() { redis-cli -h 127.0.0.1 -p 6379 ping | grep -q PONG; }
wait_ready "redis could not load the backup"
check() {
  redis-cli -h 127.0.0.1 -p 6379 info keyspace > "$V/keyspace" || return 1
  grep -q '^# Keyspace' "$V/keyspace" || return 1
  sed -n 's/^db[0-9]*:keys=\([0-9]*\),.*/\1/p' "$V/keyspace" > "$V/counts"
  say databases "$(lines "$V/counts")"
  say keys "$(sum "$V/counts")"
}
run_check
say step done
`

const verifyMongo = `MSH=$(command -v mongosh || command -v mongo) || { echo "mongosh not found in image" >&2; exit 78; }
command -v mongorestore >/dev/null || { echo "mongorestore not found in image" >&2; exit 78; }
mkdir -p "$V/data"
mongod --dbpath "$V/data" --port 27017 --bind_ip 127.0.0.1 --wiredTigerCacheSizeGB 0.25 > "$V/server.log" 2>&1 &
SRV=$!
m() { "$MSH" --quiet --host 127.0.0.1 --port 27017 --eval "$1"; }
ready() { m 'print(db.adminCommand({ping: 1}).ok)' | grep -q 1; }
restore() { exec mongorestore --host 127.0.0.1 --port 27017 --archive --gzip --drop; }
check() {
  m 'var d = 0, c = 0, n = 0;
db.adminCommand({listDatabases: 1}).databases.forEach(function (x) {
  if (["admin", "config", "local"].indexOf(x.name) >= 0) return;
  d++;
  var s = db.getSiblingDB(x.name);
  s.getCollectionInfos({type: "collection"}).forEach(function (i) {
    if (i.name.indexOf("system.") === 0) return;
    c++;
    n += Number(s.getCollection(i.name).countDocuments({}));
  });
});
print("AVENVERIFY databases " + d);
print("AVENVERIFY collections " + c);
print("AVENVERIFY documents " + n);'
}
wait_ready "the temporary database stopped while starting"
run_restore
run_check
say step done
`

// verifyLimits는 임시 컨테이너의 메모리 한도(MiB)와 필요한 디스크(KiB)다. 백업은 압축돼 있으므로 풀었을 때와 인덱스를 넉넉히 잡는다.
// 추정이 모자라도 스크립트가 여유 공간(verifyFloorKB)을 지키며 스스로 멈춘다.
func verifyLimits(kind string, size int64) (memMB int, needKB int64) {
	memMB, factor := 1024, int64(10)
	switch kind {
	case "postgres":
		memMB, factor = 768, 8
	case "redis": // 데이터가 모두 메모리에 올라간다
		memMB, factor = max(512, int(size>>20)*6+256), 2
	}
	return memMB, size/1024*factor + verifyReserveKB
}

// verifySpec은 검증 컨테이너의 설정이다. 운영 인스턴스에서 가져오는 것은 이미지, 사용자·데이터베이스 이름, initdb 옵션뿐이다.
func verifySpec(v *store.DBVerification, image string, vars map[string]string, size int64) (*dbTool, node.RunSpec, error) {
	pw := make([]byte, 16)
	if _, err := rand.Read(pw); err != nil {
		return nil, node.RunSpec{}, err
	}
	cr := dbCreds(v.Kind, vars)
	cr.Password = hex.EncodeToString(pw)
	if v.Kind == "mysql" || v.Kind == "mariadb" {
		cr.User = "root"
	}
	if v.Kind == "mongo" && cr.User == "" {
		cr.User = "root" // 복원 명령은 접속 URI를 쓰지 않지만 도구 표가 사용자를 요구한다
	}
	tool, err := agentprotocol.DBRestoreTool(v.Kind, "127.0.0.1", 0, cr)
	if err != nil {
		return nil, node.RunSpec{}, err
	}
	mem, need := verifyLimits(v.Kind, size)
	env := map[string]string{"VERIFY_DIR": verifyDir, "VERIFY_MEMINFO": "/proc/meminfo", "VERIFY_NEED_KB": fmt.Sprint(need),
		"VERIFY_RESERVE_KB": fmt.Sprint(verifyFloorKB), "VERIFY_NEED_MEM_KB": fmt.Sprint((mem + verifyMemHeadroomMB) * 1024)}
	script := verifyPrelude
	restore := "restore() {\n" + tool.Script + "\n}\n"
	switch v.Kind {
	case "postgres":
		for k, val := range tool.Env {
			env[k] = val
		}
		env["PGDATA"], env["POSTGRES_USER"], env["POSTGRES_DB"], env["POSTGRES_PASSWORD"] = verifyDir+"/pgdata", cr.User, cr.Database, cr.Password
		if a := vars["POSTGRES_INITDB_ARGS"]; a != "" {
			env["POSTGRES_INITDB_ARGS"] = a // 인코딩·정렬 규칙이 다르면 덤프가 들어가지 않을 수 있다
		}
		script += restore + verifyPostgres
	case "mysql", "mariadb":
		for k, val := range tool.Env {
			env[k] = val
		}
		delete(env, "MYSQL_PWD")
		env["MYSQL_ROOT_PASSWORD"], env["MYSQL_INITDB_SKIP_TZINFO"], env["MARIADB_INITDB_SKIP_TZINFO"] = cr.Password, "1", "1"
		script += restore + verifyMySQL
	case "redis":
		script += verifyRedis
	case "mongo":
		script += verifyMongo
	}
	name, sh := verifyName(v.ID), "/bin/sh"
	return tool, node.RunSpec{
		Name: name, Image: image, Env: env, Network: "none", User: "0",
		// 서비스·인스턴스 라벨은 붙이지 않는다: 사용량 집계, reconcile, 네트워크 수집이 서비스의 컨테이너로 보지 않게 한다.
		Labels:     map[string]string{node.LabelManaged: "true", node.LabelRole: node.RoleHelper},
		Mounts:     []node.Mount{{Volume: name, Path: verifyDir}},
		MemoryMB:   mem,
		CPUs:       "1",
		Entrypoint: &sh, Cmd: []string{"-c", script},
	}, nil
}

// parseVerifyOutput은 스크립트의 stdout에서 마지막 단계와 개수를 읽는다.
func parseVerifyOutput(out string) (step string, counts map[string]int64) {
	counts = map[string]int64{}
	for _, l := range strings.Split(out, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(l), verifyMark)
		if !ok {
			continue
		}
		k, val, _ := strings.Cut(rest, " ")
		if k == "step" {
			step = val
			continue
		}
		switch k {
		case "databases", "tables", "rows", "keys", "collections", "documents":
			if n, err := strconv.ParseInt(val, 10, 64); err == nil && n >= 0 {
				counts[k] = n
			}
		}
	}
	return step, counts
}
