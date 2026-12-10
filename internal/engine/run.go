package engine

import (
	"context"
	"time"

	"wirewake/internal/dissect"
	"wirewake/internal/model"
)

// Event is the engine's only input: a packet, or a request to start over.
type Event struct {
	Record dissect.Record
	Reset  bool
	Forget string // MAC of a device to forget
	Rename string // MAC of a device to name
	Label  string // its new name
	Merge  string // MAC of an old device that Into is the new address of
	Into   string // the new address
	Watch  string // MAC of a known device to watch, or stop watching
	On     bool   // which of the two
	Do     func() // run on the engine goroutine, which owns all engine state
}

// RunOptions wires the engine goroutine to its surroundings.
type RunOptions struct {
	Interval time.Duration
	Now      func() time.Time // capture clock: wall time live, virtual on replay
	Dropped  func() uint64    // packets lost before reaching the engine
	Publish  func(model.Snapshot)
}

// Run is the single owner of the engine until ctx ends.
func (e *Engine) Run(ctx context.Context, in <-chan Event, o RunOptions) {
	t := time.NewTicker(o.Interval)
	defer t.Stop()
	var newest time.Time
	handle := func(ev Event) {
		if ev.Do != nil {
			ev.Do()
			return
		}
		if ev.Merge != "" {
			e.Merge(ev.Merge, ev.Into)
			return
		}
		if ev.Watch != "" {
			e.Watch(ev.Watch, ev.On)
			return
		}
		if ev.Reset {
			e.Reset()
			newest = time.Time{}
			return
		}
		if ev.Forget != "" {
			e.Forget(ev.Forget)
			return
		}
		if ev.Rename != "" {
			e.Rename(ev.Rename, ev.Label)
			return
		}
		if ev.Record.TS.After(newest) {
			newest = ev.Record.TS
		}
		e.Process(ev.Record)
	}
	for {
		select {
		case <-ctx.Done():
			e.Flush()
			return
		case ev := <-in:
			handle(ev)
		case <-t.C:
			// Drain what is already queued so the tick covers it, bounded so
			// a flood cannot starve publishing.
			for n := len(in); n > 0; n-- {
				handle(<-in)
			}
			now := o.Now()
			if newest.After(now) {
				now = newest
			}
			s := e.Tick(now)
			if o.Dropped != nil {
				s.Totals.Dropped += o.Dropped()
			}
			o.Publish(s)
		}
	}
}
