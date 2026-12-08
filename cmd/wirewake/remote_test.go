package main

import "testing"

func TestRemoteOffByDefault(t *testing.T) {
	ln, _, auth, info, _, err := setupRemote("")
	if err != nil || ln != nil || auth != nil || info != nil {
		t.Fatalf("remote access is on without being asked: %v %v %v %v", ln, auth, info, err)
	}
}

func TestRemoteTurnsOn(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ln, _, auth, info, base, err := setupRemote("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if auth == nil || info == nil || len(info.Fingerprint) != 95 || base() == "" {
		t.Fatalf("incomplete: %+v", info)
	}
}
