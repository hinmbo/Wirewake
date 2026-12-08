package remote

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func setup(t *testing.T) (*Auth, *clock, http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	c := &clock{time.Unix(1_700_000_000, 0)}
	a, err := Open(dir, c.now)
	if err != nil {
		t.Fatal(err)
	}
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !IsRemote(r.Context()) {
			t.Error("a guarded request is not marked remote")
		}
		io.WriteString(w, "secret map")
	})
	return a, c, a.Wrap(inner), dir
}

func do(h http.Handler, method, target, body, cookie string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.RemoteAddr = "192.168.1.50:5000"
	if body != "" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: CookieName, Value: cookie})
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func pairing(t *testing.T, a *Auth, h http.Handler) string {
	t.Helper()
	tok, _ := a.NewLink()
	w := do(h, "POST", "/pair", url.Values{"t": {tok}, "name": {"My phone"}}.Encode(), "")
	if w.Code != http.StatusSeeOther {
		t.Fatalf("pairing: %d %s", w.Code, w.Body)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == CookieName {
			if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode {
				t.Fatalf("cookie is not locked down: %+v", c)
			}
			return c.Value
		}
	}
	t.Fatal("no cookie")
	return ""
}

func TestUnpairedIsRefused(t *testing.T) {
	_, _, h, _ := setup(t)
	for _, p := range []string{"/", "/ws", "/history?t=1", "/notes", "/remote/devices"} {
		if w := do(h, "GET", p, "", ""); w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "secret") {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	if w := do(h, "GET", "/", "", "abc.def"); w.Code != http.StatusUnauthorized {
		t.Error("a made-up cookie got in")
	}
}

func TestPairOnceThenCookieWorks(t *testing.T) {
	a, _, h, _ := setup(t)
	cookie := pairing(t, a, h)
	if w := do(h, "GET", "/", "", cookie); w.Code != 200 || w.Body.String() != "secret map" {
		t.Fatalf("paired device refused: %d", w.Code)
	}
	if d := a.Devices(); len(d) != 1 || d[0].Name != "My phone" {
		t.Fatalf("devices: %+v", d)
	}
	// The link was used up.
	tok, _ := a.NewLink()
	form := url.Values{"t": {tok}}.Encode()
	if w := do(h, "POST", "/pair", form, ""); w.Code != http.StatusSeeOther {
		t.Fatal("second device could not pair")
	}
	if w := do(h, "POST", "/pair", form, ""); w.Code != http.StatusForbidden {
		t.Fatalf("a used link worked again: %d", w.Code)
	}
}

func TestLinkExpires(t *testing.T) {
	a, c, h, _ := setup(t)
	tok, _ := a.NewLink()
	c.t = c.t.Add(LinkLife + time.Second)
	if w := do(h, "POST", "/pair", url.Values{"t": {tok}}.Encode(), ""); w.Code != http.StatusForbidden {
		t.Fatalf("expired link worked: %d", w.Code)
	}
	if w := do(h, "GET", "/pair?t="+tok, "", ""); w.Code != http.StatusForbidden {
		t.Fatal("expired link page opened")
	}
}

func TestNewLinkReplacesOld(t *testing.T) {
	a, _, h, _ := setup(t)
	old, _ := a.NewLink()
	a.NewLink()
	if w := do(h, "POST", "/pair", url.Values{"t": {old}}.Encode(), ""); w.Code != http.StatusForbidden {
		t.Fatal("the replaced link still worked")
	}
}

func TestWrongTriesAreLimited(t *testing.T) {
	a, c, h, _ := setup(t)
	for i := 0; i < failLimit; i++ {
		do(h, "POST", "/pair", "t=wrong", "")
	}
	tok, _ := a.NewLink()
	if w := do(h, "POST", "/pair", url.Values{"t": {tok}}.Encode(), ""); w.Code != http.StatusTooManyRequests {
		t.Fatalf("not shut out after %d wrong tries: %d", failLimit, w.Code)
	}
	c.t = c.t.Add(failWindow + time.Second)
	tok, _ = a.NewLink()
	if w := do(h, "POST", "/pair", url.Values{"t": {tok}}.Encode(), ""); w.Code != http.StatusSeeOther {
		t.Fatalf("still shut out after the wait: %d", w.Code)
	}
}

func TestRevokeCutsOffAndStopsStreams(t *testing.T) {
	a, _, _, _ := setup(t)
	var ctx context.Context
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ctx = r.Context(); <-r.Context().Done() })
	h := a.Wrap(inner)
	cookie := pairing(t, a, h)
	id := a.Devices()[0].ID
	done := make(chan struct{})
	go func() { do(h, "GET", "/ws", "", cookie); close(done) }()
	time.Sleep(50 * time.Millisecond)
	if !a.Revoke(id) {
		t.Fatal("revoke failed")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the open stream was not cut")
	}
	_ = ctx
	if w := do(a.Wrap(http.NotFoundHandler()), "GET", "/", "", cookie); w.Code != http.StatusUnauthorized {
		t.Fatal("a revoked cookie still works")
	}
}

func TestPairedSurvivesRestartAndExpires(t *testing.T) {
	a, c, h, dir := setup(t)
	cookie := pairing(t, a, h)
	b, err := Open(dir, c.now)
	if err != nil {
		t.Fatal(err)
	}
	h2 := b.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	if w := do(h2, "GET", "/", "", cookie); w.Code != 200 {
		t.Fatalf("lost after restart: %d", w.Code)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "devices.txt")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("devices file mode %v", fi.Mode())
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "devices.txt"))
	if strings.Contains(string(raw), strings.Split(cookie, ".")[1]) {
		t.Fatal("the cookie secret is stored, not just its hash")
	}
	c.t = c.t.Add(SessionLife + time.Hour)
	if w := do(h2, "GET", "/", "", cookie); w.Code != http.StatusUnauthorized {
		t.Fatal("an unused pairing never expires")
	}
}

func TestPairPageEscapesToken(t *testing.T) {
	a, _, h, _ := setup(t)
	tok, _ := a.NewLink()
	_ = tok
	if w := do(h, "GET", "/pair?t=%22%3E%3Cscript%3E", "", ""); strings.Contains(w.Body.String(), "<script>") {
		t.Fatal("token not escaped")
	}
}

func TestCertificateReusedUntilAddressChanges(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	c1, fp1, err := Certificate(dir, []string{"localhost", "192.168.1.5"}, now)
	if err != nil {
		t.Fatal(err)
	}
	_, fp2, _ := Certificate(dir, []string{"localhost", "192.168.1.5"}, now)
	if fp1 != fp2 {
		t.Fatal("certificate was remade for nothing")
	}
	if _, fp3, _ := Certificate(dir, []string{"localhost", "192.168.1.9"}, now); fp3 == fp1 {
		t.Fatal("a new address is not covered")
	}
	if fi, _ := os.Stat(filepath.Join(dir, "key.pem")); fi.Mode().Perm() != 0o600 {
		t.Fatal("private key is readable by others")
	}
	_ = c1
}

func TestServeOverTLS(t *testing.T) {
	a, _, _, _ := setup(t)
	cert, _, err := Certificate(t.TempDir(), []string{"127.0.0.1"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tlsListener()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Serve(ctx, ln, cert, a.Wrap(http.NotFoundHandler()))
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	resp, err := client.Get("https://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if _, err := http.Get("http://" + ln.Addr().String() + "/"); err == nil {
		// Plain HTTP to a TLS port gets a refusal page from Go, never the map.
		t.Log("plain http answered with an error page, as Go does")
	}
}
