// aven-agent는 원격 Docker 노드 또는 Kubernetes cluster controller로 동작한다.
// 서버에 outbound WebSocket(wss)으로 연결하고, 런타임별 allowlist에 있는 작업만 실행한다.
// Docker 노드에서는 이 노드의 aven-proxy(Caddy)도 agent가 띄우고 서버가 보낸 라우트를 넣는다.
// 연결이 끊겨도 컨테이너와 aven-proxy는 그대로 돈다(restart 정책 유지). agent는 다시 연결을 시도한다.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/turin-dev/aven/internal/platform"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/turin-dev/aven/internal/agent"
	"github.com/turin-dev/aven/internal/agentpki"
	"github.com/turin-dev/aven/internal/agentprotocol"
	"github.com/turin-dev/aven/internal/kubernetes"
	"github.com/turin-dev/aven/internal/mesh"
	"github.com/turin-dev/aven/internal/netlog"
	"github.com/turin-dev/aven/internal/node"
	"github.com/turin-dev/aven/internal/proxy"
)

var version = "dev"

// credentials는 노드에 저장하는 인증 정보다(0600). 새 방식: 개인키+서버가 발급한 인증서+CA. 옛 방식: Secret(Bearer).
// 옛 credentials.json(Secret만 있음)은 다음 연결 때 자동으로 키쌍+인증서로 업그레이드되고 Secret은 지워진다.
type credentials struct {
	NodeID      string `json:"node_id"`
	Secret      string `json:"secret,omitempty"`
	Key         string `json:"key,omitempty"`         // ed25519 PKCS8 PEM
	Certificate string `json:"certificate,omitempty"` // PEM
	CA          string `json:"ca,omitempty"`          // 서버 CA 인증서 PEM(갱신된 인증서 검증용)
}

func env(suffix, def string) string { return platform.EnvDefault(suffix, def) }

func envInt(suffix string, def int) int {
	if v := platform.Env(suffix); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func main() {
	server := flag.String("server", platform.Env("SERVER_URL"), "aven server URL (https://...)")
	runtimeKindFlag := flag.String("runtime", env("AGENT_RUNTIME", string(node.RuntimeDocker)), "node runtime: docker | kubernetes")
	token := flag.String("join-token", platform.Env("JOIN_TOKEN"), "one-time join token (only for the first start)")
	config := flag.String("config", env("AGENT_CREDENTIALS", filepath.Join(platform.AgentDataDir, "credentials.json")), "credentials path (AVEN_AGENT_CREDENTIALS)")
	caFile := flag.String("ca-file", platform.Env("CA_FILE"), "extra CA certificate (PEM) to trust for the server")
	dataDir := flag.String("data", env("AGENT_DATA", platform.AgentDataDir), "agent data directory (AVEN_AGENT_DATA)")
	httpPort := flag.Int("http-port", envInt("HTTP_PORT", 80), "aven-proxy HTTP port on this node")
	httpsPort := flag.Int("https-port", envInt("HTTPS_PORT", 443), "aven-proxy HTTPS port on this node")
	_ = flag.Int("proxy-admin-port", envInt("PROXY_ADMIN_PORT", 2019), "deprecated: aven-proxy's admin API is a unix socket in the aven-proxy-wake volume now (ignored)")
	proxyBind := flag.String("proxy-bind", platform.Env("PROXY_BIND"), "address aven-proxy binds to (empty: all IPv6+IPv4)")
	tlsMode := flag.String("tls", env("TLS", "auto"), "aven-proxy TLS mode: auto | internal | off")
	acmeEmail := flag.String("acme-email", platform.Env("ACME_EMAIL"), "ACME account email")
	railpack := flag.String("railpack", env("RAILPACK_BIN", agent.RailpackAuto), "railpack binary path, \"auto\" (default: download the pinned official release on first use, SHA-256 verified) or \"off\"")
	frontend := flag.String("railpack-frontend", env("RAILPACK_FRONTEND", "ghcr.io/railwayapp/railpack-frontend:v0.42.0"), "railpack BuildKit frontend image")
	ipv4 := flag.String("public-ipv4", platform.Env("PUBLIC_IPV4"), "public IPv4 of this node (default: detected)")
	ipv6 := flag.String("public-ipv6", platform.Env("PUBLIC_IPV6"), "public IPv6 of this node (default: detected)")
	ipv6Iface := flag.String("ipv6-iface", platform.Env("IPV6_IFACE"), "interface that per-domain public IPv6 addresses are added to (default: the one holding --public-ipv6, else the IPv6 default route's)")
	private := flag.String("private-address", platform.Env("PRIVATE_ADDRESS"), "private (Tailscale/WireGuard) address of this node")
	meshMode := flag.String("mesh", env("MESH", "auto"), "cross-node private networking gateway: on | off | auto (on when --private-address is a private IP)")
	meshPort := flag.Int("mesh-port", envInt("MESH_PORT", mesh.DefaultPort), "mesh gateway port (listens only on --private-address)")
	externalUps := flag.String("external-upstreams", platform.Env("EXTERNAL_UPSTREAMS"), "comma-separated host:port targets outside aven that this node's aven-proxy may route to (e.g. a compose container)")
	proxyNets := flag.String("proxy-networks", platform.Env("PROXY_NETWORKS"), "comma-separated docker networks aven-proxy joins (where the external upstreams live)")
	meshProxy := flag.String("mesh-proxy", platform.Env("MESH_PROXY"), "HTTP proxy (host:port, loopback or private) used to reach other mesh nodes, e.g. tailscaled's --outbound-http-proxy-listen in userspace networking")
	meshListen := flag.String("mesh-listen", platform.Env("MESH_LISTEN"), "IP the mesh gateway binds instead of --private-address, e.g. 127.0.0.1 when Tailscale runs with userspace networking and forwards to loopback (loopback or private IPs only)")
	netLogs := flag.String("network-logs", env("NETWORK_LOGS", "on"), "DNS query and network flow logs from the environment bridges (needs CAP_NET_RAW): on | off")
	dataPlane := flag.String("data-plane", platform.Env("K8S_DATA_PLANE"), "run one data-plane role of a Kubernetes cluster's agent chart (ingress | dns | tcp | mesh) in place of the agent")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if *dataPlane != "" {
		if err := runDataPlane(ctx, strings.TrimSpace(*dataPlane), log); err != nil && ctx.Err() == nil {
			log.Error("aven data plane", "role", *dataPlane, "err", err)
			os.Exit(1)
		}
		return
	}
	if *server == "" || !strings.HasPrefix(*server, "https://") {
		log.Error("server URL must use HTTPS")
		os.Exit(1)
	}
	client, err := httpClient(*caFile)
	if err != nil {
		log.Error("TLS setup", "err", err)
		os.Exit(1)
	}
	var kube *kubernetes.Client
	if strings.EqualFold(strings.TrimSpace(*runtimeKindFlag), string(node.RuntimeKubernetes)) {
		if kube, err = startKubernetesController(ctx, log); err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Error("Kubernetes controller", "err", err)
			os.Exit(1)
		}
	}
	// Secrets created with kubectl --from-file usually keep the file's trailing newline.
	*token = strings.TrimSpace(*token)
	cred, err := loadCredentials(*config)
	if err != nil && *token != "" {
		cred, err = enroll(ctx, client, *server, *token)
		if err == nil {
			err = saveCredentials(*config, cred)
		}
	}
	if err != nil {
		log.Error("agent enrollment", "err", err)
		os.Exit(1)
	}
	runtimeKind := node.RuntimeKind(strings.TrimSpace(strings.ToLower(*runtimeKindFlag)))
	if runtimeKind != node.RuntimeDocker && runtimeKind != node.RuntimeKubernetes {
		log.Error("unsupported node runtime", "runtime", *runtimeKindFlag)
		os.Exit(1)
	}
	var docker *node.Docker
	var caddy *proxy.Caddy
	var external []string
	var v4, v6 string
	var kubernetesDNSService string
	var kubernetesDNSLog *netlog.Collector
	var kubernetesTCPProxyService string
	var kubernetesEgressPolicyEnforced, kubernetesWorkloads, kubernetesFlowLogs bool
	var kubernetesIngress *agent.KubernetesIngress
	kubernetesNamespace := strings.TrimSpace(os.Getenv("AVEN_AGENT_NAMESPACE"))
	kubernetesRelease := strings.TrimSpace(platform.Env("K8S_RELEASE"))
	if runtimeKind == node.RuntimeDocker {
		docker = &node.Docker{}
		if err := docker.Ping(ctx); err != nil {
			log.Error("docker", "err", err)
			os.Exit(1)
		}
		docker.DisableIPv6 = docker.IsDesktop(ctx)
		if err := docker.EnsureNetwork(ctx); err != nil {
			log.Error("docker network", "err", err)
			os.Exit(1)
		}
		caddy = proxy.New(proxy.Config{HTTPPort: *httpPort, HTTPSPort: *httpsPort, BindIP: *proxyBind, MetricsHosts: proxy.ParseList(*private),
			TLS: proxy.TLSMode(*tlsMode), ACMEEmail: *acmeEmail})
		if err := caddy.EnsureRunning(ctx, node.NetworkName); err != nil {
			log.Error("aven-proxy", "err", err)
			os.Exit(1)
		}
		external, err = externalUpstreams(*externalUps)
		if err != nil {
			log.Error("external upstreams", "err", err)
			os.Exit(1)
		}
		connectProxyNetworks(ctx, caddy, proxy.ParseList(*proxyNets), log)
		startEdge(ctx, caddy, docker, log)
		v4, v6 = publicIPs()
		if *ipv4 != "" {
			v4 = *ipv4
		}
		if *ipv6 != "" {
			v6 = *ipv6
		}
	} else {
		if _, err := kube.ServerVersion(); err != nil {
			log.Error("Kubernetes API", "err", err)
			os.Exit(1)
		}
		if err := kube.SetVolumeHelperImage(env("AVEN_K8S_VOLUME_HELPER_IMAGE", "busybox:1.36.1")); err != nil {
			log.Error("Kubernetes volume helper image", "err", err)
			os.Exit(1)
		}
		kubernetesTCPProxyService = strings.TrimSpace(os.Getenv("AVEN_K8S_TCP_PROXY_SERVICE_NAME"))
		if kubernetesTCPProxyService != "" {
			if err := kube.SetTCPProxyServiceName(kubernetesTCPProxyService); err != nil {
				log.Error("Kubernetes TCP proxy Service", "err", err)
				os.Exit(1)
			}
		}
		var parseErr error
		kubernetesEgressPolicyEnforced, parseErr = strconv.ParseBool(env("K8S_EGRESS_POLICY_ENFORCED", "false"))
		if parseErr != nil {
			log.Error("Kubernetes egress NetworkPolicy setting must be true or false", "err", parseErr)
			os.Exit(1)
		}
		kube.SetNetworkPolicyEgressEnforced(kubernetesEgressPolicyEnforced)
		kubernetesWorkloads, parseErr = strconv.ParseBool(env("K8S_WORKLOADS_ENABLED", "false"))
		if parseErr != nil {
			log.Error("Kubernetes workload setting must be true or false", "err", parseErr)
			os.Exit(1)
		}
		kubernetesDNSService = strings.TrimSpace(platform.Env("K8S_DNS_SERVICE_NAME"))
		kubernetesFlowLogs, parseErr = strconv.ParseBool(env("K8S_FLOW_LOGS", "false"))
		if parseErr != nil {
			log.Error("Kubernetes flow log setting must be true or false", "err", parseErr)
			os.Exit(1)
		}
		if kubernetesEgressPolicyEnforced && kubernetesDNSService == "" {
			log.Error("Kubernetes IPv6 egress enforcement requires the Aven private DNS Service")
			os.Exit(1)
		}
		if kubernetesNamespace == "" || kubernetesRelease == "" {
			log.Error("a Kubernetes controller needs AVEN_AGENT_NAMESPACE and AVEN_K8S_RELEASE")
			os.Exit(1)
		}
		kube.SetGPUResource(strings.TrimSpace(platform.Env("K8S_GPU_RESOURCE")))
		if err := setupProjectNamespaces(kube, kubernetesNamespace, true); err != nil {
			log.Error("Kubernetes project namespaces", "err", err)
			os.Exit(1)
		}
		if kubernetesDNSService != "" {
			if err := kube.SetPrivateDNSServiceName(kubernetesDNSService); err != nil {
				log.Error("Kubernetes private DNS Service", "err", err)
				os.Exit(1)
			}
			// Workload DNS goes through the DNS Pods, so their query logs are the cluster's network logs.
			kubernetesDNSLog = &netlog.Collector{NodeID: cred.NodeID, Log: log}
			kubernetesDNSLog.SetStatus(netlog.Status{Node: cred.NodeID, Active: true})
			go followKubernetesDNSLogs(ctx, kube, kubernetesNamespace, kubernetesRelease, kubernetesDNSLog)
			if kubernetesFlowLogs {
				go followKubernetesFlowLogs(ctx, kube, kubernetesNamespace, kubernetesRelease, kubernetesDNSLog)
			}
		}
		if enabled, _ := strconv.ParseBool(env("K8S_INGRESS_ENABLED", "false")); enabled {
			secret := strings.TrimSpace(platform.Env("K8S_INGRESS_ROUTES_SECRET"))
			if secret == "" {
				log.Error("Kubernetes ingress requires AVEN_K8S_INGRESS_ROUTES_SECRET")
				os.Exit(1)
			}
			kubernetesIngress = &agent.KubernetesIngress{Client: kube, Namespace: kubernetesNamespace, Release: kubernetesRelease, Secret: secret}
		}
	}
	workDir := filepath.Join(*dataDir, "work")
	if docker != nil {
		os.RemoveAll(workDir) // 이전 실행의 남은 빌드 디렉터리
	} else {
		// Interrupted PVC uploads are process-local and can be discarded at startup.
		os.RemoveAll(filepath.Join(workDir, "uploads"))
	}
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		log.Error("work dir", "err", err)
		os.Exit(1)
	}
	h := &agent.Handler{Kubernetes: kube, KubernetesNamespace: kubernetesNamespace, KubernetesRelease: kubernetesRelease, KubernetesIngressService: strings.TrimSpace(os.Getenv("AVEN_K8S_INGRESS_SERVICE_NAME")), KubernetesTCPProxyService: kubernetesTCPProxyService, Runtime: runtimeKind, WorkDir: workDir, Railpack: *railpack, RailpackFrontend: *frontend,
		Version: version, IPv4: v4, IPv6: v6, IPv6Iface: strings.TrimSpace(*ipv6Iface), Private: *private, DataDir: *dataDir, TCPBind: *proxyBind, NodeID: cred.NodeID,
		ExternalUpstreams: external}
	if caddy != nil {
		h.Proxy = caddy
	}
	if kubernetesIngress != nil {
		h.Proxy = kubernetesIngress // same typed-nil concern as Docker: Kubernetes ingress can be disabled
	}
	if docker != nil {
		// Assign only a real client: a nil *node.Docker in the interface field would pass
		// h.Docker != nil checks and panic on Kubernetes controllers.
		h.Docker = docker
	}
	if runtimeKind == node.RuntimeKubernetes {
		h.RuntimeCapabilities = []string{node.RuntimeCapabilityKubernetesObjects, node.RuntimeCapabilityKubernetesDBTools}
		if kubernetesTCPProxyService != "" {
			if err := h.StartKubernetesTCPProxy(ctx); err != nil {
				log.Error("Kubernetes TCP proxy", "err", err)
				os.Exit(1)
			}
			h.RuntimeCapabilities = append(h.RuntimeCapabilities, node.RuntimeCapabilityKubernetesTCPProxy)
		}
		if kubernetesDNSService != "" {
			h.RuntimeCapabilities = append(h.RuntimeCapabilities, node.RuntimeCapabilityKubernetesPrivateDNS, node.RuntimeCapabilityKubernetesDNSLogs)
			if kubernetesFlowLogs {
				h.RuntimeCapabilities = append(h.RuntimeCapabilities, node.RuntimeCapabilityKubernetesFlowLogs)
			}
			h.NetLog = kubernetesDNSLog
		}
		// Aven workloads need a managed namespace for owned objects and the private DNS
		// Service so environment-scoped service names resolve inside the cluster.
		if kubernetesWorkloads {
			if h.KubernetesNamespace == "" || kubernetesDNSService == "" {
				log.Error("Kubernetes Aven workloads require AVEN_AGENT_NAMESPACE and the Aven private DNS Service")
				os.Exit(1)
			}
			h.RuntimeCapabilities = append(h.RuntimeCapabilities, node.RuntimeCapabilityAvenWorkloads)
		}
		if kubernetesEgressPolicyEnforced {
			h.RuntimeCapabilities = append(h.RuntimeCapabilities, node.RuntimeCapabilityKubernetesEgress)
		}
		if kube.HelmAvailable() {
			h.RuntimeCapabilities = append(h.RuntimeCapabilities, node.RuntimeCapabilityHelmReleases)
		}
		if addr := strings.TrimSpace(os.Getenv("AVEN_K8S_BUILDKIT_ADDR")); addr != "" {
			if _, err := exec.LookPath("buildctl"); err != nil {
				log.Error("Kubernetes builds need buildctl in the controller image", "err", err)
				os.Exit(1)
			}
			h.BuildKit = &node.BuildKit{Addr: addr, TLSDir: strings.TrimSpace(os.Getenv("AVEN_K8S_BUILDKIT_TLS_DIR"))}
			h.RuntimeCapabilities = append(h.RuntimeCapabilities, node.RuntimeCapabilityKubernetesBuilds)
		}
		if advertised := strings.TrimSpace(os.Getenv("AVEN_K8S_MESH_ADDRESS")); advertised != "" {
			address, err := kubernetesMeshAddress(advertised, cred)
			if err != nil {
				log.Error("Kubernetes mesh", "err", err)
				os.Exit(1)
			}
			settings, identity := strings.TrimSpace(platform.Env("K8S_MESH_SECRET")), strings.TrimSpace(platform.Env("K8S_MESH_IDENTITY_SECRET"))
			if settings == "" || identity == "" {
				log.Error("the Kubernetes mesh needs AVEN_K8S_MESH_SECRET and AVEN_K8S_MESH_IDENTITY_SECRET")
				os.Exit(1)
			}
			setMeshIdentity(cred)
			go publishKubernetesMeshIdentity(ctx, kube, kubernetesNamespace, identity, log)
			// The server reaches the mesh Pods at the advertised address, reported as the private address.
			h.KubernetesMeshSecret, h.MeshPort, h.Private = settings, int(address.Port()), address.Addr().String()
		}
		if enabled, _ := strconv.ParseBool(env("K8S_DOMAIN_IPV6", "false")); enabled && kubernetesIngress != nil {
			h.KubernetesDomainIPv6 = true
			h.KubernetesIPv6LoadBalancerClass = strings.TrimSpace(os.Getenv("AVEN_K8S_DOMAIN_IPV6_LB_CLASS"))
			h.RuntimeCapabilities = append(h.RuntimeCapabilities, node.RuntimeCapabilityKubernetesDomainIPv6)
		}
		if kubernetesIngress != nil {
			h.RuntimeCapabilities = append(h.RuntimeCapabilities, node.RuntimeCapabilityKubernetesIngress)
			if err := startKubernetesWake(ctx, h, platform.Env("K8S_WAKE_SECRET"), log); err != nil {
				log.Error("Kubernetes wake handler", "err", err)
				os.Exit(1)
			}
		}
	} else {
		setMeshIdentity(cred)
		if gw, err := startMesh(ctx, *meshMode, *private, *meshListen, *meshProxy, *meshPort, cred, docker, log); err != nil {
			log.Warn("mesh gateway disabled", "err", err)
		} else if gw != nil {
			h.Mesh, h.MeshPort = gw, *meshPort
		}
		if !strings.EqualFold(strings.TrimSpace(*netLogs), "off") {
			h.NetLog = &netlog.Collector{NodeID: cred.NodeID, Docker: docker, Log: log}
			go h.NetLog.Run(ctx)
		}
		startWake(ctx, h, docker, log)
	}
	log.Info("aven-agent starting", "node", cred.NodeID, "server", *server, "version", version)
	updater := newSelfUpdater(client, *server, log)
	updater.watchConfirm(ctx, updateConfirmTimeout, func() {
		log.Error("updated aven-agent did not connect to the server; exiting so systemd can roll back", "timeout", updateConfirmTimeout)
		os.Exit(1)
	})
	onConnected = func() { updater.confirm(log) }
	var retry backoff
	for ctx.Err() == nil {
		started := time.Now()
		// 메인 서버가 업데이트되면 재시작하면서 연결이 끊긴다. 다시 연결하기 전에 서버의 agent 바이너리로 맞춘다(selfupdate.go).
		if updated, uerr := updater.check(ctx, log); uerr != nil {
			if ctx.Err() == nil {
				log.Warn("agent auto-update check failed; connecting with the current binary", "err", uerr)
			}
		} else if updated {
			log.Info("aven-agent updated to the server's version; exiting so systemd restarts it", "binary", updater.exe)
			os.Exit(exitRestartForUpdate)
		}
		if cred.Key == "" {
			// 옛 Bearer 비밀키만 있으면 키쌍을 만들어 인증서로 업그레이드한다(서버가 지원하지 않으면 옛 방식 유지).
			if up, uerr := upgrade(ctx, client, *server, cred); uerr == nil {
				if serr := saveCredentials(*config, up); serr != nil {
					log.Error("saving upgraded credentials", "err", serr)
					os.Exit(1)
				}
				cred = up
				setMeshIdentity(cred)
				log.Info("upgraded node credentials to a certificate", "node", cred.NodeID)
			} else if !errors.Is(uerr, errUpgradeUnsupported) {
				log.Warn("credential upgrade failed; using the legacy secret for now", "err", uerr)
			}
		}
		err := connect(ctx, client, *server, &cred, *config, h, log)
		if ctx.Err() != nil {
			break
		}
		wait := retry.next(time.Since(started))
		log.Warn("disconnected from server; managed workloads keep running", "err", err, "retry_in", wait.Round(time.Millisecond))
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
	waitLeaseRelease()
}

func httpClient(caFile string) (*http.Client, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if caFile != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, err
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("no certificates in CA file")
		}
		cfg.RootCAs = pool
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = cfg
	// 리다이렉트를 따라가지 않는다: 307/308이면 join token이나 옛 비밀키가 담긴 POST 본문이 다른 host로 다시 간다.
	// agent는 설정한 서버 URL에만 말한다.
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

func loadCredentials(path string) (credentials, error) {
	var c credentials
	var b []byte
	var err error
	if credentialSecret.kube != nil {
		b, err = readCredentialSecret()
	} else {
		b, err = os.ReadFile(path)
	}
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err == nil && (c.NodeID == "" || (c.Secret == "" && (c.Key == "" || c.Certificate == ""))) {
		err = errors.New("invalid credentials")
	}
	return c, err
}

func saveCredentials(path string, c credentials) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if credentialSecret.kube != nil {
		return writeCredentialSecret(b)
	}
	return agentpki.WriteFileAtomic(path, b)
}

var errUpgradeUnsupported = errors.New("server does not support certificate upgrade")

// register는 enroll/upgrade 요청을 보내고 응답으로 새 credentials를 만든다.
func register(ctx context.Context, client *http.Client, server, path string, req map[string]any, key []byte) (credentials, int, error) {
	var c credentials
	body, _ := json.Marshal(req)
	hr, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(server, "/")+path, strings.NewReader(string(body)))
	if err != nil {
		return c, 0, err
	}
	hr.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(hr)
	if err != nil {
		return c, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return c, resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var r struct {
		NodeID      string `json:"node_id"`
		Certificate string `json:"certificate"`
		CA          string `json:"ca"`
		Secret      string `json:"secret"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&r); err != nil {
		return c, 200, err
	}
	if r.Certificate == "" { // 인증서를 모르는 옛 서버: Bearer 비밀키
		c = credentials{NodeID: r.NodeID, Secret: r.Secret}
	} else {
		c = credentials{NodeID: r.NodeID, Key: string(key), Certificate: r.Certificate, CA: r.CA}
	}
	if err := checkIssued(c, time.Now()); err != nil {
		return credentials{}, 200, err
	}
	return c, 200, nil
}

func enroll(ctx context.Context, client *http.Client, server, token string) (credentials, error) {
	priv, keyPEM, err := agentpki.GenerateKey()
	if err != nil {
		return credentials{}, err
	}
	c, status, err := register(ctx, client, server, "/api/agent/enroll", map[string]any{
		"token": token, "name": hostname(), "public_key": agentpki.EncodePublicKey(priv.Public().(ed25519.PublicKey)),
	}, keyPEM)
	if err != nil {
		return c, fmt.Errorf("enrollment %w", err)
	}
	_ = status
	return c, nil
}

func upgrade(ctx context.Context, client *http.Client, server string, old credentials) (credentials, error) {
	priv, keyPEM, err := agentpki.GenerateKey()
	if err != nil {
		return credentials{}, err
	}
	c, status, err := register(ctx, client, server, "/api/agent/upgrade", map[string]any{
		"node_id": old.NodeID, "secret": old.Secret, "public_key": agentpki.EncodePublicKey(priv.Public().(ed25519.PublicKey)),
	}, keyPEM)
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return c, errUpgradeUnsupported
	}
	if err == nil && c.Key == "" {
		err = errors.New("server returned no certificate")
	}
	if err == nil && c.NodeID != old.NodeID {
		err = fmt.Errorf("server returned a certificate for node %s, expected %s", c.NodeID, old.NodeID)
	}
	return c, err
}

// authenticate는 연결 직후 서버의 nonce 챌린지에 개인키로 서명한다.
// audience는 이 agent가 접속하려고 설정한 서버 host다(서버가 알려 주는 값이 아니라서, 다른 서버가 이 서명을 중계할 수 없다).
func authenticate(ctx context.Context, conn *websocket.Conn, cred *credentials, audience string) error {
	priv, err := agentpki.ParsePrivateKey([]byte(cred.Key))
	if err != nil {
		return fmt.Errorf("private key: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	conn.SetReadLimit(agentprotocol.MaxAuthMessageBytes)
	var msg agentprotocol.Message
	_, data, err := conn.Read(ctx)
	if err == nil {
		err = json.Unmarshal(data, &msg)
	}
	var ch agentprotocol.AuthChallenge
	if err != nil || msg.Operation != agentprotocol.OpAuthChallenge || json.Unmarshal(msg.Payload, &ch) != nil || ch.Nonce == "" {
		return errors.New("server sent no authentication challenge")
	}
	payload, _ := json.Marshal(agentprotocol.AuthResponse{Certificate: cred.Certificate, Signature: agentpki.Sign(priv, cred.NodeID, audience, ch.Nonce)})
	out, _ := json.Marshal(agentprotocol.Message{Operation: agentprotocol.OpAuthResponse, Payload: payload})
	if err := conn.Write(ctx, websocket.MessageText, out); err != nil {
		return err
	}
	_, data, err = conn.Read(ctx)
	if err == nil {
		err = json.Unmarshal(data, &msg)
	}
	if err != nil || msg.Operation != agentprotocol.OpAuthOK {
		return errors.New("server rejected the node certificate")
	}
	conn.SetReadLimit(agentprotocol.MaxMessageBytes)
	return nil
}

// acceptRenewal은 서버가 연결 중에 밀어 준 새 인증서를 검증하고 저장한다(같은 키, 같은 node ID(CN과 URI SAN), 지금 유효하고
// 고정해 둔 CA가 서명한 것만). 지금 인증서보다 먼저 만료되는 인증서로 되돌리지 않는다.
func acceptRenewal(cred *credentials, path string, certPEM string) error {
	var roots *x509.CertPool
	if cred.CA != "" {
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM([]byte(cred.CA)) {
			return errors.New("invalid pinned CA")
		}
	}
	if err := checkNodeCert(*cred, roots, certPEM, time.Now()); err != nil {
		return fmt.Errorf("renewed %w", err)
	}
	if cur, err := agentpki.ParseCert([]byte(cred.Certificate)); err == nil {
		if next, _ := agentpki.ParseCert([]byte(certPEM)); next != nil && next.NotAfter.Before(cur.NotAfter) {
			return errors.New("renewed certificate expires before the current one")
		}
	}
	next := *cred
	next.Certificate = certPEM
	if err := saveCredentials(path, next); err != nil {
		return err
	}
	*cred = next
	setMeshIdentity(next)
	return nil
}

// onConnected는 서버와 연결이 맺어질 때마다 불린다(자동 업데이트 확인).
var onConnected func()

func connect(ctx context.Context, client *http.Client, server string, cred *credentials, credPath string, h *agent.Handler, log *slog.Logger) error {
	wsURL := "wss://" + strings.TrimPrefix(strings.TrimRight(server, "/"), "https://") + "/api/agent/connect"
	opts := &websocket.DialOptions{HTTPClient: client}
	if cred.Key == "" { // 옛 방식(서버가 업그레이드를 지원하지 않을 때)
		opts.HTTPHeader = http.Header{"Authorization": []string{"Bearer " + cred.NodeID + ":" + cred.Secret}}
	}
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	conn, _, err := websocket.Dial(dctx, wsURL, opts)
	cancel()
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(agentprotocol.MaxMessageBytes)
	if cred.Key != "" {
		u, err := url.Parse(server)
		if err != nil {
			return err
		}
		if err := authenticate(ctx, conn, cred, u.Host); err != nil {
			return err
		}
	}
	log.Info("connected to server", "node", cred.NodeID, "auth", map[bool]string{true: "certificate", false: "legacy-bearer"}[cred.Key != ""])
	if onConnected != nil {
		onConnected()
	}
	peer := &agentprotocol.Peer{Conn: conn}
	cctx, stop := context.WithCancel(ctx)
	defer stop()
	// 서버가 사라졌는지 확인한다(반쯤 끊긴 연결이면 다시 연결).
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-cctx.Done():
				return
			case <-t.C:
				pctx, c := context.WithTimeout(cctx, 10*time.Second)
				err := conn.Ping(pctx)
				c()
				if err != nil && cctx.Err() == nil {
					log.Warn("server heartbeat failed; reconnecting", "err", err)
					conn.CloseNow()
					return
				}
			}
		}
	}()
	return h.Serve(cctx, func(ctx context.Context) ([]byte, error) {
		for {
			_, b, err := conn.Read(ctx)
			if err != nil {
				return nil, err
			}
			var m agentprotocol.Message
			if json.Unmarshal(b, &m) == nil && m.Operation == agentprotocol.OpCertRenew {
				var r agentprotocol.CertRenew
				if json.Unmarshal(m.Payload, &r) == nil {
					if err := acceptRenewal(cred, credPath, r.Certificate); err != nil {
						log.Warn("ignoring certificate renewal", "err", err)
					} else {
						log.Info("node certificate renewed")
					}
				}
				continue
			}
			return b, nil
		}
	}, peer.Write)
}

// publicIPs는 외부로 나가는 경로의 출발 주소를 찾는다(패킷은 보내지 않는다). 사설 주소면 비운다.
func publicIPs() (v4, v6 string) {
	probe := func(network, addr string) string {
		c, err := net.Dial(network, addr)
		if err != nil {
			return ""
		}
		defer c.Close()
		ip := c.LocalAddr().(*net.UDPAddr).IP
		if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			return ""
		}
		return ip.String()
	}
	return probe("udp4", "1.1.1.1:53"), probe("udp6", "[2606:4700:4700::1111]:53")
}

func hostname() string { s, _ := os.Hostname(); return s }
