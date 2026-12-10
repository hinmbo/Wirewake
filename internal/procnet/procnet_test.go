package procnet

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func hex4(a netip.Addr) string {
	b := a.As4()
	return fmt.Sprintf("%08X", binary.NativeEndian.Uint32(b[:]))
}

func hex16(a netip.Addr) string {
	b := a.As16()
	var sb strings.Builder
	for i := 0; i < 4; i++ {
		fmt.Fprintf(&sb, "%08X", binary.NativeEndian.Uint32(b[i*4:]))
	}
	return sb.String()
}

func row(local, remote string, inode int) string {
	return fmt.Sprintf("   0: %s %s 01 00000000:00000000 00:00000000 00000000  1000        0 %d 1 0000000000000000 100 0 0 10 0\n", local, remote, inode)
}

const header = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fakeProc builds a /proc with one program per entry.
func fakeProc(t *testing.T, tcp, tcp6, udp string, programs map[string][]int) string {
	root := t.TempDir()
	write(t, filepath.Join(root, "net/tcp"), header+tcp)
	write(t, filepath.Join(root, "net/tcp6"), header+tcp6)
	write(t, filepath.Join(root, "net/udp"), header+udp)
	write(t, filepath.Join(root, "net/udp6"), header)
	for pid, inodes := range programs {
		dir := filepath.Join(root, pid, "fd")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i, n := range inodes {
			if err := os.Symlink(fmt.Sprintf("socket:[%d]", n), filepath.Join(dir, fmt.Sprint(i+3))); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(t, filepath.Join(root, "not-a-pid", "fd", "x"), "")
	return root
}

func TestLookup(t *testing.T) {
	me, remote := netip.MustParseAddr("192.168.1.20"), netip.MustParseAddr("93.184.216.34")
	dns := netip.MustParseAddr("192.168.1.1")
	root := fakeProc(t,
		row(hex4(me)+":C350", hex4(remote)+":01BB", 555), // me:50000 -> remote:443
		row(strings.Repeat("0", 32)+":C351", strings.Repeat("0", 32)+":0000", 556),
		row(hex4(me)+":8000", hex4(dns)+":0035", 777)+row("00000000:14E9", "00000000:0000", 778),
		map[string][]int{"100": {555}, "200": {777}, "300": {778}})
	write(t, filepath.Join(root, "200", "comm"), "dnsclient\n")
	write(t, filepath.Join(root, "300", "comm"), "mdns\x1b[31mthing\n")
	if err := os.Symlink("/usr/lib/firefox/firefox", filepath.Join(root, "100", "exe")); err != nil {
		t.Fatal(err)
	}
	tb := &Table{root: root, addr: func() []netip.Addr { return []netip.Addr{me} }}
	tb.Refresh()

	ap := func(a netip.Addr, p uint16) netip.AddrPort { return netip.AddrPortFrom(a, p) }
	// Out and back, whichever end is named first.
	if n, local := tb.Program("tcp", ap(me, 50000), ap(remote, 443)); n != "firefox" || !local {
		t.Errorf("outgoing = %q, %v", n, local)
	}
	if n, local := tb.Program("tcp", ap(remote, 443), ap(me, 50000)); n != "firefox" || local {
		t.Errorf("incoming = %q, %v", n, local)
	}
	// A different connection on the same local port is not attributed.
	if n, _ := tb.Program("tcp", ap(me, 50000), ap(remote, 8443)); n != "" {
		t.Errorf("other port attributed to %q", n)
	}
	if n, _ := tb.Program("udp", ap(me, 0x8000), ap(dns, 53)); n != "dnsclient" {
		t.Errorf("udp = %q", n)
	}
	// An unconnected UDP socket answers by its port alone; the comm name is cleaned.
	if n, _ := tb.Program("udp", ap(remote, 9999), ap(me, 0x14E9)); n != "mdns[31mthing" {
		t.Errorf("udp listener = %q", n)
	}
	// Traffic between two other machines, or two of ours, is nobody's.
	if n, _ := tb.Program("tcp", ap(remote, 443), ap(dns, 50000)); n != "" {
		t.Errorf("foreign traffic attributed to %q", n)
	}
	if n, _ := tb.Program("tcp", ap(me, 50000), ap(me, 443)); n != "" {
		t.Errorf("own traffic attributed to %q", n)
	}
}

func TestIPv6AndMapped(t *testing.T) {
	me, remote := netip.MustParseAddr("2001:db8::5"), netip.MustParseAddr("2606:4700::1111")
	mapped := netip.MustParseAddr("::ffff:192.168.1.20")
	four := netip.MustParseAddr("192.168.1.20")
	srv := netip.MustParseAddr("93.184.216.34")
	root := fakeProc(t, "",
		row(hex16(me)+":D903", hex16(remote)+":01BB", 1)+row(hex16(mapped)+":D904", hex16(netip.AddrFrom16(srv.As16()))+":0050", 2),
		"", map[string][]int{"10": {1, 2}})
	write(t, filepath.Join(root, "10", "comm"), "curl\n")
	tb := &Table{root: root, addr: func() []netip.Addr { return []netip.Addr{me, four} }}
	tb.Refresh()
	if n, local := tb.Program("tcp", netip.AddrPortFrom(me, 55555), netip.AddrPortFrom(remote, 443)); n != "curl" || !local {
		t.Errorf("v6 = %q, %v", n, local)
	}
	// A dual-stack socket talking to an IPv4 server shows up as IPv4 on the wire.
	if n, _ := tb.Program("tcp", netip.AddrPortFrom(four, 0xD904), netip.AddrPortFrom(srv, 80)); n != "curl" {
		t.Errorf("mapped = %q", n)
	}
}

func TestParseAddrRejectsJunk(t *testing.T) {
	for _, s := range []string{"", "zz:0050", "0100007F", "0100007F:ZZZZ", "0100007F00:0050", "0100007F:12345"} {
		if _, ok := parseAddr(s); ok {
			t.Errorf("parseAddr(%q) accepted", s)
		}
	}
}

func TestCleanLimits(t *testing.T) {
	if got := clean(strings.Repeat("é", 100)); len([]rune(got)) != maxName {
		t.Errorf("clean kept %d runes", len([]rune(got)))
	}
	if got := clean("a\x00b\nc"); got != "abc" {
		t.Errorf("clean = %q", got)
	}
}
