package node

import (
	"context"
	"encoding/binary"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPortProbeArgsAreConfined(t *testing.T) {
	args := strings.Join(portProbeArgs("caddy:2-alpine", "aven-web-a"), " ")
	for _, want := range []string{"--rm", "--pull never", "--network container:aven-web-a", "--read-only", "--cap-drop ALL", "--user 65534:65534"} {
		if !strings.Contains(args, want) {
			t.Errorf("args lack %q: %s", want, args)
		}
	}
}

func TestProbeInstancePortsLimitsContainers(t *testing.T) {
	f := &fakeLister{managed: map[string]map[string]string{}, pids: map[string]int{}}
	for _, n := range []string{"a", "b", "c", "d"} {
		f.managed[n] = map[string]string{LabelInstance: "ins_x", LabelRole: RoleApp}
		f.pids[n] = 10
	}
	f.pids["a"] = 0 // stopped
	var read []string
	got, err := probeInstancePorts(context.Background(), f, "ins_x", func(_ context.Context, name string, _ int) ([]Listener, error) {
		read = append(read, name)
		return ParseProcNetTCP(strings.NewReader(fixtureTCP+fixtureTCP6), binary.LittleEndian)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(read, []string{"b", "c"}) || got.Containers != 2 || !reflect.DeepEqual(got.Ports, []int{25, 3000, 4318, 8080}) {
		t.Fatalf("read %v, got %+v", read, got)
	}
}

func TestPortProbeCache(t *testing.T) {
	var c portProbeCache
	var mu sync.Mutex
	calls := 0
	release := make(chan struct{})
	probe := func(context.Context) (*ListeningPorts, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		<-release
		return &ListeningPorts{Ports: []int{8080}, Loopback: []int{}, Containers: 1}, nil
	}
	// The first caller gives up. The probe goes on and serves the next callers.
	short, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if _, err := c.get(short, "x", probe); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	close(release)
	for range 3 {
		got, err := c.get(context.Background(), "x", probe)
		if err != nil || got.Ports[0] != 8080 {
			t.Fatalf("%+v %v", got, err)
		}
		got.Ports[0] = 1 // callers get their own copy
	}
	if calls != 1 {
		t.Fatalf("%d probes, want 1", calls)
	}
	// Errors are not kept.
	fails := 0
	for range 2 {
		if _, err := c.get(context.Background(), "y", func(context.Context) (*ListeningPorts, error) { fails++; return nil, errors.New("no") }); err == nil {
			t.Fatal("error lost")
		}
	}
	if fails != 2 {
		t.Fatalf("%d failing probes, want 2", fails)
	}
}
