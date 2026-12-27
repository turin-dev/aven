package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/turin-dev/aven/internal/sysstat"
)

// NodeCPUPlan은 노드의 CPU를 빌드와 서비스에 나눈 것이다. 값은 CPU 목록("0-5,12-17")이고 비면 모든 CPU를 쓴다.
type NodeCPUPlan struct {
	Build    string `json:"build"`
	Services string `json:"services"`
}

// Normalize는 목록을 표준 형식으로 바꾸고, 노드에 없는 CPU와 서로 겹치는 목록을 거부한다.
func (p *NodeCPUPlan) Normalize(sockets []sysstat.CPUSocket) error {
	for _, f := range []*string{&p.Build, &p.Services} {
		v, err := sysstat.NormalizeCPUList(*f, sockets)
		if err != nil {
			return err
		}
		*f = v
	}
	if p.Build == "" || p.Services == "" {
		return nil
	}
	build, _ := sysstat.ParseCPUList(p.Build)
	services, _ := sysstat.ParseCPUList(p.Services)
	for _, n := range build {
		if slices.Contains(services, n) {
			return errors.New("the build and service CPUs must not overlap")
		}
	}
	return nil
}

func parseCPUPlan(s string) (p NodeCPUPlan) {
	json.Unmarshal([]byte(s), &p)
	return p
}

func (s *Store) SetNodeCPUPlan(ctx context.Context, id string, p NodeCPUPlan) error {
	return affected(s.q.ExecContext(ctx, `UPDATE nodes SET cpu_plan=? WHERE id=?`, jsonStr(p), NormNode(id)))
}

// migrateNodeCPUPlan은 노드에 CPU 나누기(JSON) 열을 더한다.
func migrateNodeCPUPlan(ctx context.Context, tx *Store) error {
	cols, err := tx.tableColumns(ctx, "nodes")
	if err != nil || slices.Contains(cols, "cpu_plan") {
		return err
	}
	_, err = tx.q.ExecContext(ctx, `ALTER TABLE nodes ADD COLUMN cpu_plan TEXT NOT NULL DEFAULT '{}'`)
	return err
}
