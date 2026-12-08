package main

import (
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// A network is recognised by its router's hardware address. Both facts needed
// for that are already in the kernel's tables, so nothing is sent.
func readGateway(iface string) string {
	routes, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	neighbours, err := os.ReadFile("/proc/net/arp")
	if err != nil {
		return ""
	}
	return gatewayMAC(string(routes), string(neighbours), iface)
}

// gatewayMAC returns "" while iface has no default route through a router
// whose address has been resolved.
func gatewayMAC(routes, neighbours, iface string) string {
	var gw netip.Addr
	best := uint64(1 << 63)
	for _, line := range strings.Split(routes, "\n") {
		// Iface Destination Gateway Flags RefCnt Use Metric Mask ...
		f := strings.Fields(line)
		if len(f) < 8 || f[0] != iface || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		v, err1 := strconv.ParseUint(f[2], 16, 32)
		metric, err2 := strconv.ParseUint(f[6], 10, 32)
		if err1 != nil || err2 != nil || v == 0 || metric >= best {
			continue
		}
		var b [4]byte
		binary.NativeEndian.PutUint32(b[:], uint32(v)) // printed as the host reads it
		gw, best = netip.AddrFrom4(b), metric
	}
	if !gw.IsValid() {
		return ""
	}
	for _, line := range strings.Split(neighbours, "\n") {
		// IP, HW type, Flags, HW address, Mask, Device
		f := strings.Fields(line)
		if len(f) < 6 || f[0] != gw.String() || f[5] != iface {
			continue
		}
		flags, err := strconv.ParseUint(f[2], 0, 16)
		m, err2 := net.ParseMAC(f[3])
		const complete = 0x2
		if err != nil || err2 != nil || flags&complete == 0 || len(m) != 6 || m.String() == "00:00:00:00:00:00" {
			continue
		}
		return m.String()
	}
	return ""
}

type step int

const (
	stay   step = iota
	hold        // unsure which network this is: stop recording devices
	resume      // still the same network after all
	join        // another network, seen twice running
)

// follower decides what each reading of the router means. It starts held.
type follower struct {
	current, candidate string
	failed             string // a network whose list could not be read
	held               bool
}

func (f *follower) next(router string) step {
	switch {
	case router == "" || router == f.failed:
		f.candidate = ""
		return f.hold()
	case router == f.current:
		f.candidate = ""
		if f.held {
			f.held = false
			return resume
		}
		return stay
	case router != f.candidate:
		f.candidate = router
		return f.hold()
	}
	f.current, f.candidate, f.held = router, "", false
	return join
}

func (f *follower) hold() step {
	if f.held {
		return stay
	}
	f.held = true
	return hold
}

func (f *follower) fail(router string) {
	f.failed, f.current, f.held = router, "", true
}
