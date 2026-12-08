package engine

import (
	"net/netip"
	"testing"
	"time"

	"wirewake/internal/dissect"
)

func TestNetworks(t *testing.T) {
	var saved [][]Known
	save := func(list []Known, _ bool) { saved = append(saved, list) }
	renamed := map[string]string{}
	one, two := dissect.MAC{0x02, 0, 0, 0, 0, 0x0a}, dissect.MAC{0x02, 0, 0, 0, 0, 0x0b}
	phone, laptop := one.String(), two.String()
	e := New(Config{
		Learn: time.Second, Hold: true,
		Renamed:   func(mac, label string) { renamed[mac] = label },
		Elsewhere: func(mac string) bool { return mac == phone },
	})
	a, b := netip.MustParseAddr("192.168.1.10"), netip.MustParseAddr("192.168.1.11")
	send := func(from, to dissect.MAC, at time.Duration) {
		e.Process(pkt(at, from, to, a, b, 40000, 443, 100))
		e.Tick(t0.Add(at))
	}

	// Held: the map works, but nothing is learned or saved.
	send(one, two, 0)
	send(one, two, 5*time.Second)
	if s := e.Tick(t0.Add(6 * time.Second)); len(s.Hosts) == 0 || s.DeviceCount != 0 || s.Learning != 0 || len(saved) != 0 {
		t.Fatalf("held: hosts=%d devices=%d saves=%d", len(s.Hosts), s.DeviceCount, len(saved))
	}

	// Joining brings the names, so a device first seen here is already called.
	epoch := e.Tick(t0.Add(7 * time.Second)).Epoch
	e.Join(Network{Save: save, Labels: map[string]string{phone: "Phone"}})
	if s := e.Tick(t0.Add(8 * time.Second)); s.Epoch == epoch || len(s.Hosts) != 0 {
		t.Fatalf("join kept the old map: %+v", s)
	}
	send(one, two, 10*time.Second)
	s := e.Tick(t0.Add(12 * time.Second))
	if s.DeviceCount != 2 || len(s.Alerts) != 0 {
		t.Fatalf("learned quietly: %d devices, %d alerts", s.DeviceCount, len(s.Alerts))
	}
	e.Rename(laptop, "  Laptop\n ")
	if renamed[laptop] != "Laptop" || e.labels[phone] != "Phone" {
		t.Fatalf("names: %v %v", renamed, e.labels)
	}

	// Forgetting keeps a name another network still uses, and drops the rest.
	e.Forget(phone)
	e.Forget(laptop)
	if e.labels[phone] != "Phone" || e.labels[laptop] != "" || renamed[laptop] != "" {
		t.Fatalf("forget: %v %v", e.labels, renamed)
	}
	if _, ok := renamed[phone]; ok {
		t.Fatal("the shared name was reported as changed")
	}

	// Holding saves what is pending, then records nothing new.
	e.Tick(t0.Add(13 * time.Second))
	e.Hold(true)
	n := len(saved)
	other := dissect.MAC{0x02, 0, 0, 0, 0, 0x0c}
	send(other, two, 14*time.Second)
	if len(saved) != n || e.known[other.String()] != nil {
		t.Fatal("recorded while held")
	}
}
