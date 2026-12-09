package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wirewake/internal/capture"
	"wirewake/internal/engine"
)

// pcapBytes writes n generated frames as a classic pcap, as tcpdump -w - would,
// stamped long ago and by a clock that is not ours.
func pcapBytes(t *testing.T, n int) []byte {
	t.Helper()
	var b bytes.Buffer
	hdr := make([]byte, 24)
	binary.LittleEndian.PutUint32(hdr[0:], 0xa1b2c3d4)
	binary.LittleEndian.PutUint16(hdr[4:], 2)
	binary.LittleEndian.PutUint16(hdr[6:], 4)
	binary.LittleEndian.PutUint32(hdr[16:], 65535)
	binary.LittleEndian.PutUint32(hdr[20:], 1)
	b.Write(hdr)
	src := capture.NewSynthetic(1, 200, 6, time.Minute)
	for i := 0; i < n; i++ {
		f, err := src.Next()
		if err != nil {
			t.Fatal(err)
		}
		rec := make([]byte, 16)
		binary.LittleEndian.PutUint32(rec[0:], uint32(1_000_000+i))
		binary.LittleEndian.PutUint32(rec[8:], uint32(len(f.Data)))
		binary.LittleEndian.PutUint32(rec[12:], uint32(len(f.Data)))
		b.Write(rec)
		b.Write(f.Data)
	}
	return b.Bytes()
}

func TestFeedRestampsAndEnds(t *testing.T) {
	src, err := capture.OpenStream("-", bytes.NewReader(pcapBytes(t, 300)))
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan engine.Event, 1000)
	var lost atomic.Uint64
	err = readFeed(context.Background(), src, events, &lost)
	if err == nil || !strings.Contains(err.Error(), "feed ended") {
		t.Fatalf("want an ended feed, got %v", err)
	}
	close(events)
	n := 0
	for ev := range events {
		n++
		if d := time.Since(ev.Record.TS); d < 0 || d > time.Minute {
			t.Fatalf("a packet kept the sender's clock: %v", ev.Record.TS)
		}
	}
	if n < 100 {
		t.Fatalf("only %d packets decoded", n)
	}
}

func TestFeedRefusesNonCapture(t *testing.T) {
	if _, err := capture.OpenStream("-", strings.NewReader("hello, this is not a capture")); err == nil {
		t.Fatal("text accepted as a capture")
	}
	if _, err := capture.OpenStream("-", io.LimitReader(strings.NewReader(""), 0)); err == nil {
		t.Fatal("empty input accepted")
	}
}

func TestLocalNetworksFlag(t *testing.T) {
	p, err := parsePrefixes("192.168.1.7/24, fd00::1/64,")
	if err != nil || len(p) != 2 || p[0].String() != "192.168.1.0/24" {
		t.Fatalf("%v %v", p, err)
	}
	if _, err := parsePrefixes("192.168.1.0"); err == nil {
		t.Fatal("a bare address was accepted as a network")
	}
}
