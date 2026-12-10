package main

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"wirewake/internal/model"
	"wirewake/internal/stream"
)

const (
	alertKeep    = 90 * 24 * time.Hour // how long a record is kept
	alertMax     = 5000                // and how many
	alertLogFile = "alerts.txt"
)

// alertLog is a record of every alert, for the question "what happened while I
// was out?". It keeps writing whatever the notification settings, pause or
// quiet hours are: those hold back a notice, not the record.
type alertLog struct {
	mu      sync.Mutex
	path    string // "" keeps nothing
	entries []stream.AlertEntry
	rev     int
	lastID  int
	pending []pendingAlert
	now     func() time.Time
}

// openAlertLog reads the file, dropping what is too old or too many.
func openAlertLog(path string, now func() time.Time) *alertLog {
	l := &alertLog{path: path, now: now}
	if path == "" {
		return l
	}
	f, err := os.Open(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("alert history: %v", err)
		}
		return l
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if e, ok := parseEntry(s.Text()); ok {
			l.entries = append(l.entries, e)
		}
	}
	if err := s.Err(); err != nil {
		log.Printf("alert history: %v", err)
	}
	if l.trim() {
		l.rewrite()
	}
	return l
}

func parseEntry(line string) (stream.AlertEntry, bool) {
	c := strings.Split(line, "\t")
	if len(c) != 6 {
		return stream.AlertEntry{}, false
	}
	t, err := strconv.ParseInt(c[0], 10, 64)
	title, e1 := strconv.Unquote(c[3])
	body, e2 := strconv.Unquote(c[4])
	network, e3 := strconv.Unquote(c[5])
	if err != nil || t <= 0 || e1 != nil || e2 != nil || e3 != nil || c[1] == "" {
		return stream.AlertEntry{}, false
	}
	return stream.AlertEntry{Time: t, Kind: c[1], MAC: c[2], Title: title, Body: body, Network: network}, true
}

func formatEntry(e stream.AlertEntry) string {
	return fmt.Sprintf("%d\t%s\t%s\t%s\t%s\t%s\n", e.Time, e.Kind, e.MAC,
		strconv.Quote(e.Title), strconv.Quote(strings.ReplaceAll(e.Body, "\n", " · ")), strconv.Quote(e.Network))
}

// trim forgets old and surplus records and says whether it did.
func (l *alertLog) trim() bool {
	n := len(l.entries)
	cut := l.now().Add(-alertKeep).Unix()
	i := 0
	for i < len(l.entries) && l.entries[i].Time < cut {
		i++
	}
	l.entries = l.entries[i:]
	if len(l.entries) > alertMax {
		l.entries = l.entries[len(l.entries)-alertMax:]
	}
	return len(l.entries) != n
}

func (l *alertLog) rewrite() {
	var b strings.Builder
	for _, e := range l.entries {
		b.WriteString(formatEntry(e))
	}
	if err := writeFile(l.path, b.String()); err != nil {
		log.Printf("alert history: %v", err)
	}
}

// observe takes every snapshot, from one goroutine. Like the notifier it waits
// a moment for a device's name to arrive before writing it down.
func (l *alertLog) observe(s model.Snapshot, network string) {
	if l.path == "" {
		return
	}
	now := l.now()
	for _, a := range s.Alerts {
		if a.ID > l.lastID {
			l.lastID = a.ID
			l.pending = append(l.pending, pendingAlert{a, now})
		}
	}
	for len(l.pending) > 0 && now.Sub(l.pending[0].since) >= nameDelay {
		a := l.pending[0].alert
		l.pending = l.pending[1:]
		if !listed(s.Alerts, a.ID) {
			continue // forgotten before it could be written down
		}
		title, body := wording(s, a, "")
		l.add(stream.AlertEntry{Time: int64(a.Time), Kind: alertKind(a), MAC: a.MAC,
			Title: title, Body: body, Network: clean(network)})
	}
}

func alertKind(a model.Alert) string {
	switch {
	case a.Program != "":
		return "program"
	case a.Rule != "":
		return a.Rule
	case a.Watched:
		return "watched"
	case a.Away > 0:
		return "back"
	}
	return "new"
}

func (l *alertLog) add(e stream.AlertEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e.Time <= 0 {
		e.Time = l.now().Unix()
	}
	e.Title, e.Body, e.Network = clean(e.Title), clean(strings.ReplaceAll(e.Body, "\n", " · ")), clean(e.Network)
	l.entries = append(l.entries, e)
	l.rev++
	if l.trim() {
		l.rewrite()
		return
	}
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("alert history: %v", err)
		return
	}
	defer f.Close()
	if _, err := f.WriteString(formatEntry(e)); err != nil {
		log.Printf("alert history: %v", err)
	}
}

// all is the record, newest first. The caller may keep the slice.
func (l *alertLog) all() []stream.AlertEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]stream.AlertEntry, len(l.entries))
	for i, e := range l.entries {
		out[len(out)-1-i] = e
	}
	return out
}

// clear forgets the whole record.
func (l *alertLog) clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries, l.pending = nil, nil
	l.rev++
	if l.path != "" {
		if err := os.Remove(l.path); err != nil && !os.IsNotExist(err) {
			log.Printf("alert history: %v", err)
		}
	}
}

// revision changes whenever the record does, so a page knows to ask again.
func (l *alertLog) revision() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rev
}
