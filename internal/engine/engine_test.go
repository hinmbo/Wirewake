package engine

import (
	"errors"
	"io"
	"net/netip"
	"reflect"
	"testing"
	"time"

	"wirewake/internal/capture"
	"wirewake/internal/dissect"
	"wirewake/internal/model"
)

var (
	t0   = time.Unix(1000, 0)
	pcM  = dissect.MAC{2, 0, 0, 0, 0, 2}
	gwM  = dissect.MAC{2, 0, 0, 0, 0, 1}
	pc   = netip.MustParseAddr("192.168.1.10")
	gw   = netip.MustParseAddr("192.168.1.1")
	web  = netip.MustParseAddr("203.0.113.5")
	web2 = netip.MustParseAddr("198.51.100.9")
)

func pkt(at time.Duration, sm, dm dissect.MAC, s, d netip.Addr, sp, dp uint16, n int) dissect.Record {
	return dissect.Record{TS: t0.Add(at), Length: n, SrcMAC: sm, DstMAC: dm, SrcIP: s, DstIP: d,
		Proto: dissect.ProtoTCP, SrcPort: sp, DstPort: dp}
}

func find(s model.Snapshot, ip string) *model.HostNode {
	for i := range s.Hosts {
		for _, a := range s.Hosts[i].IPs {
			if a == ip {
				return &s.Hosts[i]
			}
		}
	}
	return nil
}

func TestGatewayInferenceKeepsRemoteHostsDistinct(t *testing.T) {
	e := New(Config{})
	e.Process(pkt(0, pcM, gwM, pc, web, 40000, 443, 100))
	e.Process(pkt(1, gwM, pcM, web, pc, 443, 40000, 900))
	e.Process(pkt(2, gwM, pcM, web2, pc, 443, 40001, 900))
	e.Process(pkt(3, pcM, gwM, pc, gw, 5000, 53, 60)) // gateway reveals its address
	s := e.Tick(t0.Add(time.Second))

	if len(s.Hosts) != 4 {
		t.Fatalf("want pc, gateway and two remote hosts, got %d: %+v", len(s.Hosts), s.Hosts)
	}
	g := find(s, "192.168.1.1")
	if g == nil || g.Role != model.RoleGateway || g.SubnetID != "192.168.1.0/24" {
		t.Fatalf("gateway not merged and inferred: %+v", g)
	}
	if w := find(s, "203.0.113.5"); w.Role != model.RoleWAN || len(w.MACs) != 0 {
		t.Fatalf("remote host must not inherit the router MAC: %+v", w)
	}
}

func TestRepliesShareOneEdge(t *testing.T) {
	e := New(Config{})
	e.Process(pkt(0, gwM, pcM, web, pc, 443, 40000, 900)) // capture starts mid-stream
	e.Process(pkt(1, pcM, gwM, pc, web, 40000, 443, 100))
	s := e.Tick(t0.Add(time.Second))
	if len(s.Flows) != 1 {
		t.Fatalf("want 1 flow, got %+v", s.Flows)
	}
	f := s.Flows[0]
	if f.Port != 443 || f.FwdBytes != 100 || f.RevBytes != 900 || f.DstNode != "ip:203.0.113.5" {
		t.Fatalf("bad orientation: %+v", f)
	}
}

func TestRatesBurstsAndDecay(t *testing.T) {
	e := New(Config{FlowTTL: 10 * time.Second, HostTTL: 20 * time.Second})
	e.Tick(t0)
	var s model.Snapshot
	for i := 0; i < 40; i++ { // 100 packets/s of 1000 B for 10 s
		for j := 0; j < 25; j++ {
			e.Process(pkt(time.Duration(i*250+j*10)*time.Millisecond, pcM, gwM, pc, web, 40000, 443, 1000))
		}
		s = e.Tick(t0.Add(time.Duration(i+1) * 250 * time.Millisecond))
	}
	f := s.Flows[0]
	if f.PPS < 95 || f.PPS > 105 || f.BPS < 95_000 || f.BPS > 105_000 {
		t.Fatalf("rates off: pps=%v bps=%v", f.PPS, f.BPS)
	}
	if len(s.Bursts) != 1 || s.Bursts[0].Direction != "forward" || s.Bursts[0].Intensity <= 0.5 {
		t.Fatalf("bursts: %+v", s.Bursts)
	}
	paused := e.Tick(t0.Add(10 * time.Second))
	if paused.Flows[0].BPS != f.BPS || len(paused.Bursts) != 0 {
		t.Fatalf("a frozen clock must not decay or burst: %+v", paused.Flows[0])
	}
	s = e.Tick(t0.Add(18 * time.Second))
	if len(s.Flows) != 1 || s.Flows[0].BPS >= f.BPS/10 {
		t.Fatalf("quiet flow should decay: %+v", s.Flows)
	}
	s = e.Tick(t0.Add(40 * time.Second))
	if len(s.Flows) != 0 {
		t.Fatal("flow should be pruned")
	}
	s = e.Tick(t0.Add(41 * time.Second))
	for _, h := range s.Hosts {
		if h.Role != model.RoleGateway {
			t.Fatalf("stale host survived: %+v", h)
		}
	}
}

func TestLimitsBoundMemory(t *testing.T) {
	e := New(Config{MaxHosts: 50, MaxFlows: 20})
	for i := 0; i < 1000; i++ {
		a := netip.AddrFrom4([4]byte{203, 0, byte(i >> 8), byte(i)})
		e.Process(pkt(0, gwM, pcM, a, pc, 443, uint16(i), 60))
	}
	s := e.Tick(t0)
	if s.Totals.Hosts > 50 || s.Totals.Flows > 20 || s.Totals.Dropped == 0 {
		t.Fatalf("limits not enforced: %+v", s.Totals)
	}
}

func TestSyntheticIsDeterministic(t *testing.T) {
	run := func() model.Snapshot {
		e := New(Config{})
		src := capture.NewSynthetic(1, 200, 8, 20*time.Second)
		var last time.Time
		var s model.Snapshot
		for {
			f, err := src.Next()
			if errors.Is(err, io.EOF) {
				return s
			}
			r, ok := dissect.Decode(f)
			if !ok {
				t.Fatal("synthetic frame did not decode")
			}
			e.Process(r)
			if r.TS.Sub(last) >= 250*time.Millisecond {
				s, last = e.Tick(r.TS), r.TS
			}
		}
	}
	a, b := run(), run()
	if !reflect.DeepEqual(a, b) {
		t.Fatal("same seed produced different snapshots")
	}
	if g := find(a, "10.0.0.1"); g == nil || g.Role != model.RoleGateway {
		t.Fatalf("synthetic gateway: %+v", g)
	}
}

func BenchmarkProcess(b *testing.B) {
	src := capture.NewSynthetic(1, 1000, 100, time.Hour)
	recs := make([]dissect.Record, 4096)
	for i := range recs {
		f, _ := src.Next()
		recs[i], _ = dissect.Decode(f)
	}
	e := New(Config{})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.Process(recs[i%len(recs)])
	}
}

func BenchmarkTick(b *testing.B) {
	e := New(Config{FlowTTL: time.Hour})
	for i := 0; i < 6000; i++ {
		a := netip.AddrFrom4([4]byte{203, 0, byte(i / 12 >> 8), byte(i / 12)})
		e.Process(pkt(0, gwM, pcM, a, pc, uint16(1+i%12), 40000, 60))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.Tick(t0.Add(time.Duration(i) * time.Millisecond))
	}
}

// A LAN machine with a public IPv6 address must not turn into a gateway.
func TestGlobalIPv6HostIsNotARouter(t *testing.T) {
	lan := netip.MustParseAddr("2001:db8:1:2::10")
	far := netip.MustParseAddr("2001:db8:ffff::1")
	for _, inboundFirst := range []bool{false, true} {
		out := pkt(0, pcM, gwM, lan, far, 40000, 443, 100)
		out.OnLink = true // hop limit 64, as dissect would report
		in := pkt(0, gwM, pcM, far, lan, 443, 40000, 900)
		e := New(Config{})
		if inboundFirst {
			e.Process(in)
		}
		e.Process(out)
		e.Process(in)
		s := e.Tick(t0)
		h := find(s, lan.String())
		if h == nil || h.Role != model.RoleLAN || h.SubnetID == model.ZoneWAN || len(h.MACs) != 1 {
			t.Fatalf("inboundFirst=%v: LAN host: %+v", inboundFirst, h)
		}
		if w := find(s, far.String()); w == nil || w.Role != model.RoleWAN {
			t.Fatalf("inboundFirst=%v: remote host: %+v", inboundFirst, w)
		}
		gateways := 0
		for _, n := range s.Hosts {
			if n.Role == model.RoleGateway {
				gateways++
			}
		}
		if gateways != 1 || len(s.Flows) != 1 {
			t.Fatalf("inboundFirst=%v: %d gateways, %d flows: %+v", inboundFirst, gateways, len(s.Flows), s.Hosts)
		}
	}
}

// A capture host with a public address is still local when its subnet is known.
func TestAttachedPublicSubnetIsLocal(t *testing.T) {
	me := netip.MustParseAddr("198.51.100.20")
	e := New(Config{LocalNets: []netip.Prefix{netip.MustParsePrefix("198.51.100.0/25")}})
	e.Process(pkt(0, pcM, gwM, me, web, 40000, 443, 100))
	e.Process(pkt(1, gwM, pcM, web, me, 443, 40000, 900))
	s := e.Tick(t0)
	h := find(s, me.String())
	if h == nil || h.Role != model.RoleLAN || h.SubnetID != "198.51.100.0/25" {
		t.Fatalf("%+v", h)
	}
}
