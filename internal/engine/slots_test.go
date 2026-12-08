package engine

import (
	"math/rand"
	"testing"
)

func TestSlotsMarkMerges(t *testing.T) {
	var s Slots
	for _, n := range []int64{100, 102, 101, 110, 99, 111} {
		s.Mark(n)
	}
	if got := s.String(); got != "99-102,110-111" {
		t.Fatalf("got %s", got)
	}
	if s.Mark(100) {
		t.Fatal("a slot already there was new")
	}
	s.Mark(103)
	for n := int64(104); n < 110; n++ {
		s.Mark(n)
	}
	if got := s.String(); got != "99-111" {
		t.Fatalf("not joined: %s", got)
	}
	if !s.Has(105) || s.Has(98) || s.Has(112) {
		t.Fatal("Has is wrong")
	}
}

// Any order of marking gives the same set as a plain map would.
func TestSlotsAgainstSet(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	var s Slots
	want := map[int64]bool{}
	for i := 0; i < 2000; i++ {
		n := 5000 + r.Int63n(300)
		s.Mark(n)
		want[n] = true
	}
	for n := int64(4990); n < 5310; n++ {
		if s.Has(n) != want[n] {
			t.Fatalf("slot %d: has %v, want %v", n, s.Has(n), want[n])
		}
	}
	for i := 1; i < len(s); i++ {
		if s[i].From <= s[i-1].To+1 {
			t.Fatalf("runs touch: %v", s)
		}
	}
	if again := ParseSlots(s.String()); again.String() != s.String() {
		t.Fatalf("round trip: %s vs %s", again, s)
	}
}

func TestSlotsKeepAWeek(t *testing.T) {
	var s Slots
	s.Mark(1000)
	s.Mark(1000 + SlotsKept/2)
	s.Mark(1000 + SlotsKept + 10)
	if s.Has(1000) || !s.Has(1000+SlotsKept/2) {
		t.Fatalf("trimmed wrongly: %s", s)
	}
}

func TestParseSlotsIgnoresJunk(t *testing.T) {
	got := ParseSlots("x,10-12,,5-3,-4,11-15,20,99999999999-1,30-31")
	if got.String() != "10-15,20,30-31" {
		t.Fatalf("got %q", got)
	}
}
