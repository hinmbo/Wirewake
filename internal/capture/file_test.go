package capture

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func read(t *testing.T, b []byte) []Frame {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := OpenFile(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var out []Frame
	for {
		f, err := s.Next()
		if err != nil {
			return out
		}
		f.Data = append([]byte(nil), f.Data...)
		out = append(out, f)
	}
}

func words(v ...uint32) []byte {
	var b []byte
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, x)
	}
	return b
}

func TestClassicPcap(t *testing.T) {
	b := words(0xa1b2c3d4, 0x00040002, 0, 0, 65535, 1, 5, 250000, 4, 60)
	got := read(t, append(b, 1, 2, 3, 4))
	if len(got) != 1 || got[0].WireLen != 60 || got[0].TS.UnixMilli() != 5250 || got[0].LinkType != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestPcapNG(t *testing.T) {
	b := words(0x0a0d0d0a, 28, 0x1a2b3c4d, 1, 0xffffffff, 0xffffffff, 28)
	b = append(b, words(1, 20, 1, 0, 20)...)
	b = append(b, words(6, 36, 0, 0, 2_500_000, 4, 60, 0x04030201, 36)...)
	got := read(t, b)
	if len(got) != 1 || got[0].WireLen != 60 || got[0].TS.UnixMilli() != 2500 || len(got[0].Data) != 4 {
		t.Fatalf("%+v", got)
	}
}
