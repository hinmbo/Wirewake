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
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	maxTags    = 8    // on one device
	maxTagLen  = 24   // characters
	maxTagged  = 1000 // devices with tags
	maxSilent  = 50   // tags that silence notifications
	tagsFile   = "tags.txt"
	silentFile = "silent-tags.txt"
)

// tags are the user's labels on devices ("kids", "work"), kept by MAC like
// notes, and the tags whose devices should not send desktop notifications.
// They are read by the page's requests and set by its commands, so they have a
// lock of their own.
type tags struct {
	mu     sync.Mutex
	dir    string // "" keeps them in memory only
	byMAC  map[string][]string
	silent []string
	rev    int // changes with every edit, so a page knows to ask again
}

func openTags(dir string) *tags {
	t := &tags{dir: dir, byMAC: map[string][]string{}}
	if dir == "" {
		return t
	}
	err := readPairs(filepath.Join(dir, tagsFile), func(mac, text string, _ []string) error {
		if list := cleanTags(splitTags(text)); len(list) > 0 && len(t.byMAC) < maxTagged {
			t.byMAC[mac] = list
		}
		return nil
	})
	if err == nil {
		t.silent, err = readLines(filepath.Join(dir, silentFile))
		t.silent = cleanTags(t.silent)
	}
	if err != nil {
		log.Printf("tags: %v", err)
	}
	return t
}

// cleanTag makes one short word or phrase: no commas, which separate tags, and
// no control characters.
func cleanTag(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ',' || r == ';' || r == ' ' || r == ' ' {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > maxTagLen {
		s = string([]rune(s)[:maxTagLen])
	}
	return strings.TrimSpace(s)
}

// cleanTags cleans each, drops empty ones and repeats (ignoring case) and keeps
// the first maxTags.
func cleanTags(list []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range list {
		s = cleanTag(s)
		if key := strings.ToLower(s); s != "" && !seen[key] && len(out) < maxTags {
			seen[key] = true
			out = append(out, s)
		}
	}
	return out
}

// splitTags reads a list typed or exported as "a, b; c".
func splitTags(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ';' })
}

// set replaces a device's tags; none removes them. It reports whether it took.
func (t *tags) set(mac string, list []string) bool {
	m, err := net.ParseMAC(mac)
	if err != nil || len(m) != 6 {
		return false
	}
	mac, list = m.String(), cleanTags(list)
	t.mu.Lock()
	defer t.mu.Unlock()
	had := t.byMAC[mac]
	switch {
	case slices.Equal(had, list):
		return true
	case len(list) == 0:
		delete(t.byMAC, mac)
	case had == nil && len(t.byMAC) >= maxTagged:
		return false
	default:
		t.byMAC[mac] = list
	}
	t.rev++
	var b strings.Builder
	macs := make([]string, 0, len(t.byMAC))
	for k := range t.byMAC {
		macs = append(macs, k)
	}
	slices.Sort(macs)
	for _, k := range macs {
		fmt.Fprintf(&b, "%s\t%s\n", k, strconv.Quote(strings.Join(t.byMAC[k], ",")))
	}
	t.write(tagsFile, b.String())
	return true
}

// setSilent chooses the tags whose devices send no desktop notifications.
func (t *tags) setSilent(list []string) {
	list = cleanTags(list)
	if len(list) > maxSilent {
		list = list[:maxSilent]
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if slices.Equal(t.silent, list) {
		return
	}
	t.silent = list
	t.rev++
	var b strings.Builder
	for _, s := range list {
		b.WriteString(strconv.Quote(s) + "\n")
	}
	t.write(silentFile, b.String())
}

// write is called with the lock held.
func (t *tags) write(name, content string) {
	if t.dir == "" {
		return
	}
	err := os.MkdirAll(t.dir, 0o700)
	if err == nil {
		err = writeFile(filepath.Join(t.dir, name), content)
	}
	if err != nil {
		log.Printf("tags: %v", err)
	}
}

func (t *tags) all() map[string][]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string][]string, len(t.byMAC))
	for k, v := range t.byMAC {
		out[k] = slices.Clone(v)
	}
	return out
}

// of is one device's tags.
func (t *tags) of(mac string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.byMAC[mac])
}

func (t *tags) silentTags() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.silent)
}

func (t *tags) revision() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.rev
}

// isSilent reports a device carrying any of the silenced tags.
func (t *tags) isSilent(mac string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, mine := range t.byMAC[mac] {
		for _, s := range t.silent {
			if strings.EqualFold(mine, s) {
				return true
			}
		}
	}
	return false
}

// readLines reads lines of quoted text; a missing file has none.
func readLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	s := bufio.NewScanner(f)
	for line := 1; s.Scan(); line++ {
		if s.Text() == "" {
			continue
		}
		text, err := strconv.Unquote(s.Text())
		if err != nil {
			return nil, fmt.Errorf("%s line %d is not understood", path, line)
		}
		out = append(out, text)
	}
	return out, s.Err()
}
