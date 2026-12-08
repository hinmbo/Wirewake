package main

import (
	"time"

	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"wirewake/internal/model"
)

func TestCleanTags(t *testing.T) {
	got := cleanTags([]string{"  Kids ", "kids", "work,play", "", "x\ny", strings.Repeat("é", 40), "a;b", "1", "2", "3", "4", "5", "6"})
	want := []string{"Kids", "work play", "x y", strings.Repeat("é", maxTagLen), "a b", "1", "2", "3"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if got := splitTags("a, b;c ,,d"); !reflect.DeepEqual(got, []string{"a", " b", "c ", "d"}) {
		t.Fatalf("split: %q", got)
	}
}

func TestTags(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sub")
	ts := openTags(dir)
	const mac = "02:00:00:00:00:0a"
	if !ts.set("02-00-00-00-00-0A", []string{"Kids", "tablet"}) || ts.set("nonsense", []string{"x"}) {
		t.Fatal("set took the wrong things")
	}
	rev := ts.revision()
	ts.set(mac, []string{"kids", "TABLET"}) // the same, ignoring case? it is a change of spelling
	if got := ts.all()[mac]; !reflect.DeepEqual(got, []string{"kids", "TABLET"}) {
		t.Fatalf("got %q", got)
	}
	ts.set(mac, []string{"kids", "TABLET"})
	if ts.revision() != rev+1 {
		t.Fatal("an unchanged list counted as an edit")
	}

	// Silence by tag, ignoring case.
	if ts.isSilent(mac) {
		t.Fatal("silent before being asked")
	}
	ts.setSilent([]string{"Tablet"})
	if !ts.isSilent(mac) || ts.isSilent("02:00:00:00:00:0b") {
		t.Fatal("silence did not follow the tag")
	}

	again := openTags(dir)
	if !reflect.DeepEqual(again.all()[mac], []string{"kids", "TABLET"}) || !again.isSilent(mac) {
		t.Fatalf("not kept: %v %v", again.all(), again.silentTags())
	}
	ts.set(mac, nil)
	if _, ok := openTags(dir).all()[mac]; ok {
		t.Fatal("clearing did not stick")
	}
	// A damaged file is left alone, and nothing is lost by it.
	os.WriteFile(filepath.Join(dir, tagsFile), []byte("garbage\n"), 0o600)
	if len(openTags(dir).all()) != 0 {
		t.Fatal("read a damaged file")
	}
}

// A silenced tag holds the desktop notification and saves nothing for later.
func TestSilencedTagSendsNothing(t *testing.T) {
	now := time.Unix(1000, 0)
	ts := openTags("")
	ts.set("02:00:00:00:00:01", []string{"guests"})
	ts.setSilent([]string{"Guests"})
	var sent []string
	n := &notifier{send: func(title, _, _ string) { sent = append(sent, title) }, now: func() time.Time { return now }, silent: ts.isSilent}
	var s model.Snapshot
	for id, mac := range []string{"02:00:00:00:00:01", "02:00:00:00:00:02"} {
		s.Alerts = append(s.Alerts, model.Alert{ID: id + 1, MAC: mac})
	}
	n.observe(s)
	now = now.Add(nameDelay)
	n.observe(s)
	if len(sent) != 1 {
		t.Fatalf("sent %v, want only the device without the tag", sent)
	}
}
