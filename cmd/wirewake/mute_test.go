package main

import (
	"path/filepath"
	"testing"
	"time"

	"wirewake/internal/model"
)

func TestMuteLasts(t *testing.T) {
	zone := time.FixedZone("test", 3600)
	at := func(day, hour int) time.Time { return time.Date(2030, 3, day, hour, 30, 0, 0, zone) }
	now := at(4, 21)
	m := openMute(filepath.Join(t.TempDir(), "deeper", "paused"))
	m.now = func() time.Time { return now }

	m.set(muteHour)
	if got := m.ends(); got != at(4, 22).Unix() {
		t.Fatalf("an hour ends at %v", time.Unix(got, 0).In(zone))
	}
	// A restart honours it.
	if again := openMute(m.path); !again.until.Equal(at(4, 22)) {
		t.Fatalf("reopened: %v", again.until)
	}
	now = at(4, 23)
	if m.active() || m.ends() != 0 {
		t.Fatal("still paused after the hour")
	}

	for _, c := range []struct{ now, until time.Time }{
		{at(4, 21), time.Date(2030, 3, 5, 8, 0, 0, 0, zone)},
		{at(5, 1), time.Date(2030, 3, 5, 8, 0, 0, 0, zone)},
		{at(5, 8), time.Date(2030, 3, 6, 8, 0, 0, 0, zone)},
	} {
		now = c.now
		m.set(muteMorning)
		if !m.until.Equal(c.until) {
			t.Errorf("paused at %v until %v, want %v", c.now, m.until, c.until)
		}
	}

	m.set(muteOff)
	if m.active() || !openMute(m.path).until.IsZero() {
		t.Fatal("resume did not clear the pause")
	}
	m.set(7) // not a choice
	if m.active() {
		t.Fatal("an unknown value paused")
	}
}

// Nothing is sent while paused, and nothing is saved up for afterwards.
func TestMutedSendsNothing(t *testing.T) {
	now := time.Unix(1000, 0)
	var sent []string
	m := openMute("")
	m.now = func() time.Time { return now }
	n := &notifier{send: func(title, _, _ string) { sent = append(sent, title) }, now: m.now, mute: m}
	s := model.Snapshot{}
	add := func(id int) {
		s.Alerts = append(s.Alerts, model.Alert{ID: id, MAC: "02:00:00:00:00:01"})
		n.observe(s)
		now = now.Add(nameDelay)
		n.observe(s)
	}

	m.set(muteHour)
	for id := 1; id <= burst+2; id++ {
		add(id)
	}
	n.announce("New network", "")
	if len(sent) != 0 {
		t.Fatalf("sent while paused: %v", sent)
	}
	m.set(muteOff)
	n.observe(s)
	if len(sent) != 0 {
		t.Fatalf("sent a backlog: %v", sent)
	}
	add(100)
	n.announce("New network", "")
	if len(sent) != 2 || sent[0] != "New device on your network" {
		t.Fatalf("after resuming: %v", sent)
	}
}

func TestQuietHoursInside(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2030, 3, 4, h, m, 0, 0, time.UTC) }
	night := hours{on: true, from: 23 * 60, to: 8 * 60} // crosses midnight
	day := hours{on: true, from: 13 * 60, to: 14*60 + 30}
	for _, c := range []struct {
		h    hours
		t    time.Time
		want bool
	}{
		{night, at(22, 59), false}, {night, at(23, 0), true}, {night, at(0, 0), true}, {night, at(7, 59), true},
		{night, at(8, 0), false}, {night, at(12, 0), false},
		{day, at(12, 59), false}, {day, at(13, 0), true}, {day, at(14, 29), true}, {day, at(14, 30), false},
		{hours{from: 23 * 60, to: 8 * 60}, at(1, 0), false},     // off
		{hours{on: true, from: 600, to: 600}, at(10, 0), false}, // an empty stretch
	} {
		if got := c.h.inside(c.t); got != c.want {
			t.Errorf("%+v at %v: got %v", c.h, c.t.Format("15:04"), got)
		}
	}
}

// The wall clock decides, so a clock change cannot shift the hours.
func TestQuietHoursFollowTheClock(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Athens")
	if err != nil {
		t.Skip("no time zone data")
	}
	night := hours{on: true, from: 23 * 60, to: 8 * 60}
	// 2030-03-31 is when Athens moves its clocks forward at 03:00.
	if !night.inside(time.Date(2030, 3, 31, 7, 30, 0, 0, zone)) || night.inside(time.Date(2030, 3, 31, 8, 0, 0, 0, zone)) {
		t.Fatal("the end moved with the clock change")
	}
}

func TestQuietHoursCommandAndFile(t *testing.T) {
	now := time.Date(2030, 3, 4, 23, 30, 0, 0, time.UTC)
	m := openMute(filepath.Join(t.TempDir(), "paused"))
	m.now = func() time.Time { return now }
	if m.hours.on || m.active() {
		t.Fatal("quiet hours start off")
	}
	m.setHours(true, "22:15-07:45")
	if !m.scheduled() || !m.active() || m.ends() != 0 {
		t.Fatal("not quiet inside the hours, or it counted as a pause")
	}
	m.setHours(true, "nonsense") // refused, and nothing changes
	m.setHours(true, "10:00-10:00")
	if m.hours.String() != "22:15-07:45" {
		t.Fatalf("a bad value got in: %s", m.hours)
	}
	if again := openMute(m.path); !again.hours.on || again.hours.String() != "22:15-07:45" {
		t.Fatalf("not kept: %+v", again.hours)
	}
	// A manual pause ending in the morning does not end the quiet.
	m.set(muteHour)
	now = now.Add(2 * time.Hour)
	if m.manual() || !m.scheduled() {
		t.Fatal("expected the pause over and the quiet hours still on")
	}
	m.setHours(false, "")
	if m.active() || openMute(m.path).hours.on {
		t.Fatal("switching off did not stick")
	}
	if openMute(m.path).hours.String() != "22:15-07:45" {
		t.Fatal("the times were lost when switched off")
	}
}

// Quiet hours hold what a pause holds.
func TestQuietHoursSendNothing(t *testing.T) {
	now := time.Date(2030, 3, 4, 23, 30, 0, 0, time.UTC)
	m := openMute("")
	m.now = func() time.Time { return now }
	m.hours = hours{on: true, from: 23 * 60, to: 8 * 60}
	var sent []string
	n := &notifier{send: func(title, _, _ string) { sent = append(sent, title) }, now: m.now, mute: m}
	n.announce("New network", "")
	now = time.Date(2030, 3, 5, 9, 0, 0, 0, time.UTC)
	n.announce("New network", "")
	if len(sent) != 1 {
		t.Fatalf("sent %v", sent)
	}
}
