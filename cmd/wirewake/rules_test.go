package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wirewake/internal/engine"
	"wirewake/internal/model"
)

func TestRulesSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	if r := loadRules(dir); r != (engine.Rules{}) {
		t.Fatalf("fresh install has rules on: %+v", r)
	}
	want := engine.Rules{Usage: true, Night: true}
	if err := saveRules(dir, want); err != nil {
		t.Fatal(err)
	}
	if got := loadRules(dir); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	var r engine.Rules
	if setRule(&r, "bogus", true) || r != (engine.Rules{}) {
		t.Fatal("an unknown rule changed something")
	}
}

func TestUsageSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "net.txt")
	var u engine.Usage
	u.Add(480000, 1234)
	k := engine.Known{MAC: "02:00:00:00:00:21", First: time.Unix(1000, 0), Usage: u}
	if err := writeKnown(path, []engine.Known{k}, true, nil); err != nil {
		t.Fatal(err)
	}
	var cfg engine.Config
	if err := loadKnown(&cfg, path); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Known) != 1 || cfg.Known[0].Usage.At(480000) != 1234 {
		t.Fatalf("usage lost: %+v", cfg.Known)
	}
}

func TestRuleWording(t *testing.T) {
	a := model.Alert{HostID: "h", MAC: "02:00:00:00:00:21", Rule: "usage", Detail: "About 90 MB an hour right now, 6 times its usual 15 MB."}
	s := model.Snapshot{Hosts: []model.HostNode{{ID: "h", Label: "Laptop"}}}
	title, body := wording(s, a, "Home")
	if title != "Laptop is unusually busy" || !strings.HasPrefix(body, "Home · About 90 MB") {
		t.Fatalf("%q / %q", title, body)
	}
}
