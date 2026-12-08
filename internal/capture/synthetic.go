package capture

import (
	"encoding/binary"
	"io"
	"math/rand"
	"net/netip"
	"time"
)

// synthetic builds real Ethernet frames so generated traffic exercises the same
// dissection path as a capture. Addresses are private or documentation ranges.
type synthetic struct {
	rng      *rand.Rand
	ts       time.Time
	end      time.Time
	pending  []Frame
	pps      int
	lanHosts int
}

// NewSynthetic returns a deterministic burst generator for the given seed.
// pps is the baseline packet rate; every ten seconds a bulk burst triples it.
func NewSynthetic(seed int64, pps, lanHosts int, dur time.Duration) Source {
	start := time.Unix(1_700_000_000, 0)
	return &synthetic{rng: rand.New(rand.NewSource(seed)), ts: start, end: start.Add(dur),
		pps: max(pps, 1), lanHosts: min(max(lanHosts, 2), 200)}
}

func (s *synthetic) Close() error { return nil }

func mac(last byte) [6]byte { return [6]byte{0x02, 0x00, 0x00, 0x00, 0x00, last} }

var (
	gwMAC  = mac(1)
	gwIP   = netip.MustParseAddr("10.0.0.1")
	bcast  = [6]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	mdnsIP = netip.MustParseAddr("224.0.0.251")
	mdnsM  = [6]byte{0x01, 0x00, 0x5e, 0x00, 0x00, 0xfb}
)

func ether(dst, src [6]byte, typ uint16, payload []byte) []byte {
	b := make([]byte, 14+len(payload))
	copy(b, dst[:])
	copy(b[6:], src[:])
	binary.BigEndian.PutUint16(b[12:], typ)
	copy(b[14:], payload)
	return b
}

func ipv4(src, dst netip.Addr, proto byte, l4 []byte) []byte {
	b := make([]byte, 20+len(l4))
	b[0], b[8], b[9] = 0x45, 64, proto
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
	s, d := src.As4(), dst.As4()
	copy(b[12:], s[:])
	copy(b[16:], d[:])
	copy(b[20:], l4)
	return b
}

func udp(sp, dp uint16, n int) []byte {
	b := make([]byte, 8+n)
	binary.BigEndian.PutUint16(b, sp)
	binary.BigEndian.PutUint16(b[2:], dp)
	binary.BigEndian.PutUint16(b[4:], uint16(len(b)))
	return b
}

func tcp(sp, dp uint16, flags byte, n int) []byte {
	b := make([]byte, 20+n)
	binary.BigEndian.PutUint16(b, sp)
	binary.BigEndian.PutUint16(b[2:], dp)
	b[12], b[13] = 5<<4, flags
	return b
}

func (s *synthetic) add(data []byte) {
	s.pending = append(s.pending, Frame{TS: s.ts, Data: data, WireLen: len(data), LinkType: LinkEthernet})
}

func (s *synthetic) generate() {
	n := byte(s.rng.Intn(s.lanHosts))
	host, hm := netip.AddrFrom4([4]byte{10, 0, 0, 10 + n}), mac(10+n)
	wan := netip.AddrFrom4([4]byte{203, 0, 113, byte(1 + s.rng.Intn(12))})
	port := uint16(40000 + int(n))
	// out/in route a pair of frames through the gateway.
	out := func(dst netip.Addr, proto byte, l4 []byte) {
		s.add(ether(gwMAC, hm, 0x0800, ipv4(host, dst, proto, l4)))
	}
	in := func(src netip.Addr, proto byte, l4 []byte) {
		p := ipv4(src, host, proto, l4)
		if src != gwIP {
			p[8] = 54 // forwarded packets arrive with a decremented TTL
		}
		s.add(ether(hm, gwMAC, 0x0800, p))
	}

	bursting := (s.ts.Unix() % 10) >= 7
	switch r := s.rng.Intn(100); {
	case bursting && r < 70:
		w := netip.MustParseAddr("198.51.100.7")
		out(w, 6, tcp(51000, 443, 0x10, 0))
		in(w, 6, tcp(443, 51000, 0x18, 1400))
	case r < 40:
		out(wan, 6, tcp(port, 443, 0x18, s.rng.Intn(400)))
		in(wan, 6, tcp(443, port, 0x18, s.rng.Intn(1400)))
	case r < 60:
		out(wan, 17, udp(port, 443, s.rng.Intn(1200)))
		in(wan, 17, udp(443, port, s.rng.Intn(1200)))
	case r < 75:
		out(gwIP, 17, udp(port, 53, 40))
		in(gwIP, 17, udp(53, port, 90))
	case r < 85:
		s.add(ether(mdnsM, hm, 0x0800, ipv4(host, mdnsIP, 17, udp(5353, 5353, 60))))
	case r < 92:
		arp := make([]byte, 28)
		copy(arp, []byte{0, 1, 8, 0, 6, 4, 0, 1})
		copy(arp[8:], hm[:])
		a, g := host.As4(), gwIP.As4()
		copy(arp[14:], a[:])
		copy(arp[24:], g[:])
		s.add(ether(bcast, hm, 0x0806, arp))
	default:
		peer := byte(s.rng.Intn(s.lanHosts))
		if peer != n {
			p := netip.AddrFrom4([4]byte{10, 0, 0, 10 + peer})
			s.add(ether(mac(10+peer), hm, 0x0800, ipv4(host, p, 6, tcp(port, 445, 0x18, 800))))
		}
	}
}

func (s *synthetic) Next() (Frame, error) {
	for len(s.pending) == 0 {
		if !s.ts.Before(s.end) {
			return Frame{}, io.EOF
		}
		rate := s.pps
		if s.ts.Unix()%10 >= 7 {
			rate *= 3
		}
		s.ts = s.ts.Add(time.Second / time.Duration(rate))
		s.generate()
	}
	f := s.pending[0]
	s.pending = s.pending[1:]
	return f, nil
}
