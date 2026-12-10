package engine

import (
	"net/netip"
	"testing"
	"time"

	"wirewake/internal/model"
)

// portPrograms names the program by the local port, whichever way the packet goes.
type portPrograms struct {
	me    netip.Addr
	names map[uint16]string
}

func (p portPrograms) Program(proto string, a, b netip.AddrPort) (string, bool) {
	if a.Addr() == p.me && p.names[a.Port()] != "" {
		return p.names[a.Port()], true
	}
	if b.Addr() == p.me && p.names[b.Port()] != "" {
		return p.names[b.Port()], false
	}
	return "", false
}

var testMe = netip.MustParseAddr("192.168.1.10")

func progEngine(rules Rules, extra func(*Config)) *Engine {
	cfg := Config{Baseline: true, Rules: rules, Programs: portPrograms{testMe, map[uint16]string{50000: "firefox", 50001: "newapp", 50002: "oldapp"}}}
	if extra != nil {
		extra(&cfg)
	}
	return New(cfg)
}

func send(e *Engine, at time.Duration, port uint16, n int) {
	e.Process(pkt(at, pcM, gwM, testMe, web, port, 443, n))
}

func programAlerts(s model.Snapshot) (names []string) {
	for _, a := range s.Alerts {
		if a.Program != "" {
			names = append(names, a.Program)
		}
	}
	return
}

func TestProgramHistoryAndWeek(t *testing.T) {
	e := progEngine(Rules{}, nil)
	e.Tick(t0)
	send(e, 0, 50000, 1000)
	send(e, time.Hour, 50000, 500)
	send(e, 2*time.Hour, 50001, 200)
	e.Tick(t0.Add(3 * time.Hour))
	week := e.ProgramWeek()
	if len(week) != 2 || week[0].Name != "firefox" || week[0].Bytes != 1500 || week[1].Name != "newapp" || week[1].Bytes != 200 {
		t.Fatalf("week: %+v", week)
	}
	// What is more than a week old no longer counts.
	e.Tick(t0.Add(9 * 24 * time.Hour))
	e.current = t0.Add(9 * 24 * time.Hour)
	if got := e.ProgramWeek(); len(got) != 0 {
		t.Fatalf("old traffic counted: %+v", got)
	}
}

func TestNewProgramAlert(t *testing.T) {
	e := progEngine(Rules{Program: true}, nil)
	e.Tick(t0)
	send(e, time.Hour, 50000, 100) // the first day only learns
	if got := programAlerts(e.Tick(t0.Add(time.Hour + time.Second))); len(got) != 0 {
		t.Fatalf("alerted while learning: %v", got)
	}
	send(e, 25*time.Hour, 50001, 100)
	send(e, 25*time.Hour+time.Second, 50001, 100) // the same program again: not new any more
	send(e, 25*time.Hour+2*time.Second, 50000, 100)
	got := programAlerts(e.Tick(t0.Add(25*time.Hour + 3*time.Second)))
	if len(got) != 1 || got[0] != "newapp" {
		t.Fatalf("alerts: %v", got)
	}

	// With the alert off, a new program is remembered and says nothing.
	e = progEngine(Rules{}, nil)
	e.Tick(t0)
	send(e, 30*time.Hour, 50001, 100)
	if got := programAlerts(e.Tick(t0.Add(30*time.Hour + time.Second))); len(got) != 0 || e.kprogs["newapp"] == nil {
		t.Fatalf("off: %v, known %v", got, e.kprogs)
	}
}

func TestProgramsAreSavedAndReloaded(t *testing.T) {
	var saved []KnownProgram
	var since time.Time
	saves := 0
	e := progEngine(Rules{}, func(c *Config) {
		c.SavePrograms = func(l []KnownProgram, s time.Time) { saved, since, saves = l, s, saves+1 }
	})
	e.Tick(t0)
	send(e, time.Second, 50000, 700)
	e.Tick(t0.Add(time.Minute))
	if saves != 1 { // the first save, since the list was just started
		t.Fatalf("saves = %d", saves)
	}
	send(e, 2*time.Minute, 50000, 300)
	e.Tick(t0.Add(3 * time.Minute))
	if saves != 1 {
		t.Fatalf("saved again within five minutes: %d", saves)
	}
	e.Flush()
	if saves != 2 || len(saved) != 1 || saved[0].Name != "firefox" || saved[0].Usage.At(HourOf(t0)) != 1000 || since.IsZero() {
		t.Fatalf("saved %d times: %+v since %v", saves, saved, since)
	}

	// A new run starts from what was saved, and keeps the date the list began.
	again := progEngine(Rules{}, func(c *Config) { c.KnownPrograms, c.ProgramsSince = saved, since })
	again.Tick(t0.Add(time.Hour))
	if again.progSince != since || again.kprogs["firefox"] == nil {
		t.Fatalf("reloaded: since %v, %v", again.progSince, again.kprogs)
	}
}

func TestOldProgramsAreForgotten(t *testing.T) {
	old := t0.Add(-100 * 24 * time.Hour)
	e := progEngine(Rules{}, func(c *Config) {
		c.ForgetAfter = 90 * 24 * time.Hour
		c.KnownPrograms = []KnownProgram{{Name: "gone", First: old, Last: old}, {Name: "recent", First: t0, Last: t0}}
	})
	e.Tick(t0)
	if e.kprogs["gone"] != nil || e.kprogs["recent"] == nil {
		t.Fatalf("kept: %v", e.kprogs)
	}
}
