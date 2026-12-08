package main

import (
	"bytes"
	"flag"
	"strings"
	"testing"
)

func TestUsageListsEveryFlagOnce(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	fs.String("iface", "", "interface to capture")
	fs.Bool("notify", false, "send notifications")
	fs.Int("brand-new", 3, "something added later")
	var out bytes.Buffer
	usage(&out, fs)
	text := out.String()
	for _, want := range []string{"Where traffic comes from", "-iface string", "-notify", "Other", "-brand-new int", "something added later (default 3)", "wirewake doctor"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "\n  -iface ") != 1 {
		t.Error("a flag was listed twice")
	}
}
