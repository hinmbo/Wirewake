package engine

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"wirewake/internal/dissect"
)

func TestUsageRoundTripAndTrim(t *testing.T) {
	var u Usage
	u.Add(500, 10)
	u.Add(500, 5)
	u.Add(499, 1)
	u.Add(500+UsageHours+1, 7) // pushes the oldest out of the week
	if u.At(500) != 0 && u.At(499) != 0 {
		t.Fatalf("old hours kept: %v", u)
	}
	var v Usage
	v.Add(500, 10)
	v.Add(501, 20)
	back := ParseUsage(v.String())
	if back.String() != v.String() || back.At(501) != 20 {
		t.Fatalf("round trip %q → %q", v.String(), back.String())
	}
	if got := ParseUsage("junk,5:x,0:9,-3:4,7:8"); got.String() != "7:8" {
		t.Fatalf("garbage not ignored: %q", got.String())
	}
}

func TestBytesText(t *testing.T) {
	for n, want := range map[uint64]string{999: "999 B", 1500: "1.5 kB", 20_000_000: "20.0 MB", 250_000_000: "250 MB"} {
		if got := BytesText(n); got != want {
			t.Errorf("%d → %q, want %q", n, got, want)
		}
	}
}

var (
	laptop = dissect.MAC{0x02, 0, 0, 0, 0, 0x21}
	router = dissect.MAC{0x02, 0, 0, 0, 0, 0x22}
	lan    = netip.MustParseAddr("192.168.1.20")
)

// A device is counted by the hour, and a new one that sends a lot to the
// internet soon after it appears is reported once, only with the rule on.
func TestNewBusyRule(t *testing.T) {
	for _, on := range []bool{false, true} {
		e := New(Config{Learn: time.Second, Baseline: false, Rules: Rules{NewBusy: on}})
		e.Process(pkt(0, laptop, router, lan, gw, 40000, 53, 100))
		e.Tick(t0)
		e.Tick(t0.Add(2 * time.Second)) // learning over; the next device is new
		start := 10 * time.Second
		e.Process(pkt(start, router, laptop, web, lan, 443, 40000, 100))
		e.Tick(t0.Add(start))
		for i := 0; i < 5; i++ {
			at := start + time.Duration(i+1)*time.Second
			e.Process(pkt(at, laptop, router, lan, web, 40001, 443, 100_000))
			e.Tick(t0.Add(at))
		}
		var n int
		var detail string
		for _, a := range e.alerts {
			if a.Rule == "newbusy" {
				n++
				detail = a.Detail
			}
		}
		if on && (n != 1 || !strings.Contains(detail, "to the internet")) {
			t.Fatalf("rule on: %d alerts %q", n, detail)
		}
		if !on && n != 0 {
			t.Fatal("rule off still alerted")
		}
		k := e.known[laptop.String()]
		if k == nil || k.Usage.At(HourOf(t0.Add(start))) < 500_000 {
			t.Fatalf("usage not counted: %+v", k)
		}
	}
}

// A watched device moving five times its usual traffic is reported; a normal
// hour, or too little history, is not.
func TestUsageRule(t *testing.T) {
	run := func(history int, burst int) int {
		e := New(Config{Learn: time.Second, Rules: Rules{Usage: true}})
		e.Process(pkt(0, laptop, router, lan, gw, 40000, 53, 100))
		e.Tick(t0)
		e.Tick(t0.Add(2 * time.Second))
		e.Watch(laptop.String(), true)
		k := e.known[laptop.String()]
		hour := HourOf(t0) + 1
		for h := 1; h <= history; h++ {
			k.Usage.Add(hour-int64(h), 10<<20)
		}
		// Start the next hour's judgement 20 minutes in.
		base := time.Unix(hour*3600, 0).Sub(t0) + 20*time.Minute
		for i := 0; i < 3; i++ {
			at := base + time.Duration(i)*time.Second
			e.Process(pkt(at, laptop, router, lan, web, 40001, 443, burst))
			e.Tick(t0.Add(at))
		}
		var n int
		for _, a := range e.alerts {
			if a.Rule == "usage" {
				n++
			}
		}
		return n
	}
	if n := run(24, 40<<20); n != 1 {
		t.Fatalf("busy hour: %d alerts", n)
	}
	if n := run(24, 100_000); n != 0 {
		t.Fatalf("quiet hour: %d alerts", n)
	}
	if n := run(3, 40<<20); n != 0 {
		t.Fatalf("too little history: %d alerts", n)
	}
}

// Overnight movement is only odd for a device that is usually quiet then, and
// only on nights the program was listening.
func TestNightRule(t *testing.T) {
	utc := time.UTC
	midnight := time.Date(2026, 3, 10, 0, 0, 0, 0, utc)
	run := func(listen bool) int {
		listened := new(Slots)
		e := New(Config{Learn: time.Second, Rules: Rules{Night: true}, Zone: utc, Listened: listened})
		at0 := midnight.Add(3 * time.Hour)
		e.Process(dissect.Record{TS: at0, SrcMAC: laptop, DstMAC: router, SrcIP: lan, DstIP: gw, Proto: "udp", SrcPort: 1, DstPort: 53, Length: 100})
		e.Tick(at0)
		e.Tick(at0.Add(2 * time.Second))
		if listen { // watched every night of the past week
			for d := 1; d <= 7; d++ {
				for n := SlotOf(midnight.AddDate(0, 0, -d)); n < SlotOf(midnight.AddDate(0, 0, -d))+36; n++ {
					listened.Mark(n)
				}
			}
		}
		at := at0.Add(10 * time.Second)
		for i := 0; i < 3; i++ {
			e.Process(dissect.Record{TS: at, SrcMAC: laptop, DstMAC: router, SrcIP: lan, DstIP: web, Proto: "tcp", SrcPort: 5, DstPort: 443, Length: 3 << 20})
			e.Tick(at)
			at = at.Add(time.Second)
		}
		var n int
		for _, a := range e.alerts {
			if a.Rule == "night" && a.MAC == laptop.String() {
				n++
			}
		}
		return n
	}
	if n := run(true); n != 1 {
		t.Fatalf("usually quiet: %d alerts", n)
	}
	if n := run(false); n != 0 {
		t.Fatalf("never watched at night: %d alerts", n)
	}
}
