package store

import (
	"context"
	"encoding/json"
)

// DeploymentVariables는 배포 하나에 쓰인 변수다: 사용자 변수 스냅샷과 컨테이너에 넣은 최종 값.
type DeploymentVariables struct {
	InstanceID string
	Raw        map[string]string
	Env        map[string]string
}

// RecentDeploymentVariables는 환경의 인스턴스마다 최근 배포 perInstance개와 현재 배포, 그리고 deploymentID(있으면)의
// 변수를 돌려준다. 값을 바꾼 뒤에도 옛 로그에는 옛 값이 남아 있으므로, 가릴 값을 모을 때 쓴다.
// 배포마다 다른 자동 변수는 빼고 같은 값끼리 합친다.
func (s *Store) RecentDeploymentVariables(ctx context.Context, envID string, perInstance int, deploymentID string) ([]DeploymentVariables, error) {
	rows, err := s.q.QueryContext(ctx, `WITH mine AS (SELECT id, current_deployment_id FROM instances WHERE environment_id=?),
		recent AS (SELECT id, row_number() OVER (PARTITION BY instance_id ORDER BY created_at DESC) AS n
			FROM deployments WHERE instance_id IN (SELECT id FROM mine))
		SELECT id, instance_id, vars_raw, env
		FROM deployments WHERE id IN (SELECT id FROM recent WHERE n<=?)
			OR id IN (SELECT current_deployment_id FROM mine WHERE current_deployment_id IS NOT NULL)
			OR (id=? AND instance_id IN (SELECT id FROM mine))`, envID, perInstance, deploymentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeploymentVariables
	seen := map[string]bool{}
	for rows.Next() {
		var d DeploymentVariables
		var id, raw, env string
		if err := rows.Scan(&id, &d.InstanceID, &raw, &env); err != nil {
			return nil, err
		}
		// 두 열은 암호화되어 있어 SQL로 볼 수 없다. 못 읽으면 가릴 값을 모르는 것이므로 에러로 끝낸다.
		if err := s.openVarsJSON("variables of deployment "+id, raw, &d.Raw); err != nil {
			return nil, err
		}
		if err := s.openVarsJSON("environment of deployment "+id, env, &d.Env); err != nil {
			return nil, err
		}
		delete(d.Env, "AVEN_DEPLOYMENT_ID")
		delete(d.Env, "AVEN_GIT_COMMIT_SHA")
		key := d.InstanceID + "\x00" + jsonStr(d.Raw) + "\x00" + jsonStr(d.Env)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	return out, rows.Err()
}

// 아래 Readable* 함수는 가릴 자격 증명을 모은다. 하나를 복호화하지 못해도 나머지는 돌려준다: 목록 전체가 오류가 되면
// 서버가 지금 쓰는 값까지 가리지 못한다. 못 읽은 것은 skipped로 알리고, 표를 읽지 못하면 오류다.

// ReadableChannels는 프로젝트의 알림 채널(projectID가 ""이면 서버 전체 채널)이다.
func (s *Store) ReadableChannels(ctx context.Context, projectID string, skipped func(error)) ([]*NotificationChannel, error) {
	return readable(ctx, s, skipped, s.scanChannel, `SELECT `+channelCols+` FROM notification_channels WHERE COALESCE(project_id,'')=?`, projectID)
}

// ReadableBackupDestinations는 백업 목적지다.
func (s *Store) ReadableBackupDestinations(ctx context.Context, skipped func(error)) ([]*BackupDestination, error) {
	return readable(ctx, s, skipped, s.scanDest, `SELECT `+destCols+` FROM backup_destinations`)
}

// ReadableRegistries는 프로젝트의 registry 인증 정보다.
func (s *Store) ReadableRegistries(ctx context.Context, projectID string, skipped func(error)) ([]Registry, error) {
	var raw string
	if err := s.q.QueryRowContext(ctx, `SELECT registries FROM projects WHERE id=?`, projectID).Scan(&raw); err != nil {
		return nil, notFound(err)
	}
	var regs, out []Registry
	if err := json.Unmarshal([]byte(raw), &regs); err != nil && raw != "" {
		skipped(err)
	}
	for _, g := range regs {
		var err error
		if g.Password, err = s.Unseal(g.Password); err != nil {
			skipped(err)
			continue
		}
		out = append(out, g)
	}
	return out, nil
}

func readable[T any](ctx context.Context, s *Store, skipped func(error), scan func(scanner) (*T, error), query string, args ...any) ([]*T, error) {
	rows, err := s.q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			skipped(err)
			continue
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
