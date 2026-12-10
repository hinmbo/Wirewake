package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wirewake/internal/model"
	"wirewake/internal/stream"
)

func TestAlertLogRecordsAndReloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alerts.txt")
	clock := time.Unix(1_800_000_000, 0)
	l := openAlertLog(path, func() time.Time { return clock })
	snap := model.Snapshot{
		Hosts: []model.HostNode{{ID: "h1", Label: "Annas phone", IPs: []string{"192.168.1.30"}}},
		Alerts: []model.Alert{
			{ID: 1, Time: float64(clock.Unix()), HostID: "h1", MAC: "02:00:00:00:00:01", Random: true},
			{ID: 2, Time: float64(clock.Unix()), HostID: "h1", MAC: "02:00:00:00:00:01", Away: 90000},
		},
	}
	l.observe(snap, "Home")
	if len(l.all()) != 0 {
		t.Fatal("written before the name had time to arrive")
	}
	clock = clock.Add(nameDelay)
	l.observe(snap, "Home")
	got := l.all()
	if len(got) != 2 || got[0].Kind != "back" || got[1].Kind != "new" || got[1].Network != "Home" || l.revision() != 2 {
		t.Fatalf("entries: %+v rev %d", got, l.revision())
	}
	// An alert is written once, even though later snapshots still carry it.
	clock = clock.Add(time.Minute)
	l.observe(snap, "Home")
	if len(l.all()) != 2 {
		t.Fatalf("written twice: %d", len(l.all()))
	}
	// An alert forgotten before its delay is up is never written.
	snap.Alerts = append(snap.Alerts, model.Alert{ID: 3, Time: float64(clock.Unix()), HostID: "h1", MAC: "02:00:00:00:00:02"})
	l.observe(snap, "Home")
	snap.Alerts = snap.Alerts[:2]
	clock = clock.Add(nameDelay)
	l.observe(snap, "Home")
	if len(l.all()) != 2 {
		t.Fatal("wrote a forgotten alert")
	}

	again := openAlertLog(path, func() time.Time { return clock })
	if len(again.all()) != 2 || again.all()[1].Title != got[1].Title {
		t.Fatalf("not read back: %+v", again.all())
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode: %v %v", fi, err)
	}

	again.clear()
	if len(again.all()) != 0 || len(openAlertLog(path, time.Now).all()) != 0 {
		t.Fatal("clear left records behind")
	}
}

func TestAlertLogTrimsOldAndSurplus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alerts.txt")
	now := time.Unix(1_800_000_000, 0)
	var b strings.Builder
	b.WriteString(formatEntry(stream.AlertEntry{Time: now.Add(-100 * 24 * time.Hour).Unix(), Kind: "new", Title: "ancient"}))
	for i := 0; i < alertMax+10; i++ {
		b.WriteString(formatEntry(stream.AlertEntry{Time: now.Add(-time.Hour).Unix() + int64(i), Kind: "new", Title: "t"}))
	}
	b.WriteString("this line is damaged\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	l := openAlertLog(path, func() time.Time { return now })
	if got := l.all(); len(got) != alertMax || got[0].Time <= got[len(got)-1].Time {
		t.Fatalf("kept %d, order %v", len(got), got[0].Time)
	}
	for _, e := range l.all() {
		if e.Title == "ancient" {
			t.Fatal("an old record was kept")
		}
	}
	// The file was shortened too, so it cannot grow for ever.
	if again := openAlertLog(path, func() time.Time { return now }); len(again.all()) != alertMax {
		t.Fatalf("file holds %d", len(again.all()))
	}
}

func TestAlertLogKeepsLinesApart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alerts.txt")
	l := openAlertLog(path, time.Now)
	l.add(stream.AlertEntry{Kind: "new", MAC: "m", Title: "A\ttab \"quote\"", Body: "line one\nline two", Network: "Ho\tme"})
	raw, _ := os.ReadFile(path)
	if strings.Count(string(raw), "\n") != 1 {
		t.Fatalf("record spans lines: %q", raw)
	}
	back := openAlertLog(path, time.Now).all()
	if len(back) != 1 || back[0].Kind != "new" || back[0].Body != "line one · line two" {
		t.Fatalf("read back %+v", back)
	}
	if strings.ContainsAny(back[0].Title+back[0].Body+back[0].Network, "\t\n") {
		t.Fatalf("control characters survived: %+v", back[0])
	}
}

func TestAlertLogWithoutAFileKeepsNothing(t *testing.T) {
	l := openAlertLog("", time.Now)
	l.observe(model.Snapshot{Alerts: []model.Alert{{ID: 1, MAC: "m"}}}, "")
	if len(l.all()) != 0 {
		t.Fatal("recorded without a file")
	}
}
