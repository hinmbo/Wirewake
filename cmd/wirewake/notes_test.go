package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestNotes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "notes.txt")
	n := openNotes(path)
	const mac = "02:00:00:00:00:0a"
	if !n.set("02-00-00-00-00-0A", "  Kids'\ttablet,\n lounge \x00 ") {
		t.Fatal("not taken")
	}
	if got := n.all()[mac]; got != "Kids' tablet, lounge" {
		t.Fatalf("got %q", got)
	}
	rev := n.revision()
	n.set(mac, "Kids' tablet, lounge") // unchanged
	if n.revision() != rev {
		t.Fatal("an unchanged note counted as an edit")
	}
	if n.set("nonsense", "x") || n.set("02:00:00:00:00:0a:0b", "x") {
		t.Fatal("took a note for something that is not a device")
	}
	long := strings.Repeat("é", maxNote+50)
	n.set("02:00:00:00:00:0b", long)
	if got := []rune(n.all()["02:00:00:00:00:0b"]); len(got) != maxNote {
		t.Fatalf("kept %d characters", len(got))
	}
	again := openNotes(path)
	if again.all()[mac] != "Kids' tablet, lounge" || len(again.all()) != 2 {
		t.Fatalf("after reopening: %v", again.all())
	}
	n.set(mac, "")
	if _, ok := openNotes(path).all()[mac]; ok || n.revision() == rev {
		t.Fatal("clearing did not stick")
	}
}
