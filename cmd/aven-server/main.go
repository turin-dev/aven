// aven-server: control plane + (M1에서는) 로컬 노드 agent를 한 프로세스에서 실행한다.
package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"github.com/turin-dev/aven/internal/platform"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/turin-dev/aven/internal/agentpki"
	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/alerts"
	"github.com/turin-dev/aven/internal/api"
	"github.com/turin-dev/aven/internal/deploy"
	"github.com/turin-dev/aven/internal/events"
	"github.com/turin-dev/aven/internal/ghstatus"
	"github.com/turin-dev/aven/internal/logbook"
	"github.com/turin-dev/aven/internal/metrics"
	"github.com/turin-dev/aven/internal/netcheck"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/notify"
	"github.com/turin-dev/aven/internal/prcomment"
	"github.com/turin-dev/aven/internal/proxy"
	"github.com/turin-dev/aven/internal/selfhost"
	"github.com/turin-dev/aven/internal/store"
	"github.com/turin-dev/aven/internal/tracing"
	"github.com/turin-dev/aven/internal/usage"
	"github.com/turin-dev/aven/internal/webui"
)

var version = "dev"

// env reads AVEN_<suffix> with a default.
func env(suffix, def string) string { return platform.EnvDefault(suffix, def) }

func nonEmptyString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func envInt(suffix string, def int) int {
	if v := platform.Env(suffix); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "selfhost" {
		os.Exit(selfhost.Main(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "restore" {
		os.Exit(restoreMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	if err := loadServerEnv(); err != nil {
		fmt.Fprintln(os.Stderr, "load server settings:", err)
		os.Exit(1)
	}
	logOutput, closeLog, err := serverLogOutput()
	if err != nil {
		fmt.Fprintln(os.Stderr, "open server log:", err)
		os.Exit(1)
	}
	defer closeLog()
	// The dashboard listener speaks plain HTTP, so it stays on loopback by default on every platform.
	// On Windows, Docker Desktop forwards host.docker.internal to the host's loopback, so containers still reach it.
	defaultListen := "[::1]:7070"
	if runtime.GOOS == "windows" {
		defaultListen = "127.0.0.1:7070"
	}
	listen := flag.String("listen", env("LISTEN", defaultListen), "API/UI listen address")
	dataDir := flag.String("data", env("DATA", platform.DefaultDataDir()), "data directory (AVEN_DATA)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: aven-server [-listen addr] [-data dir]\n       aven-server restore ...\n       aven-server selfhost ...\n\nConfiguration comes from AVEN_* environment variables (see deploy/aven.env.example).\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *showVersion {
		fmt.Println("aven-server", version)
		return
	}

	logLevel := slog.LevelInfo
	if platform.Env("DEBUG") != "" {
		logLevel = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(logOutput, &slog.HandlerOptions{Level: logLevel}))
	slog.SetDefault(log)
	if flag.NArg() > 0 {
		log.Warn("ignoring unexpected arguments (flags go before them)", "args", flag.Args())
	}
	if handled, err := runWindowsService(func(ctx context.Context) error {
		return runWithContext(ctx, func() {}, log, *listen, *dataDir)
	}); handled {
		if err != nil {
			log.Error("fatal", "err", err)
			os.Exit(1)
		}
		return
	}

	if err := run(log, *listen, *dataDir); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

// Shutdown timing: requests get drainTimeout to finish; then the contexts of the remaining ones (log
// streams, agent and shell WebSockets) are cancelled and they get streamTimeout to end before the
// connections are closed. Background loops then get loopTimeout before the database is closed.
var (
	drainTimeout  = 3 * time.Second
	streamTimeout = 5 * time.Second
	loopTimeout   = 10 * time.Second
)

// checkEnv validates settings that would otherwise fail late (after Docker and the proxy were touched).
func checkEnv(listen string) error {
	if len(platform.Env("ADMIN_PASSWORD")) < 8 {
		return errors.New("AVEN_ADMIN_PASSWORD must be set to at least 8 characters (see deploy/aven.env.example)")
	}
	if strings.TrimSpace(listen) == "" {
		return errors.New("the listen address is empty (set -listen or AVEN_LISTEN, e.g. [::1]:7070)")
	}
	if _, _, err := net.SplitHostPort(listen); err != nil {
		return fmt.Errorf("listen address %q: %v (set -listen or AVEN_LISTEN, e.g. [::1]:7070)", listen, err)
	}
	if (platform.Env("TLS_CERT") == "") != (platform.Env("TLS_KEY") == "") {
		return errors.New("AVEN_TLS_CERT and AVEN_TLS_KEY must be set together")
	}
	if _, err := parsePrefixes(platform.Env("TRUSTED_PROXIES")); err != nil {
		return fmt.Errorf("AVEN_TRUSTED_PROXIES: %w", err)
	}
	if _, err := sessionMaxAge(); err != nil {
		return fmt.Errorf("AVEN_SESSION_MAX_AGE: %w", err)
	}
	if _, err := tcpAllowDefault(); err != nil {
		return fmt.Errorf("AVEN_TCP_PORT_ALLOW_CIDRS: %w", err)
	}
	if v := platform.Env("LOCAL_RUNTIME"); v != "" && v != "docker" && v != "none" {
		return fmt.Errorf("AVEN_LOCAL_RUNTIME=%q: use docker (the default) or none", v)
	}
	return nil
}

// sessionMaxAge is AVEN_SESSION_MAX_AGE: the absolute lifetime of a login session, as a Go duration
// ("2160h") or a number of days ("90d"); "off" removes the cap. Unset uses api.DefaultSessionMaxAge.
func sessionMaxAge() (time.Duration, error) {
	v := strings.TrimSpace(platform.Env("SESSION_MAX_AGE"))
	switch {
	case v == "":
		return 0, nil
	case strings.EqualFold(v, "off"):
		return -1, nil
	}
	if days, ok := strings.CutSuffix(v, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 1 {
			return 0, fmt.Errorf("%q is not a number of days (e.g. 90d)", v)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < time.Hour {
		return 0, fmt.Errorf("%q: use a duration of at least 1h (e.g. 2160h), a number of days (90d) or off", v)
	}
	return d, nil
}

// tcpAllowDefault is AVEN_TCP_PORT_ALLOW_CIDRS: the client allowlist of TCP proxies without their own
// (IPv4 addresses or CIDRs separated by commas or spaces).
func tcpAllowDefault() ([]string, error) {
	return node.NormalizeTCPAllowCIDRs(strings.FieldsFunc(platform.Env("TCP_PORT_ALLOW_CIDRS"), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	}))
}

func run(log *slog.Logger, listen, dataDir string) (err error) {
	sigCtx, stopSignals := serverSignalContext()
	defer stopSignals()
	return runWithContext(sigCtx, stopSignals, log, listen, dataDir)
}

func runWithContext(sigCtx context.Context, stopSignals context.CancelFunc, log *slog.Logger, listen, dataDir string) (err error) {
	if err := checkEnv(listen); err != nil {
		return err
	}
	password := platform.Env("ADMIN_PASSWORD")
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return fmt.Errorf("data directory %s: %w (set -data or AVEN_DATA)", dataDir, err)
	}
	dbPath := platform.DBPath(dataDir)
	st, err := store.Open(dbPath)
	if err != nil {
		return fmt.Errorf("open database %s: %w", dbPath, err)
	}
	defer func() {
		if cerr := st.Close(); cerr != nil {
			log.Warn("close database", "err", cerr)
		} else {
			log.Info("database closed")
		}
	}()
	if err := loadMasterKey(context.Background(), st, dataDir, dbPath); err != nil {
		return err
	}
	if err := st.EncryptLegacySecrets(context.Background()); err != nil {
		return fmt.Errorf("encrypt legacy secrets: %w", err)
	}
	key, err := sessionKey(filepath.Join(dataDir, "session.key"))
	if err != nil {
		return fmt.Errorf("session key: %w", err)
	}
	logs, err := logbook.NewRegistry(filepath.Join(dataDir, "logs"))
	if err != nil {
		return fmt.Errorf("log directory: %w", err)
	}
	wakeAddr, wakeSecret := "", ""
	if runtime.GOOS == "windows" {
		wakeAddr = proxy.NativeWakeAddr
		wakeSecret, err = gatewaySecret(filepath.Join(dataDir, "wake.key"))
		if err != nil {
			return fmt.Errorf("wake handler secret: %w", err)
		}
	}

	ctx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()
	stopEarly := context.AfterFunc(sigCtx, cancelRun)
	defer stopEarly()
	// Background loops are tracked so the database is closed only after they returned.
	var bg sync.WaitGroup
	defer func() {
		cancelRun()
		if !waitTimeout(&bg, loopTimeout) {
			log.Warn("background tasks did not stop in time; closing the database anyway", "timeout", loopTimeout)
		}
	}()
	// reqCtx is the base context of every HTTP request; cancelling it ends long-lived streams on shutdown.
	reqCtx, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()
	baseCtx := func(net.Listener) context.Context { return reqCtx }
	var servers []*http.Server
	proxyTraceToken, err := getTracingProxyToken(st)
	if err != nil {
		return fmt.Errorf("tracing token: %w", err)
	}

	// AVEN_LOCAL_RUNTIME=none runs the server without Docker or aven-proxy, as in the Kubernetes
	// control-plane install. Workloads then run only on remote nodes, and the cluster's ingress
	// serves the server's own address.
	noLocalRuntime := platform.Env("LOCAL_RUNTIME") == "none"
	var docker *node.Docker
	var caddy *proxy.Caddy
	var externalUps []string
	if noLocalRuntime {
		log.Info("no local runtime: Docker, aven-proxy, the edge engine, the wake handler and network logs are off")
	} else {
		docker = &node.Docker{Bin: platform.Env("DOCKER_BIN"), DisableIPv6: runtime.GOOS == "windows"}
		if runtime.GOOS == "windows" {
			docker.PortProbeImage = proxy.DefaultImage // the proxy below runs from this image, so it is always present
		}
		if err := docker.Ping(ctx); err != nil {
			return fmt.Errorf("docker is not reachable: %w (is the Docker daemon running, and may this user use its socket?)", err)
		}
		if err := docker.EnsureNetwork(ctx); err != nil {
			return fmt.Errorf("docker network %s: %w", node.NetworkName, err)
		}
		caddy = proxy.New(proxy.Config{
			HTTPPort:  envInt("HTTP_PORT", 80),
			HTTPSPort: envInt("HTTPS_PORT", 443),
			BindIP:    platform.Env("PROXY_BIND"),
			TLS:       proxy.TLSMode(env("TLS", "auto")),
			ACMEEmail: platform.Env("ACME_EMAIL"),
			// 사설 주소(Tailscale)를 Host로 한 :80/metrics에 Caddy 지표를 낸다(Prometheus가 Traefik 때와 같은 대상으로 수집).
			MetricsHosts:    proxy.ParseList(platform.Env("PRIVATE_ADDRESS")),
			DockerExecAdmin: runtime.GOOS == "windows",
			WakeAddr:        wakeAddr,
			WakeSecret:      wakeSecret,
			DockerBin:       platform.Env("DOCKER_BIN"),

			OTLPEndpoint: otlpEndpoint(), TraceToken: proxyTraceToken,
		})
		if err := caddy.EnsureRunning(ctx, node.NetworkName); err != nil {
			return fmt.Errorf("start the proxy: %w (ports AVEN_HTTP_PORT/AVEN_HTTPS_PORT, default 80/443, must be free)", err)
		}
		// aven 밖의 upstream(다른 compose의 컨테이너 등): 허용 목록과 aven-proxy가 붙을 네트워크.
		externalUps = proxy.ParseList(platform.Env("EXTERNAL_UPSTREAMS"))
		for _, u := range externalUps {
			if !proxy.ValidExternalUpstream(u) {
				return fmt.Errorf("AVEN_EXTERNAL_UPSTREAMS: %q is not a container-name or private-IP host:port", u)
			}
		}
		for _, n := range proxy.ParseList(platform.Env("PROXY_NETWORKS")) {
			if err := caddy.Connect(ctx, n); err != nil {
				log.Warn("proxy could not join network", "proxy", proxy.ContainerName, "network", n, "err", err)
			} else {
				log.Info("proxy joined network", "proxy", proxy.ContainerName, "network", n)
			}
		}
		if runtime.GOOS == "windows" {
			log.Info("edge engine is unavailable on a native Windows host")
		} else {
			startEdge(ctx, caddy, docker, log)
		}
	}
	// 변수 암호화는 되돌릴 수 없는 변경이라 흔한 시작 실패(Docker, 프록시 포트)를 확인한 뒤에 한다. 아직 아무도 변수를 읽거나 쓰지 않았다.
	// Docker 없이 도는 서버(AVEN_LOCAL_RUNTIME=none)도 똑같이 암호화한다.
	if err := st.EncryptVariables(context.Background(), filepath.Join(dataDir, "backups"), log); err != nil {
		return fmt.Errorf("database %s: %w", dbPath, err)
	}

	bus := &events.Bus{Store: st, Log: log}
	// 알림: 채널(webhook/Slack/Discord/Telegram/이메일), 예전 프로젝트 webhook, 사용자 알림함. 사설 목적지는 AVEN_NOTIFY_ALLOW_PRIVATE=1일 때만.
	mailer, err := notify.MailerFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	pricing, err := usage.PricingFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	notifier := &notify.Notifier{Store: st, Log: log, Mailer: mailer, PublicURL: platform.Env("PUBLIC_URL"),
		Guard: &notify.Guard{AllowPrivate: platform.Env("NOTIFY_ALLOW_PRIVATE") == "1"}}
	bus.Notifier = notifier
	ipv4, ipv6 := publicIPs()
	railpackBin := platform.Env("RAILPACK_BIN")
	if railpackBin == "" {
		railpackBin = findRailpack()
	}
	selfHost, selfSecret, err := selfRoute()
	if err != nil {
		return err
	}
	if noLocalRuntime {
		selfHost = "" // no aven-proxy to route the server's own host through
	}
	cfg := deploy.Config{
		DataDir:            dataDir,
		NoLocalRuntime:     noLocalRuntime,
		BaseDomain:         strings.TrimPrefix(strings.ToLower(platform.Env("BASE_DOMAIN")), "."),
		PublicIPv4:         env("PUBLIC_IPV4", ipv4),
		PublicIPv6:         env("PUBLIC_IPV6", ipv6),
		TCPProxyDomain:     platform.Env("TCP_PROXY_DOMAIN"),
		NodeHostname:       nodeHostname(),
		ProxyBind:          platform.Env("PROXY_BIND"),
		GitHubToken:        platform.Env("GITHUB_TOKEN"),
		GitHubClientID:     platform.Env("GITHUB_CLIENT_ID"),
		GitHubClientSecret: platform.Env("GITHUB_CLIENT_SECRET"),
		ExternalUpstreams:  externalUps,
		SelfHost:           selfHost,
		GitHubAPIBase:      env("GITHUB_API_URL", ghstatus.DefaultAPIBase),
		Railpack:           railpackBin,
		RailpackFrontend:   env("RAILPACK_FRONTEND", "ghcr.io/railwayapp/railpack-frontend:v0.42.0"),
		TCPPortMin:         envInt("TCP_PORT_MIN", 20000),
		TCPPortMax:         envInt("TCP_PORT_MAX", 29999),
		TCPAllowDefault:    tcpAllowDefaultOrNil(),
		PrivateAddress:     strings.TrimSpace(platform.Env("PRIVATE_ADDRESS")),
		Mesh:               env("MESH", "auto"),
		MeshPort:           envInt("MESH_PORT", 7443),
		WakeAddr:           wakeAddr,
		WakeSecret:         wakeSecret,
		OTLPEndpoint:       otlpEndpoint(),
		IPv6Iface:          strings.TrimSpace(platform.Env("IPV6_IFACE")),
		SelfServiceID:      strings.TrimSpace(platform.Env("SELF_SERVICE")),
		SelfEnvFile:        env("SELF_ENV_FILE", platform.DefaultEnvFile()),
		CloudflareAPI:      strings.TrimSpace(platform.Env("CLOUDFLARE_API_URL")),
	}
	if runtime.GOOS == "windows" || noLocalRuntime {
		cfg.Mesh = "off"
	}
	// 도메인별 공개 IPv6: AVEN_IPV6_POOL(CIDR, /64~/120)이 있으면 로컬 노드 풀로 쓴다(PATCH /api/nodes/node_local 값보다 우선).
	if v := strings.TrimSpace(platform.Env("IPV6_POOL")); v != "" {
		if _, err := node.ParseIPv6Pool(v); err != nil {
			log.Warn("AVEN_IPV6_POOL ignored", "err", err)
		} else {
			cfg.IPv6Pool = v
		}
	}
	// aven-server 자신의 공개 호스트: Windows는 비밀 헤더를 검사하는 전용 TCP listener, Linux는 Caddy 공유 볼륨의 unix socket으로 받는다.
	var selfListenPath string
	if selfHost != "" {
		cfg.SelfHeaders = map[string]string{api.GatewayHeader: selfSecret}
		if runtime.GOOS == "windows" {
			cfg.SelfUpstream = proxy.NativeSelfAddr
		} else {
			mp, err := docker.VolumeMountpoint(ctx, proxy.WakeVolume)
			if err != nil {
				return fmt.Errorf("self route: %w", err)
			}
			cfg.SelfUpstream = "unix/" + proxy.WakeDir + "/" + selfSocket
			selfListenPath = filepath.Join(mp, selfSocket)
		}
	}
	// agent 인증용 내부 CA(키는 AVEN_DATA/agent-ca.key, 0600). 노드 간 mesh도 이 CA의 노드 인증서로 mTLS를 한다.
	agentCA, err := agentpki.LoadOrCreateCA(dataDir)
	if err != nil {
		return fmt.Errorf("agent CA: %w", err)
	}
	log.Info("config", "base_domain", cfg.BaseDomain, "ipv4", cfg.PublicIPv4, "ipv6", cfg.PublicIPv6, "railpack", cfg.Railpack)
	hub := &agentprotocol.Hub{}
	mgr := &deploy.Manager{
		Store: st, Docker: docker, Proxy: caddy, Logs: logs, Events: bus, Cfg: cfg, Log: log, Agents: hub, MeshCA: agentCA,
		IPRunner: node.SystemIPRunner(), // 도메인별 IPv6 주소(root일 때만, ip -6 addr replace/del)
	}
	// GitHub commit status: GitHub 토큰(대시보드 연결 또는 AVEN_GITHUB_TOKEN)이 있으면 github.com 저장소의 커밋에 배포 상태를 올린다
	// (비동기, 실패해도 배포와 무관). 토큰은 요청마다 다시 읽는다.
	poster := &ghstatus.Poster{Store: st, TokenFunc: mgr.DeploymentGitHubToken, APIBase: env("GITHUB_API_URL", ghstatus.DefaultAPIBase),
		PublicURL: platform.Env("PUBLIC_URL"), Log: log}
	// PR 미리보기 댓글(프로젝트 설정 pr_environments.comment): commit status와 같은 토큰을 쓴다.
	commenter := &prcomment.Commenter{Store: st, Token: mgr.PreviewCommentToken, APIBase: poster.APIBase, PublicURL: poster.PublicURL,
		PlainHTTP: proxy.TLSMode(env("TLS", "auto")) == proxy.TLSOff, Events: bus, Log: log}
	mgr.StatusHook = func(d store.Deployment) {
		poster.Hook(d)
		commenter.Hook(d)
	}
	// 원격 노드가 (다시) 연결되면 그 노드의 reconcile과 라우트 동기화를 바로 이어서 한다.
	hub.OnRequest = mgr.HandleAgentRequest
	hub.OnConnect = func(nodeID string) {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		time.Sleep(time.Second) // 연결 직후 status 기록과 ping이 먼저 끝나게
		var ping agentprotocol.PingResult
		pctx, pcancel := context.WithTimeout(rctx, 15*time.Second)
		err := hub.Call(pctx, nodeID, agentprotocol.OpPing, struct{}{}, &ping)
		pcancel()
		if err != nil {
			mgr.StopNodeStreams(nodeID)
			log.Warn("agent runtime check on connect", "node", nodeID, "err", err)
			return
		}
		if ping.Runtime == "" { // Older agents only report DockerVersion.
			ping.Runtime = node.RuntimeDocker
		}
		if err := mgr.Store.SetNodeInfo(rctx, nodeID, store.NodeAddress{
			IPv4: nonEmptyString(ping.IPv4), IPv6: nonEmptyString(ping.IPv6), Private: nonEmptyString(ping.Private),
		}, store.NodeInfo{
			Version: ping.AgentVersion, Runtime: ping.Runtime, RuntimeVersion: ping.RuntimeVersion, RuntimeNamespace: ping.RuntimeNamespace,
			RuntimeCapabilities: ping.Capabilities, StorageClasses: ping.StorageClasses, IngressHostname: ping.IngressHostname, TCPProxyHostname: ping.TCPProxyHostname, DockerVersion: ping.DockerVersion,
			CPUCores: ping.CPUCores, MemoryBytes: ping.MemoryBytes, DiskFreeBytes: ping.DiskFreeBytes,
			MeshPort: ping.MeshPort, ExternalUpstreams: ping.ExternalUpstreams,
		}); err != nil {
			log.Warn("save agent runtime on connect", "node", nodeID, "err", err)
		}
		if ping.Runtime == node.RuntimeKubernetes {
			mgr.StopNodeStreams(nodeID)
			if node.HasRuntimeCapability(ping.Capabilities, node.RuntimeCapabilityKubernetesObjects) {
				if err := mgr.ReconcileKubernetesStacks(rctx, nodeID); err != nil && rctx.Err() == nil {
					log.Warn("reconcile Kubernetes stacks on agent connect", "node", nodeID, "err", err)
				}
			}
			if node.HasRuntimeCapability(ping.Capabilities, node.RuntimeCapabilityKubernetesIngress) {
				if err := mgr.SyncProxy(rctx); err != nil && rctx.Err() == nil {
					log.Warn("sync Kubernetes ingress proxy on agent connect", "node", nodeID, "err", err)
				}
				mgr.StartNodeStreams(nodeID)
			}
			if node.HasRuntimeCapability(ping.Capabilities, node.RuntimeCapabilityKubernetesTCPProxy) {
				if err := mgr.ReconcileTCPNode(rctx, nodeID); err != nil && rctx.Err() == nil {
					log.Warn("reconcile Kubernetes TCP proxy routes on agent connect", "node", nodeID, "err", err)
				}
			}
			log.Info("connected Kubernetes resource controller", "node", nodeID)
			return
		}
		if ping.Runtime != node.RuntimeDocker || (len(ping.Capabilities) != 0 && !node.HasRuntimeCapability(ping.Capabilities, node.RuntimeCapabilityAvenWorkloads)) {
			mgr.StopNodeStreams(nodeID)
			log.Info("connected node does not use the Docker workload controller", "node", nodeID, "runtime", ping.Runtime)
			return
		}
		mgr.StartNodeStreams(nodeID) // access log + Docker event stream
		if err := mgr.ReconcileNode(rctx, nodeID); err != nil && rctx.Err() == nil {
			log.Warn("reconcile on agent connect", "node", nodeID, "err", err)
		}
		_ = mgr.SyncEgressNode(rctx, nodeID) // 아웃바운드 IPv6 차단 규칙(재부팅이나 agent 교체 뒤 다시 맞춘다, 오류는 egress가 기록)
		mgr.SyncDomainIPv6Async()            // 도메인별 IPv6 주소(재부팅이나 agent 교체 뒤 다시 붙인다)
		mgr.SyncCloudflareAsync()            // 다시 연결된 노드를 Cloudflare 레코드·pool에 되돌린다
	}
	if err := mgr.Init(ctx); err != nil {
		return fmt.Errorf("initialize deployments: %w", err)
	}
	// 노드 간 사설 네트워킹: AVEN_PRIVATE_ADDRESS(사설 IP):AVEN_MESH_PORT에서만 mTLS로 listen한다(AVEN_MESH=off로 끈다).
	if err := mgr.StartLocalMesh(ctx); err != nil {
		log.Warn("mesh gateway disabled", "err", err)
	} else if mgr.LocalMesh != nil {
		log.Info("mesh gateway enabled", "listen", mgr.LocalMesh.Listen)
	}
	goLoop(&bg, ctx, log, "reconcile", func() { mgr.ReconcileLoop(ctx, 30*time.Second) })
	goLoop(&bg, ctx, log, "liveness", func() { mgr.LivenessLoop(ctx, deploy.LivenessInterval) }) // live replica의 계속되는 헬스체크
	goLoop(&bg, ctx, log, "kubernetes-stacks", func() { mgr.KubernetesStackLoop(ctx, time.Minute) })
	goLoop(&bg, ctx, log, "egress", func() { mgr.EgressLoop(ctx, 30*time.Second) })       // 아웃바운드 IPv6 차단 규칙(outbound_ipv6=false)을 컨테이너 주소에 맞춘다
	goLoop(&bg, ctx, log, "domain-ipv6", func() { mgr.DomainIPv6Loop(ctx, time.Minute) }) // 도메인별 공개 IPv6(노드 풀이 있을 때만): 시작할 때, 도메인 변경 때, 60초마다
	goLoop(&bg, ctx, log, "cloudflare", func() { mgr.CloudflareLoop(ctx, time.Minute) })  // Cloudflare 연동(어드민 → Owner · Cloudflare): 노드 상태 변화도 따라간다
	// DNS 조회/연결(flow) 로그: 환경 bridge의 패킷 헤더를 관찰한다(CAP_NET_RAW 필요, AVEN_NETWORK_LOGS=off로 끈다).
	if runtime.GOOS != "windows" && !noLocalRuntime && !strings.EqualFold(strings.TrimSpace(env("NETWORK_LOGS", "on")), "off") {
		mgr.StartLocalNetworkLogs(ctx)
	}
	if !noLocalRuntime {
		goLoop(&bg, ctx, log, "watch-crashes", func() { mgr.WatchCrashes(ctx) })
	}
	goLoop(&bg, ctx, log, "cron", func() { mgr.CronLoop(ctx) })
	goLoop(&bg, ctx, log, "preview-comments", func() { commenter.Run(ctx) })
	goLoop(&bg, ctx, log, "image-updates", func() { mgr.ImageUpdateLoop(ctx) })
	goLoop(&bg, ctx, log, "deploy-gates", func() { mgr.GateLoop(ctx) }) // 대기 중인 배포(CI, 승인, 정지 시간)를 다시 확인한다
	// wake handler: aven-proxy와 같이 쓰는 볼륨의 unix socket에서만 listen한다(외부에 열지 않음).
	if noLocalRuntime {
		// Sleeping services on clusters wake through the controller's own wake handler.
	} else if wl, err := listenWake(ctx, docker); err != nil {
		log.Warn("wake handler disabled (sleeping services cannot wake)", "err", err)
	} else {
		mgr.Cfg.WakeAddr = proxy.WakeDial
		if runtime.GOOS == "windows" {
			mgr.Cfg.WakeAddr = proxy.NativeWakeAddr
		}
		wakeHandler := mgr.WakeHandler()
		if wakeSecret != "" {
			// The wake handler proxies the request on to the app, so drop the secret once it is checked.
			wakeHandler = requireHeaderSecret(wakeSecretHeader, wakeSecret, stripHeader(wakeSecretHeader, wakeHandler))
		}
		ws := &http.Server{Handler: wakeHandler, ReadHeaderTimeout: 10 * time.Second, BaseContext: baseCtx}
		servers = append(servers, ws)
		go ws.Serve(wl)
		log.Info("wake handler listening", "addr", wl.Addr().String())
	}
	goLoop(&bg, ctx, log, "sleep", func() { mgr.SleepLoop(ctx) }) // 로컬(wake handler가 있을 때)과 원격 노드의 sleeping 판정
	if !noLocalRuntime {
		goLoop(&bg, ctx, log, "access-logs", func() { caddy.FollowAccessLogs(ctx, mgr.HTTPLogs.Add) })
	}
	collector := &metrics.Collector{Store: st, Docker: docker, Log: log, DataDir: dataDir, Events: bus, RemoteNodes: func(ctx context.Context) []metrics.NodeSource {
		var out []metrics.NodeSource
		for _, id := range mgr.OnlineRemoteNodeIDs(ctx) {
			id := id
			out = append(out, metrics.NodeSource{ID: id, Stats: func(ctx context.Context) (metrics.NodeStat, error) {
				s, err := mgr.NodeStats(ctx, id)
				return metrics.NodeStat{CPUPercent: s.CPUPercent, MemoryBytes: s.MemoryBytes, DiskFreeBytes: s.DiskFreeBytes, DiskFreeOK: s.DiskFreeOK,
					NetRx: s.NetRxBytes, NetTx: s.NetTxBytes, NetOK: s.NetOK}, err
			}})
		}
		return out
	}, Remote: func(ctx context.Context) []metrics.Source {
		var out []metrics.Source
		for _, d := range mgr.OnlineRemoteDrivers(ctx) {
			out = append(out, d)
		}
		return out
	}}
	goLoop(&bg, ctx, log, "metrics", func() { collector.Run(ctx) })
	// 지표 알림 규칙(30초마다)과 시간별 사용량 집계(매시, 놓친 시간은 보관 중인 지표로 채운다).
	sources := &alerts.Sources{Store: st, HTTP: mgr.HTTPLogs.Window, Restarts: mgr.InstanceRestarts, VolumeSize: collector.VolumeSize}
	goLoop(&bg, ctx, log, "alerts", func() { (&alerts.Evaluator{Store: st, Events: bus, Log: log, Value: sources.Value}).Run(ctx) })
	// 수평 자동 확장(30초마다, 최근 2분 지표 평균으로 HPA 방식 계산).
	goLoop(&bg, ctx, log, "autoscale", func() { mgr.AutoscaleLoop(ctx) })
	goLoop(&bg, ctx, log, "usage", func() { (&usage.Roller{Store: st, Events: bus, Log: log, Instances: mgr}).Run(ctx) })
	goLoop(&bg, ctx, log, "prune", func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			st.PruneEvents(ctx, time.Now().Add(-30*24*time.Hour))
			st.PruneAudit(ctx, time.Now().Add(-365*24*time.Hour)) // 감사 기록은 1년 보관
			st.PruneSessions(ctx)                                 // 만료된 세션과 초대
			st.PruneOAuth(ctx)                                    // 만료된 OAuth 코드, 토큰
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	})

	hostname, _ := os.Hostname()
	traceReceiver := &tracing.Receiver{Store: st, ProxyToken: proxyTraceToken, Log: log}
	srv := &api.Server{
		Store: st, Agents: hub, Deploy: mgr, Events: bus, Metrics: collector, AdminPassword: password, APIToken: platform.Env("API_TOKEN"),
		AllowFileRepo: platform.Env("ALLOW_FILE_REPO") != "",
		SessionKey:    key, SecureCookie: platform.Env("INSECURE_COOKIE") == "",
		SessionMaxAge: mustSessionMaxAge(),
		Web:           webui.FS(), Version: version, NodeName: hostname, Log: log,
		GitHubSecret: platform.Env("GITHUB_WEBHOOK_SECRET"), GitHubAPIBase: env("GITHUB_API_URL", "https://api.github.com"),
		GitHubClientID: platform.Env("GITHUB_CLIENT_ID"), GitHubClientSecret: platform.Env("GITHUB_CLIENT_SECRET"), PublicURL: platform.Env("PUBLIC_URL"),
		AgentBinDir:        platform.Env("AGENT_BIN_DIR"),
		DisableSelfService: runtime.GOOS == "windows" || noLocalRuntime,
		Notifier:           notifier, Pricing: pricing,
		ProxyTLS:        proxy.TLSMode(env("TLS", "auto")),
		Traces:          traceReceiver,
		PreviewComments: commenter,
	}
	goLoop(&bg, ctx, log, "trace-retention", func() { tracing.RetentionLoop(ctx, st, traceRetention(log), log) })
	trusted, _ := parsePrefixes(platform.Env("TRUSTED_PROXIES")) // checked by checkEnv
	srv.TrustedProxies = trusted
	goLoop(&bg, ctx, log, "ha", func() { srv.RunHA(ctx) }) // 데이터베이스 HA 클러스터 감시와 자동 failover(10초마다)
	// 공개 도메인 상태 확인(DNS 분류, Cloudflare/터널 감지, 소유 확인, 인증서): 60초마다, 검증된 도메인은 최대 10분까지 간격을 늘린다.
	domainChecker := &netcheck.Checker{Store: st, Targets: srv.NetCheckTargets, CheckCerts: true, Log: log}
	// 확인 전 신규 도메인이 검증되면 라우트를 다시 보내 ACME 보류(on-demand)를 풀고 관리 정책으로 옮긴다(원격 노드 포함).
	domainChecker.OnVerified = func(host string) {
		log.Info("domain verified; resyncing proxy", "host", host)
		go func() {
			if err := mgr.SyncProxy(context.WithoutCancel(ctx)); err != nil {
				log.Warn("proxy sync after domain verification", "host", host, "err", err)
			}
		}()
	}
	domainChecker.OnCertAlert = srv.EmitCertAlert // 인증서 만료 임박·오류 → domain.cert_* 이벤트
	srv.SetNetCheck(domainChecker)
	goLoop(&bg, ctx, log, "domain-check", func() { domainChecker.Run(ctx) })
	// 옛 Bearer 비밀키 agent는 기본 허용(첫 인증서 연결 때 자동 업그레이드).
	srv.CA = agentCA
	srv.DisableLegacyAgents = platform.Env("AGENT_LEGACY_BEARER") == "off"
	// AVEN_SUPERADMINS=a@x,b@y: 모든 작업 공간에서 owner인 계정(작업 공간 격리를 넘는다).
	srv.SuperAdmins = map[string]bool{}
	for _, e := range strings.Split(platform.Env("SUPERADMINS"), ",") {
		if e = store.NormalizeEmail(e); e != "" {
			srv.SuperAdmins[e] = true
			log.Info("superadmin", "email", e)
		}
	}
	// 도메인의 aven 로그인: gate가 묻는 세션·권한 확인. wake handler가 이미 요청을 받고 있으므로 srv의 필드를 다 채운 뒤에 연결한다.
	mgr.SetAppLogin(srv.AppLogin)
	// 새로 설치한 서버면 aven-server 자신을 캔버스에서 다룰 Aven 프로젝트를 만들어 둔다(docs/aven-on-aven.md).
	if runtime.GOOS != "windows" && !noLocalRuntime {
		if err := srv.EnsureSelfProjectOnFirstRun(ctx); err != nil {
			log.Warn("self project", "err", err)
		}
	}
	// Acquire the API listener before recovering work left by the previous server.
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		shutdownServers(log, servers, cancelRequests)
		return fmt.Errorf("listen on %s: %w (set -listen or AVEN_LISTEN)", listen, err)
	}
	defer ln.Close()
	if err := st.InterruptAgentRuns(ctx); err != nil {
		return fmt.Errorf("recover agent runs: %w", err)
	}
	defer srv.StopAgentRuns()
	handler := srv.Handler()
	goLoop(&bg, ctx, log, "server-backups", func() { srv.ServerBackupLoop(ctx) }) // 제어 평면(aven.db, 키)의 정기 원격 백업
	goLoop(&bg, ctx, log, "sandboxes", func() { srv.SandboxLoop(ctx) })
	if runtime.GOOS != "windows" {
		goLoop(&bg, ctx, log, "self-update", func() { srv.SelfUpdateLoop(ctx) }) // 선택한 채널에 게시된 릴리스 확인
	}
	hs := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, BaseContext: baseCtx}
	// OTLP 수신기(OTLP/HTTP + h2c OTLP/gRPC). 컨테이너가 host-gateway로 닿아야 하므로 기본은 모든 주소다.
	// 요청마다 trace 토큰을 확인한다. 공인 주소에서 온 연결은 기본으로 거절한다(otlpSourceGuard). AVEN_OTLP_LISTEN을 docker bridge 주소로 좁히거나 off로 끌 수도 있다.
	traceServer := &http.Server{Handler: otlpSourceGuard(traceReceiver, log), ReadHeaderTimeout: 10 * time.Second, BaseContext: baseCtx}
	traceServer.Protocols = new(http.Protocols)
	traceServer.Protocols.SetHTTP1(true)
	traceServer.Protocols.SetUnencryptedHTTP2(true)
	otlpListenDefault := ":4318"
	if runtime.GOOS == "windows" {
		otlpListenDefault = "0.0.0.0:4318"
	}
	if addr := env("OTLP_LISTEN", otlpListenDefault); addr != "off" {
		if traceListener, err := net.Listen("tcp", addr); err != nil {
			log.Error("OTLP receiver disabled", "addr", addr, "err", err)
		} else {
			log.Info("OTLP receiver listening", "addr", traceListener.Addr().String())
			servers = append(servers, traceServer)
			go func() {
				if err := traceServer.Serve(traceListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
					log.Error("OTLP receiver stopped", "err", err)
				}
			}()
		}
	}
	// AVEN_LISTEN_UNIX: TLS를 끝내는 gateway(reverse proxy)와만 공유하는 unix socket. 이 listener로 온 요청만
	// X-Forwarded-Proto를 믿는다(TCP listener는 AVEN_TRUSTED_PROXIES 설정을 그대로 따른다).
	if sock := platform.Env("LISTEN_UNIX"); sock != "" {
		ul, err := listenUnix(sock)
		if err != nil {
			return fmt.Errorf("AVEN_LISTEN_UNIX: %w", err)
		}
		// AVEN_GATEWAY_SECRET_FILE: gateway(Traefik middleware)가 모든 요청에 붙이는 X-Aven-Gateway 비밀. 맞는 요청만 전달 헤더를 믿는다.
		gwSecret := ""
		if f := platform.Env("GATEWAY_SECRET_FILE"); f != "" {
			if gwSecret, err = gatewaySecret(f); err != nil {
				return fmt.Errorf("AVEN_GATEWAY_SECRET_FILE: %w", err)
			}
		} else {
			log.Warn("AVEN_LISTEN_UNIX without AVEN_GATEWAY_SECRET_FILE: every peer that can reach the socket is trusted for X-Forwarded-* headers")
		}
		us := &http.Server{Handler: api.ViaGateway(gwSecret, handler), ReadHeaderTimeout: 10 * time.Second, BaseContext: baseCtx}
		servers = append(servers, us)
		go us.Serve(ul)
		log.Info("aven-server listening (trusted gateway socket)", "socket", sock)
	}
	if selfListenPath != "" {
		sl, err := listenUnix(selfListenPath)
		if err != nil {
			return fmt.Errorf("self route socket: %w", err)
		}
		ss := &http.Server{Handler: api.ViaGateway(selfSecret, handler), ReadHeaderTimeout: 10 * time.Second, BaseContext: baseCtx}
		servers = append(servers, ss)
		go ss.Serve(sl)
		log.Info("aven-server listening for the proxy (own public host)", "host", selfHost, "socket", selfListenPath)
	}
	if runtime.GOOS == "windows" && selfHost != "" {
		selfListener, err := net.Listen("tcp", proxy.NativeSelfListen)
		if err != nil {
			return fmt.Errorf("self route listener: %w", err)
		}
		// Unlike the Linux unix socket, this TCP port can be reached from the network, so a request
		// without the proxy's secret header is refused instead of being served as an untrusted client.
		selfHandler := requireHeaderSecret(api.GatewayHeader, selfSecret, api.ViaGateway(selfSecret, handler))
		selfServer := &http.Server{Handler: selfHandler, ReadHeaderTimeout: 10 * time.Second, BaseContext: baseCtx}
		servers = append(servers, selfServer)
		go selfServer.Serve(selfListener)
		log.Info("aven-server listening for the proxy (own public host)", "host", selfHost, "addr", proxy.NativeSelfListen)
	}
	// 원격 agent의 enroll/connect는 TLS가 필요하다. 직접 TLS로 열거나(AVEN_TLS_CERT/AVEN_TLS_KEY),
	// TLS를 끝내는 reverse proxy 뒤라면 AVEN_TRUSTED_PROXIES로 그 proxy만 믿는다.
	certFile, keyFile := platform.Env("TLS_CERT"), platform.Env("TLS_KEY")
	if certFile != "" {
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			ln.Close()
			shutdownServers(log, servers, cancelRequests)
			return fmt.Errorf("load TLS certificate (AVEN_TLS_CERT/AVEN_TLS_KEY): %w", err)
		}
		hs.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
		ln = tls.NewListener(ln, hs.TLSConfig)
	}
	log.Info("aven-server listening", "addr", ln.Addr().String(), "version", version, "tls", certFile != "", "trusted_proxies", len(trusted))
	servers = append([]*http.Server{hs}, servers...)
	serveErr := make(chan error, 1)
	go func() { serveErr <- hs.Serve(ln) }()
	// From here on a signal no longer cancels ctx directly: shutdown runs in order below.
	stopEarly()
	select {
	case <-sigCtx.Done():
		log.Info("shutting down: no new connections, draining requests")
	case <-ctx.Done(): // the signal arrived just before stopEarly
		log.Info("shutting down: no new connections, draining requests")
	case err = <-serveErr:
		log.Error("API server stopped", "err", err)
	}
	stopSignals() // a second Ctrl+C now kills the process the default way
	shutdownServers(log, servers, cancelRequests)
	log.Info("stopping background tasks")
	// The deferred functions cancel ctx, wait for the background loops and close the database.
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}

// shutdownServers stops every server: no new connections, drainTimeout for running requests, then the
// request contexts are cancelled so streams end, then whatever is left is closed.
func shutdownServers(log *slog.Logger, servers []*http.Server, cancelRequests context.CancelFunc) {
	var wg sync.WaitGroup
	for _, s := range servers {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), drainTimeout)
			err := s.Shutdown(ctx)
			cancel()
			if err == nil {
				return
			}
			cancelRequests() // log streams and WebSockets end with their request context
			ctx, cancel = context.WithTimeout(context.Background(), streamTimeout)
			defer cancel()
			if err := s.Shutdown(ctx); err != nil {
				log.Warn("closing connections that did not finish", "err", err)
				s.Close()
			}
		})
	}
	wg.Wait()
	cancelRequests() // hijacked connections (WebSockets) are not tracked by Shutdown
}

// waitTimeout waits for wg, at most d. It reports whether wg finished.
func waitTimeout(wg *sync.WaitGroup, d time.Duration) bool {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// parsePrefixes는 쉼표로 구분한 IP/CIDR 목록을 읽는다(단일 IP는 /32, /128).
func parsePrefixes(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if p, err := netip.ParsePrefix(f); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(f)
		if err != nil {
			return nil, fmt.Errorf("invalid address %q", f)
		}
		out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
	}
	return out, nil
}

// gatewaySecret은 gateway 비밀을 읽는다(없으면 32바이트 난수를 0600으로 만든다). 32자 미만이면 거부한다.
func gatewaySecret(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil {
		v := strings.TrimSpace(string(b))
		if len(v) < 32 {
			return "", errors.New("secret is shorter than 32 characters")
		}
		return v, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	v, err := agentprotocol.Secret()
	if err != nil {
		return "", err
	}
	return v, os.WriteFile(path, []byte(v+"\n"), 0o600)
}

func sessionKey(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil && len(b) >= 32 {
		return b, nil
	}
	b := make([]byte, 32)
	rand.Read(b)
	return b, os.WriteFile(path, b, 0o600)
}

// publicIPs는 외부로 나가는 경로의 출발 주소를 찾는다(패킷은 보내지 않는다). 사설/ULA 주소면 비운다.
func publicIPs() (v4, v6 string) {
	probe := func(network, addr string) string {
		c, err := net.Dial(network, addr)
		if err != nil {
			return ""
		}
		defer c.Close()
		ip := c.LocalAddr().(*net.UDPAddr).IP
		if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || (ip.To4() != nil && ip[len(ip)-4] == 100 && ip[len(ip)-3]&0xc0 == 64) {
			return ""
		}
		return ip.String()
	}
	return probe("udp4", "1.1.1.1:53"), probe("udp6", "[2606:4700:4700::1111]:53")
}

func findRailpack() string {
	if p, err := exec.LookPath("railpack"); err == nil {
		return p
	}
	exe, _ := os.Executable()
	for _, c := range []string{filepath.Join(filepath.Dir(exe), "railpack"), filepath.Join(filepath.Dir(exe), "railpack.exe"), filepath.Join(filepath.Dir(exe), "..", ".tools", "railpack"), "/usr/local/bin/railpack"} {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

func nodeHostname() string {
	if h, err := os.Hostname(); err == nil {
		return h
	}
	return ""
}

// selfSocket은 aven-proxy와 공유하는 볼륨 안에서 aven-server가 자기 공개 호스트 요청을 받는 socket이다.
const selfSocket = "aven-server.sock"

// selfRoute는 AVEN_PUBLIC_URL의 호스트와 aven-proxy가 붙일 비밀을 정한다. AVEN_SELF_ROUTE=off이거나 https URL이 아니면 쓰지 않는다.
// 비밀은 AVEN_GATEWAY_SECRET_FILE이 있으면 그것, 없으면 실행마다 새로 만든다(proxy 설정은 시작할 때 다시 넣는다).
func selfRoute() (host, secret string, err error) {
	if strings.EqualFold(platform.Env("SELF_ROUTE"), "off") {
		return "", "", nil
	}
	u, err := url.Parse(platform.Env("PUBLIC_URL"))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return "", "", nil
	}
	if f := platform.Env("GATEWAY_SECRET_FILE"); f != "" {
		if secret, err = gatewaySecret(f); err != nil {
			return "", "", fmt.Errorf("AVEN_GATEWAY_SECRET_FILE: %w", err)
		}
	} else {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return "", "", err
		}
		secret = hex.EncodeToString(b)
	}
	return strings.ToLower(u.Hostname()), secret, nil
}

// listenUnix는 gateway용 unix socket을 만든다(root 전용 0600; 이전 실행의 socket 파일은 지운다).
func listenUnix(path string) (net.Listener, error) {
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s exists and is not a socket", path)
		}
		os.Remove(path)
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func listenWake(ctx context.Context, docker *node.Docker) (net.Listener, error) {
	if runtime.GOOS == "windows" {
		return net.Listen("tcp", proxy.NativeWakeListen)
	}
	mp, err := docker.VolumeMountpoint(ctx, proxy.WakeVolume)
	if err != nil {
		return nil, err
	}
	sock := filepath.Join(mp, "wake.sock")
	os.Remove(sock)
	l, err := net.Listen("unix", sock)
	if err != nil {
		return nil, err
	}
	// aven-proxy(root)와 aven-server(root)만 wake socket에 접근한다.
	if err := os.Chmod(sock, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// wakeSecretHeader carries the wake handler secret from Caddy when the wake handler listens on TCP (Windows).
const wakeSecretHeader = "X-Aven-Wake-Secret"

// requireHeaderSecret refuses requests whose header does not carry secret. An empty secret refuses everything.
func requireHeaderSecret(header, secret string, next http.Handler) http.Handler {
	want := []byte(secret)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if secret == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get(header)), want) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// stripHeader removes header from the request before next sees it.
func stripHeader(header string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del(header)
		next.ServeHTTP(w, r)
	})
}

// tcpAllowDefaultOrNil is tcpAllowDefault after checkEnv has validated it.
func tcpAllowDefaultOrNil() []string {
	l, _ := tcpAllowDefault()
	return l
}

// mustSessionMaxAge is sessionMaxAge after checkEnv has validated it.
func mustSessionMaxAge() time.Duration {
	d, _ := sessionMaxAge()
	return d
}
