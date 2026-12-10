// Package stream serves the web UI and pushes snapshots to browsers. The data
// reveals who talks to whom, so the server is strict about who may connect.
package stream

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"wirewake/internal/history"
	"wirewake/internal/model"
	"wirewake/internal/remote"
)

// Source describes where packets come from and its playback state.
type Source struct {
	Mode     string  `json:"mode"` // live, replay or synthetic
	Name     string  `json:"name"`
	Paused   bool    `json:"paused"`
	Ended    bool    `json:"ended"`
	Speed    float64 `json:"speed"`
	Notifies bool    `json:"notifies"` // the program sends desktop notices itself
	Version  string  `json:"version,omitempty"`
	// When the user's pause on notifications ends, in Unix seconds; 0 if none.
	MutedUntil int64 `json:"muted_until,omitempty"`
	// The daily quiet hours, and whether they apply at this moment.
	QuietHours *QuietHours `json:"quiet_hours,omitempty"`
	// This computer's programs are being matched to its traffic (see Programs in
	// the snapshot).
	Programs bool `json:"programs,omitempty"`
	// Remote access: where it listens and its certificate's fingerprint, when on.
	Remote *RemoteInfo `json:"remote,omitempty"`
	// Which of the extra alert rules are switched on.
	Rules *Rules `json:"rules,omitempty"`
	// The version waiting on disk when it is not the one running: an update that
	// is installed but not yet restarted.
	Pending string `json:"update_pending,omitempty"`
	// A newer release than this one exists on GitHub (only if checking is on).
	Available string `json:"update_available,omitempty"`
	// Changes whenever a device note does; the notes are fetched from /notes.
	NotesRev int `json:"notes_rev,omitempty"`
	// The record of alerts is kept, and changes whenever AlertRev does.
	AlertRev  int  `json:"alert_rev,omitempty"`
	AlertKept bool `json:"alert_kept,omitempty"`
	// Changes whenever a tag does; the tags are fetched from /tags. SilentTags
	// are those whose devices send no desktop notifications.
	TagsRev    int      `json:"tags_rev,omitempty"`
	SilentTags []string `json:"silent_tags,omitempty"`

	// Set when a device list is kept per network.
	Router       string `json:"router,omitempty"`       // its router's MAC, which identifies it
	Network      string `json:"network,omitempty"`      // the user's name for it
	Unrecognised bool   `json:"unrecognised,omitempty"` // no devices are being recorded

	NotRecording bool      `json:"not_recording,omitempty"` // the user's choice for this network
	Networks     []Network `json:"networks,omitempty"`      // every saved network
}

// Network is one saved network, as listed for the user.
type Network struct {
	Router  string `json:"router"`
	Name    string `json:"name,omitempty"`
	Devices int    `json:"devices"`        // -1 if its list cannot be read
	Last    int64  `json:"last,omitempty"` // when last connected to, in seconds
	Off     bool   `json:"off,omitempty"`  // its devices are not recorded
	Current bool   `json:"current,omitempty"`
}

// AlertEntry is one line of the record of alerts.
type AlertEntry struct {
	Time    int64  `json:"time"` // Unix seconds
	Kind    string `json:"kind"` // new, back, watched, newbusy, usage, night or program
	MAC     string `json:"mac,omitempty"`
	Title   string `json:"title"`
	Body    string `json:"body,omitempty"`
	Network string `json:"network,omitempty"`
}

// ProgramWeek is one program's traffic over the past seven days.
type ProgramWeek struct {
	Name  string `json:"name"`
	Bytes uint64 `json:"bytes"`
	Last  int64  `json:"last"`
}

// Presence is one device's past week, in slots of SlotSeconds from the epoch.
type Presence struct {
	SlotSeconds int64      `json:"slot"`
	Now         int64      `json:"now"`
	Heard       [][2]int64 `json:"heard"`
	Listened    [][2]int64 `json:"listened"`
	Usage       [][2]int64 `json:"usage"` // [hour, bytes] pairs; hours are Unix hours
}

// RemoteInfo says that remote access is on, and how to check its certificate.
type RemoteInfo struct {
	Addr        string `json:"addr"`
	Fingerprint string `json:"fingerprint"`
	Paired      int    `json:"paired"`
}

// Rules says which of the extra alerts are on.
type Rules struct {
	NewBusy bool `json:"newbusy"`
	Usage   bool `json:"usage"`
	Night   bool `json:"night"`
	Program bool `json:"program"`
}

// QuietHours are times of day, "HH:MM", between which notifications are held.
type QuietHours struct {
	On   bool   `json:"on"`
	From string `json:"from"`
	To   string `json:"to"`
	Now  bool   `json:"now"` // inside them at this moment
}

// Message is what clients receive each tick.
type Message struct {
	model.Snapshot
	Source  Source `json:"source"`
	History *Span  `json:"history,omitempty"` // what /history can show
}

// Span is a range of capture time.
type Span struct {
	From float64 `json:"from"`
	To   float64 `json:"to"`
}

// Command is a control request from a client.
type Command struct {
	Cmd   string  `json:"cmd"` // pause, resume, speed, restart, forget, merge, clearalerts, name, note, tags, silence, watch, mute, quiet, network, record or drop
	Value float64 `json:"value"`
	MAC   string  `json:"mac"` // a device's, or a router's for the network commands
	Name  string  `json:"name"`
}

const maxClients = 16

// Server fans snapshots out to WebSocket clients.
type Server struct {
	// History, if set before use, keeps past snapshots for /history.
	History *history.Store
	// AlertLog, if set, answers /alerts with the record of alerts, newest first.
	AlertLog func() []AlertEntry

	// ProgramWeek, if set, answers /programs with the busiest programs of the past week.
	ProgramWeek func() []ProgramWeek

	// Presence, if set, answers /presence for a device by its MAC.
	Presence func(mac string) (Presence, bool)
	// Version, if set, is what /version says, so that `doctor` can ask a running service.
	Version string
	// Tags, if set, answers /tags with the user's tags on devices, by MAC.
	Tags func() map[string][]string
	// Notes, if set, answers /notes with the user's notes on devices, by MAC.
	Notes func() map[string]string
	// Manage, if set, serves /remote/* to this computer only: never to a
	// remote client, nor to anyone not connecting from and to a loopback address.
	Manage http.Handler

	ui       fs.FS
	control  func(Command)
	loopback bool

	mu      sync.Mutex
	clients map[chan []byte]struct{}
	last    []byte
}

// New builds a server. With loopbackOnly set, requests whose Host header is not
// a loopback name are refused, which blocks DNS-rebinding attacks.
func New(ui fs.FS, loopbackOnly bool, control func(Command)) *Server {
	return &Server{ui: ui, control: control, loopback: loopbackOnly, clients: map[chan []byte]struct{}{}}
}

// Publish sends m to every client. A slow client skips frames rather than
// stalling the engine; every message is a full snapshot, so nothing corrupts.
func (s *Server) Publish(m Message) error {
	if h := s.History; h != nil {
		if h.Wants(m.Epoch, m.Time) {
			past, err := json.Marshal(m)
			if err != nil {
				return err
			}
			h.Add(m.Epoch, m.Time, past)
		}
		if from, to := h.Range(); to > 0 {
			m.History = &Span{from, to}
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = b
	for ch := range s.clients {
		select {
		case ch <- b:
		default:
		}
	}
	return nil
}

func loopbackHost(hostport string) bool {
	h, _, err := net.SplitHostPort(hostport)
	if err != nil {
		h = hostport
	}
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// sameOrigin stops other web pages from reading the stream through the browser.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" { // non-browser clients
		return true
	}
	u, err := url.Parse(o)
	return err == nil && u.Host == r.Host
}

// Handler returns the HTTP routes.
func (s *Server) Handler() http.Handler { return s.handler(s.loopback) }

// RemoteHandler returns the same routes for the guarded remote listener, which
// answers to any host name; whoever wraps it must check who is asking.
func (s *Server) RemoteHandler() http.Handler { return s.handler(false) }

func (s *Server) handler(loopbackOnly bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.ws)
	mux.HandleFunc("GET /history", s.past)
	mux.HandleFunc("GET /presence", s.presence)
	mux.HandleFunc("GET /notes", s.notes)
	mux.HandleFunc("GET /alerts", s.alerts)
	mux.HandleFunc("GET /programs", s.programWeek)
	mux.HandleFunc("GET /tags", s.tags)
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintln(w, s.Version)
	})
	mux.Handle("/", http.FileServerFS(s.ui))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if loopbackOnly && !loopbackHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/remote/") {
			if s.Manage == nil || remote.IsRemote(r.Context()) || !sameOrigin(r) || !loopbackHost(r.Host) || !loopbackHost(r.RemoteAddr) {
				http.NotFound(w, r)
				return
			}
			s.Manage.ServeHTTP(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:")
		mux.ServeHTTP(w, r)
	})
}

// past serves the snapshot in force at ?t=. It is already gzipped.
func (s *Server) past(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	t, err := strconv.ParseFloat(r.URL.Query().Get("t"), 64)
	if err != nil || math.IsNaN(t) {
		http.Error(w, "t must be a time", http.StatusBadRequest)
		return
	}
	var gz []byte
	ok := false
	if s.History != nil {
		gz, ok = s.History.At(t)
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Set("Cache-Control", "no-store") // traffic metadata
	w.Write(gz)
}

// presence serves a device's history, which the program keeps in its list.
func (s *Server) presence(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	hw, err := net.ParseMAC(r.URL.Query().Get("mac"))
	if err != nil || len(hw) != 6 || s.Presence == nil {
		http.NotFound(w, r)
		return
	}
	p, ok := s.Presence(hw.String())
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(p)
}

// programWeek serves what the programs on this computer moved in the past week.
func (s *Server) programWeek(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) || s.ProgramWeek == nil {
		http.Error(w, "not available", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(s.ProgramWeek())
}

// alerts serves the record of alerts.
func (s *Server) alerts(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) || s.AlertLog == nil {
		http.Error(w, "not available", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(s.AlertLog())
}

// notes serves what the user wrote about their devices.
func (s *Server) notes(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	all := map[string]string{}
	if s.Notes != nil {
		all = s.Notes()
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(all)
}

// tags serves the user's labels on their devices.
func (s *Server) tags(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	all := map[string][]string{}
	if s.Tags != nil {
		all = s.Tags()
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(all)
}

func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	s.mu.Lock()
	full := len(s.clients) >= maxClients
	s.mu.Unlock()
	if full {
		http.Error(w, "too many clients", http.StatusServiceUnavailable)
		return
	}
	c, err := upgrade(w, r)
	if err != nil {
		return
	}
	ch := make(chan []byte, 2)
	s.mu.Lock()
	if s.last != nil {
		ch <- s.last
	}
	s.clients[ch] = struct{}{}
	s.mu.Unlock()

	done := make(chan struct{})
	go func() { // reader: control commands
		defer close(done)
		for {
			p, err := c.read()
			if err != nil {
				return
			}
			var cmd Command
			if json.Unmarshal(p, &cmd) == nil && s.control != nil {
				s.control(cmd)
			}
		}
	}()
	defer func() {
		s.mu.Lock()
		delete(s.clients, ch)
		s.mu.Unlock()
		c.c.Close()
	}()
	for {
		select {
		case <-done:
			return
		case <-r.Context().Done(): // the device was unpaired
			return
		case b := <-ch:
			if c.write(opText, b) != nil {
				return
			}
		}
	}
}
