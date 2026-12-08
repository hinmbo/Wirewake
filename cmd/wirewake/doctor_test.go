package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDoctorNamesTheProblem(t *testing.T) {
	var out bytes.Buffer
	if doctor(&out, "nosuch0", "127.0.0.1:1") {
		t.Fatal("a missing interface passed")
	}
	for _, want := range []string{"Wirewake " + version, "FAIL", "nosuch0 does not exist", "Fix the FAIL lines"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, &out)
		}
	}
}

func TestBinaryVersion(t *testing.T) {
	if got := binaryVersion("/nonexistent/wirewake"); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestAskVersion(t *testing.T) {
	serve := func(code int, body string) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			w.Write([]byte(body))
		}))
		t.Cleanup(s.Close)
		return strings.TrimPrefix(s.URL, "http://")
	}
	for _, c := range []struct {
		code       int
		body, want string
	}{
		{200, "0.2\n", "0.2"}, {404, "0.2\n", ""}, {200, "<html>page</html>", ""}, {200, "", ""}, {200, "two words", ""},
	} {
		if got := askVersion(serve(c.code, c.body)); got != c.want {
			t.Errorf("%d %q: got %q, want %q", c.code, c.body, got, c.want)
		}
	}
	if askVersion("127.0.0.1:1") != "" {
		t.Fatal("answered with nothing listening")
	}
}
