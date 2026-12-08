package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"wirewake/internal/capture"
)

// doctor is "wirewake doctor": it checks what the service needs and says, in
// plain words, what to do about anything missing. It changes nothing and sends
// nothing onto the network. It returns false if something essential is wrong.
func doctor(out io.Writer, iface, listen string) bool {
	ok := true
	line := func(mark, what, detail string) { fmt.Fprintf(out, "  %-4s %-22s %s\n", mark, what, detail) }
	pass := func(what, detail string) { line("ok", what, detail) }
	warn := func(what, detail string) { line("note", what, detail) }
	fail := func(what, detail string) { ok = false; line("FAIL", what, detail) }

	fmt.Fprintf(out, "Wirewake %s\n\n", version)
	if iface == "" {
		iface = defaultInterface()
	}
	switch {
	case iface == "":
		fail("Network interface", "none has a default route. Connect first, or run: wirewake doctor -iface <name>")
	default:
		ifc, err := net.InterfaceByName(iface)
		switch {
		case err != nil:
			fail("Network interface", iface+" does not exist. See `ip link` for the names")
		case ifc.Flags&net.FlagUp == 0:
			warn("Network interface", iface+" is down. Wirewake waits until it comes back")
		default:
			pass("Network interface", iface+" is up")
		}
		if live, err := capture.OpenLive(iface, false); err != nil {
			fail("Permission to capture", "missing. Run scripts/install-service.sh again; it allows this once with sudo")
		} else {
			live.Close()
			pass("Permission to capture", "granted to this program")
		}
		if readGateway(iface) != "" {
			pass("Router recognised", "devices will be kept per network")
		} else {
			warn("Router recognised", "not yet. Normal while offline; devices are not recorded until it is")
		}
	}

	for _, t := range []struct{ name, need, fix string }{
		{"notify-send", "desktop notifications", "install libnotify (Arch: sudo pacman -S libnotify)"},
		{"xdg-open", "opening Wirewake from a notification", "install xdg-utils"},
		{"systemd-run", "opening the page from the service", "part of systemd"},
	} {
		if _, err := exec.LookPath(t.name); err != nil {
			warn(t.name, "missing; needed for "+t.need+": "+t.fix)
		} else {
			pass(t.name, "found")
		}
	}

	if dir, err := os.UserConfigDir(); err != nil {
		fail("Saved devices", "no config folder: "+err.Error())
	} else {
		own := filepath.Join(dir, "wirewake")
		if err := os.MkdirAll(own, 0o700); err != nil {
			fail("Saved devices", own+" cannot be created: "+err.Error())
		} else if f, err := os.CreateTemp(own, ".doctor-*"); err != nil {
			fail("Saved devices", own+" is not writable: "+err.Error())
		} else {
			f.Close()
			os.Remove(f.Name())
			pass("Saved devices", own)
		}
	}

	service(listen, pass, warn)
	fmt.Fprintln(out)
	if ok {
		fmt.Fprintln(out, "Nothing needs fixing.")
	} else {
		fmt.Fprintln(out, "Fix the FAIL lines above, then run this again.")
	}
	return ok
}

// service says whether the user service is running, and whether it is the
// version installed on disk: the check for an update that was never applied.
func service(listen string, pass, warn func(what, detail string)) {
	if _, err := exec.LookPath("systemctl"); err != nil {
		warn("Service", "systemctl not found; skipped")
		return
	}
	state, _ := exec.Command("systemctl", "--user", "is-active", "wirewake.service").Output()
	switch s := strings.TrimSpace(string(state)); s {
	case "active":
		pass("Service", "running")
	case "":
		warn("Service", "cannot ask systemd from here")
		return
	default:
		warn("Service", "not running ("+s+"). Start it: systemctl --user start wirewake")
		return
	}
	home, _ := os.UserHomeDir()
	file := filepath.Join(home, ".local", "bin", "wirewake")
	installed := binaryVersion(file)
	// A program allowed to capture cannot be inspected through /proc, so the
	// running one is asked over its own address.
	running := askVersion(listen)
	restart := "Restart it: systemctl --user restart wirewake"
	switch {
	case installed != "" && running != "" && installed != running:
		warn("Version", fmt.Sprintf("v%s is running but v%s is installed. %s", running, installed, restart))
	case installed != "" && running != "":
		pass("Version", "v"+running+" installed and running")
	case installed != "" && newerThanService(file):
		// A service from before this check existed does not answer it.
		warn("Version", fmt.Sprintf("v%s was installed after the service started, so the old one is still running. %s", installed, restart))
	case installed != "":
		pass("Version", "v"+installed+" installed; the service started after it")
	default:
		warn("Version", "could not read the installed version from "+file)
	}
}

// askVersion asks a running service which version it is; "" if it will not say.
func askVersion(listen string) string {
	c := http.Client{Timeout: 2 * time.Second}
	r, err := c.Get("http://" + listen + "/version")
	if err != nil {
		return ""
	}
	defer r.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(r.Body, 64))
	v := strings.TrimSpace(string(body))
	if r.StatusCode != http.StatusOK || v == "" || len(strings.Fields(v)) != 1 || strings.ContainsAny(v, "<>") {
		return ""
	}
	return v
}

// newerThanService reports a file changed after the service last started.
func newerThanService(file string) bool {
	st, err := os.Stat(file)
	if err != nil {
		return false
	}
	out, err := exec.Command("systemctl", "--user", "show", "-p", "ActiveEnterTimestampMonotonic", "--value", "wirewake.service").Output()
	if err != nil {
		return false
	}
	micros, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil || micros <= 0 {
		return false
	}
	boot, ok := bootTime()
	return ok && st.ModTime().After(boot.Add(time.Duration(micros)*time.Microsecond))
}

// bootTime is when the computer started, from /proc/stat.
func bootTime() (time.Time, bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, false
	}
	for _, l := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(l, "btime "); ok {
			if secs, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				return time.Unix(secs, 0), true
			}
		}
	}
	return time.Time{}, false
}

// binaryVersion asks a Wirewake binary its version; "" if it will not say.
func binaryVersion(path string) string {
	out, err := exec.Command(path, "-version").Output()
	if err != nil {
		return ""
	}
	f := strings.Fields(string(out))
	if len(f) != 2 || f[0] != "wirewake" {
		return ""
	}
	return f[1]
}

// defaultInterface is the one carrying the default route.
func defaultInterface() string {
	data, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(data), "\n") {
		if f := strings.Fields(l); len(f) > 7 && f[1] == "00000000" && f[7] == "00000000" {
			return f[0]
		}
	}
	return ""
}
