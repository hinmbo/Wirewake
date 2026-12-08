package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"wirewake/internal/capture"
	"wirewake/internal/dissect"
	"wirewake/internal/engine"
	"wirewake/internal/model"
)

// summarize processes a whole source as fast as possible and prints a report.
func summarize(w io.Writer, src capture.Source, e *engine.Engine) error {
	var first, last time.Time
	var frames, skipped int
	for {
		f, err := src.Next()
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}
		frames++
		r, ok := dissect.Decode(f)
		if !ok {
			skipped++
			continue
		}
		if first.IsZero() {
			first = r.TS
		}
		last = r.TS
		e.Process(r)
	}
	s := e.Tick(last)
	fmt.Fprintf(w, "%d frames (%d undecodable), %s over %.1fs, %d hosts, %d flows\n\n",
		frames, skipped, size(s.Totals.Bytes), last.Sub(first).Seconds(), s.Totals.Hosts, s.Totals.Flows)

	t := tabwriter.NewWriter(w, 2, 0, 2, ' ', 0)
	fmt.Fprintln(t, "SUBNET\tHOSTS\tBYTES (per endpoint)")
	for _, z := range s.Subnets {
		fmt.Fprintf(t, "%s\t%d\t%s\n", z.ID, z.Members, size(z.Bytes))
	}
	fmt.Fprintln(t, "\nHOST\tROLE\tZONE\tNAME\tPACKETS\tBYTES")
	name := map[string]string{}
	for _, h := range s.Hosts {
		addr := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(h.ID, "ip:"), "group:"), "mac:")
		if len(h.IPs) > 0 {
			addr = h.IPs[0]
		}
		name[h.ID] = addr
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%d\t%s\n", addr, h.Role, h.SubnetID, h.Hostname, h.Packets, size(h.Bytes))
	}
	fmt.Fprintln(t, "\nTOP FLOWS (client -> server)\tPROTO\tPORT\tPACKETS\tSENT\tRECEIVED")
	// Order by volume: end-of-file rates say little about the whole capture.
	flows := s.Flows
	slices.SortStableFunc(flows, func(a, b model.FlowEdge) int { return cmp.Compare(b.Bytes, a.Bytes) })
	for _, f := range flows[:min(15, len(flows))] {
		fmt.Fprintf(t, "%s -> %s\t%s\t%d\t%d\t%s\t%s\n", name[f.SrcNode], name[f.DstNode], f.Protocol, f.Port,
			f.Packets, size(f.FwdBytes), size(f.RevBytes))
	}
	return t.Flush()
}

func size(n uint64) string {
	switch {
	case n >= 1e6:
		return fmt.Sprintf("%.2f MB", float64(n)/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.1f kB", float64(n)/1e3)
	}
	return fmt.Sprintf("%d B", n)
}
