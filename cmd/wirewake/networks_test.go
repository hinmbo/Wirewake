package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"wirewake/internal/engine"
)

func TestGatewayMAC(t *testing.T) {
	hex := func(a, b, c, d byte) string {
		return fmt.Sprintf("%08X", binary.NativeEndian.Uint32([]byte{a, b, c, d}))
	}
	routes := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\n" +
		"wg0\t00000000\t" + hex(10, 0, 0, 1) + "\t0003\t0\t0\t0\t00000000\n" +
		"wlan0\t00000000\t" + hex(192, 168, 1, 254) + "\t0003\t0\t0\t900\t00000000\n" +
		"wlan0\t00000000\t" + hex(192, 168, 1, 1) + "\t0003\t0\t0\t100\t00000000\n"
	arp := "IP address       HW type     Flags       HW address            Mask     Device\n" +
		"192.168.1.254    0x1         0x2         02:00:00:00:00:fe     *        wlan0\n" +
		"192.168.1.1      0x1         0x2         02:00:00:00:00:99     *        eth0\n" +
		"192.168.1.1      0x1         0x2         02:00:00:00:00:01     *        wlan0\n"
	if got := gatewayMAC(routes, arp, "wlan0"); got != "02:00:00:00:00:01" {
		t.Fatalf("lowest metric route on the interface: %q", got)
	}
	for name, got := range map[string]string{
		"no route":   gatewayMAC(routes, arp, "eth0"),
		"unresolved": gatewayMAC(routes, "192.168.1.1 0x1 0x0 00:00:00:00:00:00 * wlan0\n", "wlan0"),
		"no entry":   gatewayMAC(routes, "", "wlan0"),
	} {
		if got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestFollower(t *testing.T) {
	f := follower{held: true}
	for i, c := range []struct {
		router string
		want   step
	}{
		{"", stay}, {"a", stay}, {"a", join}, {"a", stay},
		{"", hold}, {"", stay}, {"a", resume}, // a dropped connection keeps the map
		{"b", hold}, {"a", resume}, // one odd reading changes nothing
		{"b", hold}, {"b", join},
	} {
		if got := f.next(c.router); got != c.want {
			t.Fatalf("step %d (%q): got %d want %d", i, c.router, got, c.want)
		}
	}
	f.fail("b")
	if f.next("b") != stay || f.next("b") != stay || !f.held {
		t.Fatal("a failed network was retried or released")
	}
	if f.next("a") != stay || f.next("a") != join {
		t.Fatal("could not leave a failed network")
	}
}

func TestNetworkStore(t *testing.T) {
	dir := t.TempDir()
	home, cafe := "02:00:00:00:aa:01", "02:00:00:00:bb:01"
	phone, tv := "02:00:00:00:00:0a", "02:00:00:00:00:0b"
	legacy := filepath.Join(dir, "known-wlan0.txt")
	os.WriteFile(legacy, []byte(phone+"\t1700000000\t\"iPhone\"\t\"Mum's phone\"\n"+tv+"\n# learned\n"), 0o600)

	s, err := openNetworks(dir, legacy)
	if err != nil {
		t.Fatal(err)
	}
	// The first network takes over the list kept so far.
	n, unfamiliar, err := s.join(home)
	if err != nil || unfamiliar || !n.Baseline || len(n.Known) != 2 || n.Labels[phone] != "Mum's phone" {
		t.Fatalf("adopted: %+v %v %v", n, unfamiliar, err)
	}
	if _, err := os.Stat(legacy + ".old"); err != nil {
		t.Fatal("the old list was not set aside")
	}
	s.name(home, " Home\n")

	n, unfamiliar, err = s.join(cafe)
	if err != nil || !unfamiliar || n.Baseline || len(n.Known) != 0 || n.Labels[phone] != "Mum's phone" {
		t.Fatalf("second network: %+v %v %v", n, unfamiliar, err)
	}
	n.Save([]engine.Known{{MAC: phone}}, true)
	if !s.elsewhere(phone) || !s.elsewhere(tv) {
		t.Fatal("home's devices should count as elsewhere")
	}
	if s.join(home); !s.elsewhere(phone) || s.elsewhere(tv) {
		t.Fatal("only the phone is also at the cafe")
	}
	s.renamed(tv, "Telly")
	s.renamed(phone, "")

	// Everything survives a restart, and nothing is adopted twice.
	again, err := openNetworks(dir, legacy)
	if err != nil {
		t.Fatal(err)
	}
	n, unfamiliar, err = again.join(cafe)
	if err != nil || unfamiliar || !n.Baseline || len(n.Known) != 1 || n.Labels[tv] != "Telly" || n.Labels[phone] != "" || again.called[home] != "Home" {
		t.Fatalf("reopened: %+v %v %v %v", n, unfamiliar, err, again.called)
	}
	for _, f := range []string{"networks.txt", "names.txt"} {
		if i, err := os.Stat(filepath.Join(dir, f)); err != nil || i.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", f, i, err)
		}
	}
	// A file that is something else is left alone.
	os.WriteFile(filepath.Join(dir, "names.txt"), []byte("buy milk\n"), 0o600)
	if _, err := openNetworks(dir, ""); err == nil {
		t.Fatal("accepted a foreign file")
	}
}

func TestRecordingAndDeleting(t *testing.T) {
	dir := t.TempDir()
	home, spot := "02:00:00:00:aa:01", "02:00:00:00:bb:01"
	mine, theirs := "02:00:00:00:00:0a", "02:00:00:00:00:0b"
	// A file written before the last two fields existed.
	os.WriteFile(filepath.Join(dir, "networks.txt"), []byte(home+"\t\"Home\"\n"), 0o600)
	s, err := openNetworks(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	r := &roaming{store: s, eng: engine.New(engine.Config{Hold: true, Renamed: s.renamed, Elsewhere: s.elsewhere}), follower: follower{held: true}}
	visit := func(router string) { r.look(router, nil); r.look(router, nil) }

	visit(home)
	n, _, _ := s.join(home)
	n.Save([]engine.Known{{MAC: mine}}, true)
	visit(spot)
	n, _, _ = s.join(spot)
	n.Save([]engine.Known{{MAC: mine}, {MAC: theirs}}, true)
	s.renamed(mine, "Mine")
	s.renamed(theirs, "Theirs")
	if got := s.summary(); len(got) != 2 || got[0].Router != spot || !got[0].Current || got[0].Devices != 2 || got[1].Name != "Home" || got[1].Last == 0 {
		t.Fatalf("summary: %+v", got)
	}

	// The network in use is only cleared once it is no longer recorded.
	r.forget(spot)
	if list, _ := s.list(spot); len(list) != 2 {
		t.Fatal("cleared while recording")
	}
	r.setRecording(spot, false)
	r.forget(spot)
	if list, _ := s.list(spot); len(list) != 0 || !s.has(spot) || s.records(spot) {
		t.Fatalf("in use: %v %v", list, s.summary())
	}
	if s.devices[mine] != "Mine" || s.devices[theirs] != "" {
		t.Fatalf("names: %v", s.devices)
	}

	// The choice survives a restart.
	again, err := openNetworks(dir, "")
	if err != nil || again.records(spot) || !again.records(home) || again.last[home] == 0 {
		t.Fatalf("reopened: %v %+v", err, again.summary())
	}
	// Another network goes altogether.
	r.forget(home)
	if s.has(home) || s.devices[mine] != "" {
		t.Fatalf("deleted: %+v %v", s.summary(), s.devices)
	}
	if _, err := os.Stat(s.listPath(home)); err == nil {
		t.Fatal("the list is still there")
	}
}
