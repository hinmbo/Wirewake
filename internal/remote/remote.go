// Package remote lets a phone or another computer see the map, over HTTPS with
// a certificate made here, after being paired once from the computer itself.
//
// A device is paired with a link that works once and for five minutes; the
// device then holds a cookie. Everything but the pairing page needs that cookie.
package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"html"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	CookieName   = "ww_session"
	LinkLife     = 5 * time.Minute
	SessionLife  = 90 * 24 * time.Hour // since it was last used
	MaxDevices   = 10
	maxNameRunes = 30
	failLimit    = 5                // wrong tries from one address
	failWindow   = 10 * time.Minute // in this long, then it is shut out
	allFailLimit = 30               // wrong tries from anywhere
	touchEvery   = time.Hour        // how often "last seen" is written
)

type ctxKey struct{}

// IsRemote reports whether a request came in over the remote listener.
// MarkRemote notes that a request came in over the remote listener.
func MarkRemote(ctx context.Context) context.Context { return context.WithValue(ctx, ctxKey{}, true) }

func IsRemote(ctx context.Context) bool { v, _ := ctx.Value(ctxKey{}).(bool); return v }

// Device is one paired phone or computer.
type Device struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Added   time.Time `json:"added"`
	LastUse time.Time `json:"last"`
	hash    [32]byte
}

// Auth holds the paired devices and the pairing link.
type Auth struct {
	dir string // "" keeps everything in memory
	now func() time.Time

	mu       sync.Mutex
	devices  []*Device
	cancels  map[string]map[int]context.CancelFunc // open requests, by device
	next     int
	token    string // the pairing link's secret, "" if none
	tokenEnd time.Time
	fails    map[string][]time.Time
	allFails []time.Time
	touched  time.Time
}

// Open loads the paired devices from dir.
func Open(dir string, now func() time.Time) (*Auth, error) {
	a := &Auth{dir: dir, now: now, cancels: map[string]map[int]context.CancelFunc{}, fails: map[string][]time.Time{}}
	if dir == "" {
		return a, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "devices.txt"))
	if errors.Is(err, os.ErrNotExist) {
		return a, nil
	} else if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		c := strings.Split(line, "\t")
		if len(c) != 5 || len(a.devices) >= MaxDevices {
			continue
		}
		h, err := hex.DecodeString(c[1])
		add, e1 := strconv.ParseInt(c[3], 10, 64)
		last, e2 := strconv.ParseInt(c[4], 10, 64)
		name, e3 := strconv.Unquote(c[2])
		if err != nil || len(h) != 32 || e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		d := &Device{ID: c[0], Name: name, Added: time.Unix(add, 0), LastUse: time.Unix(last, 0)}
		copy(d.hash[:], h)
		a.devices = append(a.devices, d)
	}
	return a, nil
}

// save writes the list; the caller holds the lock.
func (a *Auth) save() error {
	if a.dir == "" {
		return nil
	}
	var b strings.Builder
	for _, d := range a.devices {
		fmt.Fprintf(&b, "%s\t%x\t%s\t%d\t%d\n", d.ID, d.hash, strconv.Quote(d.Name), d.Added.Unix(), d.LastUse.Unix())
	}
	path := filepath.Join(a.dir, "devices.txt")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the system has no randomness
	}
	return hex.EncodeToString(b)
}

// NewLink makes a pairing secret, replacing any earlier one, and returns it
// with when it stops working.
func (a *Auth) NewLink() (string, time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.token, a.tokenEnd = randomHex(16), a.now().Add(LinkLife)
	return a.token, a.tokenEnd
}

// linkOK says whether the secret is the live one. It does not use it up.
func (a *Auth) linkOK(t string) bool {
	if a.token == "" || a.now().After(a.tokenEnd) {
		a.token = ""
		return false
	}
	return subtle.ConstantTimeCompare([]byte(t), []byte(a.token)) == 1
}

// Devices lists those paired, oldest first.
func (a *Auth) Devices() []Device {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Device, len(a.devices))
	for i, d := range a.devices {
		out[i] = *d
	}
	return out
}

// Revoke unpairs a device and cuts its open streams.
func (a *Auth) Revoke(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.devices, func(d *Device) bool { return d.ID == id })
	if i < 0 {
		return false
	}
	a.devices = slices.Delete(a.devices, i, i+1)
	for _, cancel := range a.cancels[id] {
		cancel()
	}
	delete(a.cancels, id)
	a.save()
	return true
}

// RevokeAll unpairs everything.
func (a *Auth) RevokeAll() {
	for _, d := range a.Devices() {
		a.Revoke(d.ID)
	}
}

func cleanName(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, strings.ToValidUTF8(s, "")))
	if r := []rune(s); len(r) > maxNameRunes {
		s = strings.TrimSpace(string(r[:maxNameRunes]))
	}
	if s == "" {
		s = "Device"
	}
	return s
}

// pair uses the secret up and returns the cookie value of the new device.
func (a *Auth) pair(token, name string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.linkOK(token) || len(a.devices) >= MaxDevices {
		return "", false
	}
	a.token = ""
	id, secret := randomHex(6), randomHex(32)
	d := &Device{ID: id, Name: cleanName(name), Added: a.now(), LastUse: a.now()}
	raw, _ := hex.DecodeString(secret)
	d.hash = sha256.Sum256(raw)
	a.devices = append(a.devices, d)
	a.save()
	return id + "." + secret, true
}

// check finds the device a cookie belongs to.
func (a *Auth) check(cookie string) (*Device, bool) {
	id, secret, ok := strings.Cut(cookie, ".")
	raw, err := hex.DecodeString(secret)
	if !ok || err != nil || len(raw) != 32 {
		return nil, false
	}
	sum := sha256.Sum256(raw)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, d := range a.devices {
		if d.ID == id && subtle.ConstantTimeCompare(sum[:], d.hash[:]) == 1 {
			now := a.now()
			if now.Sub(d.LastUse) > SessionLife {
				return nil, false
			}
			if now.Sub(d.LastUse) > touchEvery {
				d.LastUse = now
				a.save()
			}
			return d, true
		}
	}
	return nil, false
}

func (a *Auth) watch(id string, cancel context.CancelFunc) func() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancels[id] == nil {
		a.cancels[id] = map[int]context.CancelFunc{}
	}
	a.next++
	n := a.next
	a.cancels[id][n] = cancel
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		cancel()
		delete(a.cancels[id], n)
	}
}

// blocked says whether this address (or everyone) has failed too often.
func (a *Auth) blocked(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cut := a.now().Add(-failWindow)
	trim := func(l []time.Time) []time.Time {
		return slices.DeleteFunc(l, func(t time.Time) bool { return t.Before(cut) })
	}
	a.fails[ip], a.allFails = trim(a.fails[ip]), trim(a.allFails)
	if len(a.fails[ip]) == 0 {
		delete(a.fails, ip)
	}
	return len(a.fails[ip]) >= failLimit || len(a.allFails) >= allFailLimit
}

func (a *Auth) failed(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.fails) < 1000 || a.fails[ip] != nil {
		a.fails[ip] = append(a.fails[ip], a.now())
	}
	a.allFails = append(a.allFails, a.now())
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// Wrap guards next: only the pairing page is open to a device without a cookie.
func (a *Auth) Wrap(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /pair", a.pairPage)
	mux.HandleFunc("POST /pair", a.pairSubmit)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "same-origin") // not "no-referrer": that makes a browser send Origin: null
		w.Header().Set("X-Frame-Options", "DENY")
		if r.URL.Path == "/pair" {
			mux.ServeHTTP(w, r)
			return
		}
		c, err := r.Cookie(CookieName)
		var d *Device
		ok := false
		if err == nil {
			d, ok = a.check(c.Value)
		}
		if !ok {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "This device is not paired with Wirewake.\nOn the computer running it, open Alerts, then Remote access, and make a pairing link.", http.StatusUnauthorized)
			return
		}
		ctx, cancel := context.WithCancel(MarkRemote(r.Context()))
		defer a.watch(d.ID, cancel)()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

const pageHead = `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Pair with Wirewake</title>
<style>body{font:16px system-ui,sans-serif;background:#0b1020;color:#e6ebf5;margin:0;display:grid;place-items:center;min-height:100vh}main{max-width:26rem;padding:1.5rem}input,button{font:inherit;padding:.6rem;border-radius:6px;border:1px solid #556;width:100%;box-sizing:border-box;margin:.4rem 0}button{background:#3b82f6;color:#fff;border:0}p{color:#aab}</style><main>`

func (a *Auth) pairPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	ip := clientIP(r)
	if a.blocked(ip) {
		http.Error(w, "Too many wrong tries. Wait ten minutes.", http.StatusTooManyRequests)
		return
	}
	t := r.URL.Query().Get("t")
	a.mu.Lock()
	ok := a.linkOK(t)
	a.mu.Unlock()
	if !ok {
		a.failed(ip)
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, pageHead+`<h1>This link has expired</h1><p>Make a new pairing link in Wirewake, on the computer, under Remote access.</p>`)
		return
	}
	fmt.Fprint(w, pageHead+`<h1>Pair this device</h1><p>It will be able to see your network map and change names, notes and tags. Only continue if you made this link yourself.</p>
<form method="post" action="/pair"><input type="hidden" name="t" value="`+html.EscapeString(t)+`"><label>Name for this device<input name="name" value="Phone" maxlength="30" autocomplete="off"></label><button>Pair</button></form>`)
}

func (a *Auth) pairSubmit(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if o := r.Header.Get("Origin"); o != "" {
		if u, err := url.Parse(o); err != nil || u.Host != r.Host {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
	}
	ip := clientIP(r)
	if a.blocked(ip) {
		http.Error(w, "Too many wrong tries. Wait ten minutes.", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.ParseForm() != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	cookie, ok := a.pair(r.PostForm.Get("t"), r.PostForm.Get("name"))
	if !ok {
		a.failed(ip)
		http.Error(w, "This link has expired or was already used.", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: cookie, Path: "/", MaxAge: int(SessionLife / time.Second),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// Certificate loads the certificate in dir, or makes one for this computer's
// addresses. It is made again when an address it should cover is missing, which
// changes its fingerprint.
func Certificate(dir string, hosts []string, now time.Time) (tls.Certificate, string, error) {
	crt, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if c, err := tls.LoadX509KeyPair(crt, key); err == nil {
		if leaf, err := x509.ParseCertificate(c.Certificate[0]); err == nil && now.Before(leaf.NotAfter.Add(-24*time.Hour)) && covers(leaf, hosts) {
			return c, Fingerprint(c.Certificate[0]), nil
		}
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 100))
	tmpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "Wirewake"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(397 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	kb, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return tls.Certificate{}, "", err
	}
	if err := os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return tls.Certificate{}, "", err
	}
	if err := os.WriteFile(crt, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return tls.Certificate{}, "", err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}, Fingerprint(der), nil
}

func covers(c *x509.Certificate, hosts []string) bool {
	for _, h := range hosts {
		if c.VerifyHostname(h) != nil {
			return false
		}
	}
	return true
}

// Fingerprint is the certificate's SHA-256, as a browser shows it.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// Addresses are this computer's own non-loopback addresses and name, for the
// certificate and the pairing link, with the most useful first.
func Addresses() (ips []string, name string) {
	name, _ = os.Hostname()
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.IsGlobalUnicast() && !n.IP.IsLinkLocalUnicast() {
			ips = append(ips, n.IP.String())
		}
	}
	slices.SortStableFunc(ips, func(a, b string) int { // IPv4 first
		return strings.Count(a, ":") - strings.Count(b, ":")
	})
	return ips, name
}

// Serve runs the HTTPS listener until ctx ends.
func Serve(ctx context.Context, ln net.Listener, cert tls.Certificate, h http.Handler) error {
	hs := &http.Server{
		Handler: h, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 2 * time.Minute,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
	}
	go func() { <-ctx.Done(); hs.Close() }()
	err := hs.ServeTLS(ln, "", "")
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Manage serves what the page on the computer itself uses to pair devices:
// /remote/pair makes a link, /remote/devices lists them, /remote/revoke removes
// one. linkBase is the address a phone should open, such as "https://192.168.1.5:8443".
func (a *Auth) Manage(linkBase func() string) http.Handler {
	mux := http.NewServeMux()
	send := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("POST /remote/pair", func(w http.ResponseWriter, _ *http.Request) {
		t, end := a.NewLink()
		send(w, map[string]any{"url": linkBase() + "/pair?t=" + t, "expires": end.Unix()})
	})
	mux.HandleFunc("GET /remote/devices", func(w http.ResponseWriter, _ *http.Request) {
		send(w, a.Devices())
	})
	mux.HandleFunc("POST /remote/revoke", func(w http.ResponseWriter, r *http.Request) {
		if !a.Revoke(r.URL.Query().Get("id")) {
			http.NotFound(w, r)
			return
		}
		send(w, a.Devices())
	})
	return mux
}
