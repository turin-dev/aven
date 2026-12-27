package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/turin-dev/aven/internal/agent"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/proxy"
)

// startWake는 이 노드의 aven-proxy와 같이 쓰는 볼륨의 unix socket에서 wake 요청을 받는다.
// 잠든 서비스의 라우트가 이 socket을 가리키며, 외부에는 열리지 않는다. 실패해도 agent는 계속 돈다(잠든 서비스만 못 깨운다).
func startWake(ctx context.Context, h *agent.Handler, docker *node.Docker, log *slog.Logger) {
	mp, err := docker.VolumeMountpoint(ctx, proxy.WakeVolume)
	if err != nil {
		log.Warn("wake handler disabled (sleeping services cannot wake on this node)", "err", err)
		return
	}
	sock := filepath.Join(mp, "wake.sock")
	os.Remove(sock)
	l, err := net.Listen("unix", sock)
	if err != nil {
		log.Warn("wake handler disabled", "err", err)
		return
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		l.Close()
		log.Warn("wake handler disabled", "err", err)
		return
	}
	srv := &http.Server{Handler: h.WakeHandler(), ReadHeaderTimeout: 10 * time.Second}
	h.AppLoginReady.Store(true) // 도메인의 aven 로그인 확인도 이 socket으로 받는다
	go srv.Serve(l)
	go func() { <-ctx.Done(); srv.Close() }()
	log.Info("wake handler listening", "socket", sock)
}

// startKubernetesWake serves the wake requests that the cluster's ingress Pods pass on for sleeping
// services. Only requests carrying the chart's wake secret are accepted; the secret is removed
// before the request reaches the woken service.
func startKubernetesWake(ctx context.Context, h *agent.Handler, secret string, log *slog.Logger) error {
	if secret == "" {
		return errors.New("AVEN_K8S_WAKE_SECRET is required")
	}
	l, err := net.Listen("tcp", kubernetesWakeListen)
	if err != nil {
		return err
	}
	wake := h.WakeHandler()
	want := []byte(secret)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(wakeSecretHeader)), want) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		r.Header.Del(wakeSecretHeader)
		wake.ServeHTTP(w, r)
	})
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(l)
	go func() { <-ctx.Done(); srv.Close() }()
	log.Info("Kubernetes wake handler listening", "address", l.Addr())
	return nil
}
