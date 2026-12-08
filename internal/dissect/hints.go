package dissect

import (
	"encoding/binary"
	"net/netip"
	"strings"
)

// HintKind says what a passive observation tells us.
type HintKind uint8

const (
	HintName       HintKind = iota + 1 // Addr is known as Name (DNS/mDNS answer)
	HintSelfName                       // the sender calls itself Name
	HintSNI                            // the destination was addressed as Name (TLS)
	HintDNSServer                      // the sender answered a DNS query
	HintMDNS                           // the sender speaks mDNS
	HintDHCPServer                     // the sender hands out leases
)

// Hint is one passive clue extracted from a payload.
type Hint struct {
	Kind HintKind
	Addr netip.Addr
	Name string
}

// maxHints bounds the work one hostile packet can cause.
const maxHints = 24

func (r *Record) add(k HintKind, a netip.Addr, name string) {
	if len(r.Hints) >= maxHints {
		return
	}
	if k == HintName || k == HintSelfName || k == HintSNI {
		if name = clean(name); name == "" {
			return
		}
	}
	r.Hints = append(r.Hints, Hint{k, a, name})
}

// clean restricts attacker-controlled names to a printable, bounded subset.
func clean(s string) string {
	s = strings.TrimSuffix(s, ".")
	if len(s) > 120 {
		s = s[:120]
	}
	return strings.Map(func(c rune) rune {
		if c == '-' || c == '_' || c == '.' || c == ' ' ||
			(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			return c
		}
		return -1
	}, s)
}

func (r *Record) udpHints(p []byte) {
	switch {
	case r.SrcPort == 5353 || r.DstPort == 5353:
		r.add(HintMDNS, r.SrcIP, "")
		r.dns(p, true)
	case r.SrcPort == 53:
		r.dns(p, false)
	case r.SrcPort == 67 || r.SrcPort == 68:
		r.dhcp(p)
	}
}

func (r *Record) tcpHints(p []byte) {
	if r.SrcPort == 53 && len(p) > 2 {
		r.dns(p[2:], false)
		return
	}
	if name := sni(p); name != "" {
		r.add(HintSNI, r.DstIP, name)
	}
}

// dnsName reads a possibly compressed name and returns the offset after it.
func dnsName(msg []byte, off int) (string, int, bool) {
	var sb strings.Builder
	end, jumps := -1, 0
	for {
		if off >= len(msg) {
			return "", 0, false
		}
		n := int(msg[off])
		switch {
		case n == 0:
			if end < 0 {
				end = off + 1
			}
			return sb.String(), end, true
		case n&0xc0 == 0xc0:
			if off+1 >= len(msg) || jumps > 10 { // guard against pointer loops
				return "", 0, false
			}
			if end < 0 {
				end = off + 2
			}
			jumps++
			off = int(binary.BigEndian.Uint16(msg[off:]) & 0x3fff)
		case n&0xc0 != 0 || off+1+n > len(msg) || sb.Len() > 255:
			return "", 0, false
		default:
			sb.Write(msg[off+1 : off+1+n])
			sb.WriteByte('.')
			off += 1 + n
		}
	}
}

func (r *Record) dns(msg []byte, mdns bool) {
	if len(msg) < 12 || msg[2]&0x80 == 0 { // responses only
		return
	}
	if !mdns {
		r.add(HintDNSServer, r.SrcIP, "")
	}
	qd := int(binary.BigEndian.Uint16(msg[4:]))
	rrs := int(binary.BigEndian.Uint16(msg[6:])) + int(binary.BigEndian.Uint16(msg[8:])) + int(binary.BigEndian.Uint16(msg[10:]))
	off, question := 12, ""
	for i := 0; i < qd && i < 8; i++ {
		name, next, ok := dnsName(msg, off)
		if !ok {
			return
		}
		if i == 0 {
			question = name
		}
		off = next + 4
	}
	for i := 0; i < rrs && i < 64; i++ {
		name, next, ok := dnsName(msg, off)
		if !ok || next+10 > len(msg) {
			return
		}
		typ, n := binary.BigEndian.Uint16(msg[next:]), int(binary.BigEndian.Uint16(msg[next+8:]))
		data := next + 10
		if data+n > len(msg) {
			return
		}
		// Through a CNAME chain, the name the client asked for is the useful one.
		if !mdns && question != "" {
			name = question
		}
		switch {
		case typ == 1 && n == 4:
			r.add(HintName, netip.AddrFrom4([4]byte(msg[data:data+4])), name)
		case typ == 28 && n == 16:
			r.add(HintName, netip.AddrFrom16([16]byte(msg[data:data+16])), name)
		}
		off = data + n
	}
}

func (r *Record) dhcp(p []byte) {
	if len(p) < 240 || binary.BigEndian.Uint32(p[236:]) != 0x63825363 {
		return
	}
	if p[0] == 2 {
		r.add(HintDHCPServer, r.SrcIP, "")
	}
	for i := 240; i+1 < len(p) && p[i] != 255; {
		if p[i] == 0 {
			i++
			continue
		}
		n := int(p[i+1])
		if i+2+n > len(p) {
			return
		}
		if p[i] == 12 && p[0] == 1 {
			r.add(HintSelfName, r.SrcIP, string(p[i+2:i+2+n]))
		}
		i += 2 + n
	}
}

// sni extracts the server name from a TLS ClientHello held in one segment.
func sni(p []byte) string {
	if len(p) < 43 || p[0] != 0x16 || p[1] != 3 || p[5] != 1 {
		return ""
	}
	i := 43 // record(5) + handshake(4) + version(2) + random(32)
	skip := func(lenBytes int) bool {
		if i+lenBytes > len(p) {
			return false
		}
		n := 0
		for k := 0; k < lenBytes; k++ {
			n = n<<8 | int(p[i+k])
		}
		i += lenBytes + n
		return i <= len(p)
	}
	if !skip(1) || !skip(2) || !skip(1) || i+2 > len(p) { // session, ciphers, compression
		return ""
	}
	i += 2
	for i+4 <= len(p) {
		typ, n := binary.BigEndian.Uint16(p[i:]), int(binary.BigEndian.Uint16(p[i+2:]))
		i += 4
		if typ == 0 {
			if i+5 > len(p) {
				return ""
			}
			l := int(binary.BigEndian.Uint16(p[i+3:]))
			if i+5+l > len(p) {
				return ""
			}
			return string(p[i+5 : i+5+l])
		}
		i += n
	}
	return ""
}

func (r *Record) lldp(d []byte) {
	for len(d) >= 2 {
		h := binary.BigEndian.Uint16(d)
		typ, n := h>>9, int(h&0x1ff)
		if typ == 0 || 2+n > len(d) {
			return
		}
		if typ == 5 {
			r.add(HintSelfName, netip.Addr{}, string(d[2:2+n]))
		}
		d = d[2+n:]
	}
}

func (r *Record) cdp(d []byte) {
	if len(d) < 4 {
		return
	}
	d = d[4:]
	for len(d) >= 4 {
		typ, n := binary.BigEndian.Uint16(d), int(binary.BigEndian.Uint16(d[2:]))
		if n < 4 || n > len(d) {
			return
		}
		if typ == 1 {
			r.add(HintSelfName, netip.Addr{}, string(d[4:n]))
		}
		d = d[n:]
	}
}
