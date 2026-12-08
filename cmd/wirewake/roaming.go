package main

import (
	"context"
	"log"
	"net/netip"
	"slices"
	"time"

	"wirewake/internal/engine"
	"wirewake/internal/stream"
)

// How often to look at which network this is. Changing networks takes seconds,
// so this notices the gap before anything is learned in the wrong list.
const lookEvery = 500 * time.Millisecond

// roaming moves the engine between per-network device lists. Apart from watch,
// it runs on the engine goroutine.
type roaming struct {
	store    *networkStore
	eng      *engine.Engine
	follower follower
	nets     []netip.Prefix
	announce func(title, body string) // may be nil
}

// look applies one reading of the router and the interface's subnets.
func (r *roaming) look(router string, nets []netip.Prefix) {
	switch r.follower.next(router) {
	case hold, resume:
		r.apply()
	case join:
		r.nets = nets
		unfamiliar, ok := r.enter(router)
		if !ok {
			r.follower.fail(router)
			r.apply()
			return
		}
		if name := r.store.called[router]; name != "" {
			log.Printf("network: %s (router %s)", clean(name), router)
		} else {
			log.Printf("network: router %s", router)
		}
		// Also what a forged router address would look like, so say it.
		if unfamiliar {
			log.Printf("network: not seen before")
			if r.announce != nil {
				r.announce("New network", "Learning its devices quietly. If you have not moved, check your router.")
			}
		}
		return
	}
	// An address can arrive or change without the router changing.
	if !r.follower.held && !slices.Equal(nets, r.nets) {
		r.nets = nets
		r.eng.SetLocalNets(nets)
	}
}

// enter loads a network's list into the engine, which starts a fresh map.
func (r *roaming) enter(router string) (unfamiliar, ok bool) {
	n, unfamiliar, err := r.store.join(router)
	if err != nil {
		log.Printf("known devices: %v; devices are not being recorded", err)
		return false, false
	}
	n.Nets = r.nets
	r.eng.Join(n)
	r.apply()
	return unfamiliar, true
}

// apply holds the engine while the network is unclear or is not to be recorded.
func (r *roaming) apply() {
	r.eng.Hold(r.follower.held || !r.store.records(r.store.current))
}

// setRecording is the user's choice for one network.
func (r *roaming) setRecording(router string, on bool) {
	if !r.store.has(router) || r.store.records(router) == on {
		return
	}
	r.store.setRecording(router, on)
	switch {
	case router != r.store.current:
	case on:
		// Afresh, so that what was seen meanwhile is learned or reported properly.
		r.enter(router)
	default:
		r.apply()
	}
}

// forget deletes a network's saved devices. The one in use must have recording
// off first, or its devices would be learned again at once.
func (r *roaming) forget(router string) {
	inUse := router == r.store.current
	if inUse && r.store.records(router) {
		return
	}
	if inUse {
		r.eng.Flush() // so that nothing pending brings the list back
	}
	if err := r.store.forget(router); err != nil {
		log.Printf("networks: %v", err)
		return
	}
	if inUse {
		r.enter(router)
	}
}

// describe tells the page which network it is looking at.
func (r *roaming) describe(src *stream.Source) {
	src.Router = r.follower.current
	src.Network = r.store.called[r.follower.current]
	src.Unrecognised = r.follower.held
	src.NotRecording = !r.follower.held && !r.store.records(r.follower.current)
	src.Networks = r.store.summary()
}

// watch reads the router until ctx ends, handing each reading to the engine.
func (r *roaming) watch(ctx context.Context, iface string, events chan<- engine.Event) {
	t := time.NewTicker(lookEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		router, nets := readGateway(iface), interfaceNets(iface)
		select {
		case events <- engine.Event{Do: func() { r.look(router, nets) }}:
		case <-ctx.Done():
			return
		}
	}
}
