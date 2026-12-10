package main

import (
	"flag"
	"fmt"
	"io"
	"strings"
)

// The flags, grouped by what they are for. A flag missing from here is still
// listed, under "Other", so that the help cannot fall behind the program.
var flagGroups = []struct {
	title string
	names []string
}{
	{"Where traffic comes from (pick one)", []string{"iface", "feed", "pcap", "synthetic", "promisc", "loop", "speed"}},
	{"The page", []string{"listen", "remote", "local", "tick", "history"}},
	{"Devices and alerts", []string{"known", "learn", "away", "watch-quiet", "forget-days", "notify", "check-updates"}},
	{"Names and owners", []string{"oui", "asn", "names", "programs", "prefix"}},
	{"Limits", []string{"flow-ttl", "host-ttl"}},
	{"Demo traffic", []string{"pps", "hosts"}},
	{"Reports", []string{"summary", "version"}},
}

const usageHead = `wirewake: a live map of your network, from listening only.

Usage:
  wirewake -iface wlp3s0 [flags]     watch a network (needs capture permission)
  wirewake -pcap file.pcap [flags]   replay a capture
  wirewake -synthetic                try it with generated traffic
  wirewake doctor [-iface name]      check what the service needs
  wirewake update [-check] [-y]      look for a newer release and install it

The page opens at the address in -listen (http://127.0.0.1:8080 by default).
Installing it as a service: scripts/install-service.sh -n
`

func usage(out io.Writer, fs *flag.FlagSet) {
	fmt.Fprint(out, usageHead)
	shown := map[string]bool{}
	print := func(title string, names []string) {
		var lines []string
		for _, name := range names {
			f := fs.Lookup(name)
			if f == nil || shown[name] {
				continue
			}
			shown[name] = true
			kind, text := flag.UnquoteUsage(f)
			head := "  -" + f.Name
			if kind != "" {
				head += " " + kind
			}
			if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "0" && f.DefValue != "0s" {
				text += " (default " + f.DefValue + ")"
			}
			lines = append(lines, fmt.Sprintf("%-24s %s", head, text))
		}
		if len(lines) > 0 {
			fmt.Fprintf(out, "\n%s\n%s\n", title, strings.Join(lines, "\n"))
		}
	}
	for _, g := range flagGroups {
		print(g.title, g.names)
	}
	var rest []string
	fs.VisitAll(func(f *flag.Flag) {
		if !shown[f.Name] {
			rest = append(rest, f.Name)
		}
	})
	print("Other", rest)
}
