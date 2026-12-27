package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/platform"
	"github.com/turin-dev/aven/internal/serverbackup"
	"github.com/turin-dev/aven/internal/store"
)

// 제어 평면(aven.db, 키, agent CA, aven.env)의 정기 원격 백업. 서버 owner만 세션으로 쓴다(owner.go와 같다).
// 복원은 서버를 멈추고 하는 `aven-server restore`다(docs/self-hosting.md).

func (s *Server) serverBackupRunner() *serverbackup.Runner {
	s.serverBackupsOnce.Do(func() {
		if s.serverBackups != nil || s.Store == nil || s.Deploy == nil || s.dataDir() == "" { // 테스트가 미리 넣은 것은 그대로 쓴다
			return
		}
		envFile := s.Deploy.Cfg.SelfEnvFile
		if envFile == "" {
			envFile = platform.DefaultEnvFile()
		}
		s.serverBackups = &serverbackup.Runner{
			Store: s.Store, DataDir: s.dataDir(), EnvFile: envFile, Version: s.Version, Log: s.Log,
			Storage: s.serverBackupStorage,
			Notify: func(kind, msg string) {
				if s.Notifier != nil {
					go s.Notifier.DispatchServer(kind, msg, s.instanceOwner)
				}
			},
		}
	})
	return s.serverBackups
}

// serverBackupStorage는 S3 목적지만 연다. 저장한 뒤 목적지가 local로 바뀌어도 이 서버의 디스크에 백업하지 않는다.
func (s *Server) serverBackupStorage(ctx context.Context, id string) (serverbackup.Storage, error) {
	d, err := s.Store.GetBackupDestination(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("backup destination %s: %w", id, err)
	}
	if d.Type != store.DestS3 {
		return nil, fmt.Errorf("backup destination %s is not an S3 storage", d.Name)
	}
	return s.Deploy.BackupStorageFor(ctx, id)
}

// ServerBackupLoop는 정기 서버 백업을 돌린다(ctx가 끝날 때까지).
func (s *Server) ServerBackupLoop(ctx context.Context) {
	if r := s.serverBackupRunner(); r != nil {
		r.Loop(ctx)
	}
}

func (s *Server) serverBackupsOr503(w http.ResponseWriter) *serverbackup.Runner {
	r := s.serverBackupRunner()
	if r == nil {
		writeErr(w, 503, "데이터 디렉터리를 알 수 없습니다")
	}
	return r
}

func (s *Server) serverBackupErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, serverbackup.ErrConfig):
		writeErr(w, 400, err.Error())
	case errors.Is(err, serverbackup.ErrBusy), errors.Is(err, serverbackup.ErrRunning), errors.Is(err, serverbackup.ErrNotDone):
		writeErr(w, 409, err.Error())
	default:
		s.storeErr(w, err)
	}
}

type serverBackupView struct {
	*store.ServerBackup
	// Object는 목적지 접두어를 포함한 버킷 전체 키다(복원 명령의 --object).
	Object string `json:"object"`
}

func (s *Server) getServerBackups(w http.ResponseWriter, r *http.Request) {
	rn := s.serverBackupsOr503(w)
	if rn == nil {
		return
	}
	cfg, st, runs, err := rn.Overview(r.Context())
	if err != nil {
		s.serverBackupErr(w, err)
		return
	}
	dests, err := s.Store.ListBackupDestinations(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	prefix := map[string]string{}
	for _, d := range dests {
		prefix[d.ID] = strings.Trim(d.Prefix, "/")
	}
	views := make([]serverBackupView, 0, len(runs))
	for _, b := range runs {
		views = append(views, serverBackupView{b, path.Join(prefix[b.DestinationID], b.ObjectKey)})
	}
	writeJSON(w, 200, map[string]any{"config": cfg, "status": st, "runs": views, "data_dir": s.dataDir()})
}

func (s *Server) putServerBackupConfig(w http.ResponseWriter, r *http.Request) {
	rn := s.serverBackupsOr503(w)
	if rn == nil {
		return
	}
	var in serverbackup.Input
	if !decode(w, r, &in) {
		return
	}
	v, err := rn.SaveConfig(r.Context(), in)
	if err != nil {
		s.serverBackupErr(w, err)
		return
	}
	msg := fmt.Sprintf("정기 서버 백업을 %s으로 저장했습니다(일정 %s, 보관 %d개, 저장소 %s, 복구 방식 %s)", yesNo(v.Enabled), v.Cron, v.Retention, v.DestinationID, v.KeyMode)
	if in.Passphrase != "" {
		msg += ". 복구 암호를 바꿨습니다"
	}
	s.audit(r, "owner.server_backup_config", "instance", msg)
	writeJSON(w, 200, v)
}

func (s *Server) startServerBackup(w http.ResponseWriter, r *http.Request) {
	rn := s.serverBackupsOr503(w)
	if rn == nil {
		return
	}
	b, err := rn.Start(r.Context(), "manual")
	if err != nil {
		s.serverBackupErr(w, err)
		return
	}
	s.audit(r, "owner.server_backup_started", b.ID, "서버 백업을 시작했습니다")
	writeJSON(w, 202, b)
}

func (s *Server) serverBackupByID(w http.ResponseWriter, r *http.Request) (*serverbackup.Runner, *store.ServerBackup) {
	rn := s.serverBackupsOr503(w)
	if rn == nil {
		return nil, nil
	}
	b, err := s.Store.GetServerBackup(r.Context(), r.PathValue("id"))
	if err != nil {
		s.storeErr(w, err)
		return nil, nil
	}
	return rn, b
}

// downloadServerBackup은 저장소의 암호화된 파일을 그대로 넘긴다.
func (s *Server) downloadServerBackup(w http.ResponseWriter, r *http.Request) {
	rn, b := s.serverBackupByID(w, r)
	if b == nil {
		return
	}
	rc, err := rn.Open(r.Context(), b)
	if errors.Is(err, serverbackup.ErrNotDone) {
		writeErr(w, 409, err.Error())
		return
	}
	if err != nil {
		writeErr(w, 502, "저장소에서 백업을 읽을 수 없습니다: "+err.Error())
		return
	}
	defer rc.Close()
	s.audit(r, "owner.server_backup_downloaded", b.ID, "서버 백업을 내려받았습니다")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+path.Base(b.ObjectKey)+`"`)
	w.Header().Set("Content-Length", fmt.Sprint(b.SizeBytes))
	w.Header().Set("Cache-Control", "no-store")
	if _, err := io.Copy(w, rc); err != nil {
		s.Log.Warn("download server backup", "id", b.ID, "err", err)
	}
}

func (s *Server) deleteServerBackup(w http.ResponseWriter, r *http.Request) {
	rn, b := s.serverBackupByID(w, r)
	if b == nil {
		return
	}
	if err := rn.Delete(r.Context(), b); err != nil {
		if errors.Is(err, serverbackup.ErrRunning) {
			writeErr(w, 409, err.Error())
			return
		}
		writeErr(w, 502, "저장소에서 백업을 지울 수 없습니다: "+err.Error())
		return
	}
	s.audit(r, "owner.server_backup_deleted", b.ID, "서버 백업을 지웠습니다: "+b.ObjectKey)
	w.WriteHeader(204)
}

// serverBackupsAllowDelete는 서버 백업이 쓰는 저장소를 지우지 못하게 한다(지우면 백업이 멈추고 기존 백업도 찾을 수 없다).
func (s *Server) serverBackupsAllowDelete(w http.ResponseWriter, r *http.Request, destID string) bool {
	n, err := s.Store.CountServerBackupsOnDestination(r.Context(), destID)
	if err != nil {
		s.storeErr(w, err)
		return false
	}
	if n > 0 {
		writeErr(w, 409, fmt.Sprintf("%d Aven server backups are stored on this destination; the server owner has to delete them first", n))
		return false
	}
	if rn := s.serverBackupRunner(); rn != nil {
		used, err := rn.UsesDestination(r.Context(), destID)
		if err != nil {
			s.storeErr(w, err)
			return false
		}
		if used {
			writeErr(w, 409, "the scheduled Aven server backup uses this destination")
			return false
		}
	}
	return true
}

var _ serverbackup.Storage = deploy.BackupStorage(nil)
