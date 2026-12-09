package capture

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// maxBlock bounds allocations so a corrupt or hostile file cannot make us
// allocate gigabytes from a bogus length field.
const maxBlock = 1 << 20

type iface struct {
	link  int
	units uint64 // timestamp units per second
}

type fileSource struct {
	f      io.Closer
	r      *bufio.Reader
	order  binary.ByteOrder
	ng     bool
	nanos  bool
	link   int
	ifaces []iface
	buf    []byte
}

// OpenFile opens a classic pcap or pcapng capture (pure Go, no libpcap).
func OpenFile(path string) (Source, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	s := &fileSource{f: f, r: bufio.NewReaderSize(f, 1<<16)}
	if err := s.header(); err != nil {
		f.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// OpenStream reads a pcap or pcapng capture as it arrives: from standard input
// when path is "-", otherwise from a file or named pipe. A pipe from
// `ssh router tcpdump -w -` is the usual use. Close ends the reading only for
// sources that can be interrupted; the program exits soon after anyway.
func OpenStream(path string, stdin io.Reader) (Source, error) {
	var r io.Reader = stdin
	var c io.Closer = io.NopCloser(nil)
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		r, c = f, f
	}
	s := &fileSource{f: c, r: bufio.NewReaderSize(r, 1<<16)}
	if err := s.header(); err != nil {
		c.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

func (s *fileSource) header() error {
	magic, err := s.r.Peek(4)
	if err != nil {
		return fmt.Errorf("read magic: %w", err)
	}
	if binary.BigEndian.Uint32(magic) == 0x0a0d0d0a {
		s.ng = true
		return nil
	}
	var h [24]byte
	if _, err := io.ReadFull(s.r, h[:]); err != nil {
		return fmt.Errorf("read header: %w", err)
	}
	switch binary.LittleEndian.Uint32(h[:4]) {
	case 0xa1b2c3d4:
		s.order = binary.LittleEndian
	case 0xa1b23c4d:
		s.order, s.nanos = binary.LittleEndian, true
	case 0xd4c3b2a1:
		s.order = binary.BigEndian
	case 0x4d3cb2a1:
		s.order, s.nanos = binary.BigEndian, true
	default:
		return errors.New("not a pcap or pcapng file")
	}
	s.link = int(s.order.Uint32(h[20:]) & 0xffff)
	return nil
}

func (s *fileSource) Close() error { return s.f.Close() }

func (s *fileSource) read(n int) ([]byte, error) {
	if n < 0 || n > maxBlock {
		return nil, fmt.Errorf("implausible record length %d", n)
	}
	if cap(s.buf) < n {
		s.buf = make([]byte, n)
	}
	b := s.buf[:n]
	if _, err := io.ReadFull(s.r, b); err != nil {
		// A capture cut off mid-record ends cleanly.
		return nil, io.EOF
	}
	return b, nil
}

func (s *fileSource) Next() (Frame, error) {
	if s.ng {
		return s.nextNG()
	}
	var h [16]byte
	if _, err := io.ReadFull(s.r, h[:]); err != nil {
		return Frame{}, io.EOF
	}
	sec, frac := int64(s.order.Uint32(h[0:])), int64(s.order.Uint32(h[4:]))
	if !s.nanos {
		frac *= 1000
	}
	data, err := s.read(int(s.order.Uint32(h[8:])))
	if err != nil {
		return Frame{}, err
	}
	return Frame{TS: time.Unix(sec, frac), Data: data, WireLen: int(s.order.Uint32(h[12:])), LinkType: s.link}, nil
}

func (s *fileSource) nextNG() (Frame, error) {
	for {
		h, err := s.r.Peek(12)
		if err != nil {
			return Frame{}, io.EOF
		}
		if binary.BigEndian.Uint32(h) == 0x0a0d0d0a { // section header sets byte order
			if binary.LittleEndian.Uint32(h[8:]) == 0x1a2b3c4d {
				s.order = binary.LittleEndian
			} else {
				s.order = binary.BigEndian
			}
			s.ifaces = s.ifaces[:0]
		}
		if s.order == nil {
			return Frame{}, errors.New("pcapng: missing section header")
		}
		typ, total := s.order.Uint32(h), int(s.order.Uint32(h[4:]))
		if total < 12 || total%4 != 0 {
			return Frame{}, fmt.Errorf("pcapng: bad block length %d", total)
		}
		if total > maxBlock {
			if _, err := s.r.Discard(total); err != nil {
				return Frame{}, io.EOF
			}
			continue
		}
		blk, err := s.read(total)
		if err != nil {
			return Frame{}, err
		}
		body := blk[8 : total-4]
		switch typ {
		case 1: // interface description
			if len(body) >= 8 {
				s.ifaces = append(s.ifaces, iface{link: int(s.order.Uint16(body)), units: s.tsResolution(body[8:])})
			}
		case 6: // enhanced packet
			if len(body) < 20 {
				continue
			}
			id, capLen := int(s.order.Uint32(body)), int(s.order.Uint32(body[12:]))
			if id < 0 || id >= len(s.ifaces) || capLen < 0 || capLen > len(body)-20 {
				continue
			}
			in := s.ifaces[id]
			t := uint64(s.order.Uint32(body[4:]))<<32 | uint64(s.order.Uint32(body[8:]))
			nanos := float64(t%in.units) / float64(in.units) * 1e9
			return Frame{TS: time.Unix(int64(t/in.units), int64(nanos)), Data: body[20 : 20+capLen],
				WireLen: int(s.order.Uint32(body[16:])), LinkType: in.link}, nil
		}
	}
}

// tsResolution reads the if_tsresol option; the default is microseconds.
func (s *fileSource) tsResolution(opts []byte) uint64 {
	for len(opts) >= 4 {
		code, n := s.order.Uint16(opts), int(s.order.Uint16(opts[2:]))
		if code == 0 || 4+n > len(opts) {
			break
		}
		if code == 9 && n >= 1 {
			v := opts[4]
			if v&0x80 != 0 && v&0x7f < 63 {
				return 1 << (v & 0x7f)
			}
			if v <= 18 {
				u := uint64(1)
				for i := byte(0); i < v; i++ {
					u *= 10
				}
				return u
			}
		}
		next := 4 + (n+3)&^3
		if next > len(opts) {
			break
		}
		opts = opts[next:]
	}
	return 1_000_000
}
