package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// KubernetesStackObjectRef identifies an object managed by one persistent Kubernetes stack.
type KubernetesStackObjectRef struct {
	APIVersion string `json:"api_version"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
}

// KubernetesStack stores encrypted desired YAML and the last known set of owned objects.
type KubernetesStack struct {
	ID                 string
	NodeID             string
	Name               string
	Namespace          string
	Manifest           string
	AllowClusterScoped bool
	ManagedRefs        []KubernetesStackObjectRef
	Status             string
	LastError          string
	Generation         int64
	CreatedAt          time.Time
	UpdatedAt          time.Time
	LastAppliedAt      time.Time
}

func migrateKubernetesStacks(ctx context.Context, tx *Store) error {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS kubernetes_stacks (
			id TEXT PRIMARY KEY,
			node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			namespace TEXT NOT NULL DEFAULT '',
			manifest TEXT NOT NULL,
			allow_cluster_scoped INTEGER NOT NULL DEFAULT 0,
			managed_refs TEXT NOT NULL DEFAULT '[]',
			status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','ready','error','deleting')),
			last_error TEXT NOT NULL DEFAULT '',
			generation INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			last_applied_at TEXT,
			UNIQUE(node_id, name)
		)`,
		`CREATE INDEX IF NOT EXISTS kubernetes_stacks_node ON kubernetes_stacks(node_id, created_at, id)`,
	} {
		if _, err := tx.q.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

const kubernetesStackCols = `id, node_id, name, namespace, manifest, allow_cluster_scoped, managed_refs, status, last_error, generation, created_at, updated_at, last_applied_at`

func scanKubernetesStack(s *Store, row scanner) (*KubernetesStack, error) {
	var stack KubernetesStack
	var sealedManifest, refs, created, updated string
	var lastApplied sql.NullString
	if err := row.Scan(&stack.ID, &stack.NodeID, &stack.Name, &stack.Namespace, &sealedManifest,
		&stack.AllowClusterScoped, &refs, &stack.Status, &stack.LastError, &stack.Generation, &created, &updated, &lastApplied); err != nil {
		return nil, notFound(err)
	}
	manifest, err := s.Unseal(sealedManifest)
	if err != nil {
		return nil, err
	}
	stack.Manifest = manifest
	if err := json.Unmarshal([]byte(refs), &stack.ManagedRefs); err != nil {
		return nil, err
	}
	if stack.ManagedRefs == nil {
		stack.ManagedRefs = []KubernetesStackObjectRef{}
	}
	stack.CreatedAt, stack.UpdatedAt = parseTS(created), parseTS(updated)
	if lastApplied.Valid {
		stack.LastAppliedAt = parseTS(lastApplied.String)
	}
	return &stack, nil
}

func (s *Store) CreateKubernetesStack(ctx context.Context, stack *KubernetesStack) error {
	if stack.ID == "" {
		stack.ID = NewID("k8s")
	}
	now := time.Now().UTC()
	stack.CreatedAt, stack.UpdatedAt, stack.Status = now, now, "pending"
	if stack.ManagedRefs == nil {
		stack.ManagedRefs = []KubernetesStackObjectRef{}
	}
	_, err := s.q.ExecContext(ctx, `INSERT INTO kubernetes_stacks
		(id, node_id, name, namespace, manifest, allow_cluster_scoped, managed_refs, status, generation, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`, stack.ID, stack.NodeID, stack.Name, stack.Namespace, s.Seal(stack.Manifest),
		stack.AllowClusterScoped, jsonStr(stack.ManagedRefs), stack.Status, 1, ts(now), ts(now))
	stack.Generation = 1
	return conflict(err)
}

func (s *Store) GetKubernetesStack(ctx context.Context, nodeID, id string) (*KubernetesStack, error) {
	return scanKubernetesStack(s, s.q.QueryRowContext(ctx, `SELECT `+kubernetesStackCols+` FROM kubernetes_stacks WHERE node_id=? AND id=?`, nodeID, id))
}

func (s *Store) ListKubernetesStacks(ctx context.Context, nodeID string) ([]*KubernetesStack, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT `+kubernetesStackCols+` FROM kubernetes_stacks WHERE node_id=? ORDER BY created_at, id`, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*KubernetesStack{}
	for rows.Next() {
		stack, err := scanKubernetesStack(s, rows)
		if err != nil {
			return nil, err
		}
		out = append(out, stack)
	}
	return out, rows.Err()
}

func (s *Store) UpdateKubernetesStack(ctx context.Context, stack *KubernetesStack) error {
	stack.UpdatedAt = time.Now().UTC()
	err := affected(s.q.ExecContext(ctx, `UPDATE kubernetes_stacks SET namespace=?, manifest=?, allow_cluster_scoped=?, managed_refs=?, status='pending', last_error='', generation=generation+1, updated_at=?
		WHERE node_id=? AND id=? AND status<>'deleting'`, stack.Namespace, s.Seal(stack.Manifest), stack.AllowClusterScoped, jsonStr(stack.ManagedRefs),
		ts(stack.UpdatedAt), stack.NodeID, stack.ID))
	if err == nil {
		stack.Generation++
	}
	return err
}

func (s *Store) MarkKubernetesStackDeleting(ctx context.Context, nodeID, id string) error {
	now := time.Now().UTC()
	return affected(s.q.ExecContext(ctx, `UPDATE kubernetes_stacks SET status='deleting', last_error='', generation=generation+1, updated_at=? WHERE node_id=? AND id=?`, ts(now), nodeID, id))
}

func (s *Store) SetKubernetesStackSyncState(ctx context.Context, nodeID, id string, generation int64, status, lastError string, refs []KubernetesStackObjectRef, applied bool) error {
	if refs == nil {
		refs = []KubernetesStackObjectRef{}
	}
	refsJSON, err := json.Marshal(refs)
	if err != nil {
		return err
	}
	now := ts(time.Now().UTC())
	if applied {
		return updateKubernetesStackState(ctx, s, `UPDATE kubernetes_stacks SET managed_refs=?, status=?, last_error=?, updated_at=?, last_applied_at=? WHERE node_id=? AND id=? AND generation=?`,
			string(refsJSON), status, lastError, now, now, nodeID, id, generation)
	}
	return updateKubernetesStackState(ctx, s, `UPDATE kubernetes_stacks SET managed_refs=?, status=?, last_error=?, updated_at=? WHERE node_id=? AND id=? AND generation=?`,
		string(refsJSON), status, lastError, now, nodeID, id, generation)
}

func updateKubernetesStackState(ctx context.Context, s *Store, query string, args ...any) error {
	result, err := s.q.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil || rows == 0 {
		return err
	}
	return nil
}

func (s *Store) DeleteKubernetesStack(ctx context.Context, nodeID, id string) error {
	return affected(s.q.ExecContext(ctx, `DELETE FROM kubernetes_stacks WHERE node_id=? AND id=?`, nodeID, id))
}

func (s *Store) CountKubernetesStacks(ctx context.Context, nodeID string) (int, error) {
	var count int
	err := s.q.QueryRowContext(ctx, `SELECT count(*) FROM kubernetes_stacks WHERE node_id=?`, nodeID).Scan(&count)
	return count, err
}
