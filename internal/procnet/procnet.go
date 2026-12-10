// Package procnet finds which program on this computer owns a network
// connection, by reading /proc. It only looks at the computer it runs on, sends
// nothing, and sees only programs run by the same user: the kernel hides the
// open files of other users' programs from everyone but root.
package procnet

import (
	"bufio"
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Interval is how often the table is rebuilt. A connection that starts and ends
// in between is not attributed.
const Interval = 2 * time.Second

const maxName = 32

type connKey struct {
	proto         string
	local, remote netip.AddrPort
}

type portKey struct {
	proto string
	port  uint16
}

type table struct {
	own  map[netip.Addr]bool
	conn map[connKey]string
	port map[portKey]string
}

// Table answers Program from a snapshot that Refresh replaces whole, so lookups
// from the packet path never wait.
type Table struct {
	root string              // "/proc", or a copy of it in tests
	addr func() []netip.Addr // this computer's own addresses
	cur  atomic.Pointer[table]
}

// New reads from the real /proc.
func New() *Table { return &Table{root: "/proc", addr: ownAddrs} }

// Run keeps the table fresh until ctx ends.
func (t *Table) Run(ctx context.Context) {
	t.Refresh()
	tick := time.NewTicker(Interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			t.Refresh()
		}
	}
}

// Program implements engine.Programs.
func (t *Table) Program(proto string, a, b netip.AddrPort) (string, bool) {
	cur := t.cur.Load()
	if cur == nil {
		return "", false
	}
	aOwn, bOwn := cur.own[a.Addr().Unmap()], cur.own[b.Addr().Unmap()]
	if aOwn == bOwn { // both ends are this computer, or neither is
		return "", false
	}
	local, remote := a, b
	if bOwn {
		local, remote = b, a
	}
	local = netip.AddrPortFrom(local.Addr().Unmap(), local.Port())
	remote = netip.AddrPortFrom(remote.Addr().Unmap(), remote.Port())
	if name := cur.conn[connKey{proto, local, remote}]; name != "" {
		return name, aOwn
	}
	if proto == "udp" {
		return cur.port[portKey{proto, local.Port()}], aOwn
	}
	return "", aOwn
}

type socket struct {
	proto         string
	local, remote netip.AddrPort
}

// Refresh rebuilds the table now.
func (t *Table) Refresh() {
	socks := map[uint64]socket{} // by inode
	for _, f := range []struct{ file, proto string }{
		{"net/tcp", "tcp"}, {"net/tcp6", "tcp"}, {"net/udp", "udp"}, {"net/udp6", "udp"},
	} {
		readSockets(filepath.Join(t.root, f.file), f.proto, socks)
	}
	next := &table{own: map[netip.Addr]bool{}, conn: map[connKey]string{}, port: map[portKey]string{}}
	for _, a := range t.addr() {
		next.own[a.Unmap().WithZone("")] = true
	}
	for inode, name := range t.owners(socks) {
		s := socks[inode]
		switch {
		case s.remote.Addr().IsUnspecified() || s.remote.Port() == 0:
			if s.proto == "udp" {
				next.port[portKey{s.proto, s.local.Port()}] = name
			}
		default:
			next.conn[connKey{s.proto, s.local, s.remote}] = name
		}
	}
	t.cur.Store(next)
}

// owners maps each wanted socket to the program holding it open.
func (t *Table) owners(socks map[uint64]socket) map[uint64]string {
	out := map[uint64]string{}
	if len(socks) == 0 {
		return out
	}
	procs, err := os.ReadDir(t.root)
	if err != nil {
		return out
	}
	for _, p := range procs {
		if _, err := strconv.Atoi(p.Name()); err != nil {
			continue
		}
		fds, err := os.ReadDir(filepath.Join(t.root, p.Name(), "fd"))
		if err != nil {
			continue // another user's program, or one that just ended
		}
		name := ""
		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join(t.root, p.Name(), "fd", fd.Name()))
			if err != nil || !strings.HasPrefix(link, "socket:[") {
				continue
			}
			inode, err := strconv.ParseUint(strings.TrimSuffix(link[len("socket:["):], "]"), 10, 64)
			if err != nil {
				continue
			}
			if _, wanted := socks[inode]; !wanted {
				continue
			}
			if name == "" {
				if name = t.nameOf(p.Name()); name == "" {
					break
				}
			}
			if _, taken := out[inode]; !taken {
				out[inode] = name
			}
		}
	}
	return out
}

// nameOf is the program's file name, or failing that its process name.
func (t *Table) nameOf(pid string) string {
	if exe, err := os.Readlink(filepath.Join(t.root, pid, "exe")); err == nil {
		exe = strings.TrimSuffix(exe, " (deleted)")
		if n := clean(filepath.Base(exe)); n != "" && n != "." && n != "/" {
			return n
		}
	}
	if b, err := os.ReadFile(filepath.Join(t.root, pid, "comm")); err == nil {
		return clean(strings.TrimSpace(string(b)))
	}
	return ""
}

// clean keeps a name short and printable: it comes from a file name, which a
// program can choose freely.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r > 0x7e && r < 0xa0 {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	if r := []rune(s); len(r) > maxName {
		s = string(r[:maxName])
	}
	return strings.TrimSpace(s)
}

func readSockets(path, proto string, into map[uint64]socket) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Scan() // the header
	for n := 0; sc.Scan() && n < 100000; n++ {
		fields := strings.Fields(sc.Text())
		if len(fields) < 10 {
			continue
		}
		local, ok1 := parseAddr(fields[1])
		remote, ok2 := parseAddr(fields[2])
		inode, err := strconv.ParseUint(fields[9], 10, 64)
		if !ok1 || !ok2 || err != nil || inode == 0 {
			continue
		}
		into[inode] = socket{proto, local, remote}
	}
}

// parseAddr reads "0100007F:0035": the kernel prints each 32-bit word of the
// address in the computer's own byte order, and the port as plain hex.
func parseAddr(s string) (netip.AddrPort, bool) {
	host, port, ok := strings.Cut(s, ":")
	if !ok {
		return netip.AddrPort{}, false
	}
	p, err := strconv.ParseUint(port, 16, 16)
	if err != nil {
		return netip.AddrPort{}, false
	}
	var a netip.Addr
	switch len(host) {
	case 8:
		var b [4]byte
		if !word(b[:], host) {
			return netip.AddrPort{}, false
		}
		a = netip.AddrFrom4(b)
	case 32:
		var b [16]byte
		for i := 0; i < 4; i++ {
			if !word(b[i*4:i*4+4], host[i*8:i*8+8]) {
				return netip.AddrPort{}, false
			}
		}
		a = netip.AddrFrom16(b).Unmap()
	default:
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(a, uint16(p)), true
}

func word(dst []byte, hex string) bool {
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return false
	}
	binary.NativeEndian.PutUint32(dst, uint32(v))
	return true
}

func ownAddrs() []netip.Addr {
	var out []netip.Addr
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Addr())
		}
	}
	return out
}
