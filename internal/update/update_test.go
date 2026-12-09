package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.1", "0.2", true}, {"0.2", "0.2", false}, {"0.2", "0.1", false},
		{"0.9", "0.10", true}, {"0.1", "v0.1.1", true}, {"1.0", "0.9.9", false},
		{"0.1", "garbage", false}, {"0.1", "", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q,%q)=%v", c.a, c.b, got)
		}
	}
}

func TestKeyParsing(t *testing.T) {
	if _, err := parseKey("# nothing yet\n"); err == nil {
		t.Fatal("an empty key file was accepted")
	}
	if _, err := parseKey("zz"); err == nil {
		t.Fatal("a bad key was accepted")
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	if k, err := parseKey("# c\n" + hex.EncodeToString(pub) + "\n"); err != nil || !k.Equal(pub) {
		t.Fatalf("good key: %v", err)
	}
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, body := range files {
		h := &zip.FileHeader{Name: name}
		h.SetMode(0o644)
		if strings.HasSuffix(name, ".sh") {
			h.SetMode(0o755)
		}
		f, _ := w.CreateHeader(h)
		f.Write([]byte(body))
	}
	w.Close()
	return b.Bytes()
}

// release serves a fake GitHub with one release; tamper can change what it serves.
func release(t *testing.T, version string, priv ed25519.PrivateKey, tamper func(zip, sums *[]byte, sig *string)) (*httptest.Server, string) {
	t.Helper()
	z := zipOf(t, map[string]string{"wirewake/scripts/install-service.sh": "#!/bin/sh\n", "wirewake/README.md": "hi"})
	sum := sha256.Sum256(z)
	sums := []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), ZipName(version)))
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sums))
	if tamper != nil {
		tamper(&z, &sums, &sig)
	}
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		base := srv.URL
		json.NewEncoder(w).Encode(map[string]any{"tag_name": "v" + version, "html_url": "https://github.com/x/y/releases/v" + version,
			"assets": []map[string]string{
				{"name": ZipName(version), "browser_download_url": base + "/zip"},
				{"name": SumsName, "browser_download_url": base + "/sums"},
				{"name": SigName, "browser_download_url": base + "/sig"},
			}})
	})
	mux.HandleFunc("/zip", func(w http.ResponseWriter, r *http.Request) { w.Write(z) })
	mux.HandleFunc("/sums", func(w http.ResponseWriter, r *http.Request) { w.Write(sums) })
	mux.HandleFunc("/sig", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(sig)) })
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, srv.URL + "/latest"
}

func TestLatestAndFetch(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	srv, api := release(t, "0.2", priv, nil)
	_ = srv
	r, err := Latest(context.Background(), Client(), api)
	if err != nil || r.Version != "0.2" || !Newer("0.1", r.Version) {
		t.Fatalf("latest: %+v %v", r, err)
	}
	data, err := r.Fetch(context.Background(), Client(), pub)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	folder, err := Extract(data, dir)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(folder, "scripts", "install-service.sh")); err != nil || fi.Mode()&0o100 == 0 {
		t.Fatalf("script missing or not runnable: %v", err)
	}
}

func TestFetchRefusesBadReleases(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	cases := map[string]struct {
		priv   ed25519.PrivateKey
		tamper func(z, s *[]byte, sig *string)
	}{
		"signed by someone else": {otherPriv, nil},
		"zip swapped":            {priv, func(z, s *[]byte, sig *string) { *z = append([]byte("x"), *z...) }},
		"sums altered":           {priv, func(z, s *[]byte, sig *string) { *s = []byte(strings.Replace(string(*s), "a", "b", 1) + " ") }},
		"signature garbage":      {priv, func(z, s *[]byte, sig *string) { *sig = "!!!" }},
		"sums omit the zip": {priv, func(z, s *[]byte, sig *string) {
			*s = []byte("00  other.zip\n")
			*sig = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, *s))
		}},
	}
	for name, c := range cases {
		_, api := release(t, "0.2", c.priv, c.tamper)
		r, err := Latest(context.Background(), Client(), api)
		if err != nil {
			t.Fatal(name, err)
		}
		if _, err := r.Fetch(context.Background(), Client(), pub); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRefusesPlainHTTPAwayFromHome(t *testing.T) {
	if _, err := get(context.Background(), Client(), "http://example.com/x", 10); err == nil {
		t.Fatal("plain http to a remote host was allowed")
	}
}

func TestExtractRefusesTraps(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"path escape": {"../evil": "x"},
		"absolute":    {"/tmp/evil": "x"},
		"no script":   {"wirewake/README.md": "x"},
	} {
		if _, err := Extract(zipOf(t, files), t.TempDir()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	h := &zip.FileHeader{Name: "wirewake/link"}
	h.SetMode(os.ModeSymlink | 0o777)
	f, _ := w.CreateHeader(h)
	f.Write([]byte("/etc/passwd"))
	w.Close()
	if _, err := Extract(b.Bytes(), t.TempDir()); err == nil {
		t.Error("a symlink was accepted")
	}
}

func TestBinaryFetch(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	bin := []byte("\x7fELF pretend program")
	serve := func(served []byte) string {
		z := zipOf(t, map[string]string{"wirewake/scripts/install-service.sh": "#!/bin/sh\n"})
		zs, bs := sha256.Sum256(z), sha256.Sum256(bin) // the list always names the real binary
		sums := []byte(fmt.Sprintf("%x  %s\n%x  %s\n", zs, ZipName("0.2"), bs, BinaryName("0.2", "linux", "amd64")))
		sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sums))
		var srv *httptest.Server
		mux := http.NewServeMux()
		mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.2", "html_url": "https://github.com/x/y", "assets": []map[string]string{
				{"name": ZipName("0.2"), "browser_download_url": srv.URL + "/zip"},
				{"name": BinaryName("0.2", "linux", "amd64"), "browser_download_url": srv.URL + "/bin"},
				{"name": SumsName, "browser_download_url": srv.URL + "/sums"},
				{"name": SigName, "browser_download_url": srv.URL + "/sig"}}})
		})
		mux.HandleFunc("/zip", func(w http.ResponseWriter, r *http.Request) { w.Write(z) })
		mux.HandleFunc("/bin", func(w http.ResponseWriter, r *http.Request) { w.Write(served) })
		mux.HandleFunc("/sums", func(w http.ResponseWriter, r *http.Request) { w.Write(sums) })
		mux.HandleFunc("/sig", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(sig)) })
		srv = httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		return srv.URL + "/latest"
	}
	ctx := context.Background()
	r, err := Latest(ctx, Client(), serve(bin))
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Verify(ctx, Client(), pub)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.FetchBinary(ctx, "linux", "amd64"); err != nil || !bytes.Equal(got, bin) {
		t.Fatalf("binary: %q %v", got, err)
	}
	if got, err := s.FetchBinary(ctx, "linux", "arm64"); got != nil || err != nil {
		t.Fatalf("a system with no binary should get nothing and no error: %q %v", got, err)
	}
	r2, _ := Latest(ctx, Client(), serve([]byte("swapped for something else")))
	s2, err := r2.Verify(ctx, Client(), pub)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.FetchBinary(ctx, "linux", "amd64"); err == nil {
		t.Fatal("a swapped binary was accepted")
	}
}
