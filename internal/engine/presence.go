package engine

import (
	"time"

	"wirewake/internal/dissect"
	"wirewake/internal/model"
)

// Presence keeps only when each known device was last heard, not a history.
const (
	hereWithin = 10 * time.Minute // heard this recently counts as present
	lastEvery  = 5 * time.Minute  // how often fresher times are worth saving

	// A pause between ticks this long means the program was not listening, as
	// when the computer sleeps.
	deafAfter = time.Minute
	// A device heard this soon after listening (re)starts was probably there all
	// along, so it says nothing about arriving.
	settle = 5 * time.Minute
)

// hear notes that a station sent something.
func (e *Engine) hear(m dissect.MAC, at time.Time) {
	if !m.IsUnicast() {
		return
	}
	if t, ok := e.heard[m]; ok || len(e.heard) < maxKnown {
		if at.After(t) {
			e.heard[m] = at
		}
	}
}

// resetPresence notes when the saved list was last being kept up to date.
func (e *Engine) resetPresence() {
	e.heard = map[dissect.MAC]time.Time{}
	e.watched, e.lastSaved = time.Time{}, time.Time{}
	e.unsaved = false
	e.since, e.ticked = time.Time{}, time.Time{}
	for _, k := range e.cfg.Known {
		if k.Last.After(e.watched) {
			e.watched = k.Last
		}
	}
}

// listen tracks how long the program has been hearing without a break.
func (e *Engine) listen(now time.Time) {
	if e.since.IsZero() || now.Sub(e.ticked) > deafAfter {
		e.since = now
	}
	e.ticked = now
}

// seen moves a known device's last-heard time forward, and reports a return if
// it had been gone long enough. The program being switched off before this run
// says nothing about the device, so that time is not counted: otherwise every
// device would "return" after a week without Wirewake.
func (e *Engine) seen(k *Known, m dissect.MAC, hostID string, now time.Time) {
	at, ok := e.heard[m]
	if !ok || !at.After(k.Last) {
		return
	}
	last := k.Last
	k.Last, e.unsaved = at, true
	k.Heard.Mark(SlotOf(at))
	if last.IsZero() {
		return
	}
	away := at.Sub(last)
	report := func(watched bool) {
		e.dirty = true // save at once, so a restart does not report it again
		e.alert(model.Alert{Time: unix(now), HostID: hostID, MAC: k.MAC, Random: m[0]&2 != 0, Away: round(away.Seconds()), Watched: watched})
	}
	if k.Watch && e.cfg.Quiet > 0 && away >= e.cfg.Quiet && at.Sub(e.since) >= settle {
		report(true)
		return
	}
	if e.cfg.Away <= 0 {
		return
	}
	counted := away
	if !last.After(e.watched) { // not yet heard in this run
		counted -= max(0, e.started.Sub(e.watched))
	}
	if counted < e.cfg.Away {
		return
	}
	report(false)
}

func (e *Engine) alert(a model.Alert) {
	e.alertSeq++
	a.ID = e.alertSeq
	e.alerts = append(e.alerts, a)
	if len(e.alerts) > maxAlerts {
		e.alerts = e.alerts[1:]
	}
}

// Flush saves anything still waiting, for shutdown.
func (e *Engine) Flush() {
	e.dirty = e.dirty || e.unsaved
	e.saveDevices()
	e.savePrograms(e.current, true)
}
