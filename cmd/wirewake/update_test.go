package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUpdateNoticed(t *testing.T) {
	file := filepath.Join(t.TempDir(), "wirewake")
	write := func(version string) {
		script := "#!/bin/sh\necho wirewake " + version + "\n"
		if err := os.WriteFile(file, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("1.0")
	st, _ := os.Stat(file)
	u := &updateWatch{path: file, size: st.Size(), mtime: st.ModTime(), every: time.Nanosecond}
	now := time.Now()
	check := func() string {
		now = now.Add(time.Second)
		u.check(now)
		for i := 0; i < 100; i++ { // the question is asked in the background
			time.Sleep(20 * time.Millisecond)
			u.mu.Lock()
			busy := u.asking
			u.mu.Unlock()
			if !busy {
				break
			}
		}
		return u.installed()
	}
	if got := check(); got != "" {
		t.Fatalf("an unchanged program reported %q", got)
	}
	write("2.0, longer so that its size differs")
	os.Chtimes(file, now.Add(time.Hour), now.Add(time.Hour))
	if got := check(); got != "?" && got != "2.0," {
		// The fake prints more than a version, so it is "?"; a real one says 2.0.
		t.Fatalf("got %q", got)
	}
	write("3.0")
	os.Chtimes(file, now.Add(2*time.Hour), now.Add(2*time.Hour))
	if got := check(); got != "3.0" {
		t.Fatalf("got %q", got)
	}
	var none *updateWatch
	none.check(now) // not watching: nothing happens
	if none.installed() != "" {
		t.Fatal("a missing watch reported something")
	}
}
