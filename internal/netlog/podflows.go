package netlog

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"regexp"
	"sync"
	"time"
)

// PodFlows records the connections of Aven workload Pods on one Kubernetes node. It captures on
// the host side of every Pod interface whose name matches Interfaces. Each packet is counted once:
// on the interface of the Pod that sent it, or, for a packet from outside the node, on the
// interface of the Pod that receives it. DNS is left to the private DNS server's query log.
type PodFlows struct {
	Interfaces *regexp.Regexp
	// Endpoints returns the Aven workload Pods by address and the addresses of all Pods on this node.
	Endpoints func(ctx context.Context) (map[netip.Addr]Endpoint, map[netip.Addr]bool, error)
	Emit      func(Event)
	Log       *slog.Logger
	// open is replaced in tests.
	open func(ifname string) (directionalCapture, error)
}

// directionalCapture is a capture that also says whether a frame left the host on the interface.
type directionalCapture interface {
	ReadDirection(buf []byte) (n, wire int, outgoing bool, err error)
	Close() error
}

type capturedPacket struct {
	packet   Packet
	outgoing bool
}

// Run captures until ctx ends. It calls ready after the first look at the interfaces.
func (p *PodFlows) Run(ctx context.Context, ready func()) {
	if p.open == nil {
		p.open = openDirectionalCapture
	}
	packets := make(chan capturedPacket, 4096)
	var tracker Tracker
	tracker.NoDNS = true
	var mu sync.RWMutex
	endpoints, local := map[netip.Addr]Endpoint{}, map[netip.Addr]bool{}
	tracker.Classify = func(a netip.Addr) Endpoint {
		mu.RLock()
		ep, ok := endpoints[a.Unmap()]
		mu.RUnlock()
		if ok {
			return ep
		}
		return addressKind(a)
	}
	tracker.Emit = p.Emit
	refresh := func() {
		next, nextLocal, err := p.Endpoints(ctx)
		if err != nil {
			p.log().Warn("read the Pods for flow logs", "err", err)
			return
		}
		mu.Lock()
		endpoints, local = next, nextLocal
		mu.Unlock()
	}
	refresh()
	running := map[string]context.CancelFunc{}
	p.syncInterfaces(ctx, running, packets)
	ready()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	seconds := 0
	for {
		select {
		case <-ctx.Done():
			tracker.Flush(time.Now())
			return
		case cp := <-packets:
			mu.RLock()
			duplicate := duplicateFrame(cp, local)
			mu.RUnlock()
			if !duplicate {
				tracker.Packet(cp.packet, time.Now())
			}
		case now := <-tick.C:
			tracker.Sweep(now)
			if seconds++; seconds%5 == 0 {
				refresh()
				p.syncInterfaces(ctx, running, packets)
			}
		}
	}
}

// syncInterfaces captures on new Pod interfaces and stops on removed ones.
func (p *PodFlows) syncInterfaces(ctx context.Context, running map[string]context.CancelFunc, out chan<- capturedPacket) {
	interfaces, err := net.Interfaces()
	if err != nil {
		p.log().Warn("list network interfaces", "err", err)
		return
	}
	present := map[string]bool{}
	for _, ifc := range interfaces {
		if !p.Interfaces.MatchString(ifc.Name) || ifc.Flags&net.FlagUp == 0 {
			continue
		}
		present[ifc.Name] = true
		if running[ifc.Name] != nil {
			continue
		}
		capture, err := p.open(ifc.Name)
		if err != nil {
			p.log().Warn("capture on a Pod interface", "interface", ifc.Name, "err", err)
			continue
		}
		captureCtx, stop := context.WithCancel(ctx)
		running[ifc.Name] = stop
		go readPodInterface(captureCtx, capture, out)
	}
	for name, stop := range running {
		if !present[name] {
			stop()
			delete(running, name)
		}
	}
}

func readPodInterface(ctx context.Context, capture directionalCapture, out chan<- capturedPacket) {
	defer capture.Close()
	buf := make([]byte, 2048)
	for ctx.Err() == nil {
		n, wire, outgoing, err := capture.ReadDirection(buf)
		if err != nil {
			return // The interface went away with its Pod.
		}
		if n == 0 {
			continue
		}
		if packet, ok := ParseFrame(buf[:n], wire); ok {
			packet.Payload = nil
			select {
			case out <- capturedPacket{packet: packet, outgoing: outgoing}:
			default: // The tracker is behind: drop rather than block the capture.
			}
		}
	}
}

func (p *PodFlows) log() *slog.Logger {
	if p.Log == nil {
		return slog.Default()
	}
	return p.Log
}

// duplicateFrame reports whether a frame was already counted: a frame the host sends to a Pod
// was counted on the sending Pod's interface when the sender runs on this node.
func duplicateFrame(cp capturedPacket, local map[netip.Addr]bool) bool {
	return cp.outgoing && local[cp.packet.Src.Unmap()]
}

// addressKind classifies an address that is not an Aven workload.
func addressKind(a netip.Addr) Endpoint {
	a = a.Unmap()
	switch {
	case a.IsLoopback() || a.IsLinkLocalUnicast():
		return Endpoint{Kind: "host"}
	case a.IsPrivate() || cgnat.Contains(a):
		return Endpoint{Kind: "private"}
	case a.IsGlobalUnicast():
		return Endpoint{Kind: "internet"}
	}
	return Endpoint{Kind: "unknown"}
}

// RecordFlow adds a connection seen outside this collector's capture, such as by a Kubernetes
// node's flow Pod.
func (c *Collector) RecordFlow(f Flow) { c.record(Event{Kind: "network", Flow: &f}) }
