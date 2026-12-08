package engine

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"wirewake/internal/asn"
	"wirewake/internal/dissect"
)

func TestNewDeviceAlerts(t *testing.T) {
	var saved []Known
	var learned bool
	e := New(Config{Learn: 10 * time.Second, Save: func(l []Known, done bool) { saved, learned = l, done }})
	addr := func(n byte) netip.Addr { return netip.AddrFrom4([4]byte{192, 168, 1, n}) }
	say := func(at int, m dissect.MAC, n byte) {
		e.Process(pkt(time.Duration(at)*time.Second, m, gwM, addr(n), web, 40000, 443, 100))
	}
	say(0, pcM, 10)
	s := e.Tick(t0)
	if s.Learning != 10 || len(s.Alerts) != 0 {
		t.Fatalf("start: %v %v", s.Learning, s.Alerts)
	}
	early := dissect.MAC{0x00, 1, 2, 3, 4, 5}
	say(5, early, 11)
	if s = e.Tick(t0.Add(5 * time.Second)); len(s.Alerts) != 0 || learned {
		t.Fatalf("alert while learning: %+v", s.Alerts)
	}
	e.Tick(t0.Add(11 * time.Second))
	late := dissect.MAC{0x02, 9, 9, 9, 9, 9} // locally administered
	say(12, late, 12)
	say(12, pcM, 10)
	s = e.Tick(t0.Add(12 * time.Second))
	if len(s.Alerts) != 1 || s.Alerts[0].MAC != late.String() || !s.Alerts[0].Random || !learned {
		t.Fatalf("alerts %+v learned %v", s.Alerts, learned)
	}
	if h := find(s, addr(12).String()); h == nil || !h.NewDevice {
		t.Fatalf("host not flagged: %+v", h)
	}
	if s = e.Tick(t0.Add(13 * time.Second)); len(s.Alerts) != 1 {
		t.Fatalf("repeated alert: %+v", s.Alerts)
	}
	// The remote server is behind the gateway and must never count as a device.
	if len(saved) != 4 || len(s.Devices) != 4 || s.DeviceCount != 4 { // pc, early, late, gateway
		t.Fatalf("saved %v listed %+v", saved, s.Devices)
	}
	if d := s.Devices[0]; d.MAC != late.String() || !d.New || d.First != 1012 || d.HostID == "" {
		t.Fatalf("new device should head the list: %+v", d)
	}

	// Forgetting removes it, and it stays gone until it sends again.
	e.Forget(late.String())
	e.Forget("not a device")
	s = e.Tick(t0.Add(14 * time.Second))
	if len(s.Alerts) != 0 || len(s.Devices) != 3 || len(saved) != 3 {
		t.Fatalf("after forget: %+v %+v", s.Alerts, s.Devices)
	}
	// Traffic towards it is not the device speaking.
	e.Process(pkt(15*time.Second, gwM, late, web, addr(12), 443, 40000, 100))
	if s = e.Tick(t0.Add(15 * time.Second)); len(s.Alerts) != 0 {
		t.Fatalf("alerted without hearing it: %+v", s.Alerts)
	}
	say(16, late, 12)
	if s = e.Tick(t0.Add(16 * time.Second)); len(s.Alerts) != 1 || s.Alerts[0].ID != 2 {
		t.Fatalf("no alert on return: %+v", s.Alerts)
	}

	// A replay restart keeps what was saved.
	e.Reset()
	say(0, late, 12)
	if s = e.Tick(t0); s.Learning != 0 || len(s.Alerts) != 0 || len(s.Devices) != 4 {
		t.Fatalf("after reset: %v %+v %+v", s.Learning, s.Alerts, s.Devices)
	}

	// Forgetting during learning still alerts.
	e = New(Config{Learn: 10 * time.Second})
	say(0, pcM, 10)
	e.Tick(t0)
	e.Forget(pcM.String())
	say(1, pcM, 10)
	if s = e.Tick(t0.Add(time.Second)); len(s.Alerts) != 1 {
		t.Fatalf("forget while learning: %+v", s.Alerts)
	}

	// A slow tick must not extend learning to devices that arrived after it.
	e = New(Config{Learn: 10 * time.Second})
	say(0, pcM, 10)
	say(9, early, 11)
	say(12, late, 12)
	if s = e.Tick(t0.Add(15 * time.Second)); len(s.Alerts) != 1 || s.Alerts[0].MAC != late.String() {
		t.Fatalf("coarse tick: %+v", s.Alerts)
	}

	// With a saved baseline there is no learning period, even before traffic.
	e = New(Config{Known: []Known{{MAC: pcM.String(), Name: "pc"}, {MAC: gwM.String()}}, Baseline: true})
	if s = e.Tick(t0); s.Learning != 0 || len(s.Devices) != 2 {
		t.Fatalf("idle baseline: %v %+v", s.Learning, s.Devices)
	}
	say(0, pcM, 10)
	say(0, late, 12)
	if s = e.Tick(t0); s.Learning != 0 || len(s.Alerts) != 1 || s.Alerts[0].MAC != late.String() {
		t.Fatalf("baseline: %v %+v", s.Learning, s.Alerts)
	}
}

func TestExternalHostsGetOwners(t *testing.T) {
	e := New(Config{Owner: func(a netip.Addr) (asn.Owner, bool) {
		return asn.Owner{ASN: 64500, Country: "NL", Org: "EXAMPLE"}, true
	}})
	e.Process(pkt(0, pcM, gwM, netip.MustParseAddr("192.168.1.10"), web, 40000, 443, 100))
	s := e.Tick(t0)
	if h := find(s, web.String()); h == nil || h.Org != "EXAMPLE" || h.ASN != 64500 || h.Country != "NL" {
		t.Fatalf("remote: %+v", h)
	}
	if h := find(s, "192.168.1.10"); h == nil || h.Org != "" {
		t.Fatalf("LAN host must not have an owner: %+v", h)
	}
}

func TestRename(t *testing.T) {
	var saved []Known
	e := New(Config{Save: func(l []Known, _ bool) { saved = l }})
	lan := netip.MustParseAddr("192.168.1.10")
	say := func() { e.Process(pkt(0, pcM, gwM, lan, web, 40000, 443, 100)) }
	say()
	e.Tick(t0)
	e.Rename(pcM.String(), "  Mum's\n\u202ephone  ")
	e.Rename("not a device", "x")
	s := e.Tick(t0.Add(time.Second))
	if h := find(s, lan.String()); h == nil || h.Label != "Mum'sphone" {
		t.Fatalf("host label: %+v", h)
	}
	if h := find(s, web.String()); h == nil || h.Label != "" {
		t.Fatalf("remote host must not take the gateway's name: %+v", h)
	}
	if len(saved) != 2 || saved[0].Label+saved[1].Label != "Mum'sphone" {
		t.Fatalf("saved: %+v", saved)
	}
	// A name read from the file survives, and one set now survives a restart.
	e = New(Config{Known: []Known{{MAC: pcM.String(), Label: "desk"}}, Baseline: true})
	say()
	if h := find(e.Tick(t0), lan.String()); h.Label != "desk" {
		t.Fatalf("loaded: %+v", h)
	}
	e.Rename(pcM.String(), strings.Repeat("é", 60))
	e.Reset()
	say()
	if h := find(e.Tick(t0), lan.String()); h.Label != strings.Repeat("é", 40) {
		t.Fatalf("after reset: %q", h.Label)
	}
	e.Rename(pcM.String(), "")
	if h := find(e.Tick(t0.Add(time.Second)), lan.String()); h.Label != "" {
		t.Fatalf("cleared: %q", h.Label)
	}
}
