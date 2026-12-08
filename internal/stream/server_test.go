package stream

import (
	"bufio"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"wirewake/internal/history"
	"wirewake/internal/model"
)

func dial(t *testing.T, addr, host, origin string) (net.Conn, *bufio.Reader, int) {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(3 * time.Second))
	req := "GET /ws HTTP/1.1\r\nHost: " + host + "\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n" +
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"
	if origin != "" {
		req += "Origin: " + origin + "\r\n"
	}
	io.WriteString(c, req+"\r\n")
	br := bufio.NewReader(c)
	res, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode == 101 && res.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatal("bad accept key")
	}
	return c, br, res.StatusCode
}

func masked(op byte, p string) []byte {
	b := []byte{0x80 | op, 0x80 | byte(len(p)), 1, 2, 3, 4}
	for i := range p {
		b = append(b, p[i]^byte(1+i&3))
	}
	return b
}

func TestStreamAndControl(t *testing.T) {
	got := make(chan Command, 1)
	s := New(fstest.MapFS{}, true, func(c Command) { got <- c })
	big := strings.Repeat("x", 70000) // forces the 64-bit length form
	if err := s.Publish(Message{Snapshot: model.Snapshot{Type: "snapshot"}, Source: Source{Name: big}}); err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(s.Handler())
	defer hs.Close()
	addr := hs.Listener.Addr().String()

	c, br, code := dial(t, addr, addr, "http://"+addr)
	if code != 101 {
		t.Fatal(code)
	}
	h := make([]byte, 10)
	if _, err := io.ReadFull(br, h); err != nil || h[0] != 0x81 || h[1] != 127 {
		t.Fatalf("header %v %v", h, err)
	}
	if _, err := io.CopyN(io.Discard, br, int64(binary.BigEndian.Uint64(h[2:]))); err != nil {
		t.Fatal(err)
	}
	c.Write(masked(opText, `{"cmd":"speed","value":5}`))
	select {
	case cmd := <-got:
		if cmd.Cmd != "speed" || cmd.Value != 5 {
			t.Fatalf("%+v", cmd)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no command")
	}
}

func TestRejectsForeignOriginAndHost(t *testing.T) {
	hs := httptest.NewServer(New(fstest.MapFS{}, true, nil).Handler())
	defer hs.Close()
	addr := hs.Listener.Addr().String()
	if _, _, code := dial(t, addr, addr, "http://evil.example"); code != 403 {
		t.Fatalf("foreign origin: %d", code)
	}
	if _, _, code := dial(t, addr, "evil.example", "http://evil.example"); code != 403 {
		t.Fatalf("rebound host: %d", code)
	}
}

func TestHistoryEndpoint(t *testing.T) {
	s := New(fstest.MapFS{}, true, nil)
	s.History = history.New(60, 1<<20)
	for _, at := range []float64{100, 200.5} {
		if at == 200.5 {
			at = 130
		}
		if err := s.Publish(Message{Snapshot: model.Snapshot{Epoch: 1, Time: at, Type: "snapshot"}}); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(string(s.last), `"history":{"from":100,"to":130}`) {
		t.Fatalf("live message: %s", s.last)
	}
	get := func(url, host, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", url, nil)
		r.Host = host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	w := get("/history?t=110", "localhost:8080", "")
	z, err := gzip.NewReader(w.Body)
	if w.Code != 200 || err != nil {
		t.Fatal(w.Code, err)
	}
	var m Message
	if err := json.NewDecoder(z).Decode(&m); err != nil || m.Time != 100 {
		t.Fatalf("at 110: %v %v", m.Time, err)
	}
	for _, c := range []struct {
		url, host, origin string
		code              int
	}{
		{"/history?t=110", "evil.example", "", 403},
		{"/history?t=110", "localhost:8080", "http://evil.example", 403},
		{"/history?t=NaN", "localhost:8080", "", 400},
		{"/history", "localhost:8080", "", 400},
	} {
		if w := get(c.url, c.host, c.origin); w.Code != c.code {
			t.Errorf("%v: got %d", c, w.Code)
		}
	}
}
