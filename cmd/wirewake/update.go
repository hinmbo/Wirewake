package main

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// updateWatch notices that the program on disk is no longer the one running,
// which is what installing an update looks like until the service restarts.
// It only reads the file; it never goes online to look for anything.
type updateWatch struct {
	path  string
	size  int64
	mtime time.Time
	every time.Duration

	mu      sync.Mutex
	next    time.Time
	asking  bool
	pending string // the installed version, "?" if it would not say; "" if none
}

// watchUpdates starts from the program as it is now. It returns nil if the
// program cannot find itself.
func watchUpdates() *updateWatch {
	path, err := os.Executable()
	if err != nil {
		return nil
	}
	path = strings.TrimSuffix(path, " (deleted)")
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	return &updateWatch{path: path, size: st.Size(), mtime: st.ModTime(), every: 30 * time.Second}
}

// check looks at the file now and then, which is cheap enough to call often.
func (u *updateWatch) check(now time.Time) {
	if u == nil {
		return
	}
	u.mu.Lock()
	if now.Before(u.next) || u.asking {
		u.mu.Unlock()
		return
	}
	u.next = now.Add(u.every)
	u.mu.Unlock()
	st, err := os.Stat(u.path)
	if err != nil || (st.Size() == u.size && st.ModTime().Equal(u.mtime)) {
		u.set("")
		return
	}
	u.mu.Lock()
	u.asking = true
	u.mu.Unlock()
	go func() { // running a program takes a moment
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		version := "?"
		if out, err := exec.CommandContext(ctx, u.path, "-version").Output(); err == nil {
			if f := strings.Fields(string(out)); len(f) == 2 && f[0] == "wirewake" {
				version = f[1]
			}
		}
		u.mu.Lock()
		u.asking = false
		u.mu.Unlock()
		u.set(version)
	}()
}

func (u *updateWatch) set(v string) {
	u.mu.Lock()
	u.pending = v
	u.mu.Unlock()
}

// installed is the version waiting on disk, or "" if the program is current.
func (u *updateWatch) installed() string {
	if u == nil {
		return ""
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.pending
}
