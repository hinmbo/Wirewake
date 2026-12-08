// Package capture produces raw link-layer frames from files, synthetic
// generators and live interfaces.
package capture

import "time"

// Link types (https://www.tcpdump.org/linktypes.html) understood by dissect.
const (
	LinkEthernet = 1
	LinkRaw      = 101
	LinkSLL      = 113
)

// Frame is one captured packet. Data may be shorter than WireLen if truncated.
type Frame struct {
	TS       time.Time
	Data     []byte
	WireLen  int
	LinkType int
}

// Source yields frames in capture order and returns io.EOF when exhausted.
// The returned Data is owned by the caller until the next call to Next.
type Source interface {
	Next() (Frame, error)
	Close() error
}
