package engine

import (
	"maps"
	"net/netip"
	"time"
)

// Network is what the engine needs to know about the network it is attached to.
type Network struct {
	Known    []Known
	Baseline bool
	Save     func(list []Known, learned bool)
	Listened *Slots
	Labels   map[string]string // the user's names across every network
	Nets     []netip.Prefix    // the interface's own subnets
}

// Join starts over on another network. The map and the timeline belong to the
// one being left, so only the user's device names come along.
func (e *Engine) Join(n Network) {
	e.Flush()
	e.cfg.Known, e.cfg.Baseline, e.cfg.Save, e.cfg.Listened = n.Known, n.Baseline, n.Save, n.Listened
	e.cfg.Labels, e.cfg.LocalNets = n.Labels, n.Nets
	e.held = false
	e.resetLabels()
	e.Reset()
}

// Hold pauses or resumes device tracking, for while it is unclear which network
// this is: another network's devices must not end up in this one's list.
func (e *Engine) Hold(on bool) {
	if on && !e.held {
		e.Flush()
	}
	if !on && e.held {
		e.since = time.Time{} // nothing was being heard
	}
	e.held = on
}

// SetLocalNets updates the interface's own subnets.
func (e *Engine) SetLocalNets(nets []netip.Prefix) { e.cfg.LocalNets = nets }

// resetLabels takes the user's names from Labels, or else from the list itself.
func (e *Engine) resetLabels() {
	if e.cfg.Labels != nil {
		e.labels = maps.Clone(e.cfg.Labels)
		return
	}
	e.labels = map[string]string{}
	for _, k := range e.cfg.Known {
		if k.Label != "" {
			e.labels[k.MAC] = k.Label
		}
	}
}
