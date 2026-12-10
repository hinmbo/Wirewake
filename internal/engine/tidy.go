package engine

import (
	"net"
	"slices"
	"strings"
	"time"

	"wirewake/internal/model"
)

// staleEvery is how often, in capture time, the list is checked for devices
// that have not been heard in a long while.
const staleEvery = time.Hour

// minSameName is the shortest name that can say two addresses are one device.
// Shorter ones ("pc", "tv") are too common to mean anything.
const minSameName = 4

// dropStale forgets devices not heard for Config.ForgetAfter, so that guests
// and phones with changing private addresses do not pile up for ever. A device
// the user has named, watched, written a note on or tagged stays, and so does
// one with no recorded last-heard time. A device that comes back is new again.
func (e *Engine) dropStale(now time.Time) {
	if e.cfg.ForgetAfter <= 0 || (!e.staleAt.IsZero() && now.Sub(e.staleAt) < staleEvery) {
		return
	}
	e.staleAt = now
	e.dropStalePrograms(now)
	dropped := 0
	for mac, k := range e.known {
		if k.Last.IsZero() || now.Sub(k.Last) <= e.cfg.ForgetAfter || k.Label != "" || k.Watch || e.labels[mac] != "" {
			continue
		}
		if e.cfg.Keep != nil && e.cfg.Keep(mac) {
			continue
		}
		delete(e.known, mac)
		delete(e.fresh, mac)
		e.forgotten[mac] = false
		e.alerts = slices.DeleteFunc(e.alerts, func(a model.Alert) bool { return a.MAC == mac })
		dropped++
	}
	if dropped > 0 {
		e.dirty = true
		if e.cfg.Pruned != nil {
			e.cfg.Pruned(dropped)
		}
	}
}

// isRandom reports a locally administered address, which phones and laptops
// use when they hide behind a private one.
func isRandom(mac string) bool {
	m, err := net.ParseMAC(mac)
	return err == nil && len(m) == 6 && m[0]&2 != 0
}

// sameIndex lists the devices by their lower-cased names, for finding a
// device's earlier address.
func (e *Engine) sameIndex() map[string][]string {
	idx := map[string][]string{}
	for mac, k := range e.known {
		if name := sameKey(k.Name); name != "" {
			idx[name] = append(idx[name], mac)
		}
	}
	return idx
}

func sameKey(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if len(name) < minSameName {
		return ""
	}
	return name
}

// sameAs names the device that mac may be the new private address of: one with
// the same hostname that has gone quiet since before mac first appeared. A name
// is easy to copy, so this is only ever a suggestion for the user to confirm.
func (e *Engine) sameAs(idx map[string][]string, mac string, now time.Time) string {
	k := e.known[mac]
	if k == nil || !isRandom(mac) {
		return ""
	}
	best := ""
	var bestLast time.Time
	for _, other := range idx[sameKey(k.Name)] {
		o := e.known[other]
		if other == mac || o == nil || o.Last.IsZero() {
			continue
		}
		if !k.First.IsZero() && o.Last.After(k.First.Add(time.Minute)) {
			continue // it was still talking after this one appeared: two devices
		}
		if at, ok := e.lastHeard(other); ok && now.Sub(at) <= hereWithin {
			continue
		}
		if best == "" || o.Last.After(bestLast) {
			best, bestLast = other, o.Last
		}
	}
	return best
}

func (e *Engine) lastHeard(mac string) (t time.Time, ok bool) {
	m, err := net.ParseMAC(mac)
	if err != nil || len(m) != 6 {
		return time.Time{}, false
	}
	t, ok = e.heard[[6]byte(m)]
	return
}

// Merge says that the device at old is the same one as now. The new address
// takes over the old one's name, watch, history and age, and the old entry goes.
func (e *Engine) Merge(old, now string) bool {
	o, k := e.known[old], e.known[now]
	if o == nil || k == nil || old == now {
		return false
	}
	if k.Label == "" && e.labels[now] == "" {
		label := cleanOr(o.Label, e.labels[old])
		if label != "" {
			e.labels[now], k.Label = label, label
			e.renamed(now, label)
		}
	}
	k.Watch = k.Watch || o.Watch
	if !o.First.IsZero() && (k.First.IsZero() || o.First.Before(k.First)) {
		k.First = o.First
	}
	if o.Last.After(k.Last) {
		k.Last = o.Last
	}
	for _, r := range o.Heard {
		for n := r.From; n <= r.To; n++ {
			k.Heard.Mark(n)
		}
	}
	for _, h := range o.Usage {
		k.Usage.Add(h.Hour, h.Bytes)
	}
	delete(e.known, old)
	delete(e.fresh, old)
	delete(e.fresh, now)
	delete(e.forgotten, old)
	if e.labels[old] != "" && (e.cfg.Elsewhere == nil || !e.cfg.Elsewhere(old)) {
		delete(e.labels, old)
		e.renamed(old, "")
	}
	e.alerts = slices.DeleteFunc(e.alerts, func(a model.Alert) bool {
		return a.MAC == old || (a.MAC == now && a.Away == 0 && a.Rule == "")
	})
	e.dirty = true
	return true
}

func cleanOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
