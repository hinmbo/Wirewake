package main

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"log"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"wirewake/internal/model"
)

const (
	nameDelay   = 3 * time.Second // a device's name often follows it
	burst       = 5               // notifications per window before going quiet
	burstWindow = 10 * time.Minute
)

type pendingAlert struct {
	alert model.Alert
	since time.Time
}

// notifier turns new, returning and watched devices into desktop notifications.
// It is limited, because joining a busy network or MAC spoofing can produce a
// flood.
type notifier struct {
	send    func(title, body, mac string) // mac is the device a click opens, if any
	network func() string                 // the user's name for this network; may be nil
	mute    *mute                         // the user's pause; may be nil
	note    func(mac string) string       // the user's note on a device; may be nil
	silent  func(mac string) bool         // its tags are ones the user silenced; may be nil
	now     func() time.Time
	lastID  int
	pending []pendingAlert
	sent    []time.Time
	muted   bool
}

// observe takes every snapshot, from one goroutine.
func (n *notifier) observe(s model.Snapshot) {
	now := n.now()
	for _, a := range s.Alerts {
		if a.ID > n.lastID {
			n.lastID = a.ID
			n.pending = append(n.pending, pendingAlert{a, now})
		}
	}
	for len(n.pending) > 0 && now.Sub(n.pending[0].since) >= nameDelay {
		a := n.pending[0].alert
		n.pending = n.pending[1:]
		if !listed(s.Alerts, a.ID) {
			continue // forgotten, or pushed out by a flood
		}
		network := ""
		if n.network != nil {
			network = clean(n.network())
		}
		title, body := wording(s, a, network)
		if n.note != nil {
			body = withNote(body, n.note(a.MAC))
		}
		// Kept in the journal either way.
		line := title + ": " + strings.ReplaceAll(body, "\n", " · ")
		if a.MAC != "" && !strings.Contains(line, a.MAC) {
			line += " (" + a.MAC + ")"
		}
		log.Printf("notice: %s", line)
		if n.paused() || (n.silent != nil && n.silent(a.MAC)) {
			continue // dropped, not saved up
		}
		for len(n.sent) > 0 && now.Sub(n.sent[0]) > burstWindow {
			n.sent = n.sent[1:]
		}
		if len(n.sent) < burst {
			n.sent, n.muted = append(n.sent, now), false
			n.send(title, body, a.MAC)
		} else if !n.muted {
			n.muted = true
			n.send("Several devices at once", "Open Wirewake to review them. Holding further notifications for a few minutes.", "")
		}
	}
}

func (n *notifier) paused() bool { return n.mute != nil && n.mute.active() }

// announce sends a notice about something other than a device.
func (n *notifier) announce(title, body string) {
	if !n.paused() {
		n.send(title, body, "")
	}
}

// wording is a short headline and, under it, the details.
func wording(s model.Snapshot, a model.Alert, network string) (title, body string) {
	if a.Program != "" {
		body = clean(a.Program) + " had not used the network before"
		if network != "" {
			body = network + " · " + body
		}
		return "New program using the network", body
	}
	var name, vendor, addr string
	for _, h := range s.Hosts {
		if h.ID != a.HostID {
			continue
		}
		name, vendor = clean(h.Label), clean(h.Vendor)
		if name == "" {
			name = clean(h.Hostname)
		}
		if len(h.IPs) > 0 {
			addr = h.IPs[0]
		}
	}
	if a.Random {
		vendor = "" // for private addresses it only says that again
	}
	// What to call it in a headline.
	called := name
	if called == "" && vendor != "" {
		called = vendor + " device"
	}

	if a.Rule != "" {
		if called == "" {
			called = addr
		}
		if called == "" {
			called = "A device"
		}
		switch a.Rule {
		case "newbusy":
			title = called + " is sending a lot, and is new"
		case "usage":
			title = called + " is unusually busy"
		default:
			title = called + " is active overnight"
		}
		body = clean(a.Detail)
		if network != "" {
			body = network + " · " + body
		}
		return title, body
	}
	if a.Watched || a.Away > 0 {
		if called == "" {
			called = addr
		}
		if called == "" {
			called = "A known device"
		}
		title, body = called+" is back", "First heard in "+awayText(a.Away)
		if a.Watched {
			title, body = called+" is here", "Quiet for "+awayText(a.Away)
		}
		if network != "" {
			body = network + " · " + body
		}
		return title, body
	}

	title = "New device on your network"
	if network != "" {
		title = "New device on " + network
	}
	first := name
	if first == "" {
		first = addr
	}
	details := []string{vendor}
	if a.Random {
		details[0] = "Private address"
	}
	if first != addr {
		details = append(details, addr)
	}
	details = append(details, a.MAC)
	lines := []string{first, strings.Join(slices.DeleteFunc(details, func(p string) bool { return p == "" }), " · ")}
	if a.Same != "" {
		// Only a hostname says so, and anyone can copy one: a hint, not a fact.
		earlier := a.Same
		for _, d := range s.Devices {
			if d.MAC == a.Same {
				earlier = cmp.Or(clean(d.Label), clean(d.Name), earlier)
			}
		}
		lines = append(lines, "Same name as "+earlier+", which has gone quiet. Perhaps it changed its private address.")
	}
	return title, strings.Join(slices.DeleteFunc(lines, func(p string) bool { return p == "" }), "\n")
}

// withNote adds the user's own note, as the last line of a notification.
func withNote(body, note string) string {
	note = cleanNote(note)
	if r := []rune(note); len(r) > 100 {
		note = string(r[:99]) + "…"
	}
	if note == "" {
		return body
	}
	return body + "\nNote: " + note
}

// awayText rounds an absence down to its largest whole unit.
func awayText(seconds float64) string {
	for _, u := range []struct {
		size float64
		name string
	}{{86400, "day"}, {3600, "hour"}, {60, "minute"}} {
		if n := int(seconds / u.size); n >= 1 {
			if n > 1 {
				u.name += "s"
			}
			return fmt.Sprintf("%d %s", n, u.name)
		}
	}
	return "under a minute"
}

func listed(alerts []model.Alert, id int) bool {
	for _, a := range alerts {
		if a.ID == id {
			return true
		}
	}
	return false
}

// clean makes a name from the network fit for one line of a log or notice.
func clean(s string) string {
	r := []rune(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s))
	return string(r[:min(len(r), 80)])
}

// Notification servers may read the body as markup.
var markup = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

const (
	waiting    = 8                // notifications that may await a click at once
	clickWaits = 10 * time.Minute // how long each one does
)

// desktopSender runs notify-send away from the engine goroutine, dropping
// notices rather than blocking it. Given open, a click on a notification calls
// it with the device concerned.
func desktopSender(ctx context.Context, open func(mac string)) (func(title, body, mac string), error) {
	path, err := exec.LookPath("notify-send")
	if err != nil {
		return nil, fmt.Errorf("-notify needs notify-send (package libnotify): %w", err)
	}
	var noActions atomic.Bool // this notify-send is too old to report clicks
	slots := make(chan struct{}, waiting)
	run := func(title, body, mac string, clickable bool) {
		args := []string{"--app-name=Wirewake"}
		limit := 10 * time.Second
		if clickable {
			// It then stays until the notification is clicked or closed.
			args, limit = append(args, "--action=default=Open"), clickWaits
		}
		// No shell is involved, and "--" ends option parsing.
		args = append(args, "--", title, markup.Replace(body))
		c, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		var out, errs bytes.Buffer
		cmd := exec.CommandContext(c, path, args...)
		cmd.Stdout, cmd.Stderr = &out, &errs
		switch err := cmd.Run(); {
		case err == nil:
			if clickable && strings.TrimSpace(out.String()) == "default" {
				open(mac)
			}
		case clickable && strings.Contains(errs.String(), "Unknown option"):
			noActions.Store(true)
			if err := exec.CommandContext(c, path, "--app-name=Wirewake", "--", title, markup.Replace(body)).Run(); err != nil {
				log.Printf("notify-send: %v", err)
			}
		case c.Err() == nil: // not simply given up waiting
			log.Printf("notify-send: %v %s", err, errs.String())
		}
	}
	return func(title, body, mac string) {
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				run(title, body, mac, open != nil && !noActions.Load())
			}()
		default:
			// Enough are waiting already; show this one without a click. The
			// notifier's own limit keeps these rare.
			go run(title, body, mac, false)
		}
	}, nil
}
