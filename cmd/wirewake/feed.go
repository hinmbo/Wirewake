package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"

	"wirewake/internal/capture"
	"wirewake/internal/dissect"
	"wirewake/internal/engine"
)

// readFeed follows a capture stream, such as `ssh router tcpdump -U -w -`.
// Packets are stamped with the time they arrive here, not the sender's clock,
// so a router whose clock is wrong does not confuse "when" for anything. Like
// readLive it never blocks on the engine, and counts what it drops.
func readFeed(ctx context.Context, src capture.Source, events chan<- engine.Event, lost *atomic.Uint64) error {
	defer src.Close()
	for ctx.Err() == nil {
		f, err := src.Next()
		if errors.Is(err, io.EOF) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("the feed ended (did the connection drop?)")
		} else if err != nil {
			return err
		}
		f.TS = time.Now()
		if r, ok := dissect.Decode(f); ok {
			select {
			case events <- engine.Event{Record: r}:
			default:
				lost.Add(1)
			}
		}
	}
	return ctx.Err()
}

// parsePrefixes reads "192.168.1.0/24,fd00::/64".
func parsePrefixes(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, fmt.Errorf("%q is not a network such as 192.168.1.0/24", part)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}
