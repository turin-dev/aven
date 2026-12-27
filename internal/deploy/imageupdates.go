package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/turin-dev/aven/internal/catalog"
	"github.com/turin-dev/aven/internal/ha"
	"github.com/turin-dev/aven/internal/imageupdate"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/store"
)

const (
	ImageUpdateInterval = 5 * time.Minute
	ImageUpdateCache    = 30 * time.Minute
)

var (
	ErrImageUpdateChanged  = errors.New("image source changed since this update was detected")
	ErrImageUpdateBusy     = errors.New("image update is already being applied")
	ErrImageUpdateNotImage = errors.New("image auto updates are available for image and database services only")
	ErrImageUpdateHA       = errors.New("members of a high availability cluster cannot use image auto updates; update them one at a time")
)

// registryClient는 테스트에서 가짜 레지스트리로 바꿀 수 있다.
var newRegistryClient = func(auth *imageupdate.Auth) *imageupdate.Client { return imageupdate.NewClient(auth) }

// ImageUpdatable은 이미지 업데이트를 확인할 수 있는 서비스인지다. 버킷 이미지는 버전마다 태그가 고정이라 뺀다.
func ImageUpdatable(svc *store.Service) bool {
	return svc.SourceType == "image" || (svc.SourceType == "database" && svc.DatabaseKind != nil && *svc.DatabaseKind != catalog.BucketKind)
}

// CheckImageUpdatePolicy는 켜진 자동 업데이트 정책을 이 서비스에 쓸 수 있는지 검사한다.
// 데이터베이스는 데이터 파일이 호환되는 범위에서만 바뀌어야 한다. 그래서 patch만 받고, 태그가 그 범위를 고정해야 한다:
// postgres는 major(17-alpine), 나머지는 major.minor(8.4). latest처럼 움직이는 태그는 major가 바뀔 수 있다.
func CheckImageUpdatePolicy(svc *store.Service, image, policy string) error {
	if !imageupdate.Enabled(policy) {
		return nil
	}
	if !ImageUpdatable(svc) {
		return ErrImageUpdateNotImage
	}
	if svc.SourceType != "database" {
		return nil
	}
	if policy != "patch" {
		return errors.New("databases support the patch policy only")
	}
	v, err := ha.ImageVersion(image)
	if err != nil {
		return errors.New("image auto updates for a database need a version tag such as postgres:17-alpine or mysql:8.4")
	}
	if *svc.DatabaseKind != "postgres" && v.Minor < 0 {
		return errors.New("image auto updates for this database need a major.minor tag such as mysql:8.4")
	}
	return nil
}

// imageUpdateAllowed는 지금 이 인스턴스의 이미지를 업데이트해도 되는지다. HA 구성원은 서로 엇갈려 재시작하면 안 된다.
func (m *Manager) imageUpdateAllowed(ctx context.Context, t *Target) error {
	if !ImageUpdatable(t.Service) {
		return ErrImageUpdateNotImage
	}
	if t.Service.SourceType != "database" {
		return nil
	}
	_, err := m.Store.GetHAClusterForService(ctx, t.Service.ID, t.Env.ID)
	if err == nil {
		return ErrImageUpdateHA
	}
	if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return nil
}

// ImageUpdateLoop checks registries and applies discovered updates during their
// configured UTC windows. The registry cache limits checks to once per 30 minutes.
func (m *Manager) ImageUpdateLoop(ctx context.Context) {
	ticker := time.NewTicker(ImageUpdateInterval)
	defer ticker.Stop()
	for {
		m.imageUpdateTick(ctx, time.Now().UTC())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Manager) imageUpdateTick(ctx context.Context, now time.Time) {
	instances, err := m.Store.ListInstances(ctx)
	if err != nil {
		m.warn("image update list instances", "err", err)
		return
	}
	for _, in := range instances {
		if ctx.Err() != nil {
			return
		}
		if in.CurrentDeploymentID == nil || in.Image == nil || *in.Image == "" || !imageupdate.Enabled(in.ImageUpdatePolicy) {
			continue
		}
		state, err := m.Store.GetImageUpdateState(ctx, in.ID)
		if err != nil || (state.LastCheckedAt != nil && now.Sub(*state.LastCheckedAt) < ImageUpdateCache) {
			continue
		}
		if _, err := m.CheckImageUpdate(ctx, in, now); err != nil && !errors.Is(err, ErrImageUpdateNotImage) && !errors.Is(err, ErrImageUpdateHA) {
			m.warn("image update registry check", "instance", in.ID, "image", *in.Image, "err", err)
		}
	}

	available, err := m.Store.ListAvailableImageUpdates(ctx)
	if err != nil {
		m.warn("image update list available", "err", err)
		return
	}
	for _, update := range available {
		in, err := m.Store.GetInstance(ctx, update.InstanceID)
		if err != nil {
			continue
		}
		// 감지한 뒤 사용자가 이미지를 바꿨으면 그 항목은 더 이상 의미가 없다.
		if in.Image == nil || *in.Image != update.CurrentImage {
			_ = m.Store.SupersedeImageUpdate(ctx, update.ID)
			continue
		}
		if !imageupdate.Enabled(in.ImageUpdatePolicy) || in.Status != store.InstOnline ||
			!imageupdate.InWindow(in.ImageUpdateWindow, in.ImageUpdateDays, in.ImageUpdateStartHour, in.ImageUpdateEndHour, now) {
			continue
		}
		if _, err := m.ApplyImageUpdate(ctx, in, update, true); err != nil {
			m.warn("automatic image update", "instance", in.ID, "err", err)
		}
	}
}

// CheckImageUpdate asks the registry for a newer version of the instance's image and
// records it as an available update. It returns nil when the image is up to date.
func (m *Manager) CheckImageUpdate(ctx context.Context, in *store.Instance, now time.Time) (*store.ImageUpdate, error) {
	t, err := m.Load(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if in.Image == nil || *in.Image == "" {
		return nil, ErrImageUpdateNotImage
	}
	if err := m.imageUpdateAllowed(ctx, t); err != nil {
		return nil, err
	}
	policy := in.ImageUpdatePolicy
	if t.Service.SourceType == "database" {
		policy = "patch" // 정책을 켜지 않고 확인만 할 때도 같은 범위에서 찾는다
		if err := CheckImageUpdatePolicy(t.Service, *in.Image, policy); err != nil {
			return nil, err
		}
	}
	image := *in.Image
	state, err := m.Store.GetImageUpdateState(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if state.LastDigest == "" {
		state.LastDigest = m.runningDigest(ctx, in)
	}
	var creds *imageupdate.Auth
	if a := m.registryAuth(ctx, t.Project.ID, image, nil); a != nil {
		creds = &imageupdate.Auth{Username: a.Username, Password: a.Password}
	}
	discovery, err := newRegistryClient(creds).Discover(ctx, image, policy, state.LastDigest)
	checked := now
	state.LastCheckedAt = &checked
	if err != nil {
		_ = m.Store.SetImageUpdateState(ctx, state)
		return nil, err
	}
	// mutable 태그의 첫 확인이면 기준 digest를 남긴다. 이후에는 배포가 끝날 때 실제 digest로 바뀐다.
	if state.LastDigest == "" {
		state.LastDigest = discovery.CurrentDigest
	}
	if err := m.Store.SetImageUpdateState(ctx, state); err != nil {
		return nil, err
	}
	if discovery.Candidate == nil {
		return nil, nil
	}
	return m.Store.SaveAvailableImageUpdate(ctx, &store.ImageUpdate{InstanceID: in.ID, CurrentImage: image,
		TargetImage: discovery.Candidate.Image, Digest: discovery.Candidate.Digest, DigestImage: discovery.Candidate.DigestImage})
}

// runningDigest는 현재 배포가 실제로 쓰는 이미지의 manifest digest다(모르면 "").
func (m *Manager) runningDigest(ctx context.Context, in *store.Instance) string {
	if in.CurrentDeploymentID == nil {
		return ""
	}
	d, err := m.Store.GetDeployment(ctx, *in.CurrentDeploymentID)
	if err != nil || d.Image == nil || d.BuilderUsed == nil || *d.BuilderUsed != "image" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	digest, err := m.driverFor(d).ImageDigest(ctx, *d.Image)
	if err != nil {
		return ""
	}
	return digest
}

// recordDeployedDigest는 일반 배포(수동 redeploy 등)가 live가 됐을 때 실제 digest를 기준으로 남기고,
// 그 digest를 가리키던 업데이트 항목은 이미 반영된 것으로 정리한다.
func (m *Manager) recordDeployedDigest(ctx context.Context, d *store.Deployment, now time.Time) {
	if d.BuilderUsed == nil || *d.BuilderUsed != "image" || d.Image == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	digest, err := m.driverFor(d).ImageDigest(ctx, *d.Image)
	if err != nil || digest == "" {
		return
	}
	_ = m.Store.SetImageUpdateState(ctx, &store.ImageUpdateState{InstanceID: d.InstanceID, LastDigest: digest, LastCheckedAt: &now})
	_ = m.Store.SupersedeImageUpdatesWithDigest(ctx, d.InstanceID, digest)
}

// LockImageUpdates는 이미지 업데이트의 시작을 막고 푸는 함수를 돌려준다. HA로 전환하는 쪽이 진행 중인 업데이트를 확인하고
// 클러스터를 저장할 때까지 잡는다.
func (m *Manager) LockImageUpdates() func() {
	m.imageUpdMu.Lock()
	return m.imageUpdMu.Unlock
}

// updateDatabaseImage는 데이터베이스를 멈추고 볼륨을 백업한 뒤 새 이미지를 배포한다. 도는 DB의 데이터 파일을 복사하면
// 복원할 수 있다는 보장이 없으므로 백업이 끝날 때까지 DB는 멈춰 있다. 배포하지 못하면 이전 컨테이너를 다시 띄운다.
func (m *Manager) updateDatabaseImage(ctx context.Context, t *Target, update *store.ImageUpdate, automatic bool) {
	where := fmt.Sprintf("%s (%s)", t.Service.Name, t.Env.Name)
	fail := func(status string, err error) {
		_ = m.Store.ResetImageUpdate(ctx, update.ID, status, err.Error())
		if status == "failed" {
			m.emit(ctx, t, "image.update_failed", fmt.Sprintf("%s: 이미지 업데이트를 적용하지 않았습니다: %v", where, err))
		}
	}
	in, err := m.Store.GetInstance(ctx, t.Instance.ID)
	if err != nil {
		fail("available", err)
		return
	}
	resume, err := m.holdDatabase(ctx, in)
	if err != nil {
		fail("failed", err)
		return
	}
	if err := m.backupBeforeImageUpdate(ctx, in, update); err != nil {
		resume(true)
		fail("failed", fmt.Errorf("volume backup failed: %w", err))
		return
	}
	// 백업하는 동안 바뀐 것을 다시 본다.
	cur, err := m.databaseUpdateCurrent(ctx, t, in, automatic)
	if err != nil {
		resume(true)
		fail("available", err)
		return
	}
	d, err := m.enqueueImageUpdate(ctx, cur, update)
	if err != nil {
		resume(true)
		m.warn("database image update", "instance", in.ID, "err", err)
		return
	}
	// 배포가 이전 컨테이너를 이어받는다(실패하면 배포가 다시 띄운다). 승인이나 정지 시간을 기다리게 됐으면 그동안 DB를 멈춰 두지 않는다.
	resume(d.Status == store.DepWaiting)
}

// holdDatabase는 인스턴스의 컨테이너를 멈추고 reconcile이 다시 띄우지 못하게 한다. 돌려준 함수가 그 상태를 풀고,
// start가 true면 (그사이 서비스가 중지되거나 다른 배포로 바뀌지 않았을 때만) 컨테이너를 다시 띄운다.
func (m *Manager) holdDatabase(ctx context.Context, in *store.Instance) (func(start bool), error) {
	if in.Status == store.InstDeploying {
		return nil, errors.New("a deployment is in progress")
	}
	if in.CurrentDeploymentID == nil || in.Status == store.InstOffline {
		return func(bool) {}, nil // 도는 컨테이너가 없다
	}
	d, err := m.Store.GetDeployment(ctx, *in.CurrentDeploymentID)
	if err != nil {
		return nil, err
	}
	if !m.nodeOnline(d.NodeID) {
		return nil, fmt.Errorf("node %s is offline", nodeKey(d.NodeID))
	}
	drv := m.driverFor(d)
	names := d.AllContainers()
	m.mu.Lock()
	m.paused[in.ID] = true
	for _, c := range names {
		m.drain[c] = true
	}
	m.mu.Unlock()
	release := func(start bool) {
		if start {
			fresh, err := m.Store.GetInstance(ctx, in.ID)
			if err == nil && fresh.Status == in.Status && fresh.CurrentDeploymentID != nil && *fresh.CurrentDeploymentID == d.ID {
				for _, c := range names {
					if err := drv.Start(ctx, c); err != nil {
						m.warn("restart database after image update", "container", c, "err", err)
					}
				}
			}
		}
		m.mu.Lock()
		delete(m.paused, in.ID)
		for _, c := range names {
			delete(m.drain, c)
		}
		m.mu.Unlock()
	}
	for _, c := range names {
		if err := drv.Stop(ctx, c, d.Spec.DrainGrace(30)); err != nil && !errors.Is(err, node.ErrNoContainer) {
			release(true)
			return nil, fmt.Errorf("stop %s before the backup: %w", c, err)
		}
	}
	return release, nil
}

// databaseUpdateCurrent는 백업한 뒤에도 이 업데이트를 적용해도 되는지 다시 확인하고 최신 인스턴스를 돌려준다.
func (m *Manager) databaseUpdateCurrent(ctx context.Context, t *Target, before *store.Instance, automatic bool) (*store.Instance, error) {
	cur, err := m.Store.GetInstance(ctx, before.ID)
	if err != nil {
		return nil, err
	}
	same := (cur.CurrentDeploymentID == nil) == (before.CurrentDeploymentID == nil) &&
		(cur.CurrentDeploymentID == nil || *cur.CurrentDeploymentID == *before.CurrentDeploymentID)
	if !same || cur.Status != before.Status {
		return nil, errors.New("the service changed during the backup")
	}
	if err := m.imageUpdateAllowed(ctx, t); err != nil {
		return nil, err
	}
	if automatic && (!imageupdate.Enabled(cur.ImageUpdatePolicy) ||
		!imageupdate.InWindow(cur.ImageUpdateWindow, cur.ImageUpdateDays, cur.ImageUpdateStartHour, cur.ImageUpdateEndHour, time.Now().UTC())) {
		return nil, errors.New("outside the configured image update window")
	}
	return cur, nil
}

// ApplyImageUpdate queues the selected update. Manual requests bypass the
// maintenance window; automatic requests are checked against the saved UTC window.
// It returns no deployment when a backup has to finish first (automatic updates and databases).

func (m *Manager) ApplyImageUpdate(ctx context.Context, in *store.Instance, update *store.ImageUpdate, automatic bool) (*store.Deployment, error) {
	if in == nil || update == nil || in.ID != update.InstanceID || in.Image == nil || *in.Image != update.CurrentImage {
		return nil, ErrImageUpdateChanged
	}
	t, err := m.Load(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if automatic {
		now := time.Now().UTC()
		if !imageupdate.Enabled(in.ImageUpdatePolicy) || !imageupdate.InWindow(in.ImageUpdateWindow, in.ImageUpdateDays, in.ImageUpdateStartHour, in.ImageUpdateEndHour, now) {
			return nil, errors.New("outside the configured image update window")
		}
	}
	// HA 전환은 같은 잠금 안에서 진행 중인 업데이트가 있는지 본다. 그래서 확인과 claim 사이에 클러스터가 생기지 않는다.
	unlock := m.LockImageUpdates()
	err = m.imageUpdateAllowed(ctx, t)
	claimed := false
	if err == nil {
		claimed, err = m.Store.ClaimImageUpdate(ctx, update.ID, automatic)
	}
	unlock()
	if err != nil {
		return nil, err
	}
	if !claimed {
		return nil, ErrImageUpdateBusy
	}
	if t.Service.SourceType == "database" {
		// 수동 업데이트도 DB를 멈추고 백업한 뒤에 배포하므로 뒤에서 돈다(배포는 나중에 생긴다).
		go m.updateDatabaseImage(context.WithoutCancel(ctx), t, update, automatic)
		return nil, nil
	}
	if automatic {
		// 백업은 오래 걸릴 수 있으니 스케줄러를 막지 않는다. 백업이 실패하면 배포하지 않는다.
		go func() {
			ctx := context.WithoutCancel(ctx)
			if err := m.backupBeforeImageUpdate(ctx, in, update); err != nil {
				_ = m.Store.ResetImageUpdate(ctx, update.ID, "failed", "volume backup failed: "+err.Error())
				m.emit(ctx, t, "image.update_failed", fmt.Sprintf("%s (%s): 볼륨 백업 실패로 이미지 업데이트를 건너뜁니다: %v", t.Service.Name, t.Env.Name, err))
				return
			}
			if _, err := m.enqueueImageUpdate(ctx, in, update); err != nil {
				m.warn("automatic image update", "instance", in.ID, "err", err)
			}
		}()
		return nil, nil
	}
	return m.enqueueImageUpdate(ctx, in, update)
}

func (m *Manager) enqueueImageUpdate(ctx context.Context, in *store.Instance, update *store.ImageUpdate) (*store.Deployment, error) {
	cur, err := m.Store.GetInstance(ctx, in.ID)
	if err != nil {
		_ = m.Store.ResetImageUpdate(ctx, update.ID, "available", err.Error())
		return nil, err
	}
	if cur.Image == nil || *cur.Image != update.CurrentImage {
		_ = m.Store.ResetImageUpdate(ctx, update.ID, "superseded", ErrImageUpdateChanged.Error())
		return nil, ErrImageUpdateChanged
	}
	previous := *cur.Image
	cur.Image = &update.TargetImage
	if err := m.Store.UpdateInstanceConfig(ctx, cur); err != nil {
		_ = m.Store.ResetImageUpdate(ctx, update.ID, "available", err.Error())
		return nil, err
	}
	digestImage := update.DigestImage
	if digestImage == "" {
		digestImage = update.TargetImage
	}
	builder := "image"
	d, err := m.Enqueue(ctx, cur, EnqueueOpts{Trigger: "image_update", ImageUpdateID: update.ID,
		Image: &digestImage, Spec: &cur.Spec, ReqSpec: &cur.Spec, BuilderUsed: &builder})
	if err != nil {
		_ = m.Store.RestoreImageIf(context.WithoutCancel(ctx), cur.ID, update.TargetImage, previous)
		_ = m.Store.ResetImageUpdate(context.WithoutCancel(ctx), update.ID, "failed", err.Error())
		return nil, err
	}
	return d, nil
}

// backupBeforeImageUpdate는 인스턴스에 붙은 볼륨을 차례로 백업하고 끝날 때까지 기다린다.
func (m *Manager) backupBeforeImageUpdate(ctx context.Context, in *store.Instance, update *store.ImageUpdate) error {
	vols, err := m.Store.ListVolumesByInstance(ctx, in.ID)
	if err != nil {
		return err
	}
	for _, v := range vols {
		if _, err := m.volumeDriver(ctx, v); err != nil {
			return err
		}
		dir := filepath.Join(m.backupDir(), v.ID)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return err
		}
		b := &store.Backup{VolumeID: v.ID, Status: "running"}
		if err := m.Store.CreateBackup(ctx, b); err != nil {
			return err
		}
		b.Path = m.backupPath(v, b)
		m.Store.UpdateBackup(ctx, b)
		if err := m.writeBackup(ctx, v, b); err != nil {
			msg := err.Error()
			b.Status, b.Error = "failed", &msg
			m.removeBackupData(ctx, v, b)
			m.Store.UpdateBackup(ctx, b)
			m.emitVolume(ctx, v, "volume.backup.failed", fmt.Sprintf("볼륨 %s 백업 실패 (이미지 자동 업데이트 %s): %v", v.Name, update.TargetImage, err))
			return fmt.Errorf("volume %s: %w", v.Name, err)
		}
		b.Status = "done"
		m.Store.UpdateBackup(ctx, b)
		m.emitVolume(ctx, v, "backup.done", fmt.Sprintf("볼륨 %s 백업 완료 (이미지 자동 업데이트 %s, %s)", v.Name, update.TargetImage, HumanBytes(b.SizeBytes)))
		m.pruneBackups(ctx, v)
	}
	return nil
}

// finishImageUpdate는 배포가 끝날 때 불린다. 이미지 업데이트 배포면 기록을 마치고 알림을 보내며,
// 실패하면 (그 사이 사용자가 바꾸지 않았다면) 설정한 이미지를 이전 값으로 되돌린다.
func (m *Manager) finishImageUpdate(ctx context.Context, d *store.Deployment, s store.DeployStatus, errMsg string, now time.Time) {
	ctx = context.WithoutCancel(ctx)
	update, err := m.Store.CompleteImageUpdate(ctx, d.ID, imageUpdateStatus(s), errMsg)
	if err != nil {
		return
	}
	if update == nil {
		if s == store.DepLive {
			m.recordDeployedDigest(ctx, d, now)
		}
		return
	}
	t, err := m.Load(ctx, update.InstanceID)
	if s == store.DepLive {
		if err == nil {
			kind := "수동"
			if update.Automatic {
				kind = "자동"
			}
			m.emit(ctx, t, "image.updated", fmt.Sprintf("%s (%s): 이미지를 %s에서 %s로 업데이트했습니다 (%s)",
				t.Service.Name, t.Env.Name, update.CurrentImage, update.TargetImage, kind))
		}
		return
	}
	if update.CurrentImage != update.TargetImage {
		_ = m.Store.RestoreImageIf(ctx, update.InstanceID, update.TargetImage, update.CurrentImage)
	}
	if err == nil && update.Status == "failed" {
		m.emit(ctx, t, "image.update_failed", fmt.Sprintf("%s (%s): 이미지 %s 업데이트에 실패했습니다", t.Service.Name, t.Env.Name, update.TargetImage))
	}
}

func imageUpdateStatus(s store.DeployStatus) string {
	switch s {
	case store.DepLive:
		return "applied"
	case store.DepFailed, store.DepCrashed:
		return "failed"
	default:
		return "superseded"
	}
}

func (m *Manager) warn(msg string, args ...any) {
	if m.Log != nil {
		m.log().Warn(msg, args...)
	}
}
