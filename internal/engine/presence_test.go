package engine

import (
	"net/netip"
	"testing"
	"time"

	"wirewake/internal/dissect"
)

// A device is marked in the slots it is heard in, and the listening in every
// slot the program ran, so that a gap with nobody listening is not "away".
func TestPresenceHistory(t *testing.T) {
	phone, other := dissect.MAC{0x02, 0, 0, 0, 0, 0x0a}, dissect.MAC{0x02, 0, 0, 0, 0, 0x0b}
	a, b := netip.MustParseAddr("192.168.1.10"), netip.MustParseAddr("192.168.1.11")
	listened := new(Slots)
	e := New(Config{Learn: time.Second, Listened: listened})
	for _, at := range []time.Duration{0, 2 * time.Second} {
		e.Process(pkt(at, phone, other, a, b, 40000, 443, 100))
		e.Tick(t0.Add(at))
	}
	// Quiet and listening for 25 minutes, then heard again.
	for at := 30 * time.Second; at <= 25*time.Minute; at += 30 * time.Second {
		e.Tick(t0.Add(at))
	}
	e.Process(pkt(25*time.Minute, phone, other, a, b, 40000, 443, 100))
	e.Tick(t0.Add(25*time.Minute + time.Second))

	p, ok := e.PresenceOf(phone.String())
	if !ok {
		t.Fatal("no history for a known device")
	}
	first, last := SlotOf(t0), SlotOf(t0.Add(25*time.Minute))
	if !p.Heard.Has(first) || !p.Heard.Has(last) {
		t.Fatalf("heard %s, want slots %d and %d", p.Heard, first, last)
	}
	if !p.Listened.Has(first) || !p.Listened.Has(last) || len(*listened) == 0 {
		t.Fatalf("listened %s", p.Listened)
	}
	if _, ok := e.PresenceOf("02:aa:aa:aa:aa:aa"); ok {
		t.Fatal("history for a device never seen")
	}
}
