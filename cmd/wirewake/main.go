// Command wirewake is Wirewake, a Passive Live Network Map: it draws network
// topology from live traffic or captures.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"

	"wirewake/internal/asn"
	"wirewake/internal/capture"
	"wirewake/internal/dissect"
	"wirewake/internal/engine"
	"wirewake/internal/history"
	"wirewake/internal/model"
	"wirewake/internal/procnet"
	"wirewake/internal/remote"
	"wirewake/internal/stream"
	"wirewake/ui"
)

// version is shown by -version and in the page's ? window.
const version = "0.4"

// Compressed history is capped, so a busy network keeps less than -history.
const historyBytes = 64 << 20

type options struct {
	pcap, iface, listen, oui   string
	feed, local                string
	synthetic, summary         bool
	asn, known                 string
	learn, history, away       time.Duration
	loop, promisc, notify      bool
	names, programs            bool
	forgetDays                 int
	remote                     string
	checkUpdates               bool
	speed                      float64
	prefix, pps, hosts         int
	tick, flowTTL, hostTimeout time.Duration
	quiet                      time.Duration
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "update" {
		os.Exit(updateCommand(os.Stdout, os.Stdin, os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "doctor" {
		fs := flag.NewFlagSet("doctor", flag.ExitOnError)
		iface := fs.String("iface", "", "interface to check (default: the one with the default route)")
		listen := fs.String("listen", "127.0.0.1:8080", "where the service listens")
		fs.Parse(os.Args[2:])
		if !doctor(os.Stdout, *iface, *listen) {
			os.Exit(1)
		}
		return
	}
	var o options
	flag.StringVar(&o.pcap, "pcap", "", "pcap/pcapng file to replay")
	flag.StringVar(&o.feed, "feed", "", `experimental: follow a pcap stream as live traffic: "-" for standard input, or a file or pipe (for example from tcpdump on a router)`)
	flag.StringVar(&o.local, "local", "", "networks that count as yours, such as 192.168.1.0/24 (default: guessed from addresses, or the interface's)")
	flag.StringVar(&o.iface, "iface", "", "interface to capture live (Linux, needs CAP_NET_RAW)")
	flag.BoolVar(&o.synthetic, "synthetic", false, "generate synthetic traffic")
	flag.BoolVar(&o.summary, "summary", false, "with -pcap: print a report and exit")
	flag.StringVar(&o.listen, "listen", "127.0.0.1:8080", "HTTP listen address")
	flag.Float64Var(&o.speed, "speed", 1, "replay speed multiplier (0.1-100)")
	flag.BoolVar(&o.loop, "loop", true, "restart the replay when it ends")
	flag.BoolVar(&o.promisc, "promisc", false, "put the interface in promiscuous mode")
	flag.StringVar(&o.oui, "oui", "", "Wireshark manuf or IEEE oui.txt file for vendor names")
	flag.IntVar(&o.prefix, "prefix", 24, "assumed IPv4 LAN prefix length")
	flag.IntVar(&o.pps, "pps", 200, "synthetic baseline packets per second")
	flag.IntVar(&o.hosts, "hosts", 12, "synthetic LAN host count")
	flag.DurationVar(&o.tick, "tick", 300*time.Millisecond, "snapshot interval (250ms-500ms)")
	flag.DurationVar(&o.flowTTL, "flow-ttl", time.Minute, "forget flows idle this long")
	flag.DurationVar(&o.hostTimeout, "host-ttl", 10*time.Minute, "forget hosts idle this long")
	flag.StringVar(&o.asn, "asn", "", "IPtoASN .tsv or .tsv.gz file, to name who owns external addresses")
	flag.StringVar(&o.known, "known", "", `known-device list; "off" keeps none (default: your config directory when live)`)
	flag.DurationVar(&o.learn, "learn", time.Minute, "learn devices this long before alerting")
	flag.DurationVar(&o.away, "away", 7*24*time.Hour, "report a known device that returns after this long; 0 never")
	flag.DurationVar(&o.quiet, "watch-quiet", 30*time.Minute, "report a watched device heard again after this long; 0 never")
	flag.DurationVar(&o.history, "history", 15*time.Minute, "how far back the timeline reaches; 0 keeps none")
	flag.BoolVar(&o.names, "names", false, "name external hosts from DNS answers and TLS server names")
	flag.BoolVar(&o.notify, "notify", false, "send desktop notifications for new devices (needs notify-send)")
	flag.IntVar(&o.forgetDays, "forget-days", 90, "forget a device not heard for this many days, unless it is named, watched, noted or tagged; 0 keeps every device (live and feed only)")
	flag.BoolVar(&o.programs, "programs", true, "with -iface on Linux, show which program on this computer is behind its own traffic; -programs=false turns it off")
	flag.StringVar(&o.remote, "remote", "", `also serve over HTTPS to paired devices at this address or port, such as 8443 (off by default)`)
	flag.BoolVar(&o.checkUpdates, "check-updates", false, "once a day, ask GitHub whether a newer release exists (the only thing that goes online; off by default)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Usage = func() { usage(os.Stderr, flag.CommandLine) }
	flag.Parse()
	if *showVersion {
		fmt.Println("wirewake", version)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, o, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "wirewake:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, o options, out io.Writer) error {
	n := 0
	for _, on := range []bool{o.pcap != "", o.iface != "", o.synthetic, o.feed != ""} {
		if on {
			n++
		}
	}
	if n != 1 {
		return errors.New("choose exactly one of -pcap, -iface, -feed or -synthetic (-h for help)")
	}
	oui, _, err := engine.LoadOUI(o.oui)
	if err != nil {
		return fmt.Errorf("load OUI table: %w", err)
	}
	cfg := engine.Config{Prefix4: o.prefix, OUI: oui, FlowTTL: o.flowTTL, HostTTL: o.hostTimeout, Learn: o.learn, Away: o.away, Quiet: o.quiet, SiteNames: o.names}
	if o.asn != "" {
		table, err := asn.Load(o.asn)
		if err != nil {
			return fmt.Errorf("load -asn: %w", err)
		}
		cfg.Owner = table.Lookup
		fmt.Fprintf(out, "wirewake: %d address ranges loaded\n", table.Len())
	}

	if o.summary {
		if o.pcap == "" {
			return errors.New("-summary needs -pcap")
		}
		// Retain everything so the report covers the whole file.
		cfg.FlowTTL, cfg.HostTTL = 1<<62, 1<<62
		src, err := capture.OpenFile(o.pcap)
		if err != nil {
			return err
		}
		defer src.Close()
		return summarize(out, src, engine.New(cfg))
	}

	// Only live captures keep a device list by default: replaying someone
	// else's file must not teach the program about your network.
	// By default a list is kept for each network; -known names a single one.
	var roam *roaming
	path := o.known
	if path == "" && o.feed != "" {
		// A feed has no interface to tell networks apart by, so it keeps one list.
		if dir, err := os.UserConfigDir(); err == nil {
			path = defaultKnownPath(dir, "feed")
		}
	}
	if path == "" && o.iface != "" {
		if dir, err := os.UserConfigDir(); err == nil {
			own := filepath.Join(dir, "wirewake")
			legacy := ""
			if _, err := os.Stat(filepath.Join(own, "networks.txt")); errors.Is(err, fs.ErrNotExist) {
				legacy = defaultKnownPath(dir, o.iface)
			} else {
				legacy = filepath.Join(own, "known-"+filepath.Base(o.iface)+".txt")
			}
			store, err := openNetworks(own, legacy)
			if err != nil {
				return fmt.Errorf("known devices: %w", err)
			}
			roam = &roaming{store: store, follower: follower{held: true}}
			cfg.Hold, cfg.Renamed, cfg.Elsewhere = true, store.renamed, store.elsewhere
			fmt.Fprintf(out, "wirewake: known devices in %s, one list per network\n", own)
		}
	}
	if path != "" && path != "off" {
		if err := useKnownDevices(&cfg, path); err != nil {
			return fmt.Errorf("known devices: %w", err)
		}
		fmt.Fprintf(out, "wirewake: known devices in %s\n", path)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := make(chan engine.Event, 8192)
	var lost atomic.Uint64
	var replay *capture.Replayer
	var live *capture.Live
	var feedSrc capture.Source
	info := stream.Source{Speed: 1}
	now := time.Now

	switch {
	case o.iface != "":
		if live, err = capture.OpenLive(o.iface, o.promisc); err != nil {
			return err
		}
		info.Mode, info.Name = "live", o.iface
		cfg.LocalNets = interfaceNets(o.iface)
	case o.feed != "":
		if feedSrc, err = capture.OpenStream(o.feed, os.Stdin); err != nil {
			return err
		}
		name := "feed"
		if o.feed != "-" {
			name = "feed: " + filepath.Base(o.feed)
		}
		info.Mode, info.Name = "live", name
	default:
		open := func() (capture.Source, error) { return capture.OpenFile(o.pcap) }
		info.Mode, info.Name = "replay", filepath.Base(o.pcap)
		if o.synthetic {
			info.Mode, info.Name = "synthetic", "generated traffic"
			open = func() (capture.Source, error) {
				return capture.NewSynthetic(1, o.pps, o.hosts, 24*time.Hour), nil
			}
		}
		// Fail now, not after the server is up, if the file is unusable.
		src, err := open()
		if err != nil {
			return err
		}
		src.Close()
		replay = capture.NewReplayer(open, o.speed, o.loop)
		now = replay.Now
	}

	// Pausing covers the page's own notifications too, so it exists without -notify.
	if o.local != "" {
		nets, err := parsePrefixes(o.local)
		if err != nil {
			return fmt.Errorf("-local: %w", err)
		}
		cfg.LocalNets = append(cfg.LocalNets, nets...)
	}
	pausedFile := ""
	if o.iface != "" || o.feed != "" {
		if dir, err := os.UserConfigDir(); err == nil {
			pausedFile = filepath.Join(dir, "wirewake", "paused")
		}
	}
	quiet := openMute(pausedFile)
	notesFile := ""
	if pausedFile != "" {
		notesFile = filepath.Join(filepath.Dir(pausedFile), "notes.txt")
	}
	deviceNotes := openNotes(notesFile)
	alertsFile := ""
	if pausedFile != "" {
		alertsFile = filepath.Join(filepath.Dir(pausedFile), alertLogFile)
	}
	alerts := openAlertLog(alertsFile, time.Now)
	tagsDir := ""
	if pausedFile != "" {
		tagsDir = filepath.Dir(pausedFile)
	}
	deviceTags := openTags(tagsDir)
	rules := loadRules(tagsDir)
	cfg.Rules = rules
	if (o.iface != "" || o.feed != "") && o.forgetDays > 0 {
		cfg.ForgetAfter = time.Duration(o.forgetDays) * 24 * time.Hour
		cfg.Keep = func(mac string) bool { return deviceNotes.get(mac) != "" || len(deviceTags.of(mac)) > 0 }
		cfg.Pruned = func(n int) {
			log.Printf("forgot %d device(s) not heard for %d days (named, watched, noted and tagged ones stay)", n, o.forgetDays)
		}
	}
	if o.iface != "" && o.programs && runtime.GOOS == "linux" {
		if dir, err := os.UserConfigDir(); err == nil {
			useKnownPrograms(&cfg, filepath.Join(dir, "wirewake", programsFile))
		}
		table := procnet.New()
		table.Refresh()
		go table.Run(ctx)
		cfg.Programs, info.Programs = table, true
	}
	updates := watchUpdates()
	var releases *releaseWatch
	if o.checkUpdates {
		releases = &releaseWatch{}
		go releases.run(ctx)
	}
	info.Version = version

	var notes *notifier
	if o.notify {
		send, err := desktopSender(ctx, opener(o.listen))
		if err != nil {
			return err
		}
		notes = &notifier{send: send, now: time.Now, mute: quiet, note: deviceNotes.get, silent: deviceTags.isSilent}
		info.Notifies = true
	}

	host, _, err := net.SplitHostPort(o.listen)
	if err != nil {
		return fmt.Errorf("-listen: %w", err)
	}
	ip := net.ParseIP(host)
	loopback := host == "localhost" || (ip != nil && ip.IsLoopback())
	if !loopback {
		log.Printf("warning: listening on %s without authentication; anyone who can reach it sees your traffic metadata", o.listen)
	}
	var eng *engine.Engine
	remoteLn, remoteCert, remoteAuth, remoteInfo, remoteBase, err := setupRemote(o.remote)
	if err != nil {
		return err
	}
	srv := stream.New(ui.Dist(), loopback, func(c stream.Command) {
		if c.Cmd == "tags" {
			deviceTags.set(c.MAC, splitTags(c.Name))
			return
		}
		if c.Cmd == "silence" {
			deviceTags.setSilent(splitTags(c.Name))
			return
		}
		if c.Cmd == "rule" {
			ev := engine.Event{Do: func() {
				next := rules
				if setRule(&next, c.Name, c.Value != 0) {
					rules = next
					eng.SetRules(next)
					if err := saveRules(tagsDir, next); err != nil {
						log.Printf("rules: %v", err)
					}
				}
			}}
			select {
			case events <- ev:
			case <-ctx.Done():
			}
			return
		}
		if c.Cmd == "clearalerts" {
			alerts.clear()
			return
		}
		if c.Cmd == "merge" { // the device at MAC is now the one at Name
			from, errA := net.ParseMAC(c.MAC)
			into, errB := net.ParseMAC(c.Name)
			if errA != nil || errB != nil || len(from) != 6 || len(into) != 6 {
				return
			}
			old, now := from.String(), into.String()
			ev := engine.Event{Do: func() {
				if !eng.Merge(old, now) {
					return
				}
				moveDetails(deviceNotes, deviceTags, old, now)
			}}
			select {
			case events <- ev:
			case <-ctx.Done():
			}
			return
		}
		if c.Cmd == "note" {
			deviceNotes.set(c.MAC, c.Name)
			return
		}
		networkCmd := c.Cmd == "network" || c.Cmd == "record" || c.Cmd == "drop"
		if c.Cmd == "forget" || c.Cmd == "name" || c.Cmd == "watch" || c.Cmd == "mute" || c.Cmd == "quiet" || (networkCmd && roam != nil) {
			ev := engine.Event{Forget: c.MAC}
			switch c.Cmd {
			case "watch":
				ev = engine.Event{Watch: c.MAC, On: c.Value != 0}
			case "mute":
				ev = engine.Event{Do: func() { quiet.set(int(c.Value)) }}
			case "quiet":
				ev = engine.Event{Do: func() { quiet.setHours(c.Value != 0, c.Name) }}
			case "name":
				ev = engine.Event{Rename: c.MAC, Label: c.Name}
			case "network":
				ev = engine.Event{Do: func() { roam.store.name(c.MAC, c.Name) }}
			case "record":
				ev = engine.Event{Do: func() { roam.setRecording(c.MAC, c.Value != 0) }}
			case "drop":
				ev = engine.Event{Do: func() { roam.forget(c.MAC) }}
			}
			select { // the engine goroutine owns the list
			case events <- ev:
			case <-ctx.Done():
			}
			return
		}
		if replay == nil {
			return // live traffic cannot be paused; the timeline holds the view
		}
		switch c.Cmd {
		case "pause":
			replay.SetPaused(true)
		case "resume":
			replay.SetPaused(false)
		case "speed":
			replay.SetSpeed(c.Value)
		case "restart":
			replay.Restart()
		}
	})
	srv.Version = version
	if remoteAuth != nil {
		srv.Manage = remoteAuth.Manage(remoteBase)
	}
	if alertsFile != "" {
		srv.AlertLog = alerts.all
	}
	if cfg.Programs != nil {
		srv.ProgramWeek = func() []stream.ProgramWeek {
			answer := make(chan []engine.ProgramWeek, 1)
			ask := engine.Event{Do: func() { answer <- eng.ProgramWeek() }}
			select {
			case events <- ask:
			case <-ctx.Done():
				return nil
			}
			select {
			case week := <-answer:
				out := make([]stream.ProgramWeek, len(week))
				for i, p := range week {
					out[i] = stream.ProgramWeek{Name: p.Name, Bytes: p.Bytes, Last: p.Last.Unix()}
				}
				return out
			case <-time.After(2 * time.Second):
			case <-ctx.Done():
			}
			return nil
		}
	}
	srv.Notes = deviceNotes.all
	srv.Tags = deviceTags.all
	srv.Presence = func(mac string) (stream.Presence, bool) {
		// The list belongs to the engine goroutine, so ask it.
		answer := make(chan stream.Presence, 1)
		ask := engine.Event{Do: func() {
			p, ok := eng.PresenceOf(mac)
			if !ok {
				answer <- stream.Presence{}
				return
			}
			answer <- stream.Presence{SlotSeconds: int64(engine.SlotLength / time.Second), Now: now().Unix(), // capture time, which a replay keeps of its own
				Heard: runs(p.Heard), Listened: runs(p.Listened), Usage: usageRuns(p.Usage)}
		}}
		select {
		case events <- ask:
		case <-ctx.Done():
			return stream.Presence{}, false
		}
		select {
		case p := <-answer:
			return p, p.SlotSeconds != 0
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
		}
		return stream.Presence{}, false
	}
	if o.history > 0 {
		srv.History = history.New(o.history.Seconds(), historyBytes)
	}
	ln, err := net.Listen("tcp", o.listen)
	if err != nil {
		return err
	}
	if remoteLn != nil {
		defer remoteLn.Close()
	}
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 5 * time.Second}

	failed := make(chan error, 3)
	go func() { failed <- hs.Serve(ln) }()
	if remoteLn != nil {
		go func() { failed <- remote.Serve(ctx, remoteLn, remoteCert, remoteAuth.Wrap(srv.RemoteHandler())) }()
	}
	go func() {
		if live != nil {
			failed <- readLive(ctx, live, events, &lost)
			return
		}
		if feedSrc != nil {
			failed <- readFeed(ctx, feedSrc, events, &lost)
			return
		}
		send := func(ev engine.Event) {
			select {
			case events <- ev:
			case <-ctx.Done():
			}
		}
		failed <- replay.Run(ctx, func(f capture.Frame) {
			if r, ok := dissect.Decode(f); ok {
				send(engine.Event{Record: r})
			}
		}, func() { send(engine.Event{Reset: true}) })
	}()

	eng = engine.New(cfg)
	if roam != nil {
		roam.eng = eng
		if notes != nil {
			roam.announce = notes.announce
			notes.network = func() string { return roam.store.called[roam.follower.current] }
		}
		// Twice, because a change is only believed when seen twice running.
		router, nets := readGateway(o.iface), interfaceNets(o.iface)
		roam.look(router, nets)
		roam.look(router, nets)
		go roam.watch(ctx, o.iface, events)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		eng.Run(ctx, events, engine.RunOptions{
			Interval: min(max(o.tick, 250*time.Millisecond), 500*time.Millisecond),
			Now:      now,
			Dropped:  lost.Load,
			Publish: func(s model.Snapshot) {
				if notes != nil {
					notes.observe(s)
				}
				m := stream.Message{Snapshot: s, Source: info}
				m.Source.MutedUntil = quiet.ends()
				m.Source.QuietHours = &stream.QuietHours{On: quiet.hours.on, From: clockText(quiet.hours.from),
					To: clockText(quiet.hours.to), Now: quiet.scheduled()}
				m.Source.Rules = &stream.Rules{NewBusy: rules.NewBusy, Usage: rules.Usage, Night: rules.Night, Program: rules.Program}
				if remoteInfo != nil {
					ri := *remoteInfo
					ri.Paired = len(remoteAuth.Devices())
					m.Source.Remote = &ri
				}
				m.Source.NotesRev = deviceNotes.revision()
				m.Source.TagsRev = deviceTags.revision()
				m.Source.SilentTags = deviceTags.silentTags()
				updates.check(time.Now())
				m.Source.Pending = updates.installed()
				m.Source.Available = releases.available()
				if roam != nil {
					roam.describe(&m.Source)
				}
				if replay != nil {
					st := replay.Status()
					m.Source.Paused, m.Source.Ended, m.Source.Speed = st.Paused, st.Ended, st.Speed
				}
				if alertsFile != "" {
					alerts.observe(s, m.Source.Network)
					m.Source.AlertKept, m.Source.AlertRev = true, alerts.revision()
				}
				if err := srv.Publish(m); err != nil {
					log.Printf("publish: %v", err)
				}
			},
		})
	}()

	fmt.Fprintf(out, "wirewake %s: %s %s - open http://%s\n", version, info.Mode, info.Name, ln.Addr())
	select {
	case <-ctx.Done():
		err = nil
	case err = <-failed:
	}
	cancel()
	hs.Close()
	<-done
	return err
}

// interfaceNets returns the subnets configured on name. Failure only costs
// accuracy, since the engine falls back to guessing from address ranges.
func interfaceNets(name string) []netip.Prefix {
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return nil
	}
	addrs, err := ifc.Addrs()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && !p.Addr().IsLinkLocalUnicast() {
			out = append(out, p.Masked())
		}
	}
	return out
}

// readLive never blocks on the engine: under overload it counts losses instead,
// so the kernel buffer keeps draining and the UI can report what was missed.
func readLive(ctx context.Context, l *capture.Live, events chan<- engine.Event, lost *atomic.Uint64) error {
	defer l.Close()
	checked := time.Now()
	for ctx.Err() == nil {
		f, err := l.Next()
		if time.Since(checked) > time.Second {
			lost.Add(l.Drops())
			checked = time.Now()
		}
		if errors.Is(err, capture.ErrTimeout) {
			continue
		} else if err != nil {
			return err
		}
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

func runs(s engine.Slots) [][2]int64 {
	out := make([][2]int64, len(s))
	for i, r := range s {
		out[i] = [2]int64{r.From, r.To}
	}
	return out
}

func usageRuns(u engine.Usage) [][2]int64 {
	out := make([][2]int64, len(u))
	for i, h := range u {
		out[i] = [2]int64{h.Hour, int64(h.Bytes)}
	}
	return out
}
