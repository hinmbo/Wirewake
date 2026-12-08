package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The values of the "mute" command.
const (
	muteOff     = 0
	muteHour    = 1
	muteMorning = 2
)

const morning = 8 // o'clock, local time: when "until tomorrow" ends

// hours is a daily stretch of quiet, in minutes after midnight on the wall
// clock, so that it follows the clock when it changes for daylight saving.
type hours struct {
	on       bool
	from, to int
}

const defaultFrom, defaultTo = 23 * 60, 8 * 60

// inside reports whether the clock is within the quiet stretch, which may
// cross midnight.
func (h hours) inside(t time.Time) bool {
	if !h.on || h.from == h.to {
		return false
	}
	m := t.Hour()*60 + t.Minute()
	if h.from < h.to {
		return h.from <= m && m < h.to
	}
	return m >= h.from || m < h.to
}

func (h hours) String() string { return clockText(h.from) + "-" + clockText(h.to) }

func clockText(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

// parseHours reads "HH:MM-HH:MM", the two being different.
func parseHours(text string) (from, to int, ok bool) {
	a, b, found := strings.Cut(text, "-")
	if !found {
		return 0, 0, false
	}
	read := func(s string) (int, bool) {
		t, err := time.Parse("15:04", strings.TrimSpace(s))
		return t.Hour()*60 + t.Minute(), err == nil
	}
	from, ok1 := read(a)
	to, ok2 := read(b)
	return from, to, ok1 && ok2 && from != to
}

// mute is the user's pause on desktop notifications: one they start by hand,
// and quiet hours that repeat daily. It belongs to the engine goroutine, like
// the notifier that asks it.
type mute struct {
	path      string // where the pause is kept, so that a restart honours it; "" keeps none
	hoursPath string // likewise for quiet hours
	until     time.Time
	hours     hours
	now       func() time.Time
}

// openMute reads a pause still running from before.
func openMute(path string) *mute {
	m := &mute{path: path, now: time.Now, hours: hours{from: defaultFrom, to: defaultTo}}
	if path == "" {
		return m
	}
	m.hoursPath = filepath.Join(filepath.Dir(path), "quiet-hours")
	m.loadHours()
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("notifications: %v", err)
		}
		return m
	}
	if t, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); err == nil {
		m.until = time.Unix(t, 0)
	}
	return m
}

// set applies one "mute" command.
func (m *mute) set(mode int) {
	now := m.now()
	switch mode {
	case muteOff:
		m.until = time.Time{}
	case muteHour:
		m.until = now.Add(time.Hour)
	case muteMorning:
		// The next 8 o'clock, which after midnight is still today.
		at := time.Date(now.Year(), now.Month(), now.Day(), morning, 0, 0, 0, now.Location())
		if !at.After(now) {
			at = at.AddDate(0, 0, 1)
		}
		m.until = at
	default:
		return
	}
	// Compare by the clock on the wall: Go's monotonic clock stops while the
	// computer sleeps, which would stretch the pause.
	m.until = m.until.Round(0)
	if m.manual() {
		log.Printf("notifications: paused until %s", m.until.Format("Mon 15:04"))
	} else {
		log.Printf("notifications: resumed")
	}
	m.save()
}

// manual reports a pause the user started.
func (m *mute) manual() bool { return m.now().Round(0).Before(m.until) }

// scheduled reports being inside quiet hours.
func (m *mute) scheduled() bool { return m.hours.inside(m.now()) }

// active reports that nothing should be sent now, for either reason.
func (m *mute) active() bool { return m.manual() || m.scheduled() }

// ends is when the pause stops, in Unix seconds, or 0 if there is none.
func (m *mute) ends() int64 {
	if !m.manual() {
		return 0
	}
	return m.until.Unix()
}

func (m *mute) save() {
	if m.path == "" {
		return
	}
	var err error
	if m.manual() {
		if err = os.MkdirAll(filepath.Dir(m.path), 0o700); err == nil {
			err = writeFile(m.path, strconv.FormatInt(m.until.Unix(), 10)+"\n")
		}
	} else if err = os.Remove(m.path); errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		log.Printf("notifications: the pause will not outlast a restart: %v", err)
	}
}

// setHours applies one "quiet" command: on or off, and "HH:MM-HH:MM" if given.
func (m *mute) setHours(on bool, text string) {
	if text != "" {
		from, to, ok := parseHours(text)
		if !ok {
			log.Printf("notifications: ignoring quiet hours %q", text)
			return
		}
		m.hours.from, m.hours.to = from, to
	}
	m.hours.on = on
	if on {
		log.Printf("notifications: quiet hours %s", m.hours)
	} else {
		log.Printf("notifications: quiet hours off")
	}
	m.saveHours()
}

// loadHours reads "on|off HH:MM-HH:MM".
func (m *mute) loadHours() {
	data, err := os.ReadFile(m.hoursPath)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("notifications: %v", err)
		}
		return
	}
	state, text, _ := strings.Cut(strings.TrimSpace(string(data)), " ")
	if from, to, ok := parseHours(text); ok {
		m.hours = hours{on: state == "on", from: from, to: to}
	}
}

func (m *mute) saveHours() {
	if m.hoursPath == "" {
		return
	}
	state := "off"
	if m.hours.on {
		state = "on"
	}
	err := os.MkdirAll(filepath.Dir(m.hoursPath), 0o700)
	if err == nil {
		err = writeFile(m.hoursPath, state+" "+m.hours.String()+"\n")
	}
	if err != nil {
		log.Printf("notifications: quiet hours will not outlast a restart: %v", err)
	}
}
