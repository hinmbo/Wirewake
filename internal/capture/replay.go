package capture

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

// ReplayStatus describes the replay control state.
type ReplayStatus struct {
	Paused bool
	Ended  bool
	Speed  float64
}

// Replayer paces a Source against a virtual capture-time clock, so pause and
// speed changes apply uniformly to packets and to the engine's rate maths.
type Replayer struct {
	open func() (Source, error)
	loop bool

	mu      sync.Mutex
	st      ReplayStatus
	clock   time.Time
	restart bool
}

// NewReplayer builds a replayer; open is called again on every restart or loop.
func NewReplayer(open func() (Source, error), speed float64, loop bool) *Replayer {
	r := &Replayer{open: open, loop: loop}
	r.st.Speed = 1
	r.SetSpeed(speed)
	return r
}

// Now returns the current position in capture time.
func (r *Replayer) Now() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.clock }

// Status returns the current control state.
func (r *Replayer) Status() ReplayStatus { r.mu.Lock(); defer r.mu.Unlock(); return r.st }

// SetPaused pauses or resumes playback.
func (r *Replayer) SetPaused(p bool) { r.mu.Lock(); r.st.Paused = p; r.mu.Unlock() }

// SetSpeed changes the playback multiplier, clamped to a sane range.
func (r *Replayer) SetSpeed(s float64) {
	if !(s > 0) { // also rejects NaN
		return
	}
	r.mu.Lock()
	r.st.Speed = min(max(s, 0.1), 100)
	r.mu.Unlock()
}

// Restart replays from the beginning.
func (r *Replayer) Restart() { r.mu.Lock(); r.restart = true; r.st.Paused = false; r.mu.Unlock() }

// Run emits frames until ctx ends. reset is called before every pass after the
// first so downstream state does not see time running backwards.
func (r *Replayer) Run(ctx context.Context, emit func(Frame), reset func()) error {
	for pass := 0; ; pass++ {
		if pass > 0 {
			reset()
		}
		if err := r.pass(ctx, emit); err != nil {
			return err
		}
	}
}

// pass plays the source once; it returns nil when a new pass should start.
func (r *Replayer) pass(ctx context.Context, emit func(Frame)) error {
	src, err := r.open()
	if err != nil {
		return err
	}
	defer src.Close()

	next, err := src.Next()
	if errors.Is(err, io.EOF) {
		return errors.New("capture contains no packets")
	} else if err != nil {
		return err
	}
	r.mu.Lock()
	r.clock, r.restart, r.st.Ended = next.TS, false, false
	r.mu.Unlock()

	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	last, have := time.Now(), true
	var endedAt time.Time
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		now := time.Now()
		elapsed := now.Sub(last)
		last = now

		r.mu.Lock()
		restart := r.restart
		if !r.st.Paused && have {
			r.clock = r.clock.Add(time.Duration(float64(elapsed) * r.st.Speed))
			// Skip long silences so a sparse capture does not look frozen.
			if next.TS.Sub(r.clock) > 5*time.Second {
				r.clock = next.TS.Add(-5 * time.Second)
			}
		}
		clock, paused := r.clock, r.st.Paused
		r.mu.Unlock()

		if restart {
			return nil
		}
		for n := 0; have && !paused && !next.TS.After(clock) && n < 20000; n++ {
			emit(next)
			next, err = src.Next()
			if errors.Is(err, io.EOF) {
				have, endedAt = false, now
				r.mu.Lock()
				r.st.Ended = !r.loop
				r.mu.Unlock()
			} else if err != nil {
				return err
			}
		}
		// Hold the final picture briefly before looping. When not looping the
		// clock stays frozen so the end state remains on screen.
		if !have && r.loop && now.Sub(endedAt) > 2*time.Second {
			return nil
		}
	}
}
