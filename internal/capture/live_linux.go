//go:build linux

package capture

import (
	"errors"
	"fmt"
	"net"
	"os"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	solPacket           = 263
	packetAddMembership = 1
	packetStatistics    = 6
	packetMrPromisc     = 1
)

// Live reads an interface through an AF_PACKET socket (no libpcap or CGO).
type Live struct {
	fd       int
	index    int  // the interface's
	down     bool // it went down, and nothing has arrived since
	loopback bool
	link     int
	buf      []byte
	closed   atomic.Bool
}

func htons(v uint16) uint16 { return v<<8 | v>>8 }

// OpenLive opens name for passive capture; it needs root or CAP_NET_RAW.
func OpenLive(name string, promisc bool) (*Live, error) {
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return nil, fmt.Errorf("interface %q: %w", name, err)
	}
	// Protocol 0 receives nothing until Bind, so no other interface's packets
	// can slip in between socket creation and binding.
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, syscall.EPERM) || errors.Is(err, os.ErrPermission) {
			return nil, fmt.Errorf("live capture needs CAP_NET_RAW: run with sudo, or `sudo setcap cap_net_raw+ep ./wirewake` (%w)", err)
		}
		return nil, fmt.Errorf("socket: %w", err)
	}
	fail := func(what string, err error) (*Live, error) {
		syscall.Close(fd)
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrLinklayer{Protocol: htons(syscall.ETH_P_ALL), Ifindex: ifc.Index}); err != nil {
		return fail("bind", err)
	}
	if promisc {
		// struct packet_mreq; the kernel drops membership when the socket closes.
		mreq := struct {
			ifindex int32
			typ     uint16
			alen    uint16
			addr    [8]byte
		}{ifindex: int32(ifc.Index), typ: packetMrPromisc}
		if err := syscall.SetsockoptString(fd, solPacket, packetAddMembership,
			string((*[16]byte)(unsafe.Pointer(&mreq))[:])); err != nil {
			return fail("promiscuous mode", err)
		}
	}
	_ = syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_RCVBUF, 4<<20)
	// A receive timeout lets Next return so Close takes effect on quiet links.
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Usec: 200000}); err != nil {
		return fail("set timeout", err)
	}
	loopback := ifc.Flags&net.FlagLoopback != 0
	link := LinkEthernet
	// Tunnels such as WireGuard or tun deliver bare IP packets with no MAC.
	if len(ifc.HardwareAddr) == 0 && !loopback {
		link = LinkRaw
	}
	return &Live{fd: fd, index: ifc.Index, loopback: loopback, link: link, buf: make([]byte, 65536)}, nil
}

// ErrTimeout means no packet arrived within the poll interval.
var ErrTimeout = errors.New("capture: timeout")

// Next returns the next frame, or ErrTimeout on a quiet interface.
func (l *Live) Next() (Frame, error) {
	for {
		if l.closed.Load() {
			return Frame{}, os.ErrClosed
		}
		// MSG_TRUNC reports the real length even if it exceeds the buffer.
		n, from, err := syscall.Recvfrom(l.fd, l.buf, syscall.MSG_TRUNC)
		if err != nil {
			switch {
			// An interface may be taken down to change networks. The socket
			// stays bound and resumes when it comes back up.
			case errors.Is(err, syscall.ENETDOWN):
				l.down = true
				time.Sleep(200 * time.Millisecond)
			case !errors.Is(err, syscall.EAGAIN) && !errors.Is(err, syscall.EINTR):
				return Frame{}, fmt.Errorf("recv: %w", err)
			}
			// One that was removed will not come back to this socket.
			if l.down {
				if _, err := net.InterfaceByIndex(l.index); err != nil {
					return Frame{}, fmt.Errorf("interface removed: %w", err)
				}
			}
			return Frame{}, ErrTimeout
		}
		l.down = false
		// Loopback delivers every packet twice (outgoing and incoming).
		if sa, ok := from.(*syscall.SockaddrLinklayer); ok && l.loopback && sa.Pkttype == syscall.PACKET_OUTGOING {
			continue
		}
		return Frame{TS: time.Now(), Data: l.buf[:min(n, len(l.buf))], WireLen: n, LinkType: l.link}, nil
	}
}

// Drops returns packets the kernel dropped since the previous call.
func (l *Live) Drops() uint64 {
	var st struct{ packets, drops uint32 }
	size := uint32(unsafe.Sizeof(st))
	_, _, errno := syscall.Syscall6(syscall.SYS_GETSOCKOPT, uintptr(l.fd), solPacket, packetStatistics,
		uintptr(unsafe.Pointer(&st)), uintptr(unsafe.Pointer(&size)), 0)
	if errno != 0 {
		return 0
	}
	return uint64(st.drops)
}

// Close releases the socket. Call it from the goroutine that calls Next, so the
// descriptor is never closed (and reused) while a read is in flight.
func (l *Live) Close() error {
	if l.closed.Swap(true) {
		return nil
	}
	return syscall.Close(l.fd)
}
