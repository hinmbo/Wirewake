// Package history keeps recent snapshots in memory so the browser can look back.
// Each is stored gzipped, one per second of capture time, within fixed bounds.
package history

import (
	"bytes"
	"compress/gzip"
	"slices"
	"sync"
)

const (
	step = 1.0 // seconds between kept snapshots
	// A capture clock stepping back this far starts the history again.
	rewind = 5.0
)

type entry struct {
	time float64
	gz   []byte
}

// Store is safe for concurrent use.
type Store struct {
	window   float64 // seconds kept
	maxBytes int

	mu    sync.Mutex
	items []entry
	size  int
	epoch int
}

// New keeps up to window seconds, or maxBytes of compressed data if less fits.
func New(window float64, maxBytes int) *Store {
	return &Store{window: window, maxBytes: maxBytes}
}

// Wants reports whether a snapshot taken at t would be kept.
func (s *Store) Wants(epoch int, t float64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.items)
	return t > 0 && (n == 0 || epoch != s.epoch || t >= s.items[n-1].time+step || t < s.items[n-1].time-rewind)
}

// Add stores the encoded snapshot taken at t. A new epoch discards the old one.
func (s *Store) Add(epoch int, t float64, snapshot []byte) {
	if !s.Wants(epoch, t) {
		return
	}
	var b bytes.Buffer
	z, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed) // the level is valid
	z.Write(snapshot)                               // a buffer cannot fail
	z.Close()

	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.items); n > 0 && (epoch != s.epoch || t < s.items[n-1].time) {
		s.items, s.size = nil, 0
	}
	s.epoch = epoch
	gz := bytes.Clone(b.Bytes()) // do not retain the buffer's spare capacity
	s.items = append(s.items, entry{t, gz})
	s.size += len(gz)
	drop := 0
	for drop < len(s.items)-1 && (t-s.items[drop].time > s.window || s.size > s.maxBytes) {
		s.size -= len(s.items[drop].gz)
		drop++
	}
	s.items = slices.Delete(s.items, 0, drop) // Delete clears the vacated slots
}

// Range is the oldest and newest time held; both are zero when empty.
func (s *Store) Range() (from, to float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.items) == 0 {
		return 0, 0
	}
	return s.items[0].time, s.items[len(s.items)-1].time
}

// At returns the gzipped snapshot in force at t: the last one not after it, or
// the oldest if t is earlier than everything held. The caller must not modify it.
func (s *Store) At(t float64) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.items) == 0 {
		return nil, false
	}
	i, found := slices.BinarySearchFunc(s.items, t, func(e entry, t float64) int {
		switch {
		case e.time < t:
			return -1
		case e.time > t:
			return 1
		}
		return 0
	})
	if !found && i > 0 {
		i--
	}
	return s.items[i].gz, true
}

// Size is the number of snapshots and compressed bytes held.
func (s *Store) Size() (count, bytes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.items), s.size
}
