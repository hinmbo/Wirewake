package engine

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Presence history is kept in slots of this length, for this long.
const (
	SlotLength  = 10 * time.Minute
	SlotsKept   = 7 * 24 * 6 // a week
	slotSeconds = int64(SlotLength / time.Second)
)

// SlotOf is the slot a moment falls in.
func SlotOf(t time.Time) int64 { return t.Unix() / slotSeconds }

// Run is a stretch of consecutive slots, both ends included.
type Run struct{ From, To int64 }

// Slots is a set of slots as sorted runs that neither overlap nor touch.
type Slots []Run

// Mark adds a slot and reports whether it was new.
func (s *Slots) Mark(n int64) bool {
	i, found := slices.BinarySearchFunc(*s, n, func(r Run, n int64) int {
		switch {
		case r.To < n-1:
			return -1
		case r.From > n+1:
			return 1
		}
		return 0
	})
	if !found {
		*s = slices.Insert(*s, i, Run{n, n})
		s.trim(n)
		return true
	}
	r := &(*s)[i]
	if r.From <= n && n <= r.To {
		return false
	}
	r.From, r.To = min(r.From, n), max(r.To, n)
	// The run may now touch its neighbours.
	if i+1 < len(*s) && (*s)[i+1].From <= r.To+1 {
		r.To = max(r.To, (*s)[i+1].To)
		*s = slices.Delete(*s, i+1, i+2)
	}
	if i > 0 && (*s)[i-1].To >= r.From-1 {
		(*s)[i-1].To = max((*s)[i-1].To, r.To)
		*s = slices.Delete(*s, i, i+1)
	}
	return true
}

// trim forgets what is more than a week before now.
func (s *Slots) trim(now int64) {
	cut := now - SlotsKept
	for len(*s) > 0 && (*s)[0].To < cut {
		*s = (*s)[1:]
	}
	if len(*s) > 0 && (*s)[0].From < cut {
		(*s)[0].From = cut
	}
}

func (s Slots) Has(n int64) bool {
	_, found := slices.BinarySearchFunc(s, n, func(r Run, n int64) int {
		switch {
		case r.To < n:
			return -1
		case r.From > n:
			return 1
		}
		return 0
	})
	return found
}

// String is "from-to,from-to,from", for the saved list.
func (s Slots) String() string {
	parts := make([]string, len(s))
	for i, r := range s {
		parts[i] = strconv.FormatInt(r.From, 10)
		if r.To != r.From {
			parts[i] += "-" + strconv.FormatInt(r.To, 10)
		}
	}
	return strings.Join(parts, ",")
}

// ParseSlots reads String's output, ignoring anything it cannot make sense of.
func ParseSlots(text string) Slots {
	var runs Slots
	for _, part := range strings.Split(text, ",") {
		from, to, ranged := strings.Cut(part, "-")
		a, err := strconv.ParseInt(from, 10, 64)
		b := a
		if ranged && err == nil {
			b, err = strconv.ParseInt(to, 10, 64)
		}
		if err == nil && a > 0 && b >= a && b-a <= SlotsKept {
			runs = append(runs, Run{a, b})
		}
	}
	slices.SortFunc(runs, func(x, y Run) int { return cmp.Compare(x.From, y.From) })
	var out Slots // overlapping or touching runs become one
	for _, r := range runs {
		if n := len(out); n > 0 && r.From <= out[n-1].To+1 {
			out[n-1].To = max(out[n-1].To, r.To)
		} else {
			out = append(out, r)
		}
	}
	return out
}

// Presence is what the engine knows of one device's past week: the slots it
// was heard in, and those Wirewake was listening in, which tell "not there"
// from "not watching".
type Presence struct {
	Heard, Listened Slots
	Usage           Usage
}

// PresenceOf reports a known device's history. Call it on the engine goroutine.
func (e *Engine) PresenceOf(mac string) (Presence, bool) {
	k := e.known[mac]
	if k == nil || e.listened == nil {
		return Presence{}, false
	}
	return Presence{Heard: slices.Clone(k.Heard), Listened: slices.Clone(*e.listened), Usage: slices.Clone(k.Usage)}, true
}
