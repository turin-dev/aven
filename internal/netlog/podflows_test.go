package netlog

import (
	"context"
	"encoding/binary"
	"net/netip"
	"regexp"
	"testing"
	"time"
)

type frame struct {
	data     []byte
	outgoing bool
}

type fakePodCapture struct{ frames chan frame }

func (f *fakePodCapture) ReadDirection(buf []byte) (int, int, bool, error) {
	select {
	case fr := <-f.frames:
		return copy(buf, fr.data), len(fr.data), fr.outgoing, nil
	case <-time.After(10 * time.Millisecond):
		return 0, 0, false, nil
	}
}

func (f *fakePodCapture) Close() error { return nil }

// tcpFrame builds an Ethernet IPv4 TCP frame with flags and payload bytes.
func tcpFrame(src, dst netip.Addr, sport, dport uint16, flags uint8, payload int) []byte {
	b := make([]byte, 14+20+20+payload)
	binary.BigEndian.PutUint16(b[12:], 0x0800)
	ip := b[14:]
	ip[0] = 0x45
	binary.BigEndian.PutUint16(ip[2:], uint16(20+20+payload))
	ip[9] = protoTCP
	copy(ip[12:16], src.AsSlice())
	copy(ip[16:20], dst.AsSlice())
	tcp := ip[20:]
	binary.BigEndian.PutUint16(tcp[0:], sport)
	binary.BigEndian.PutUint16(tcp[2:], dport)
	tcp[12] = 5 << 4
	tcp[13] = flags
	return b
}

// A connection between two Pods of the same node is seen on both Pod interfaces; it is recorded
// once, with each packet counted once.
func TestPodFlowsCountsLocalTrafficOnce(t *testing.T) {
	client, server := netip.MustParseAddr("10.244.1.5"), netip.MustParseAddr("10.244.1.6")
	ifaces := map[string]*fakePodCapture{"vethclient": {frames: make(chan frame, 16)}, "vethserver": {frames: make(chan frame, 16)}}
	events := make(chan Event, 4)
	flows := &PodFlows{
		Interfaces: regexp.MustCompile("^lo$"),
		Endpoints: func(context.Context) (map[netip.Addr]Endpoint, map[netip.Addr]bool, error) {
			return map[netip.Addr]Endpoint{
				client: {Kind: "service", ServiceID: "svc_web", EnvironmentID: "env_a"},
				server: {Kind: "service", ServiceID: "svc_db", EnvironmentID: "env_a"},
			}, map[netip.Addr]bool{client: true, server: true}, nil
		},
		Emit: func(e Event) { events <- e },
	}
	flows.open = func(name string) (directionalCapture, error) { return ifaces[name], nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan capturedPacket, 64)
	go readPodInterface(ctx, ifaces["vethclient"], out)
	go readPodInterface(ctx, ifaces["vethserver"], out)
	send := func(src, dst netip.Addr, sport, dport uint16, flags uint8, payload int) {
		data := tcpFrame(src, dst, sport, dport, flags, payload)
		// The sender's interface receives the frame; the receiver's interface sends it.
		sender, receiver := ifaces["vethclient"], ifaces["vethserver"]
		if src == server {
			sender, receiver = receiver, sender
		}
		sender.frames <- frame{data: data}
		receiver.frames <- frame{data: data, outgoing: true}
	}
	send(client, server, 40000, 5432, tcpSYN, 0)
	send(server, client, 5432, 40000, tcpSYN|tcpACK, 0)
	send(client, server, 40000, 5432, tcpACK, 100)
	send(client, server, 40000, 5432, tcpFIN|tcpACK, 0)
	send(server, client, 5432, 40000, tcpFIN|tcpACK, 0)

	endpoints, local, _ := flows.Endpoints(ctx)
	tracker := Tracker{NoDNS: true, Emit: flows.Emit, Classify: func(a netip.Addr) Endpoint { return endpoints[a] }}
	deadline := time.After(2 * time.Second)
	for seen := 0; seen < 10; {
		select {
		case cp := <-out:
			seen++
			if !duplicateFrame(cp, local) {
				tracker.Packet(cp.packet, time.Now())
			}
		case <-deadline:
			t.Fatalf("saw %d of 10 frames", seen)
		}
	}
	select {
	case e := <-events:
		if e.Flow == nil || e.Flow.ServiceID != "svc_web" || e.Flow.Environment != "env_a" || e.Flow.Packets != 5 || e.Flow.BytesSent != 3*40+100 {
			t.Fatalf("flow = %+v", e.Flow)
		}
	case <-time.After(time.Second):
		t.Fatal("no flow recorded")
	}
	select {
	case e := <-events:
		t.Fatalf("recorded a second event: %+v", e.Flow)
	default:
	}
}
