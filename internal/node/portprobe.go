package node

import (
	"context"
	"encoding/binary"
	"strings"
	"sync"
	"time"
)

// Windows 호스트의 포트 감지: Docker Desktop의 Linux VM 안에 있는 /proc는 호스트에서 열 수 없다.
// 대상 컨테이너의 network namespace에 붙은 짧은 컨테이너로 /proc/net/tcp{,6}를 읽는다.
// 대상 이미지에 셸이 없어도 되고, 대상 컨테이너 안에서는 아무것도 실행하지 않는다.

const (
	// maxProbeContainers는 한 번에 확인하는 replica 수다. 읽을 때마다 컨테이너를 띄우므로 /proc를 직접 읽을 때보다 적다.
	maxProbeContainers = 2
	portProbeTTL       = 20 * time.Second
	portProbeTimeout   = 20 * time.Second
)

func portProbeArgs(image, container string) []string {
	return []string{"run", "--rm", "--pull", "never", "--network", "container:" + container,
		"--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--user", "65534:65534",
		"--memory", "32m", "--pids-limit", "16", "--log-driver", "none", "--entrypoint", "sh", image,
		"-c", "cat /proc/net/tcp && { cat /proc/net/tcp6 2>/dev/null || true; }"}
}

func (d *Docker) probeListeners(ctx context.Context, name string, _ int) ([]Listener, error) {
	out, err := run(ctx, nil, nil, d.bin(), portProbeArgs(d.PortProbeImage, name)...)
	if err != nil {
		return nil, err
	}
	return ParseProcNetTCP(strings.NewReader(out), binary.NativeEndian)
}

func probeInstancePorts(ctx context.Context, d containerLister, instanceID string, read func(context.Context, string, int) ([]Listener, error)) (*ListeningPorts, error) {
	return instancePorts(ctx, d, instanceID, maxProbeContainers, read)
}

// portProbeCache는 화면이 자주 새로 읽어도 컨테이너를 매번 띄우지 않게 결과를 잠시 갖고 있는다.
// 같은 인스턴스의 동시 요청은 확인 하나를 같이 기다린다.
type portProbeCache struct {
	mu      sync.Mutex
	entries map[string]*portProbeEntry
}

type portProbeEntry struct {
	done  chan struct{} // 확인이 끝나면 닫힌다
	until time.Time     // done 뒤에만 읽는다
	ports *ListeningPorts
	err   error
}

func (e *portProbeEntry) expired(now time.Time) bool {
	select {
	case <-e.done:
		return !now.Before(e.until)
	default:
		return false
	}
}

// get의 확인은 호출자보다 오래 살 수 있다. 호출자가 먼저 시간 초과로 돌아가도 다음 요청이 그 결과를 쓴다.
func (c *portProbeCache) get(ctx context.Context, key string, probe func(context.Context) (*ListeningPorts, error)) (*ListeningPorts, error) {
	c.mu.Lock()
	now := time.Now()
	for k, e := range c.entries {
		if e.expired(now) {
			delete(c.entries, k)
		}
	}
	e := c.entries[key]
	if e == nil {
		e = &portProbeEntry{done: make(chan struct{})}
		if c.entries == nil {
			c.entries = map[string]*portProbeEntry{}
		}
		c.entries[key] = e
		go func() {
			pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), portProbeTimeout)
			defer cancel()
			e.ports, e.err = probe(pctx)
			if e.err == nil && e.ports.Containers > 0 { // 실패와 '컨테이너 없음'은 다음 요청에서 바로 다시 본다
				e.until = time.Now().Add(portProbeTTL)
			}
			close(e.done)
		}()
	}
	c.mu.Unlock()
	select {
	case <-e.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if e.err != nil {
		return nil, e.err
	}
	out := *e.ports
	out.Ports = append([]int{}, e.ports.Ports...)
	out.Loopback = append([]int{}, e.ports.Loopback...)
	return &out, nil
}
