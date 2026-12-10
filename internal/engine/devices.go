package engine

import (
	"cmp"
	"net"
	"slices"
	"strings"
	"time"
	"unicode"

	"wirewake/internal/dissect"
	"wirewake/internal/model"
)

const (
	maxKnown   = 4096 // bounds memory and the state file under MAC spoofing
	maxAlerts  = 50
	maxListed  = 256 // devices sent to the browser each tick
	maxNameLen = 128
	maxLabel   = 40 // runes
)

// Known is a local station seen before.
type Known struct {
	MAC   string
	First time.Time // zero when not recorded
	Name  string    // last name it was seen with
	Label string    // the user's own name for it
	Last  time.Time // when it was last heard; zero when not recorded
	Watch bool      // the user wants to know when it shows up again
	Heard Slots     // the last week, in slots it was heard in
	Usage Usage     // its traffic by the hour, for a week
}

// resetDevices restores the baseline the engine was configured with.
func (e *Engine) resetDevices() {
	e.known = map[string]*Known{}
	for _, k := range e.cfg.Known {
		k.Label = e.labels[k.MAC] // renames outlive a replay restart
		e.known[k.MAC] = &k
	}
	if e.listened = e.cfg.Listened; e.listened == nil {
		e.listened = new(Slots)
	}
	e.use, e.external, e.fired = map[dissect.MAC]*tally{}, map[string]uint64{}, map[string]time.Time{}
	e.fresh = map[string]bool{}
	e.staleAt = time.Time{}
	e.forgotten = map[string]bool{}
	e.alerts = nil
	e.started = time.Time{}
	e.learned = e.cfg.Baseline
	e.dirty = false
	e.resetPresence()
}

// Forget drops a device, so that it alerts again the next time it sends.
func (e *Engine) Forget(mac string) {
	if e.known[mac] == nil {
		return
	}
	delete(e.known, mac)
	delete(e.fresh, mac)
	// The name goes too, unless the device is also known on another network.
	if e.labels[mac] != "" && (e.cfg.Elsewhere == nil || !e.cfg.Elsewhere(mac)) {
		delete(e.labels, mac)
		e.renamed(mac, "")
	}
	e.forgotten[mac] = false // not heard from since
	e.alerts = slices.DeleteFunc(e.alerts, func(a model.Alert) bool { return a.MAC == mac })
	e.dirty = true
}

// Watch asks to be told when a known device shows up after being quiet.
func (e *Engine) Watch(mac string, on bool) {
	if k := e.known[mac]; k != nil && k.Watch != on {
		k.Watch, e.dirty = on, true
	}
}

// Rename sets the user's name for a known device; empty removes it.
func (e *Engine) Rename(mac, label string) {
	k := e.known[mac]
	if k == nil {
		return
	}
	label = CleanLabel(label)
	if label == "" {
		delete(e.labels, mac)
	} else {
		e.labels[mac] = label
	}
	k.Label, e.dirty = label, true
	e.renamed(mac, label)
}

func (e *Engine) renamed(mac, label string) {
	if e.cfg.Renamed != nil {
		e.cfg.Renamed(mac, label)
	}
}

// CleanLabel fits a name typed by the user: one short line without control or
// invisible formatting runes, which can disguise text.
func CleanLabel(label string) string {
	clean := []rune(strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, strings.ToValidUTF8(label, ""))))
	return strings.TrimSpace(string(clean[:min(len(clean), maxLabel)]))
}

// checkDevices compares local stations with the known set. During the learning
// period they are recorded silently, so startup does not flood the user.
func (e *Engine) checkDevices(now time.Time) (learning float64) {
	if e.started.IsZero() {
		if e.learned {
			return 0
		}
		return e.cfg.Learn.Seconds()
	}
	// Judged by when each node appeared, not by when this tick happens to run.
	end := e.started.Add(e.cfg.Learn)
	if !e.learned {
		learning = (e.cfg.Learn - now.Sub(e.started)).Seconds()
	}
	ids := make([]string, 0, len(e.hosts))
	for id, h := range e.hosts {
		if len(h.macs) > 0 && h.zone != model.ZoneWAN && h.zone != model.ZoneMulticast {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		h := e.hosts[id]
		// One familiar address is enough: nodes can merge several.
		familiar := false
		for _, m := range h.macs {
			familiar = familiar || e.known[m.String()] != nil
		}
		name := h.name
		if len(name) > maxNameLen {
			name = strings.ToValidUTF8(name[:maxNameLen], "")
		}
		for _, m := range h.macs {
			s := m.String()
			if k := e.known[s]; k != nil {
				e.seen(k, m, id, now)
				if name != "" && k.Name != name {
					k.Name, e.dirty = name, true
				}
				continue
			}
			heard, forgot := e.forgotten[s]
			if (forgot && !heard) || len(e.known) >= maxKnown {
				continue
			}
			first := h.first
			if forgot {
				first = now
				delete(e.forgotten, s)
			}
			nk := &Known{MAC: s, First: first, Name: name, Label: e.labels[s], Last: e.heard[m]}
			if !nk.Last.IsZero() {
				nk.Heard.Mark(SlotOf(nk.Last))
			}
			e.known[s], e.dirty = nk, true
			if familiar || (!forgot && !e.cfg.Baseline && h.first.Before(end)) {
				continue
			}
			familiar = true
			e.fresh[s] = true
			e.alert(model.Alert{Time: unix(now), HostID: id, MAC: s, Random: m[0]&2 != 0})
		}
	}
	if !e.learned && learning <= 0 {
		e.learned, e.dirty = true, true
	}
	return round(max(0, learning))
}

// saveDevices hands the list to the caller when it has changed.
func (e *Engine) saveDevices() {
	// Fresher last-heard times alone are only worth an occasional write.
	if e.unsaved && !e.current.Before(e.lastSaved.Add(lastEvery)) {
		e.dirty = true
	}
	if !e.dirty || e.cfg.Save == nil {
		return
	}
	e.dirty, e.unsaved, e.lastSaved = false, false, e.current
	list := make([]Known, 0, len(e.known))
	for _, k := range e.known {
		list = append(list, *k)
	}
	slices.SortFunc(list, func(a, b Known) int {
		return cmp.Or(a.First.Compare(b.First), cmp.Compare(a.MAC, b.MAC))
	})
	e.cfg.Save(list, e.learned)
	// A replay restart must not return to what was true before this save.
	e.cfg.Known, e.cfg.Baseline = list, e.learned
}

// deviceList is new devices first, then those present, then the rest.
func (e *Engine) deviceList(now time.Time) []model.Device {
	present := map[string]string{}
	for id, h := range e.hosts {
		for _, m := range h.macs {
			if h.zone != model.ZoneWAN && h.zone != model.ZoneMulticast {
				present[m.String()] = id
			}
		}
	}
	out := make([]model.Device, 0, len(e.known))
	idx := e.sameIndex()
	for mac, k := range e.known {
		d := model.Device{MAC: mac, HostID: present[mac], Name: k.Name, Label: k.Label, New: e.fresh[mac], Watched: k.Watch, Random: isRandom(mac)}
		if d.Random && k.Name != "" {
			d.Same = e.sameAs(idx, mac, now)
		}
		if !k.First.IsZero() {
			d.First = unix(k.First)
		}
		if !k.Last.IsZero() {
			d.Last = unix(k.Last)
		}
		if m, err := net.ParseMAC(mac); err == nil && len(m) == 6 {
			at, ok := e.heard[dissect.MAC(m)]
			d.Here = ok && now.Sub(at) <= hereWithin
		}
		out = append(out, d)
	}
	rank := func(d model.Device) int {
		switch {
		case d.New:
			return 0
		case d.Here:
			return 1
		}
		return 2
	}
	slices.SortFunc(out, func(a, b model.Device) int {
		lastAway := func(d model.Device) float64 {
			if d.Here {
				return 0
			}
			return d.Last
		}
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(lastAway(b), lastAway(a)), cmp.Compare(b.First, a.First), cmp.Compare(a.MAC, b.MAC))
	})
	return out[:min(len(out), maxListed)]
}

func unix(t time.Time) float64 { return float64(t.UnixMilli()) / 1000 }
