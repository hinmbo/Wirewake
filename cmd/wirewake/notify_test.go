package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wirewake/internal/model"
)

func TestNotifier(t *testing.T) {
	at := time.Unix(1000, 0)
	var got []string
	n := &notifier{now: func() time.Time { return at }, send: func(title, body, _ string) { got = append(got, title+": "+body) }}
	s := model.Snapshot{
		Hosts:  []model.HostNode{{ID: "h", Vendor: "Acme", IPs: []string{"192.168.1.9"}}},
		Alerts: []model.Alert{{ID: 1, HostID: "h", MAC: "00:11:22:33:44:55"}},
	}
	n.observe(s)
	if len(got) != 0 {
		t.Fatal("did not wait for a name")
	}
	s.Hosts[0].Hostname = "printer\n\x1b[31m"
	at = at.Add(nameDelay)
	n.observe(s)
	n.observe(s)
	if len(got) != 1 || got[0] != "New device on your network: printer[31m\nAcme · 192.168.1.9 · 00:11:22:33:44:55" {
		t.Fatalf("%q", got)
	}

	// Forgotten before it was sent: nothing.
	s.Alerts = append(s.Alerts, model.Alert{ID: 2, HostID: "h"})
	n.observe(s)
	s.Alerts = s.Alerts[:1]
	at = at.Add(nameDelay)
	n.observe(s)
	if len(got) != 1 {
		t.Fatalf("forgotten: %q", got)
	}

	// A flood is cut off with a single notice, then recovers.
	got = nil
	for id := 3; id < 30; id++ {
		s.Alerts = append(s.Alerts, model.Alert{ID: id, HostID: "h", Random: true})
	}
	n.observe(s)
	at = at.Add(nameDelay)
	n.observe(s)
	if len(got) != burst || !strings.HasPrefix(got[burst-1], "Several devices at once") {
		t.Fatalf("flood: %d %q", len(got), got)
	}
	got = nil
	at = at.Add(burstWindow + time.Second)
	s.Alerts = append(s.Alerts, model.Alert{ID: 40, HostID: "h", MAC: "m"})
	n.observe(s)
	at = at.Add(nameDelay)
	n.observe(s)
	if len(got) != 1 {
		t.Fatalf("after the window: %q", got)
	}
}

func TestDesktopSenderTreatsNamesAsData(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '[%s]' \"$a\"; done > " + log + ".tmp && mv " + log + ".tmp " + log + "\n"
	if err := os.WriteFile(filepath.Join(dir, "notify-send"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	send, err := desktopSender(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	send("Title", "--urgency=critical <a href=x>$(id)</a> & more", "")
	want := "[--app-name=Wirewake][--][Title][--urgency=critical &lt;a href=x&gt;$(id)&lt;/a&gt; &amp; more]"
	for range 200 {
		if b, err := os.ReadFile(log); err == nil {
			if string(b) != want {
				t.Fatalf("got  %s\nwant %s", b, want)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("notify-send was not run")
}

func TestReturnNotice(t *testing.T) {
	at := time.Unix(1000, 0)
	var got string
	n := &notifier{now: func() time.Time { return at }, send: func(title, body, _ string) { got = title + ": " + body }}
	s := model.Snapshot{Alerts: []model.Alert{{ID: 1, MAC: "00:11:22:33:44:55", Away: 9.5 * 86400}}}
	n.observe(s)
	at = at.Add(nameDelay)
	n.observe(s)
	if got != "A known device is back: First heard in 9 days" {
		t.Fatalf("%q", got)
	}
}

func TestWording(t *testing.T) {
	s := model.Snapshot{Hosts: []model.HostNode{
		{ID: "phone", Label: "Mum's phone", Vendor: "Acme", IPs: []string{"192.168.1.9"}},
		{ID: "tv", Vendor: "Acme", IPs: []string{"192.168.1.10"}},
		{ID: "anon", IPs: []string{"192.168.1.11"}},
	}, Devices: []model.Device{{MAC: "aa", Name: "Annas-iPhone"}}}
	for _, c := range []struct {
		alert   model.Alert
		network string
		want    string
	}{
		{model.Alert{HostID: "phone", Watched: true, Away: 7300}, "Home", "Mum's phone is here|Home · Quiet for 2 hours"},
		{model.Alert{HostID: "tv", Away: 8 * 86400}, "", "Acme device is back|First heard in 8 days"},
		{model.Alert{HostID: "tv", MAC: "m"}, "Home", "New device on Home|192.168.1.10\nAcme · m"},
		{model.Alert{HostID: "anon", MAC: "m", Random: true}, "", "New device on your network|192.168.1.11\nPrivate address · m"},
		{model.Alert{HostID: "gone", MAC: "m"}, "", "New device on your network|m"},
		{model.Alert{Program: "newapp"}, "", "New program using the network|newapp had not used the network before"},
		{model.Alert{HostID: "anon", MAC: "m", Random: true, Same: "aa"}, "", "New device on your network|192.168.1.11\nPrivate address · m\nSame name as Annas-iPhone, which has gone quiet. Perhaps it changed its private address."},
	} {
		title, body := wording(s, c.alert, c.network)
		if got := title + "|" + body; got != c.want {
			t.Errorf("got  %q\nwant %q", got, c.want)
		}
	}
}

// A click is reported by notify-send printing the action it was given.
func TestClickOpens(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$2\" in --action=default=Open) echo default;; esac\n"
	if err := os.WriteFile(filepath.Join(dir, "notify-send"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opened := make(chan string, 1)
	send, err := desktopSender(ctx, func(mac string) { opened <- mac })
	if err != nil {
		t.Fatal(err)
	}
	send("Title", "body", "02:00:00:00:00:0a")
	select {
	case mac := <-opened:
		if mac != "02:00:00:00:00:0a" {
			t.Fatal(mac)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the click was not reported")
	}
	for listen, want := range map[string]string{"127.0.0.1:8080": "http://127.0.0.1:8080/", ":9": "http://127.0.0.1:9/", "[::1]:9": "http://[::1]:9/"} {
		if got := pageURL(listen); got != want {
			t.Errorf("%s: %s", listen, got)
		}
	}
}

func TestNoteInNotification(t *testing.T) {
	if got := withNote("Dave\nApple · 192.168.1.9", "  Kids' tablet,\nlounge "); got != "Dave\nApple · 192.168.1.9\nNote: Kids' tablet, lounge" {
		t.Fatalf("got %q", got)
	}
	if got := withNote("body", ""); got != "body" {
		t.Fatalf("no note changed the body: %q", got)
	}
	long := withNote("b", strings.Repeat("x", 300))
	if r := []rune(strings.TrimPrefix(long, "b\nNote: ")); len(r) != 100 || r[99] != '…' {
		t.Fatalf("not shortened: %d", len(r))
	}
}
