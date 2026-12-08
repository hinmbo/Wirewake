package main

import (
	"log"
	"net"
	"net/url"
	"os"
	"os/exec"
)

// pageURL is where a browser on this computer reaches the map.
func pageURL(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/"
}

// opener returns what a click on a notification does: show the device in the
// user's browser. It is nil where that cannot be done.
func opener(listen string) func(mac string) {
	page := pageURL(listen)
	xdg, err := exec.LookPath("xdg-open")
	// As root there is no user's browser to open it in.
	if err != nil || page == "" || os.Geteuid() == 0 {
		return nil
	}
	systemd, _ := exec.LookPath("systemd-run")
	return func(mac string) {
		target := page
		if mac != "" {
			target += "#device=" + url.QueryEscape(mac)
		}
		// Through the user's service manager where possible: it knows the
		// desktop session, and a browser started that way does not belong to
		// this service, so restarting Wirewake leaves it open.
		if systemd != "" {
			if exec.Command(systemd, "--user", "--collect", "--quiet", "--property=KillMode=process", "--", xdg, target).Run() == nil {
				return
			}
		}
		cmd := exec.Command(xdg, target)
		if err := cmd.Start(); err != nil {
			log.Printf("open: %v", err)
			return
		}
		go cmd.Wait()
	}
}
