// Package asn maps public addresses to the network that announces them, using a
// local IPtoASN file, so no address is ever sent to a lookup service.
package asn

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"io"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Owner describes who announces an address range.
type Owner struct {
	ASN     uint32
	Country string // where the network is registered, not where a server sits
	Org     string
}

type span struct {
	from, to netip.Addr
	owner    *Owner
}

// Table is a sorted, read-only set of ranges.
type Table struct{ spans []span }

// Len is the number of ranges loaded.
func (t *Table) Len() int { return len(t.spans) }

// Load reads ip2asn-v4, -v6 or -combined TSV, optionally gzipped:
// start, end, AS number, country, description.
func Load(path string) (*Table, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	br := bufio.NewReader(f)
	var r io.Reader = br
	if head, _ := br.Peek(2); len(head) == 2 && head[0] == 0x1f && head[1] == 0x8b {
		if r, err = gzip.NewReader(br); err != nil {
			return nil, err
		}
	}
	return parse(r)
}

func parse(r io.Reader) (*Table, error) {
	t := &Table{}
	owners := map[uint32]*Owner{} // shared, since each network has many ranges
	s := bufio.NewScanner(r)
	for s.Scan() {
		c := strings.Split(s.Text(), "\t")
		if len(c) < 5 {
			continue
		}
		from, err1 := netip.ParseAddr(c[0])
		to, err2 := netip.ParseAddr(c[1])
		n, err3 := strconv.ParseUint(c[2], 10, 32)
		// AS 0 marks space that nobody announces.
		if err1 != nil || err2 != nil || err3 != nil || n == 0 || to.Less(from) {
			continue
		}
		o := owners[uint32(n)]
		if o == nil {
			cc := c[3]
			if len(cc) != 2 {
				cc = ""
			}
			o = &Owner{ASN: uint32(n), Country: strings.Clone(cc), Org: strings.Clone(c[4])}
			owners[o.ASN] = o
		}
		t.spans = append(t.spans, span{from, to, o})
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	if len(t.spans) == 0 {
		return nil, fmt.Errorf("no ranges found; expected an IPtoASN .tsv file")
	}
	slices.SortFunc(t.spans, func(a, b span) int { return a.from.Compare(b.from) })
	return t, nil
}

// Lookup returns the owner of a.
func (t *Table) Lookup(a netip.Addr) (Owner, bool) {
	a = a.Unmap()
	i, exact := slices.BinarySearchFunc(t.spans, a, func(s span, a netip.Addr) int { return s.from.Compare(a) })
	if !exact {
		i--
	}
	if i < 0 || a.Is4() != t.spans[i].from.Is4() || t.spans[i].to.Less(a) {
		return Owner{}, false
	}
	return *t.spans[i].owner, true
}
