package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"wirewake/internal/engine"
)

// A line saying the first learning period finished. Without it the list is
// partial (the program quit early) and learning runs again.
const learnedMark = "# learned"

// A line giving the slots, of ten minutes, the program was listening in.
const listenedMark = "# listened "

// useKnownDevices loads the device list at path into cfg and keeps it updated.
// Each line is a MAC, then optionally a first-seen Unix time, a quoted network
// name, a quoted label of the user's own, a last-heard Unix time and the word
// "watch", separated by tabs.
func useKnownDevices(cfg *engine.Config, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := loadKnown(cfg, path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if cfg.Listened == nil {
		cfg.Listened = new(engine.Slots)
	}
	listened := cfg.Listened
	// Written now so that an unusable path fails at startup.
	if err := writeKnown(path, cfg.Known, cfg.Baseline, *listened); err != nil {
		return err
	}
	cfg.Save = func(list []engine.Known, learned bool) {
		if err := writeKnown(path, list, learned, *listened); err != nil {
			log.Printf("known devices: %v", err)
		}
	}
	return nil
}

func loadKnown(cfg *engine.Config, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for line := 1; s.Scan(); line++ {
		text := s.Text()
		if text == learnedMark {
			cfg.Baseline = true
		}
		if rest, ok := strings.CutPrefix(text, listenedMark); ok {
			l := engine.ParseSlots(strings.TrimSpace(rest))
			cfg.Listened = &l
		}
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		c := strings.Split(text, "\t")
		m, err := net.ParseMAC(c[0])
		if err != nil {
			// The file gets rewritten, so never accept one that is something else.
			return fmt.Errorf("%s line %d is not a device; refusing to overwrite the file", path, line)
		}
		k := engine.Known{MAC: m.String()}
		if len(c) > 1 {
			if t, err := strconv.ParseInt(c[1], 10, 64); err == nil && t > 0 {
				k.First = time.Unix(t, 0)
			}
		}
		if len(c) > 2 {
			k.Name, _ = strconv.Unquote(c[2])
		}
		if len(c) > 3 {
			k.Label, _ = strconv.Unquote(c[3])
		}
		if len(c) > 4 {
			if t, err := strconv.ParseInt(c[4], 10, 64); err == nil && t > 0 {
				k.Last = time.Unix(t, 0)
			}
		}
		k.Watch = len(c) > 5 && c[5] == "watch"
		if len(c) > 6 {
			k.Heard = engine.ParseSlots(c[6])
		}
		if len(c) > 7 {
			k.Usage = engine.ParseUsage(c[7])
		}
		cfg.Known = append(cfg.Known, k)
	}
	return s.Err()
}

// writeKnown replaces the file in one step, so a crash cannot truncate it.
func writeKnown(path string, list []engine.Known, learned bool, listened engine.Slots) error {
	var b strings.Builder
	for _, k := range list {
		unixOr0 := func(t time.Time) int64 {
			if t.IsZero() {
				return 0
			}
			return t.Unix()
		}
		// Names come from the network; quoting keeps them on one line.
		fmt.Fprintf(&b, "%s\t%d\t%s\t%s\t%d", k.MAC, unixOr0(k.First), strconv.Quote(k.Name), strconv.Quote(k.Label), unixOr0(k.Last))
		if k.Watch || len(k.Heard) > 0 || len(k.Usage) > 0 {
			b.WriteString("\t")
			if k.Watch {
				b.WriteString("watch")
			}
		}
		if len(k.Heard) > 0 || len(k.Usage) > 0 {
			b.WriteString("\t" + k.Heard.String())
		}
		if len(k.Usage) > 0 {
			b.WriteString("\t" + k.Usage.String())
		}
		b.WriteString("\n")
	}
	if learned {
		b.WriteString(learnedMark + "\n")
	}
	if len(listened) > 0 {
		b.WriteString(listenedMark + listened.String() + "\n")
	}
	return writeFile(path, b.String())
}

// writeFile replaces path in one step, readable by its owner only.
func writeFile(path, content string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".known-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // no-op once renamed
	_, err = f.WriteString(content)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// defaultKnownPath is where live captures keep their list.
func defaultKnownPath(configDir, iface string) string {
	return filepath.Join(configDir, "wirewake", "known-"+filepath.Base(iface)+".txt")
}
