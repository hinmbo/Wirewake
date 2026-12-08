// Package dissect turns raw frames into compact, self-contained records. A
// Record never aliases the capture buffer, so it is safe to send across
// goroutines.
package dissect

import (
	"encoding/binary"
	"net"
	"net/netip"
	"time"

	"wirewake/internal/capture"
)

// MAC is a hardware address held by value.
type MAC [6]byte

func (m MAC) String() string { return net.HardwareAddr(m[:]).String() }

// IsUnicast reports whether m identifies a single station.
func (m MAC) IsUnicast() bool { return m != MAC{} && m[0]&1 == 0 }

// Transport / protocol names used in Record.Proto.
const (
	ProtoTCP   = "tcp"
	ProtoUDP   = "udp"
	ProtoICMP  = "icmp"
	ProtoARP   = "arp"
	ProtoLLDP  = "lldp"
	ProtoCDP   = "cdp"
	ProtoOther = "other"
)

// Record is the normalised view of one packet.
type Record struct {
	TS               time.Time
	Length           int // bytes on the wire
	SrcMAC, DstMAC   MAC
	SrcIP, DstIP     netip.Addr // zero for non-IP frames
	Proto            string
	SrcPort, DstPort uint16
	SYN, ACK         bool
	OnLink           bool // SrcIP is proven to be on this segment (ARP, NDP, IPv6 hop limit)
	Hints            []Hint
}

// Decode parses one frame. ok is false if nothing useful could be extracted.
func Decode(f capture.Frame) (r Record, ok bool) {
	r.TS, r.Length = f.TS, f.WireLen
	d := f.Data
	var etype uint16
	switch f.LinkType {
	case capture.LinkEthernet:
		if len(d) < 14 {
			return r, false
		}
		copy(r.DstMAC[:], d)
		copy(r.SrcMAC[:], d[6:])
		etype, d = binary.BigEndian.Uint16(d[12:]), d[14:]
	case capture.LinkSLL:
		if len(d) < 16 {
			return r, false
		}
		if binary.BigEndian.Uint16(d[4:]) == 6 {
			copy(r.SrcMAC[:], d[6:])
		}
		etype, d = binary.BigEndian.Uint16(d[14:]), d[16:]
	case capture.LinkRaw:
		if len(d) < 1 {
			return r, false
		}
		etype = 0x0800
		if d[0]>>4 == 6 {
			etype = 0x86dd
		}
	default:
		return r, false
	}
	for (etype == 0x8100 || etype == 0x88a8) && len(d) >= 4 { // VLAN tags
		etype, d = binary.BigEndian.Uint16(d[2:]), d[4:]
	}
	switch {
	case etype == 0x0800:
		return r, r.ipv4(d)
	case etype == 0x86dd:
		return r, r.ipv6(d)
	case etype == 0x0806:
		return r, r.arp(d)
	case etype == 0x88cc:
		r.Proto = ProtoLLDP
		r.lldp(d)
		return r, true
	case etype <= 1500: // 802.3 length field: CDP lives in LLC/SNAP
		if len(d) >= 8 && d[0] == 0xaa && d[1] == 0xaa && d[3] == 0 && d[4] == 0 && d[5] == 0x0c &&
			binary.BigEndian.Uint16(d[6:]) == 0x2000 {
			r.Proto = ProtoCDP
			r.cdp(d[8:])
			return r, true
		}
	}
	r.Proto = ProtoOther
	return r, true
}

func (r *Record) arp(d []byte) bool {
	if len(d) < 28 || binary.BigEndian.Uint16(d[2:]) != 0x0800 || d[4] != 6 || d[5] != 4 {
		return false
	}
	r.Proto = ProtoARP
	copy(r.SrcMAC[:], d[8:]) // the sender hardware address is authoritative
	r.SrcIP = netip.AddrFrom4([4]byte(d[14:18]))
	r.DstIP = netip.AddrFrom4([4]byte(d[24:28]))
	r.OnLink = true
	return true
}

func (r *Record) ipv4(d []byte) bool {
	if len(d) < 20 || d[0]>>4 != 4 {
		return false
	}
	hl, total := int(d[0]&0x0f)*4, int(binary.BigEndian.Uint16(d[2:]))
	if hl < 20 || hl > len(d) {
		return false
	}
	r.SrcIP = netip.AddrFrom4([4]byte(d[12:16]))
	r.DstIP = netip.AddrFrom4([4]byte(d[16:20]))
	proto := d[9]
	end := len(d)
	if total >= hl && total < end {
		end = total // strip Ethernet padding
	}
	if binary.BigEndian.Uint16(d[6:])&0x1fff != 0 { // later fragment: no L4 header
		r.Proto = ipProtoName(proto)
		return true
	}
	r.transport(proto, d[hl:end])
	return true
}

func (r *Record) ipv6(d []byte) bool {
	if len(d) < 40 || d[0]>>4 != 6 {
		return false
	}
	r.SrcIP = netip.AddrFrom16([16]byte(d[8:24]))
	r.DstIP = netip.AddrFrom16([16]byte(d[24:40]))
	next, p := d[6], d[40:]
	// Routers decrement the hop limit, so a unicast packet still carrying a
	// common initial value was sent by a station on this segment.
	if hl := d[7]; (hl == 64 || hl == 128 || hl == 255) && r.DstIP.IsGlobalUnicast() {
		r.OnLink = true
	}
	if n := int(binary.BigEndian.Uint16(d[4:])); n > 0 && n < len(p) {
		p = p[:n]
	}
	for i := 0; i < 8; i++ { // bounded walk over extension headers
		switch next {
		case 0, 43, 60:
			if len(p) < 8 || (int(p[1])+1)*8 > len(p) {
				r.Proto = ProtoOther
				return true
			}
			next, p = p[0], p[(int(p[1])+1)*8:]
		case 44:
			if len(p) < 8 || binary.BigEndian.Uint16(p[2:])&0xfff8 != 0 {
				r.Proto = ProtoOther
				return true
			}
			next, p = p[0], p[8:]
		default:
			// Neighbor solicitation/advertisement never cross a router.
			if next == 58 && len(p) > 0 && (p[0] == 135 || p[0] == 136) {
				r.OnLink = true
			}
			r.transport(next, p)
			return true
		}
	}
	r.Proto = ProtoOther
	return true
}

func ipProtoName(p byte) string {
	switch p {
	case 6:
		return ProtoTCP
	case 17:
		return ProtoUDP
	case 1, 58:
		return ProtoICMP
	}
	return ProtoOther
}

func (r *Record) transport(proto byte, p []byte) {
	r.Proto = ipProtoName(proto)
	switch r.Proto {
	case ProtoTCP:
		if len(p) < 20 {
			return
		}
		r.SrcPort, r.DstPort = binary.BigEndian.Uint16(p), binary.BigEndian.Uint16(p[2:])
		r.SYN, r.ACK = p[13]&0x02 != 0, p[13]&0x10 != 0
		if off := int(p[12]>>4) * 4; off >= 20 && off < len(p) {
			r.tcpHints(p[off:])
		}
	case ProtoUDP:
		if len(p) < 8 {
			return
		}
		r.SrcPort, r.DstPort = binary.BigEndian.Uint16(p), binary.BigEndian.Uint16(p[2:])
		r.udpHints(p[8:])
	}
}
