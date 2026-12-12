package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/turin-dev/aven/internal/platform"
)

// 자동 업데이트: aven-agent 바이너리는 aven-server 이미지 안에 함께 들어 있고 /downloads/aven-agent-v2-linux-<arch>로 나간다.
// 메인 서버가 새 버전으로 배포되면 서버가 재시작되면서 모든 agent 연결이 끊긴다. agent는 다시 연결하기 전에
// 서버의 .sha256과 지금 실행 중인 바이너리를 비교하고, 다르면 새 바이너리를 받아 확인한 뒤 자기 파일을 바꾸고 종료한다.
// systemd(Restart=always)가 새 바이너리로 다시 띄운다. 끊긴 상태에서만 바꾸므로 진행 중인 작업을 끊지 않는다.
//
// 다시 연결하기 전에 하는 일이므로 시간을 짧게 잡는다: 체크섬은 15초, 바이너리는 3분 안에 받지 못하면 지금 바이너리로
// 연결하고 다음 재연결 때 다시 시도한다.
//
// 롤백: 바꾸기 전에 지금 바이너리를 <exe>.prev로 남기고 <exe>.update-pending 표시를 쓴다. 새 바이너리가 서버에 연결되면
// 둘 다 지운다. 연결하지 못하고 updateConfirmTimeout이 지나면 새 바이너리는 오류로 끝난다. 시작하자마자 죽는 바이너리는
// 이 확인조차 못 하므로, install-agent.sh의 unit이 ExecStartPre에서(새 바이너리와 무관하게) 시작 횟수를 세고
// 세 번을 넘으면 .prev를 되돌려 놓는다.
//
// AVEN_AGENT_AUTO_UPDATE=off로 끈다. systemd 밖(INVOCATION_ID 없음, 예: 컨테이너나 수동 실행)에서는 다시 띄워 줄
// 감독자가 없으므로 바꾸지 않고 새 버전이 있다고만 남긴다.

const maxAgentBinaryBytes = 256 << 20

const (
	checksumTimeout      = 15 * time.Second
	downloadTimeout      = 3 * time.Minute
	updateConfirmTimeout = 5 * time.Minute
)

// exitRestartForUpdate는 바이너리를 바꾼 뒤의 종료 코드다. 0이 아니어야 Restart=on-failure 유닛도 다시 띄운다.
const exitRestartForUpdate = 75

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

type selfUpdater struct {
	client  *http.Client
	server  string
	exe     string // 실행 중인 바이너리(심볼릭 링크를 따라간 실제 경로)
	running string // 시작할 때 잰 실행 중인 바이너리의 sha256
	enabled bool   // 파일을 바꾸고 재시작까지 할 수 있는가
	warned  string // 바꿀 수 없을 때 이미 알린 서버 sha256(같은 경고를 재연결마다 반복하지 않게)
	noAgent bool   // 서버가 이 아키텍처의 agent 바이너리를 내주지 않는다고 이미 알렸다
}

// errNotServed는 서버가 그 파일을 내주지 않는다(404)는 뜻이다: 자동 업데이트 전의 서버이거나 AVEN_AGENT_BIN_DIR에 바이너리가 없다.
var errNotServed = errors.New("not served")

func newSelfUpdater(client *http.Client, server string, log *slog.Logger) *selfUpdater {
	if strings.EqualFold(strings.TrimSpace(platform.Env("AGENT_AUTO_UPDATE")), "off") {
		log.Info("agent auto-update is off (AVEN_AGENT_AUTO_UPDATE=off)")
		return nil
	}
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		return nil
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		log.Warn("agent auto-update disabled: cannot find the running binary", "err", err)
		return nil
	}
	sum, err := fileSum(exe)
	if err != nil {
		log.Warn("agent auto-update disabled: cannot hash the running binary", "err", err)
		return nil
	}
	return &selfUpdater{client: client, server: strings.TrimRight(server, "/"), exe: exe, running: sum,
		enabled: os.Getenv("INVOCATION_ID") != ""}
}

func fileSum(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// check는 서버의 agent 바이너리가 실행 중인 것과 다르면 바꾼다. 바꿨으면(재시작해야 하면) true다.
// 실패는 연결을 막지 않는다: 호출한 쪽은 오류를 기록하고 그대로 연결한다.
func (u *selfUpdater) check(ctx context.Context, log *slog.Logger) (bool, error) {
	if u == nil || u.pendingConfirm() {
		// A trial boot must connect or roll back before another update can replace its backup.
		return false, nil
	}
	url := u.server + "/downloads/aven-agent-v2-linux-" + runtime.GOARCH
	pctx, pcancel := context.WithTimeout(ctx, checksumTimeout)
	b, err := u.get(pctx, url+".sha256", 4096)
	pcancel()
	if errors.Is(err, errNotServed) {
		// 재연결마다 같은 경고를 남기지 않는다. 서버가 나중에 바이너리를 내주면 다시 업데이트한다.
		if !u.noAgent {
			u.noAgent = true
			log.Info("the server does not serve an aven-agent binary for this architecture; auto-update waits until it does", "url", url)
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	u.noAgent = false
	want, _, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	if !sha256Re.MatchString(want) {
		return false, errors.New("server returned an invalid agent checksum")
	}
	if want == u.running {
		return false, nil
	}
	if !u.enabled {
		if u.warned != want {
			u.warned = want
			log.Warn("a newer aven-agent is available but this agent is not run by systemd; re-run install-agent.sh to update", "server_sha256", want[:12])
		}
		return false, nil
	}
	// The unit records the failed artifact before restoring the previous executable.
	rejected, err := os.ReadFile(u.exe + ".update-rejected")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("read rejected agent update: %w", err)
	}
	if strings.TrimSpace(string(rejected)) == want {
		if u.warned != want {
			u.warned = want
			log.Warn("skipping the rolled-back aven-agent binary", "server_sha256", want[:12])
		}
		return false, nil
	}
	// 이미 디스크에 새 바이너리가 있으면(예: 지난번에 바꾸고 재시작하지 못했다) 받지 않고 재시작만 한다.
	if disk, err := fileSum(u.exe); err == nil && disk == want {
		return true, nil
	}
	log.Info("downloading the server's aven-agent", "sha256", want[:12])
	tmp, err := os.CreateTemp(filepath.Dir(u.exe), ".aven-agent-update-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name()) // rename에 성공하면 이미 없다
	defer tmp.Close()
	dctx, dcancel := context.WithTimeout(ctx, downloadTimeout)
	err = u.download(dctx, url, tmp)
	dcancel()
	if err != nil {
		return false, err
	}
	if err := tmp.Sync(); err != nil {
		return false, err
	}
	got, err := fileSum(tmp.Name())
	if err != nil {
		return false, err
	}
	if got != want {
		return false, fmt.Errorf("checksum mismatch for the downloaded agent (want %s, got %s)", want[:12], got[:12])
	}
	if err := tmp.Chmod(0o755); err != nil {
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	// 되돌릴 수 있게 지금 바이너리를 남긴다(같은 디렉터리라 hard link면 복사가 필요 없다).
	prev, pending := u.exe+".prev", u.exe+".update-pending"
	os.Remove(prev)
	if err := os.Link(u.exe, prev); err != nil {
		return false, fmt.Errorf("keep the current agent for rollback: %w", err)
	}
	if err := os.WriteFile(pending, []byte("0\n"+want+"\n"), 0o600); err != nil {
		os.Remove(prev)
		return false, err
	}
	if err := os.Rename(tmp.Name(), u.exe); err != nil {
		os.Remove(pending)
		os.Remove(prev)
		return false, err
	}
	return true, nil
}

// pendingConfirm은 이 바이너리가 방금 업데이트로 들어와 아직 서버에 연결하지 못했는지다.
func (u *selfUpdater) pendingConfirm() bool {
	if u == nil {
		return false
	}
	_, err := os.Stat(u.exe + ".update-pending")
	return err == nil
}

// watchConfirm은 업데이트로 들어온 바이너리가 timeout 안에 서버에 연결하지 못하면 fail을 부른다(main은 종료한다).
// 그러면 systemd가 다시 띄우고, unit의 ExecStartPre가 시작 횟수를 세다가 이전 바이너리를 되돌린다.
func (u *selfUpdater) watchConfirm(ctx context.Context, timeout time.Duration, fail func()) {
	if !u.pendingConfirm() {
		return
	}
	go func() {
		select {
		case <-ctx.Done():
		case <-time.After(timeout):
			if u.pendingConfirm() {
				fail()
			}
		}
	}()
}

// confirm은 서버에 연결된 뒤 부른다: 업데이트가 성공했으니 롤백용 파일을 지운다.
func (u *selfUpdater) confirm(log *slog.Logger) {
	if !u.pendingConfirm() {
		return
	}
	os.Remove(u.exe + ".update-pending")
	os.Remove(u.exe + ".prev")
	log.Info("aven-agent update confirmed: connected with the new binary", "version", version)
}

func (u *selfUpdater) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	resp, err := u.do(ctx, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func (u *selfUpdater) download(ctx context.Context, url string, w io.Writer) error {
	resp, err := u.do(ctx, url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	n, err := io.Copy(w, io.LimitReader(resp.Body, maxAgentBinaryBytes+1))
	if err == nil && n > maxAgentBinaryBytes {
		err = errors.New("agent binary is too large")
	}
	return err
}

func (u *selfUpdater) do(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("GET %s: %w", url, errNotServed)
		}
		return nil, fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	return resp, nil
}
