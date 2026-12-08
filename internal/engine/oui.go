package engine

import (
	"bufio"
	"encoding/hex"
	"io"
	"os"
	"strings"

	"wirewake/internal/dissect"
)

// LoadOUI builds a vendor lookup from a Wireshark "manuf" or IEEE "oui.txt"
// file. With path empty it tries common system locations. No table is bundled;
// without a file, only locally administered (often randomised) MACs are labelled.
func LoadOUI(path string) (lookup func(dissect.MAC) string, loaded int, err error) {
	table := map[[3]byte]string{}
	paths := []string{path}
	if path == "" {
		paths = []string{"/usr/share/wireshark/manuf", "/usr/share/ieee-data/oui.txt", "/usr/share/misc/oui.txt"}
	}
	for _, p := range paths {
		f, openErr := os.Open(p)
		if openErr != nil {
			if path != "" {
				err = openErr
			}
			continue
		}
		parseOUI(f, table)
		f.Close()
		if len(table) > 0 {
			break
		}
	}
	return func(m dissect.MAC) string {
		if m[0]&0x02 != 0 {
			return "Locally administered"
		}
		return table[[3]byte(m[:3])]
	}, len(table), err
}

func parseOUI(r io.Reader, table map[[3]byte]string) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		var prefix, name string
		if i := strings.Index(line, "(hex)"); i > 0 { // IEEE: 00-00-0C   (hex)  Name
			prefix, name = strings.TrimSpace(line[:i]), line[i+5:]
		} else if fields := strings.Split(line, "\t"); len(fields) >= 2 { // manuf
			prefix, name = fields[0], fields[len(fields)-1]
		}
		b, err := hex.DecodeString(strings.NewReplacer(":", "", "-", "").Replace(strings.TrimSpace(prefix)))
		if err != nil || len(b) != 3 {
			continue
		}
		table[[3]byte(b)] = strings.TrimSpace(name)
	}
}
