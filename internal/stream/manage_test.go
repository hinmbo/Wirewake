package stream

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"wirewake/internal/remote"
)

// The pairing endpoints answer the page on this computer and nobody else.
func TestManageIsLocalOnly(t *testing.T) {
	s := New(nil, true, nil)
	s.Manage = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	h := s.Handler()
	try := func(host, from, origin string, remoteCtx bool) int {
		r := httptest.NewRequest("POST", "/remote/pair", nil)
		r.Host, r.RemoteAddr = host, from
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if remoteCtx {
			r = r.WithContext(remote.MarkRemote(r.Context()))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := try("127.0.0.1:8080", "127.0.0.1:5555", "", false); c != 200 {
		t.Fatalf("this computer refused: %d", c)
	}
	if c := try("127.0.0.1:8080", "192.168.1.9:5555", "", false); c != 404 {
		t.Fatalf("another computer allowed: %d", c)
	}
	if c := try("127.0.0.1:8080", "127.0.0.1:5555", "https://evil.example", false); c != 404 {
		t.Fatalf("another web page allowed: %d", c)
	}
	if c := try("127.0.0.1:8080", "127.0.0.1:5555", "", true); c != 404 {
		t.Fatalf("a paired device allowed: %d", c)
	}
	rh := s.RemoteHandler()
	r := httptest.NewRequest("POST", "/remote/pair", nil)
	r.RemoteAddr = "127.0.0.1:1"
	r = r.WithContext(remote.MarkRemote(r.Context()))
	w := httptest.NewRecorder()
	rh.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatalf("remote listener serves pairing: %d", w.Code)
	}
}
