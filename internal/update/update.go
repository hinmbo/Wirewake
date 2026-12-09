// Package update finds a newer release on GitHub and installs it only if it is
// signed with the project's key. Nothing here runs unless the user asks for it
// (the daily check is opt-in).
package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Repo is where releases are published.
const Repo = "hinmbo/Wirewake"

// LatestURL is the page that says what the newest release is.
const LatestURL = "https://api.github.com/repos/" + Repo + "/releases/latest"

//go:embed pubkey.txt
var pubkeyText string

// Names of the files in a release. The zip is named for its version.
const (
	SumsName = "SHA256SUMS"
	SigName  = "SHA256SUMS.sig"
)

const (
	maxAPI   = 1 << 20
	maxZip   = 64 << 20
	maxUnzip = 256 << 20
	maxFiles = 5000
)

var versionRE = regexp.MustCompile(`^v?([0-9]+(\.[0-9]+){0,3})(-[0-9A-Za-z.]+)?$`)

// Release is what the newest release offers.
type Release struct {
	Version string // without the leading v
	Page    string
	assets  map[string]string
}

// PublicKey is the embedded signing key, or an error if none is set.
func PublicKey() (ed25519.PublicKey, error) { return parseKey(pubkeyText) }

func parseKey(text string) (ed25519.PublicKey, error) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		b, err := hex.DecodeString(line)
		if err != nil || len(b) != ed25519.PublicKeySize {
			return nil, errors.New("the signing key in this build is not valid")
		}
		return ed25519.PublicKey(b), nil
	}
	return nil, errors.New("this build has no release signing key, so it cannot check updates")
}

// Newer reports whether version b is later than a, comparing numbers part by part.
func Newer(a, b string) bool {
	pa, pb := parts(a), parts(b)
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return y > x
		}
	}
	return false
}

func parts(v string) []int {
	m := versionRE.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return nil
	}
	var out []int
	for _, s := range strings.Split(m[1], ".") {
		n, _ := strconv.Atoi(s)
		out = append(out, n)
	}
	return out
}

// loopback lets tests talk to a server on this computer without TLS.
func loopback(u *url.URL) bool {
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func get(ctx context.Context, hc *http.Client, raw string, limit int64) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && !(u.Scheme == "http" && loopback(u))) {
		return nil, fmt.Errorf("refusing to fetch %q: not https", raw)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "wirewake-update")
	req.Header.Set("Accept", "application/vnd.github+json, application/octet-stream")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", u.Host, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s sent more than %d bytes", u.Host, limit)
	}
	return data, nil
}

// Client returns an HTTP client with timeouts, for the check and the download.
func Client() *http.Client {
	return &http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if r.URL.Scheme != "https" && !loopback(r.URL) {
			return errors.New("redirected away from https")
		}
		return nil
	}}
}

// Latest asks which release is newest. Drafts and pre-releases are not offered.
func Latest(ctx context.Context, hc *http.Client, apiURL string) (*Release, error) {
	data, err := get(ctx, hc, apiURL, maxAPI)
	if err != nil {
		if strings.Contains(err.Error(), "404") {
			return nil, errors.New("no release has been published yet")
		}
		return nil, err
	}
	var doc struct {
		Tag    string `json:"tag_name"`
		Page   string `json:"html_url"`
		Draft  bool   `json:"draft"`
		Pre    bool   `json:"prerelease"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, errors.New("could not read the release information")
	}
	m := versionRE.FindStringSubmatch(doc.Tag)
	if m == nil || doc.Draft || doc.Pre {
		return nil, errors.New("the newest release has no usable version number")
	}
	r := &Release{Version: strings.TrimPrefix(doc.Tag, "v"), Page: doc.Page, assets: map[string]string{}}
	if u, err := url.Parse(r.Page); err != nil || u.Scheme != "https" {
		r.Page = "https://github.com/" + Repo + "/releases"
	}
	for _, a := range doc.Assets {
		r.assets[a.Name] = a.URL
	}
	return r, nil
}

// ZipName is the file name of the source release for a version.
func ZipName(version string) string { return "wirewake-v" + version + ".zip" }

// BinaryName is the file name of the ready-built program for a system.
func BinaryName(version, goos, goarch string) string {
	return "wirewake-v" + version + "-" + goos + "-" + goarch
}

// Signed is a release whose checksum list is signed by the project's key.
type Signed struct {
	r    *Release
	hc   *http.Client
	sums map[string]string // file name to SHA-256, from the signed list
}

// Verify downloads the checksum list and its signature, and returns the release
// only if the signature is made by key. Nothing it lists is trusted before that.
func (r *Release) Verify(ctx context.Context, hc *http.Client, key ed25519.PublicKey) (*Signed, error) {
	for _, n := range []string{SumsName, SigName} {
		if r.assets[n] == "" {
			return nil, fmt.Errorf("the release is missing %s", n)
		}
	}
	sums, err := get(ctx, hc, r.assets[SumsName], 1<<16)
	if err != nil {
		return nil, err
	}
	sigText, err := get(ctx, hc, r.assets[SigName], 1<<12)
	if err != nil {
		return nil, err
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigText)))
	if err != nil || !ed25519.Verify(key, sums, sig) {
		return nil, errors.New("the release's signature does not match the project's key; nothing was installed")
	}
	s := &Signed{r: r, hc: hc, sums: map[string]string{}}
	for _, line := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(line); len(f) == 2 && len(f[0]) == 64 {
			s.sums[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
		}
	}
	return s, nil
}

// Has says whether the signed list names the file and the release carries it.
func (s *Signed) Has(name string) bool { return s.sums[name] != "" && s.r.assets[name] != "" }

// Get downloads a file and returns it only if it matches the signed checksum.
func (s *Signed) Get(ctx context.Context, name string, limit int64) ([]byte, error) {
	if !s.Has(name) {
		return nil, fmt.Errorf("the signed checksums do not list %s", name)
	}
	data, err := get(ctx, s.hc, s.r.assets[name], limit)
	if err != nil {
		return nil, err
	}
	if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != s.sums[name] {
		return nil, errors.New("the download does not match its signed checksum; nothing was installed")
	}
	return data, nil
}

// Fetch returns the release's source zip, checked against the signed list.
func (r *Release) Fetch(ctx context.Context, hc *http.Client, key ed25519.PublicKey) ([]byte, error) {
	s, err := r.Verify(ctx, hc, key)
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, ZipName(r.Version), maxZip)
}

// HasBinary says whether the release carries a ready-built program for a system.
func (s *Signed) HasBinary(goos, goarch string) bool {
	return s.Has(BinaryName(s.r.Version, goos, goarch))
}

// Zip returns the release's source zip, checked against the signed list.
func (s *Signed) Zip(ctx context.Context) ([]byte, error) {
	return s.Get(ctx, ZipName(s.r.Version), maxZip)
}

// FetchBinary returns the ready-built program for a system, or nil if the
// release has none for it. s comes from Verify.
func (s *Signed) FetchBinary(ctx context.Context, goos, goarch string) ([]byte, error) {
	name := BinaryName(s.r.Version, goos, goarch)
	if !s.Has(name) {
		return nil, nil
	}
	return s.Get(ctx, name, maxZip)
}

// Extract unpacks a release zip into dir, refusing paths that leave it, links,
// and anything oversized. It returns the folder that holds scripts/install-service.sh.
func Extract(data []byte, dir string) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	if len(zr.File) > maxFiles {
		return "", errors.New("the release has too many files")
	}
	root, _ := filepath.Abs(dir)
	var total int64
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("the release contains a link (%s)", f.Name)
		}
		dest := filepath.Join(root, filepath.FromSlash(f.Name))
		if dest != root && !strings.HasPrefix(dest, root+string(filepath.Separator)) {
			return "", fmt.Errorf("the release has a path outside its folder (%s)", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return "", err
			}
			continue
		}
		if total += int64(f.UncompressedSize64); total > maxUnzip {
			return "", errors.New("the release unpacks to too much")
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return "", err
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		mode := os.FileMode(0o644)
		if f.Mode()&0o111 != 0 {
			mode = 0o755
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
		if err == nil {
			_, err = io.Copy(out, io.LimitReader(rc, int64(f.UncompressedSize64)+1))
			if cerr := out.Close(); err == nil {
				err = cerr
			}
		}
		rc.Close()
		if err != nil {
			return "", err
		}
	}
	folder := filepath.Join(root, "wirewake")
	if _, err := os.Stat(filepath.Join(folder, "scripts", "install-service.sh")); err != nil {
		return "", errors.New("the release has no scripts/install-service.sh")
	}
	return folder, nil
}
