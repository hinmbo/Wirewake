package dissect

import (
	"encoding/binary"
	"net/netip"
	"testing"

	"wirewake/internal/capture"
)

func frame(b []byte) capture.Frame {
	return capture.Frame{Data: b, WireLen: len(b), LinkType: capture.LinkEthernet}
}

func udp4(sp, dp uint16, payload []byte) []byte {
	b := make([]byte, 14+20+8+len(payload))
	b[0], b[6] = 2, 2
	b[12] = 0x08
	ip := b[14:]
	ip[0], ip[9] = 0x45, 17
	binary.BigEndian.PutUint16(ip[2:], uint16(len(ip)))
	copy(ip[12:], []byte{192, 168, 1, 1, 192, 168, 1, 10})
	u := ip[20:]
	binary.BigEndian.PutUint16(u, sp)
	binary.BigEndian.PutUint16(u[2:], dp)
	copy(u[8:], payload)
	return b
}

func TestDNSAnswerNamesAddress(t *testing.T) {
	msg := []byte{0, 1, 0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0,
		7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 3, 'c', 'o', 'm', 0, 0, 1, 0, 1,
		0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 93, 184, 216, 34}
	r, ok := Decode(frame(udp4(53, 40000, msg)))
	if !ok {
		t.Fatal("decode failed")
	}
	want := Hint{HintName, netip.MustParseAddr("93.184.216.34"), "example.com"}
	for _, h := range r.Hints {
		if h == want {
			return
		}
	}
	t.Fatalf("missing name hint: %+v", r.Hints)
}

func TestCompressionLoopTerminates(t *testing.T) {
	msg := []byte{0, 1, 0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0, 0xc0, 12, 0, 1, 0, 1}
	Decode(frame(udp4(53, 40000, msg)))
}

func TestHostileNamesAreCleaned(t *testing.T) {
	if got := clean("<img src=x onerror=1>\x00."); got != "img srcx onerror1" {
		t.Fatalf("got %q", got)
	}
}

// Run with: go test -fuzz=FuzzDecode ./internal/dissect
func FuzzDecode(f *testing.F) {
	f.Add(udp4(53, 1, make([]byte, 40)), 1)
	f.Add(udp4(68, 67, make([]byte, 260)), 1)
	f.Add(udp4(5353, 5353, []byte{0, 0, 0x84, 0, 0, 0, 0, 1}), 1)
	f.Fuzz(func(t *testing.T, b []byte, link int) {
		Decode(capture.Frame{Data: b, WireLen: len(b), LinkType: link})
		Decode(frame(b))
	})
}

func TestIPv6HopLimitMarksOnLink(t *testing.T) {
	for hl, want := range map[byte]bool{64: true, 255: true, 57: false} {
		b := make([]byte, 14+40+8)
		b[12], b[13] = 0x86, 0xdd
		ip := b[14:]
		ip[0], ip[5], ip[6], ip[7] = 0x60, 8, 17, hl
		ip[8], ip[9], ip[24], ip[25] = 0x20, 0x01, 0x20, 0x01
		r, ok := Decode(frame(b))
		if !ok || r.OnLink != want {
			t.Fatalf("hop limit %d: ok=%v onLink=%v", hl, ok, r.OnLink)
		}
	}
}
