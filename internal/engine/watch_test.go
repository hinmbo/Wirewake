package engine

import (
	"net/netip"
	"testing"
	"time"

	"wirewake/internal/dissect"
)

func TestWatch(t *testing.T) {
	phone, other := dissect.MAC{0x02, 0, 0, 0, 0, 0x0a}, dissect.MAC{0x02, 0, 0, 0, 0, 0x0b}
	var saved []Known
	e := New(Config{Learn: time.Second, Away: 7 * 24 * time.Hour, Quiet: 30 * time.Minute,
		Save: func(list []Known, _ bool) { saved = list }})
	a, b := netip.MustParseAddr("192.168.1.10"), netip.MustParseAddr("192.168.1.11")
	var now time.Duration
	// until ticks along, as a running program does.
	until := func(at time.Duration) {
		for ; now+30*time.Second <= at; now += 30 * time.Second {
			e.Tick(t0.Add(now + 30*time.Second))
		}
		now = at
	}
	hear := func(at time.Duration) (alerts int, watched bool) {
		e.Process(pkt(at, phone, other, a, b, 40000, 443, 100))
		s := e.Tick(t0.Add(at))
		now = at
		if n := len(s.Alerts); n > 0 {
			watched = s.Alerts[n-1].Watched
		}
		return len(s.Alerts), watched
	}
	hear(0)
	hear(2 * time.Second)
	e.Watch(phone.String(), true)
	e.Tick(t0.Add(3 * time.Second))
	watching := false
	for _, k := range saved {
		watching = watching || k.MAC == phone.String() && k.Watch
	}
	if !watching {
		t.Fatalf("not saved: %+v", saved)
	}

	// A short silence is nothing.
	until(20 * time.Minute)
	if n, _ := hear(20 * time.Minute); n != 0 {
		t.Fatal("reported after 20 minutes")
	}
	// A long one is reported, once.
	until(55 * time.Minute)
	if n, w := hear(55 * time.Minute); n != 1 || !w {
		t.Fatalf("not reported: %d %v", n, w)
	}
	if n, _ := hear(55*time.Minute + 5*time.Second); n != 1 {
		t.Fatal("reported twice")
	}

	// Hours asleep: heard on waking, it was probably there all along.
	now = 10 * time.Hour
	if n, _ := hear(10 * time.Hour); n != 1 {
		t.Fatal("reported on waking")
	}
	// The same after a dropped connection.
	e.Hold(true)
	now = 12 * time.Hour
	e.Hold(false)
	e.Tick(t0.Add(12 * time.Hour))
	if n, _ := hear(12*time.Hour + time.Minute); n != 1 {
		t.Fatal("reported on reconnecting")
	}
	// But one that stays silent well after waking has arrived.
	now = 20 * time.Hour
	e.Tick(t0.Add(now))
	until(20*time.Hour + 6*time.Minute)
	if n, w := hear(20*time.Hour + 6*time.Minute); n != 2 || !w {
		t.Fatalf("arrival after waking: %d %v", n, w)
	}

	e.Watch(phone.String(), false)
	until(22 * time.Hour)
	if n, _ := hear(22 * time.Hour); n != 2 {
		t.Fatal("reported after watching stopped")
	}
}
