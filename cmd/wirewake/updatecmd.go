package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"wirewake/internal/update"
)

// releaseWatch asks GitHub, only when switched on with -check-updates, whether
// a newer release exists. It is the only thing in the program that goes online.
type releaseWatch struct {
	mu     sync.Mutex
	latest string
}

// run checks a minute after start-up and then daily, until ctx ends.
func (w *releaseWatch) run(ctx context.Context) {
	wait := time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		r, err := update.Latest(c, update.Client(), update.LatestURL)
		cancel()
		if err != nil {
			wait = time.Hour // not logged: being offline is normal
			continue
		}
		w.mu.Lock()
		w.latest = ""
		if update.Newer(version, r.Version) {
			w.latest = r.Version
		}
		w.mu.Unlock()
		wait = 24 * time.Hour
	}
}

// available is the newer version found, or "".
func (w *releaseWatch) available() string {
	if w == nil {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.latest
}

var (
	ifaceOK = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)
	portOK  = regexp.MustCompile(`^[0-9]{1,5}$`)
)

// installArgs turns the flags of the installed service back into the install
// script's own, so an update keeps the settings the person chose.
func installArgs(unit string) []string {
	var args []string
	for _, line := range strings.Split(unit, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "ExecStart=")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		for i := 0; i < len(f); i++ {
			switch f[i] {
			case "-iface":
				if i+1 < len(f) && ifaceOK.MatchString(f[i+1]) {
					args = append(args, "-i", f[i+1])
				}
			case "-remote":
				if i+1 < len(f) && portOK.MatchString(f[i+1]) {
					args = append(args, "-r", f[i+1])
				}
			case "-names":
				args = append(args, "-n")
			case "-check-updates":
				args = append(args, "-u")
			}
		}
	}
	return args
}

// updateCommand is `wirewake update`: find the newest release and, if the
// person agrees, install it over this one.
func updateCommand(out io.Writer, in io.Reader, args []string) int {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	check := fs.Bool("check", false, "only say whether a newer release exists")
	yes := fs.Bool("y", false, "do not ask before installing")
	fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	fmt.Fprintln(out, "Asking GitHub for the newest release of", update.Repo, "...")
	r, err := update.Latest(ctx, update.Client(), update.LatestURL)
	if err != nil {
		fmt.Fprintln(out, "Could not check:", err)
		return 1
	}
	if !update.Newer(version, r.Version) {
		fmt.Fprintf(out, "Wirewake v%s is up to date (the newest release is v%s).\n", version, r.Version)
		return 0
	}
	fmt.Fprintf(out, "v%s is available; this is v%s. Release notes: %s\n", r.Version, version, r.Page)
	if *check {
		fmt.Fprintln(out, "To install it, run: wirewake update")
		return 0
	}
	key, err := update.PublicKey()
	if err != nil {
		fmt.Fprintln(out, "Cannot install:", err)
		fmt.Fprintln(out, "Download the release yourself from", r.Page)
		return 1
	}
	home, _ := os.UserHomeDir()
	unitPath := filepath.Join(home, ".config", "systemd", "user", "wirewake.service")
	unit, err := os.ReadFile(unitPath)
	if err != nil {
		fmt.Fprintln(out, "Wirewake is not installed as a service here, so there is nothing to update in place.")
		fmt.Fprintln(out, "Download the release from", r.Page, "and run scripts/install-service.sh.")
		return 1
	}
	if !*yes {
		fmt.Fprintf(out, "Download v%s, check its signature, and install it now? It keeps your settings and saved devices,\nasks for sudo once, and restarts the service. [y/N] ", r.Version)
		answer, _ := bufio.NewReader(in).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Fprintln(out, "Not installed.")
			return 0
		}
	}
	signed, err := r.Verify(ctx, update.Client(), key)
	if err != nil {
		fmt.Fprintln(out, "Not installed:", err)
		return 1
	}
	prebuilt := signed.HasBinary(runtime.GOOS, runtime.GOARCH)
	if !prebuilt {
		if _, err := exec.LookPath("go"); err != nil {
			fmt.Fprintf(out, "This release has no ready-built program for %s/%s, so it must be built, and Go was not found.\nInstall Go 1.22 or newer, then run this again.\n", runtime.GOOS, runtime.GOARCH)
			return 1
		}
	}
	data, err := signed.Zip(ctx)
	if err != nil {
		fmt.Fprintln(out, "Not installed:", err)
		return 1
	}
	dir, err := os.MkdirTemp("", "wirewake-update-")
	if err != nil {
		fmt.Fprintln(out, "Not installed:", err)
		return 1
	}
	defer os.RemoveAll(dir)
	folder, err := update.Extract(data, dir)
	if err != nil {
		fmt.Fprintln(out, "Not installed:", err)
		return 1
	}
	script := append([]string{filepath.Join(folder, "scripts", "install-service.sh")}, installArgs(string(unit))...)
	if prebuilt {
		bin, err := signed.FetchBinary(ctx, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			fmt.Fprintln(out, "Not installed:", err)
			return 1
		}
		path := filepath.Join(dir, "wirewake-new")
		if err := os.WriteFile(path, bin, 0o700); err != nil {
			fmt.Fprintln(out, "Not installed:", err)
			return 1
		}
		// Prove it is the right program for this computer before it replaces the old one.
		got, err := exec.Command(path, "-version").Output()
		if err != nil || strings.TrimSpace(string(got)) != "wirewake "+r.Version {
			fmt.Fprintln(out, "Not installed: the downloaded program did not run, or is not v"+r.Version+".")
			return 1
		}
		script = append(script, "-b", path)
		fmt.Fprintln(out, "Signature and checksums are good; installing the ready-built program (no Go needed).")
	} else {
		fmt.Fprintln(out, "Signature and checksum are good; building it here.")
	}
	cmd := exec.Command("sh", script...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, out, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(out, "The install did not finish:", err)
		return 1
	}
	return 0
}
