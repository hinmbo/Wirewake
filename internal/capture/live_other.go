//go:build !linux

package capture

import "errors"

// Live is only implemented on Linux; replay and synthetic modes work anywhere.
type Live struct{}

// ErrTimeout means no packet arrived within the poll interval.
var ErrTimeout = errors.New("capture: timeout")

// OpenLive always fails on this platform.
func OpenLive(string, bool) (*Live, error) {
	return nil, errors.New("live capture is only supported on Linux; use -pcap or -synthetic")
}

func (*Live) Next() (Frame, error) { return Frame{}, ErrTimeout }
func (*Live) Drops() uint64        { return 0 }
func (*Live) Close() error         { return nil }
