package main

import (
	"fmt"
	"log"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	maxNote  = 200  // characters
	maxNotes = 1000 // devices with one
)

// notes are the user's own words about a device, kept by MAC across networks.
// They are looked at from the page's requests and set from its commands, so
// they have a lock of their own rather than belonging to the engine.
type notes struct {
	mu    sync.Mutex
	path  string // "" keeps them in memory only
	byMAC map[string]string
	rev   int // changes with every edit, so a page knows to ask again
}

func openNotes(path string) *notes {
	n := &notes{path: path, byMAC: map[string]string{}}
	if path == "" {
		return n
	}
	err := readPairs(path, func(mac, text string, _ []string) error {
		if m, err := net.ParseMAC(mac); err == nil && len(m) == 6 && text != "" && len(n.byMAC) < maxNotes {
			n.byMAC[m.String()] = cleanNote(text)
		}
		return nil
	})
	if err != nil {
		log.Printf("notes: %v", err)
	}
	return n
}

// cleanNote keeps one line of at most maxNote characters.
func cleanNote(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > maxNote {
		s = string([]rune(s)[:maxNote])
	}
	return s
}

// set replaces a device's note; empty removes it. It reports whether it took.
func (n *notes) set(mac, text string) bool {
	m, err := net.ParseMAC(mac)
	if err != nil || len(m) != 6 {
		return false
	}
	mac, text = m.String(), cleanNote(text)
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, had := n.byMAC[mac]; text == "" {
		if !had {
			return true
		}
		delete(n.byMAC, mac)
	} else if !had && len(n.byMAC) >= maxNotes {
		return false
	} else if n.byMAC[mac] == text {
		return true
	} else {
		n.byMAC[mac] = text
	}
	n.rev++
	n.save()
	return true
}

// get is one device's note, or "".
func (n *notes) get(mac string) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.byMAC[mac]
}

func (n *notes) all() map[string]string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return maps.Clone(n.byMAC)
}

func (n *notes) revision() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.rev
}

// save is called with the lock held.
func (n *notes) save() {
	if n.path == "" {
		return
	}
	var b strings.Builder
	macs := make([]string, 0, len(n.byMAC))
	for mac := range n.byMAC {
		macs = append(macs, mac)
	}
	slices.Sort(macs)
	for _, mac := range macs {
		fmt.Fprintf(&b, "%s\t%s\n", mac, strconv.Quote(n.byMAC[mac]))
	}
	err := os.MkdirAll(filepath.Dir(n.path), 0o700)
	if err == nil {
		err = writeFile(n.path, b.String())
	}
	if err != nil {
		log.Printf("notes: %v", err)
	}
}
