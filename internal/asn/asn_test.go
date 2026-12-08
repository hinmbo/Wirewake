package asn

import (
	"compress/gzip"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

const sample = "1.0.0.0\t1.0.0.255\t13335\tUS\tCLOUDFLARENET\n" +
	"1.0.1.0\t1.0.3.255\t0\tNone\tNot routed\n" +
	"8.8.8.0\t8.8.8.255\t15169\tUS\tGOOGLE\n" +
	"2001:db8::\t2001:db8::ffff\t64500\tZZ\tV6 NET\n" +
	"garbage line\n"

func TestLookupPlainAndGzip(t *testing.T) {
	dir := t.TempDir()
	plain, zipped := filepath.Join(dir, "a.tsv"), filepath.Join(dir, "a.tsv.gz")
	if err := os.WriteFile(plain, []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(zipped)
	if err != nil {
		t.Fatal(err)
	}
	z := gzip.NewWriter(f)
	z.Write([]byte(sample))
	z.Close()
	f.Close()
	for _, path := range []string{plain, zipped} {
		tab, err := Load(path)
		if err != nil || tab.Len() != 3 {
			t.Fatalf("%s: len/err %v", path, err)
		}
		for addr, want := range map[string]string{
			"1.0.0.0": "CLOUDFLARENET", "1.0.0.255": "CLOUDFLARENET", "8.8.8.8": "GOOGLE",
			"::ffff:8.8.8.8": "GOOGLE", "2001:db8::1": "V6 NET",
			"0.0.0.1": "", "1.0.2.1": "", "9.9.9.9": "", "2001:db9::1": "", "::1": "",
		} {
			o, _ := tab.Lookup(netip.MustParseAddr(addr))
			if o.Org != want {
				t.Errorf("%s: got %q want %q", addr, o.Org, want)
			}
		}
	}
	if _, err := Load(os.DevNull); err == nil {
		t.Error("empty file accepted")
	}
}
