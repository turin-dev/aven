package store

import (
	"context"
	"encoding/json"
)

// 0.6.0 이전 버킷의 기본 이미지와 시작 명령이다. 이전(migration)은 이 두 값을 그대로 쓰는 버킷만 바꾸므로 고치지 않는다.
const (
	bucketImageV1 = "pgsty/minio:RELEASE.2026-08-04T00-00-00Z"
	bucketStartV1 = `minio server /data --console-address :9001 & p=$!; trap 'kill -TERM $p' TERM INT; ` +
		`(i=0; until MC_CONFIG_DIR=/tmp/.mc MC_HOST_aven="http://$MINIO_ROOT_USER:$MINIO_ROOT_PASSWORD@127.0.0.1:9000" mc mb --ignore-existing "aven/$BUCKET" >/dev/null 2>&1; ` +
		`do i=$((i+1)); if [ $i -ge 60 ]; then echo "aven: bucket $BUCKET를 만들지 못했습니다" >&2; break; fi; sleep 1; done) & ` +
		`wait $p; trap - TERM INT; wait $p`

	bucketImageV2 = "pgsty/silo:RELEASE.2026-12-26T00-00-00Z"
	bucketStartV2 = `S=$(command -v silo || command -v minio); "$S" server /data --console-address :9001 & p=$!; trap 'kill -TERM $p' TERM INT; ` +
		`(i=0; until MC_CONFIG_DIR=/tmp/.mc MC_HOST_aven="http://$MINIO_ROOT_USER:$MINIO_ROOT_PASSWORD@127.0.0.1:9000" mc mb --ignore-existing "aven/$BUCKET" >/dev/null 2>&1; ` +
		`do i=$((i+1)); if [ $i -ge 60 ]; then echo "aven: bucket $BUCKET를 만들지 못했습니다" >&2; break; fi; sleep 1; done) & ` +
		`wait $p; trap - TERM INT; wait $p`
)

// migrateBucketImage는 기본값을 그대로 쓰는 버킷의 설정을 SILO 이미지로 바꾼다. pgsty/minio에는 새 버전이 올라오지 않는다.
// 설정만 바꾸므로 pending change로 보이고, 도는 컨테이너는 사용자가 배포할 때 바뀐다. 사용자가 고친 버킷은 건드리지 않는다.
func migrateBucketImage(ctx context.Context, tx *Store) error {
	rows, err := tx.q.QueryContext(ctx, `SELECT i.id, i.spec FROM instances i JOIN services s ON s.id=i.service_id WHERE s.database_kind='bucket'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type change struct{ id, spec string }
	var changes []change
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return err
		}
		// 모르는 필드를 잃지 않도록 Spec으로 풀지 않는다.
		var spec map[string]json.RawMessage
		var image, start string
		if json.Unmarshal([]byte(raw), &spec) != nil || json.Unmarshal(spec["image"], &image) != nil || json.Unmarshal(spec["start_command"], &start) != nil {
			continue
		}
		if image != bucketImageV1 || start != bucketStartV1 {
			continue
		}
		spec["image"], spec["start_command"] = json.RawMessage(jsonStr(bucketImageV2)), json.RawMessage(jsonStr(bucketStartV2))
		changes = append(changes, change{id, jsonStr(spec)})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, c := range changes {
		if _, err := tx.q.ExecContext(ctx, `UPDATE instances SET spec=? WHERE id=?`, c.spec, c.id); err != nil {
			return err
		}
	}
	return nil
}
