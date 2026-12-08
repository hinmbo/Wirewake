package engine

import (
	"fmt"
	"net/netip"
	"slices"
	"testing"
	"time"

	"wirewake/internal/dissect"
)

func named(sm, dm dissect.MAC, d netip.Addr, hints ...dissect.Hint) dissect.Record {
	r := pkt(0, sm, dm, netip.MustParseAddr("192.168.1.10"), d, 40000, 443, 100)
	r.Hints = hints
	return r
}

func TestSiteNames(t *testing.T) {
	me, gw := dissect.MAC{2, 0, 0, 0, 0, 1}, dissect.MAC{2, 0, 0, 0, 0, 2}
	site, local := netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("192.168.1.20")
	hint := func(a netip.Addr, n string) dissect.Hint {
		return dissect.Hint{Kind: dissect.HintName, Addr: a, Name: n}
	}

	for _, on := range []bool{false, true} {
		e := New(Config{SiteNames: on})
		// The answer may arrive before the host is ever seen.
		e.Process(named(me, gw, site, hint(site, "one.example"), hint(site, "two.example"), hint(site, "one.example"), hint(local, "nas.lan")))
		e.Process(named(me, gw, local))
		s := e.Tick(t0.Add(time.Second))
		h := find(s, site.String())
		if !on {
			if h.Hostname != "" || h.Names != nil {
				t.Errorf("off: external host named %q %q", h.Hostname, h.Names)
			}
		} else if h.Hostname != "one.example" || !slices.Equal(h.Names, []string{"one.example", "two.example"}) {
			t.Errorf("on: name %q, names %q", h.Hostname, h.Names)
		}
		if n := find(s, local.String()); n.Hostname != "nas.lan" || n.Names != nil {
			t.Errorf("local device: name %q, names %q", n.Hostname, n.Names)
		}
	}
}

func TestNameTableIsBounded(t *testing.T) {
	e := New(Config{SiteNames: true})
	addr := func(i int) netip.Addr { return netip.AddrFrom4([4]byte{93, byte(i >> 16), byte(i >> 8), byte(i)}) }
	for i := range dnsNameLimit + 10 {
		e.learnName(addr(i), "a.example", 1)
	}
	for i := range 3 * maxNames {
		e.learnName(addr(dnsNameLimit+9), fmt.Sprintf("n%d.example", i), 1)
	}
	if len(e.names) != dnsNameLimit || len(e.named) != dnsNameLimit {
		t.Fatalf("table holds %d, queue %d", len(e.names), len(e.named))
	}
	if e.names[addr(0)] != nil || e.names[addr(dnsNameLimit+9)] == nil {
		t.Error("the oldest entry should give way to new ones")
	}
	if n := len(e.names[addr(dnsNameLimit+9)].all); n != maxNames {
		t.Errorf("%d names kept for one address", n)
	}
}
