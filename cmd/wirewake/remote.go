package main

import (
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wirewake/internal/remote"
	"wirewake/internal/stream"
)

// setupRemote opens the HTTPS listener for paired devices when -remote is given.
// With it off, everything it returns is nil.
func setupRemote(arg string) (ln net.Listener, cert tls.Certificate, auth *remote.Auth, info *stream.RemoteInfo, base func() string, err error) {
	if arg == "" {
		return
	}
	if strings.Trim(arg, "0123456789") == "" {
		arg = ":" + arg
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		return nil, cert, nil, nil, nil, fmt.Errorf("-remote needs a config folder: %w", err)
	}
	dir := filepath.Join(cfg, "wirewake", "remote")
	ips, name := remote.Addresses()
	hosts := append([]string{"localhost", "127.0.0.1"}, ips...)
	if name != "" {
		hosts = append(hosts, name, name+".local")
	}
	var fp string
	if cert, fp, err = remote.Certificate(dir, hosts, time.Now()); err != nil {
		return nil, cert, nil, nil, nil, fmt.Errorf("-remote certificate: %w", err)
	}
	if auth, err = remote.Open(dir, time.Now); err != nil {
		return nil, cert, nil, nil, nil, fmt.Errorf("-remote: %w", err)
	}
	if ln, err = net.Listen("tcp", arg); err != nil {
		return nil, cert, nil, nil, nil, fmt.Errorf("-remote: %w", err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	// Which address a phone should be sent to: the one asked for, else this computer's own.
	base = func() string {
		host := ""
		if h, _, _ := net.SplitHostPort(arg); h != "" && h != "0.0.0.0" && h != "::" {
			host = h
		} else if now, _ := remote.Addresses(); len(now) > 0 {
			host = now[0]
		} else {
			host = "localhost"
		}
		return "https://" + net.JoinHostPort(host, port)
	}
	info = &stream.RemoteInfo{Addr: base(), Fingerprint: fp}
	log.Printf("remote access is ON at %s (certificate %s). Pair a device from the page on this computer.", info.Addr, fp)
	return ln, cert, auth, info, base, nil
}
