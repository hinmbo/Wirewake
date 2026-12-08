package main

import (
	"reflect"
	"testing"
)

func TestInstallArgsKeepTheServicesSettings(t *testing.T) {
	unit := "[Service]\nExecStart=%h/.local/bin/wirewake -iface wlp3s0 -notify -asn %h/.local/share/wirewake/ip2asn.db -names -remote 8443 -check-updates\nRestart=on-failure\n"
	want := []string{"-i", "wlp3s0", "-n", "-r", "8443", "-u"}
	if got := installArgs(unit); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := installArgs("ExecStart=wirewake -iface eth0"); !reflect.DeepEqual(got, []string{"-i", "eth0"}) {
		t.Fatalf("plain: %v", got)
	}
}

func TestInstallArgsRefuseOddValues(t *testing.T) {
	// A hand-edited unit must not get through to the shell script as options.
	if got := installArgs("ExecStart=wirewake -iface $(reboot) -remote 80;ls"); len(got) != 0 {
		t.Fatalf("passed through: %v", got)
	}
}

func TestNoWatcherMeansNothingAvailable(t *testing.T) {
	var w *releaseWatch
	if w.available() != "" {
		t.Fatal("a missing watcher found an update")
	}
}
