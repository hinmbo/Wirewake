package main

import (
	"slices"
	"testing"
)

func TestMoveDetails(t *testing.T) {
	n, tg := openNotes(""), openTags("")
	old, now, third := "02:00:00:00:00:01", "06:00:00:00:00:02", "0a:00:00:00:00:03"
	n.set(old, "Anna's phone")
	tg.set(old, []string{"family", "phones"})
	moveDetails(n, tg, old, now)
	if n.get(now) != "Anna's phone" || n.get(old) != "" || !slices.Equal(tg.of(now), []string{"family", "phones"}) || len(tg.of(old)) != 0 {
		t.Fatalf("not moved: %q %q %v %v", n.get(now), n.get(old), tg.of(now), tg.of(old))
	}
	// What the new address already has is kept; the old one is still cleared.
	n.set(third, "mine")
	tg.set(third, []string{"guest"})
	n.set(old, "stale")
	tg.set(old, []string{"stale"})
	moveDetails(n, tg, old, third)
	if n.get(third) != "mine" || !slices.Equal(tg.of(third), []string{"guest"}) || n.get(old) != "" || len(tg.of(old)) != 0 {
		t.Fatalf("overwrote or left behind: %q %v %q %v", n.get(third), tg.of(third), n.get(old), tg.of(old))
	}
}
