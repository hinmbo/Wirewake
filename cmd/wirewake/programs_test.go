package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"wirewake/internal/engine"
)

func TestProgramsFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), programsFile)
	since := time.Unix(1_800_000_000, 0)
	list := []engine.KnownProgram{
		{Name: "firefox", First: since, Last: since.Add(time.Hour), Usage: engine.Usage{{Hour: 500000, Bytes: 12}, {Hour: 500001, Bytes: 34}}},
		{Name: `we"ird name`, First: since, Last: since},
	}
	var cfg engine.Config
	useKnownPrograms(&cfg, path)
	cfg.SavePrograms(list, since)

	var back engine.Config
	useKnownPrograms(&back, path)
	if !back.ProgramsSince.Equal(since) || len(back.KnownPrograms) != 2 {
		t.Fatalf("read back %+v since %v", back.KnownPrograms, back.ProgramsSince)
	}
	if got := back.KnownPrograms[0]; got.Name != "firefox" || got.Usage.At(500001) != 34 || !got.Last.Equal(since.Add(time.Hour)) {
		t.Fatalf("first: %+v", got)
	}
	if back.KnownPrograms[1].Name != `we"ird name` {
		t.Fatalf("second: %+v", back.KnownPrograms[1])
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode: %v %v", fi, err)
	}
}

func TestProgramsFileIgnoresDamage(t *testing.T) {
	path := filepath.Join(t.TempDir(), programsFile)
	os.WriteFile(path, []byte("# since nonsense\ngarbage\n\"ok\"\t10\t20\t\n\"\"\t1\t2\n\"bad\x1b\"\t1\t2\n\"x\"\tx\t2\n"), 0o600)
	var cfg engine.Config
	useKnownPrograms(&cfg, path)
	if len(cfg.KnownPrograms) != 1 || cfg.KnownPrograms[0].Name != "ok" || !cfg.ProgramsSince.IsZero() {
		t.Fatalf("kept %+v since %v", cfg.KnownPrograms, cfg.ProgramsSince)
	}
}
