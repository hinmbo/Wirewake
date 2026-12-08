package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"wirewake/internal/engine"
)

func TestKnownFile(t *testing.T) {
	dir := t.TempDir()
	// A list from before first-seen times were kept: bare addresses.
	path := defaultKnownPath(dir, "eth0")
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, []byte("02:00:00:00:00:01\n02:00:00:00:00:02\n# learned\n"), 0o600)
	var cfg engine.Config
	if err := useKnownDevices(&cfg, path); err != nil {
		t.Fatal(err)
	}
	if !cfg.Baseline || len(cfg.Known) != 2 || !cfg.Known[0].First.IsZero() {
		t.Fatalf("read: %+v", cfg)
	}

	// Hostile names stay on their line and round-trip.
	name := "evil\n02:00:00:00:00:99\t# learned"
	cfg.Save([]engine.Known{{MAC: "02:00:00:00:00:03", First: time.Unix(1700000000, 0), Name: name, Label: "Mum's phone", Last: time.Unix(1700000500, 0)}}, false)
	var again engine.Config
	if err := loadKnown(&again, path); err != nil {
		t.Fatal(err)
	}
	if again.Baseline || len(again.Known) != 1 || again.Known[0].Name != name || again.Known[0].Label != "Mum's phone" || again.Known[0].First.Unix() != 1700000000 || again.Known[0].Last.Unix() != 1700000500 {
		t.Fatalf("round trip: %+v", again)
	}
	if i, err := os.Stat(path); err != nil || i.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", i.Mode(), err)
	}

	// Pointing -known at some other file must not destroy it.
	other := filepath.Join(dir, "notes.txt")
	os.WriteFile(other, []byte("buy milk\n"), 0o600)
	var c engine.Config
	if err := useKnownDevices(&c, other); err == nil {
		t.Fatal("accepted a foreign file")
	}
	if b, _ := os.ReadFile(other); string(b) != "buy milk\n" {
		t.Fatalf("foreign file changed: %q", b)
	}
}

func TestWatchedIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.txt")
	if err := writeKnown(path, []engine.Known{{MAC: "02:00:00:00:00:0a", Watch: true}, {MAC: "02:00:00:00:00:0b"}}, true, nil); err != nil {
		t.Fatal(err)
	}
	var cfg engine.Config
	if err := loadKnown(&cfg, path); err != nil || len(cfg.Known) != 2 || !cfg.Known[0].Watch || cfg.Known[1].Watch {
		t.Fatalf("%+v %v", cfg.Known, err)
	}
}

func TestHistoryIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known.txt")
	list := []engine.Known{
		{MAC: "02:00:00:00:00:01", Heard: engine.ParseSlots("100-110,200")},
		{MAC: "02:00:00:00:00:02", Watch: true, Heard: engine.ParseSlots("300")},
		{MAC: "02:00:00:00:00:03", Watch: true},
	}
	if err := writeKnown(path, list, true, engine.ParseSlots("90-210")); err != nil {
		t.Fatal(err)
	}
	var cfg engine.Config
	if err := loadKnown(&cfg, path); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Known) != 3 || cfg.Known[0].Heard.String() != "100-110,200" || cfg.Known[0].Watch ||
		cfg.Known[1].Heard.String() != "300" || !cfg.Known[1].Watch || !cfg.Known[2].Watch || len(cfg.Known[2].Heard) != 0 {
		t.Fatalf("read back %+v", cfg.Known)
	}
	if cfg.Listened == nil || cfg.Listened.String() != "90-210" {
		t.Fatalf("listening: %v", cfg.Listened)
	}
}
