package engine

import (
	"net/netip"
	"testing"
	"time"

	"wirewake/internal/dissect"
	"wirewake/internal/model"
)

func TestStaleDevicesAreDropped(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	old := now.Add(-100 * 24 * time.Hour)
	mac := func(n byte) string { return dissect.MAC{0, 0, 0, 0, 0, n}.String() }
	known := []Known{
		{MAC: mac(1), First: old, Last: old},                                                     // guest: goes
		{MAC: mac(2), First: old, Last: old, Label: "Dad's laptop"},                              // named: stays
		{MAC: mac(3), First: old, Last: old, Watch: true},                                        // watched: stays
		{MAC: mac(4), First: old, Last: old},                                                     // has a note: stays
		{MAC: mac(5), First: now.Add(-30 * 24 * time.Hour), Last: now.Add(-30 * 24 * time.Hour)}, // recent: stays
		{MAC: mac(6), First: old},                                                                // no last-heard time: stays
	}
	pruned := 0
	e := New(Config{Known: known, Baseline: true, ForgetAfter: 90 * 24 * time.Hour,
		Keep:   func(m string) bool { return m == mac(4) },
		Pruned: func(n int) { pruned += n }})
	s := e.Tick(now)
	if pruned != 1 || s.DeviceCount != 5 {
		t.Fatalf("pruned %d, %d devices left: %+v", pruned, s.DeviceCount, s.Devices)
	}
	for _, d := range s.Devices {
		if d.MAC == mac(1) {
			t.Fatal("the stale guest is still listed")
		}
	}
	// Checked once an hour, not on every tick.
	e.known[mac(5)].Last = old
	e.Tick(now.Add(time.Minute))
	if len(e.known) != 5 {
		t.Fatal("checked again within the hour")
	}
	e.Tick(now.Add(2 * time.Hour))
	if len(e.known) != 4 || pruned != 2 {
		t.Fatalf("not dropped on the next check: %d, %d", len(e.known), pruned)
	}

	// Nothing goes when the option is off.
	e = New(Config{Known: known, Baseline: true})
	if s = e.Tick(now); s.DeviceCount != 6 {
		t.Fatalf("dropped with ForgetAfter unset: %d", s.DeviceCount)
	}
}

func TestStaleDeviceReturnsAsNew(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	old := now.Add(-100 * 24 * time.Hour)
	guest := dissect.MAC{0, 0, 0, 0, 0, 9}
	e := New(Config{Known: []Known{{MAC: guest.String(), First: old, Last: old}}, Baseline: true, ForgetAfter: 90 * 24 * time.Hour})
	e.Tick(now)
	if len(e.known) != 0 {
		t.Fatal("guest not dropped")
	}
	r := pkt(0, guest, gwM, netip.MustParseAddr("192.168.1.77"), web, 40000, 443, 100)
	r.TS = now.Add(time.Minute)
	e.Process(r)
	s := e.Tick(now.Add(time.Minute))
	if _, ok := alertFor(s, guest); !ok {
		t.Fatalf("a returning stranger should alert: %+v", s.Alerts)
	}
}

// alertFor is the new-device alert about one MAC, if there is one. The test
// gateway is unknown too, so it alerts as well.
func alertFor(s model.Snapshot, mac dissect.MAC) (model.Alert, bool) {
	for _, a := range s.Alerts {
		if a.MAC == mac.String() {
			return a, true
		}
	}
	return model.Alert{}, false
}

func withName(r dissect.Record, name string) dissect.Record {
	r.Hints = []dissect.Hint{{Kind: dissect.HintSelfName, Addr: r.SrcIP, Name: name}}
	return r
}

func TestPrivateAddressSuggestionAndMerge(t *testing.T) {
	oldMAC := dissect.MAC{0x02, 0xaa, 0, 0, 0, 1}
	newMAC := dissect.MAC{0x06, 0xbb, 0, 0, 0, 2}
	other := dissect.MAC{0x0a, 0xcc, 0, 0, 0, 3}
	ip := netip.MustParseAddr("192.168.1.30")
	known := []Known{
		{MAC: oldMAC.String(), First: t0.Add(-30 * 24 * time.Hour), Last: t0.Add(-2 * time.Hour), Name: "Annas-iPhone", Watch: true,
			Usage: Usage{{Hour: HourOf(t0) - 5, Bytes: 100}}},
		{MAC: other.String(), First: t0.Add(-30 * 24 * time.Hour), Last: t0.Add(-3 * time.Hour), Name: "ab"}, // too short to say anything
	}
	renames := map[string]string{}
	e := New(Config{Known: known, Baseline: true, Labels: map[string]string{oldMAC.String(): "Anna's phone"},
		Renamed: func(m, l string) { renames[m] = l }})
	e.Process(withName(pkt(0, newMAC, gwM, ip, web, 40000, 443, 100), "annas-iphone"))
	s := e.Tick(t0)
	if a, ok := alertFor(s, newMAC); !ok || !a.Random || a.Same != oldMAC.String() {
		t.Fatalf("alerts: %+v", s.Alerts)
	}
	var d model.Device
	for _, x := range s.Devices {
		if x.MAC == newMAC.String() {
			d = x
		}
	}
	if !d.Random || d.Same != oldMAC.String() {
		t.Fatalf("device: %+v", d)
	}

	if !e.Merge(oldMAC.String(), newMAC.String()) {
		t.Fatal("merge refused")
	}
	s = e.Tick(t0.Add(time.Second))
	if _, ok := alertFor(s, newMAC); ok {
		t.Fatalf("alert survived the merge: %+v", s.Alerts)
	}
	k := e.known[newMAC.String()]
	if e.known[oldMAC.String()] != nil || k == nil {
		t.Fatalf("known after merge: %+v", e.known)
	}
	if k.Label != "Anna's phone" || !k.Watch || !k.First.Equal(t0.Add(-30*24*time.Hour)) || k.Usage.At(HourOf(t0)-5) != 100 {
		t.Fatalf("merged device lost something: %+v", *k)
	}
	if renames[newMAC.String()] != "Anna's phone" || renames[oldMAC.String()] != "" {
		t.Fatalf("names not moved: %v", renames)
	}
	if _, left := renames[oldMAC.String()]; !left {
		t.Fatal("old name not cleared")
	}
	// Merging nothing, or a device into itself, does no harm.
	if e.Merge("nope", newMAC.String()) || e.Merge(newMAC.String(), newMAC.String()) {
		t.Fatal("a no-op merge reported success")
	}
	if e.known[newMAC.String()] == nil {
		t.Fatal("a no-op merge removed the device")
	}
}

func TestNoSuggestionWhileTheOtherIsStillTalking(t *testing.T) {
	oldMAC := dissect.MAC{0x02, 0xaa, 0, 0, 0, 1}
	newMAC := dissect.MAC{0x06, 0xbb, 0, 0, 0, 2}
	known := []Known{{MAC: oldMAC.String(), First: t0.Add(-time.Hour), Last: t0.Add(-time.Minute), Name: "Familys-iPad"}}
	e := New(Config{Known: known, Baseline: true})
	e.Process(withName(pkt(0, oldMAC, gwM, netip.MustParseAddr("192.168.1.31"), web, 40001, 443, 100), "familys-ipad"))
	e.Process(withName(pkt(time.Second, newMAC, gwM, netip.MustParseAddr("192.168.1.32"), web, 40002, 443, 100), "familys-ipad"))
	s := e.Tick(t0.Add(2 * time.Second))
	if a, ok := alertFor(s, newMAC); !ok || a.Same != "" {
		t.Fatalf("two devices talking together are not one: %+v", s.Alerts)
	}
	// A real (not private) address is never suggested as a successor.
	if isRandom(dissect.MAC{0x00, 1, 2, 3, 4, 5}.String()) || !isRandom(dissect.MAC{0x02, 1, 2, 3, 4, 5}.String()) {
		t.Fatal("isRandom is wrong")
	}
}

type fakePrograms struct{ me netip.Addr }

func (f fakePrograms) Program(proto string, a, b netip.AddrPort) (string, bool) {
	switch {
	case a.Addr() == f.me && a.Port() == 50000:
		return "firefox", true
	case b.Addr() == f.me && b.Port() == 50000:
		return "firefox", false
	case a.Addr() == f.me && a.Port() == 50001:
		return "curl", true
	}
	return "", false
}

func TestProgramsAreCounted(t *testing.T) {
	me := netip.MustParseAddr("192.168.1.10")
	e := New(Config{Programs: fakePrograms{me}})
	e.Process(pkt(0, pcM, gwM, me, web, 50000, 443, 100))
	e.Process(pkt(time.Second, gwM, pcM, web, me, 443, 50000, 900))
	e.Process(pkt(2*time.Second, pcM, gwM, me, web, 50001, 80, 60))
	e.Process(pkt(2*time.Second, pcM, gwM, me, web, 50002, 80, 60)) // unknown program
	e.Tick(t0)
	s := e.Tick(t0.Add(3 * time.Second))
	if len(s.Programs) != 2 || s.Programs[0].Name != "firefox" || s.Programs[0].Up != 100 || s.Programs[0].Down != 900 {
		t.Fatalf("programs: %+v", s.Programs)
	}
	if s.Programs[1].Name != "curl" || s.Programs[1].Up != 60 {
		t.Fatalf("second program: %+v", s.Programs[1])
	}
	h := find(s, web.String())
	if h == nil || len(s.Programs[0].Peers) != 1 || s.Programs[0].Peers[0] != h.ID {
		t.Fatalf("peers %v, server %+v", s.Programs[0].Peers, h)
	}
	if s.Programs[0].BPS <= 0 {
		t.Errorf("no rate: %+v", s.Programs[0])
	}
	// Quiet programs leave the list, and the rate decays.
	s = e.Tick(t0.Add(programIdle + 10*time.Second))
	if len(s.Programs) != 0 {
		t.Fatalf("idle programs kept: %+v", s.Programs)
	}

	// Without a source of names there is no list at all.
	e = New(Config{})
	e.Process(pkt(0, pcM, gwM, me, web, 50000, 443, 100))
	if s = e.Tick(t0.Add(time.Second)); s.Programs != nil {
		t.Fatalf("programs without a resolver: %+v", s.Programs)
	}
}
