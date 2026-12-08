package main

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"wirewake/internal/engine"
	"wirewake/internal/stream"
)

// networkStore keeps one device list per network, plus the user's names for
// networks and for devices. It belongs to the engine goroutine.
//
//	networks.txt            router MAC, quoted name, last connected, on or off
//	names.txt               device MAC, quoted name (shared by all networks)
//	net-<router MAC>.txt    that network's device list
type networkStore struct {
	dir     string
	legacy  string // the single list kept before, adopted by the first network
	routers []string
	called  map[string]string // network names, by router MAC
	last    map[string]int64  // when each was last connected to
	off     map[string]bool   // networks whose devices are not to be recorded
	count   map[string]int    // devices in each list; -1 if unreadable
	devices map[string]string // device names, by MAC
	current string
}

func openNetworks(dir, legacy string) (*networkStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &networkStore{dir: dir, legacy: legacy, called: map[string]string{}, last: map[string]int64{},
		off: map[string]bool{}, count: map[string]int{}, devices: map[string]string{}}
	err := readPairs(filepath.Join(dir, "networks.txt"), func(mac, name string, more []string) error {
		if !slices.Contains(s.routers, mac) {
			s.routers = append(s.routers, mac)
		}
		s.called[mac] = name
		// Both were added later, so a file may lack them.
		if len(more) > 0 {
			at, err := strconv.ParseInt(more[0], 10, 64)
			if err != nil {
				return err
			}
			s.last[mac] = at
		}
		if len(more) > 1 {
			if more[1] != "on" && more[1] != "off" {
				return errors.New("neither on nor off")
			}
			s.off[mac] = more[1] == "off"
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = readPairs(filepath.Join(dir, "names.txt"), func(mac, name string, _ []string) error {
		if name != "" {
			s.devices[mac] = name
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, r := range s.routers {
		list, err := s.list(r)
		if s.count[r] = len(list); err != nil {
			s.count[r] = -1
		}
	}
	// Written now so that an unusable directory fails at startup.
	return s, s.writeNetworks()
}

func (s *networkStore) listPath(router string) string {
	return filepath.Join(s.dir, "net-"+strings.ReplaceAll(router, ":", "")+".txt")
}

// list reads a network's saved devices; one with none yet is empty.
func (s *networkStore) list(router string) ([]engine.Known, error) {
	var cfg engine.Config
	if err := loadKnown(&cfg, s.listPath(router)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return cfg.Known, nil
}

// join loads the list for the network behind router. unfamiliar reports a
// network not seen before, other than the very first.
func (s *networkStore) join(router string) (n engine.Network, unfamiliar bool, err error) {
	path := s.listPath(router)
	isNew := !slices.Contains(s.routers, router)
	adopted := false
	if isNew && len(s.routers) == 0 && s.legacy != "" {
		var old engine.Config
		switch err := loadKnown(&old, s.legacy); {
		case err == nil:
			if err := writeKnown(path, old.Known, old.Baseline, nil); err != nil {
				return n, false, err
			}
			for _, k := range old.Known {
				if k.Label != "" && s.devices[k.MAC] == "" {
					s.devices[k.MAC] = k.Label
				}
			}
			if err := s.writeDevices(); err != nil {
				return n, false, err
			}
			adopted = true
		case !errors.Is(err, fs.ErrNotExist):
			return n, false, err
		}
	}
	var cfg engine.Config
	if err := loadKnown(&cfg, path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return n, false, err
	}
	if isNew {
		s.routers = append(s.routers, router)
	}
	if cfg.Listened == nil {
		cfg.Listened = new(engine.Slots)
	}
	listened := cfg.Listened
	s.last[router], s.count[router] = time.Now().Unix(), len(cfg.Known)
	if err := s.writeNetworks(); err != nil {
		return n, false, err
	}
	if adopted {
		// Set aside, so that it is never adopted a second time.
		if err := os.Rename(s.legacy, s.legacy+".old"); err != nil {
			log.Printf("known devices: %v", err)
		}
	}
	s.current = router
	return engine.Network{
		Known: cfg.Known, Baseline: cfg.Baseline, Labels: maps.Clone(s.devices), Listened: listened,
		Save: func(list []engine.Known, learned bool) {
			if err := writeKnown(path, list, learned, *listened); err != nil {
				log.Printf("known devices: %v", err)
				return
			}
			s.count[router] = len(list)
		},
	}, isNew && len(s.routers) > 1, nil
}

// renamed records the user's name for a device; empty removes it.
func (s *networkStore) renamed(mac, label string) {
	if label == "" {
		delete(s.devices, mac)
	} else {
		s.devices[mac] = label
	}
	if err := s.writeDevices(); err != nil {
		log.Printf("device names: %v", err)
	}
}

// elsewhere reports whether another network's list has the device.
func (s *networkStore) elsewhere(mac string) bool { return s.listed(mac, s.current) }

func (s *networkStore) listed(mac, except string) bool {
	for _, r := range s.routers {
		if r == except {
			continue
		}
		list, err := s.list(r)
		if err != nil {
			return true // unreadable: keep the name rather than guess
		}
		if slices.ContainsFunc(list, func(k engine.Known) bool { return k.MAC == mac }) {
			return true
		}
	}
	return false
}

func (s *networkStore) has(router string) bool     { return slices.Contains(s.routers, router) }
func (s *networkStore) records(router string) bool { return !s.off[router] }

func (s *networkStore) setRecording(router string, on bool) {
	if !s.has(router) {
		return
	}
	s.off[router] = !on
	if err := s.writeNetworks(); err != nil {
		log.Printf("networks: %v", err)
	}
}

// forget deletes a network's devices, and the names of those no other network
// has. The network itself goes too, unless it is the one in use.
func (s *networkStore) forget(router string) error {
	if !s.has(router) {
		return nil
	}
	list, err := s.list(router)
	if err != nil {
		return err // not a file of ours to delete
	}
	if err := os.Remove(s.listPath(router)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	s.count[router] = 0
	if router != s.current {
		s.routers = slices.DeleteFunc(s.routers, func(r string) bool { return r == router })
		delete(s.called, router)
		delete(s.last, router)
		delete(s.off, router)
		delete(s.count, router)
	}
	for _, k := range list {
		if !s.listed(k.MAC, router) {
			delete(s.devices, k.MAC)
		}
	}
	return errors.Join(s.writeDevices(), s.writeNetworks())
}

// summary lists the networks for the page: the one in use, then by how recently
// each was connected to.
func (s *networkStore) summary() []stream.Network {
	out := make([]stream.Network, 0, len(s.routers))
	for _, r := range s.routers {
		out = append(out, stream.Network{Router: r, Name: s.called[r], Devices: s.count[r], Last: s.last[r],
			Off: s.off[r], Current: r == s.current})
	}
	slices.SortStableFunc(out, func(a, b stream.Network) int {
		switch {
		case a.Current != b.Current && a.Current:
			return -1
		case a.Current != b.Current:
			return 1
		}
		return cmp.Compare(b.Last, a.Last)
	})
	return out
}

// name records what the user calls a network; empty removes the name.
func (s *networkStore) name(router, name string) {
	if !s.has(router) {
		return
	}
	s.called[router] = engine.CleanLabel(name)
	if err := s.writeNetworks(); err != nil {
		log.Printf("network names: %v", err)
	}
}

func (s *networkStore) writeNetworks() error {
	var b strings.Builder
	for _, r := range s.routers {
		record := "on"
		if s.off[r] {
			record = "off"
		}
		fmt.Fprintf(&b, "%s\t%s\t%d\t%s\n", r, strconv.Quote(s.called[r]), s.last[r], record)
	}
	return writeFile(filepath.Join(s.dir, "networks.txt"), b.String())
}

func (s *networkStore) writeDevices() error {
	var b strings.Builder
	macs := make([]string, 0, len(s.devices))
	for mac := range s.devices {
		macs = append(macs, mac)
	}
	slices.Sort(macs)
	for _, mac := range macs {
		fmt.Fprintf(&b, "%s\t%s\n", mac, strconv.Quote(s.devices[mac]))
	}
	return writeFile(filepath.Join(s.dir, "names.txt"), b.String())
}

// readPairs reads "MAC<tab>quoted text", each line optionally followed by more
// tab-separated fields. A missing file has none.
func readPairs(path string, add func(mac, text string, more []string) error) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for line := 1; s.Scan(); line++ {
		if s.Text() == "" || strings.HasPrefix(s.Text(), "#") {
			continue
		}
		fields := strings.Split(s.Text(), "\t")
		bad := fmt.Errorf("%s line %d is not understood; refusing to overwrite the file", path, line)
		if len(fields) < 2 {
			return bad
		}
		m, err := net.ParseMAC(fields[0])
		text, err2 := strconv.Unquote(fields[1])
		if err != nil || err2 != nil || len(m) != 6 || add(m.String(), text, fields[2:]) != nil {
			return bad
		}
	}
	return s.Err()
}
