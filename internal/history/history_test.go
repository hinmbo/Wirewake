package history

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"testing"
)

func read(t *testing.T, s *Store, at float64) string {
	t.Helper()
	gz, ok := s.At(at)
	if !ok {
		return ""
	}
	r, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestStore(t *testing.T) {
	s := New(10, 1<<20)
	if _, ok := s.At(1); ok {
		t.Fatal("empty store returned something")
	}
	for i := 0; i <= 100; i++ { // every 0.3 s from 1000 to 1030
		at := 1000 + float64(i)*0.3
		s.Add(1, at, fmt.Appendf(nil, "%.1f", at))
	}
	from, to := s.Range()
	if to-from > 10 || to < 1029 || from < 1019 {
		t.Fatalf("range %v %v", from, to)
	}
	if n, _ := s.Size(); n > 11 {
		t.Fatalf("more than one per second: %d", n)
	}
	if got := read(t, s, 0); got != fmt.Sprintf("%.1f", from) {
		t.Fatalf("before the start: %s", got)
	}
	if got := read(t, s, 1e12); got != fmt.Sprintf("%.1f", to) {
		t.Fatalf("after the end: %s", got)
	}
	if got := read(t, s, from+0.5); got != fmt.Sprintf("%.1f", from) {
		t.Fatalf("between: %s", got)
	}

	s.Add(2, 500, []byte("restarted"))
	if f, to := s.Range(); f != 500 || to != 500 {
		t.Fatalf("new epoch: %v %v", f, to)
	}
	s.Add(2, 499, []byte("jitter")) // small step back: ignored
	s.Add(2, 100, []byte("clock reset"))
	if f, to := s.Range(); f != 100 || to != 100 {
		t.Fatalf("clock reset: %v %v", f, to)
	}

	// The byte cap wins over the window, but the newest always stays.
	s = New(1000, 1)
	s.Add(1, 1, []byte("a"))
	s.Add(1, 3, []byte("b"))
	if n, _ := s.Size(); n != 1 || read(t, s, 3) != "b" {
		t.Fatalf("cap: %d", n)
	}
}
