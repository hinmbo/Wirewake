// Package engine owns the topology state. An Engine is not safe for concurrent
// use: exactly one goroutine (Run, or a test) may call its methods.
package engine

import (
	"cmp"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"wirewake/internal/asn"
	"wirewake/internal/dissect"
	"wirewake/internal/model"
)

// Config tunes retention and safety limits. Zero values take defaults.
type Config struct {
	FlowTTL  time.Duration
	HostTTL  time.Duration
	MaxHosts int // caps memory under scans or spoofed traffic
	MaxFlows int
	Prefix4  int // assumed LAN prefix length, since masks are not on the wire
	OUI      func(dissect.MAC) string
	// LocalNets are subnets known to be attached, such as the capture
	// interface's own. They override the private-range guess and Prefix4.
	LocalNets []netip.Prefix

	Owner func(netip.Addr) (asn.Owner, bool) // who announces an external address

	// SiteNames keeps the names external addresses were looked up or addressed
	// by (DNS answers, TLS SNI). That is a record of sites visited, so it is
	// opt-in. Names of local devices are read either way.
	SiteNames bool

	// New device detection. Known lists devices seen before; Baseline says that
	// list is complete, which skips the Learn period. Save lets the caller
	// persist it.
	Learn    time.Duration
	Away     time.Duration // report a known device back after this long; 0 never
	Quiet    time.Duration // report a watched device heard again after this long; 0 never
	Known    []Known
	Baseline bool
	Save     func(list []Known, learned bool) // called when the list changes
	// Listened is when the program was listening, to tell a device being away
	// from nobody looking. It is kept with the list; Save sees it change.
	Listened *Slots
	// Rules are the extra alerts that start switched on; Zone is the clock the
	// "overnight" rule uses (the computer's, if nil).
	Rules Rules
	Zone  *time.Location

	// For lists kept per network, where the user's names follow a device from
	// one to another. Labels holds all of them by MAC, Renamed records a change
	// and Elsewhere reports a device that another network's list also has.
	Labels    map[string]string
	Renamed   func(mac, label string)
	Elsewhere func(mac string) bool

	// ForgetAfter drops a device not heard for this long, unless the user has
	// named, watched, noted or tagged it (Keep says whether it has a note or a
	// tag). Pruned hears how many went. 0 keeps every device.
	ForgetAfter time.Duration
	Keep        func(mac string) bool
	Pruned      func(n int)

	// KnownPrograms are the programs that have used the network before, with
	// when the list was started; SavePrograms is called as it changes.
	KnownPrograms []KnownProgram
	ProgramsSince time.Time
	SavePrograms  func(list []KnownProgram, since time.Time)

	// Programs names the program behind this computer's own connections. Nil
	// where that cannot be known.
	Programs Programs

	// Hold starts with device tracking paused, until it is known which network's
	// list applies. See Join.
	Hold bool
}

const (
	rateTau      = 1.5 // seconds; smoothing time constant for rates
	maxBursts    = 160
	maxViewFlows = 700
	maxViewHosts = 500
	maxHostIPs   = 16
	dnsNameLimit = 4096
	maxPrefixes  = 16
	maxRouted    = 8 // off-segment addresses remembered per MAC
	maxNames     = 8 // names remembered per address
)

type meter struct {
	packets, bytes   uint64
	winPkts, winByte uint64
	pps, bps         float64
}

func (m *meter) add(n int) {
	m.packets++
	m.bytes += uint64(n)
	m.winPkts++
	m.winByte += uint64(n)
}

func (m *meter) tick(dt float64) {
	a := 1 - math.Exp(-dt/rateTau)
	m.pps += a * (float64(m.winPkts)/dt - m.pps)
	m.bps += a * (float64(m.winByte)/dt - m.bps)
	if m.pps < 0.05 {
		m.pps, m.bps = 0, 0
	}
	m.winPkts, m.winByte = 0, 0
}

func (m *meter) counters() model.Counters {
	return model.Counters{Packets: m.packets, Bytes: m.bytes, PPS: round(m.pps), BPS: round(m.bps)}
}

func round(v float64) float64 { return math.Round(v*10) / 10 }

type host struct {
	id        string
	macs      []dissect.MAC
	ips       []netip.Addr
	zone      string
	name      string
	nameRank  int
	services  map[string]bool
	dns, mdns bool
	dhcp      bool
	router    bool
	first     time.Time // capture time the node appeared
	last      time.Time
	meter
}

type flowKey struct {
	a, b, proto string
	port        uint16
}

type flow struct {
	id       string
	src, dst string
	proto    string
	port     uint16
	fwdBytes uint64
	revBytes uint64
	winDir   [2]struct{ pkts, bytes uint64 }
	last     time.Time
	meter
}

// Engine holds hosts and flows.
type Engine struct {
	cfg      Config
	hosts    map[string]*host
	byIP     map[netip.Addr]*host
	byMAC    map[dissect.MAC]*host               // on-segment stations
	routers  map[dissect.MAC]map[netip.Addr]bool // off-segment addresses each MAC carried
	onLink   map[netip.Prefix]bool               // global IPv6 /64s proven to be local
	names    map[netip.Addr]*nameHint
	named    []netip.Addr // keys of names, oldest first, for eviction
	flows    map[flowKey]*flow
	total    meter
	dropped  uint64
	seq      int
	epoch    int
	lastTick time.Time

	known     map[string]*Known        // by MAC
	listened  *Slots                   // when this list's network was being heard
	rules     Rules                    // the extra alerts that are on
	use       map[dissect.MAC]*tally   // traffic counted since the last tick
	external  map[string]uint64        // by MAC: bytes with the internet, while the device is young
	fired     map[string]time.Time     // when each extra alert last went off
	fresh     map[string]bool          // MACs alerted on
	kprogs    map[string]*KnownProgram // every program seen, with its week
	progSince time.Time                // when the list of programs was started
	progDirty bool                     // it has unsaved changes
	progSaved time.Time
	progs     map[string]*progUse       // this computer's programs, by name
	staleAt   time.Time                 // when the list was last checked for stale devices
	forgotten map[string]bool           // MACs forgotten; true once heard again
	dirty     bool                      // known has unsaved changes
	heard     map[dissect.MAC]time.Time // when each station last sent
	watched   time.Time                 // newest time in the saved list at the start
	unsaved   bool                      // last-heard times have moved on
	lastSaved time.Time
	labels    map[string]string // the user's names, by MAC
	alerts    []model.Alert
	alertSeq  int       // never reset, so IDs stay unique
	started   time.Time // first packet
	current   time.Time // packet being processed
	learned   bool
	held      bool      // devices are neither learned nor reported
	since     time.Time // listening without a break since then
	ticked    time.Time
}

type nameHint struct {
	name string // the most telling one so far
	rank int
	all  []string // oldest first
}

// New returns an empty engine.
func New(cfg Config) *Engine {
	if cfg.FlowTTL <= 0 {
		cfg.FlowTTL = time.Minute
	}
	if cfg.HostTTL <= 0 {
		cfg.HostTTL = 10 * time.Minute
	}
	if cfg.MaxHosts <= 0 {
		cfg.MaxHosts = 2000
	}
	if cfg.MaxFlows <= 0 {
		cfg.MaxFlows = 6000
	}
	if cfg.Prefix4 <= 0 || cfg.Prefix4 > 32 {
		cfg.Prefix4 = 24
	}
	if cfg.Learn <= 0 {
		cfg.Learn = time.Minute
	}
	e := &Engine{cfg: cfg, held: cfg.Hold, rules: cfg.Rules, kprogs: map[string]*KnownProgram{}, progSince: cfg.ProgramsSince}
	for _, kp := range cfg.KnownPrograms {
		if kp.Name != "" && len(e.kprogs) < maxKnownPrograms {
			c := kp
			c.Usage = slices.Clone(kp.Usage)
			e.kprogs[kp.Name] = &c
		}
	}
	e.resetLabels()
	e.Reset()
	return e
}

// Reset forgets everything, for replay restarts.
func (e *Engine) Reset() {
	e.hosts = map[string]*host{}
	e.byIP = map[netip.Addr]*host{}
	e.byMAC = map[dissect.MAC]*host{}
	e.routers = map[dissect.MAC]map[netip.Addr]bool{}
	e.onLink = map[netip.Prefix]bool{}
	e.names, e.named = map[netip.Addr]*nameHint{}, nil
	e.flows = map[flowKey]*flow{}
	e.progs = map[string]*progUse{}
	e.total, e.dropped, e.seq, e.lastTick = meter{}, 0, 0, time.Time{}
	e.resetDevices()
	e.epoch++
}

// local reports whether an address belongs to private or link-scoped space.
func local(a netip.Addr) bool { return a.IsPrivate() || a.IsLinkLocalUnicast() }

func isGroup(a netip.Addr, m dissect.MAC) bool {
	if a.IsValid() {
		// A subnet broadcast has a unicast-looking IP but the all-ones MAC.
		return a.IsMulticast() || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) ||
			m == dissect.MAC{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	}
	return m != dissect.MAC{} && !m.IsUnicast()
}

func (e *Engine) zoneFor(a netip.Addr) string {
	if !a.IsValid() {
		return model.ZoneL2
	}
	if p, ok := e.localNet(a); ok {
		if a.Is4() {
			return p.String()
		}
		return ""
	}
	if e.onLinkGlobal(a) {
		return "" // joins its owner's LAN
	}
	if !local(a) {
		return model.ZoneWAN
	}
	if a.Is4() && !a.IsLinkLocalUnicast() {
		p, _ := a.Prefix(e.cfg.Prefix4)
		return p.String()
	}
	return "" // link-local and ULA join their owner's zone when known
}

func (e *Engine) localNet(a netip.Addr) (netip.Prefix, bool) {
	for _, p := range e.cfg.LocalNets {
		if p.Contains(a) {
			return p.Masked(), true
		}
	}
	return netip.Prefix{}, false
}

func (e *Engine) onLinkGlobal(a netip.Addr) bool {
	if !a.Is6() || local(a) {
		return false
	}
	p, _ := a.Prefix(64)
	return e.onLink[p]
}

// proveOnLink records that a global IPv6 /64 belongs to this segment and undoes
// anything inferred while it still looked remote.
func (e *Engine) proveOnLink(a netip.Addr) {
	p, _ := a.Prefix(64)
	if e.onLink[p] || len(e.onLink) >= maxPrefixes {
		return
	}
	e.onLink[p] = true
	for _, set := range e.routers {
		for r := range set {
			if p.Contains(r) {
				delete(set, r)
			}
		}
	}
	for m, set := range e.routers {
		if h := e.byMAC[m]; h != nil && len(set) == 0 {
			h.router = false
		}
	}
	for id, h := range e.hosts {
		if h.zone != model.ZoneWAN || !slices.ContainsFunc(h.ips, p.Contains) {
			continue
		}
		for k := range e.flows {
			if k.a == id || k.b == id {
				delete(e.flows, k)
			}
		}
		e.remove(h)
	}
}

func (e *Engine) isRouter(m dissect.MAC) bool { return len(e.routers[m]) > 0 }

func (e *Engine) newHost(id string) *host {
	if h := e.hosts[id]; h != nil {
		return h
	}
	if len(e.hosts) >= e.cfg.MaxHosts {
		e.dropped++
		return nil
	}
	h := &host{id: id, services: map[string]bool{}, first: e.current}
	e.hosts[id] = h
	return h
}

func (h *host) addMAC(m dissect.MAC) {
	if len(h.macs) < 4 && !slices.Contains(h.macs, m) {
		h.macs = append(h.macs, m)
	}
}

func (e *Engine) addIP(h *host, a netip.Addr) {
	if len(h.ips) < maxHostIPs && !slices.Contains(h.ips, a) {
		h.ips = append(h.ips, a)
		e.byIP[a] = h
		if z := e.zoneFor(a); z != "" && (h.zone == "" || h.zone == model.ZoneL2) {
			h.zone = z
		}
		if n, ok := e.names[a]; ok {
			h.setName(n.name, n.rank)
		}
	}
}

func (h *host) setName(n string, rank int) {
	if rank > h.nameRank {
		h.name, h.nameRank = n, rank
	}
}

// endpoint maps one side of a packet to a node, creating it if needed.
func (e *Engine) endpoint(a netip.Addr, m dissect.MAC) *host {
	_, attached := e.localNet(a)
	switch {
	case isGroup(a, m):
		id, label := "group:"+m.String(), ""
		if a.IsValid() {
			id, label = "group:"+a.String(), a.String()
		}
		h := e.newHost(id)
		if h != nil && h.zone == "" {
			h.zone = model.ZoneMulticast
			if label != "" {
				e.addIP(h, a)
				h.zone = model.ZoneMulticast
			} else {
				h.addMAC(m)
			}
		}
		return h

	case a.IsValid() && a.IsUnspecified():
		// 0.0.0.0 (DHCP, ARP probes) identifies nobody; fall back to the MAC.
		return e.endpoint(netip.Addr{}, m)

	case a.IsValid() && !local(a) && !attached && !e.onLinkGlobal(a) && e.byIP[a] == nil:
		// Off-segment: identified by address only. The frame's MAC is the
		// router's, so merging by MAC would collapse the internet into it.
		if m.IsUnicast() {
			e.markRouter(m, a)
		}
		h := e.newHost("ip:" + a.String())
		if h != nil {
			e.addIP(h, a)
		}
		return h

	case a.IsValid():
		h := e.byIP[a]
		if h != nil {
			if h.zone != model.ZoneWAN && m.IsUnicast() {
				if owner := e.byMAC[m]; owner == nil && !e.isRouter(m) {
					e.byMAC[m] = h
					h.addMAC(m)
				}
			} else if h.zone == model.ZoneWAN && m.IsUnicast() {
				e.markRouter(m, a)
			}
			return h
		}
		// A second address on a known station merges only when it plausibly
		// is the station's own rather than something routed through it.
		if owner := e.byMAC[m]; owner != nil && e.sameStation(owner, a, m) {
			e.addIP(owner, a)
			return owner
		}
		id := "ip:" + a.String()
		if h = e.newHost(id); h == nil {
			return nil
		}
		e.addIP(h, a)
		if m.IsUnicast() && e.byMAC[m] == nil {
			e.byMAC[m] = h
			h.addMAC(m)
		}
		if h.zone == "" {
			h.zone = e.defaultZone()
		}
		return h

	case m.IsUnicast():
		if h := e.byMAC[m]; h != nil {
			return h
		}
		h := e.newHost("mac:" + m.String())
		if h != nil {
			h.addMAC(m)
			h.zone = model.ZoneL2
			e.byMAC[m] = h
		}
		return h
	}
	return nil
}

func (e *Engine) sameStation(owner *host, a netip.Addr, m dissect.MAC) bool {
	if len(owner.ips) == 0 || a.IsLinkLocalUnicast() {
		return true
	}
	if a.Is6() { // ULA beside an existing address
		return !e.isRouter(m)
	}
	z := e.zoneFor(a)
	hasV4 := false
	for _, ip := range owner.ips {
		if ip.Is4() && !ip.IsLinkLocalUnicast() {
			hasV4 = true
			if e.zoneFor(ip) == z {
				return !e.isRouter(m)
			}
		}
	}
	return !hasV4
}

func (e *Engine) defaultZone() string {
	best, n := "", 0
	count := map[string]int{}
	for _, h := range e.hosts {
		if p, err := netip.ParsePrefix(h.zone); err == nil && p.Addr().Is4() {
			count[h.zone]++
			if c := count[h.zone]; c > n || (c == n && h.zone < best) {
				best, n = h.zone, c
			}
		}
	}
	if best == "" {
		return "link-local"
	}
	return best
}

// markRouter records that m forwards traffic for the off-segment address a and
// flags its node.
func (e *Engine) markRouter(m dissect.MAC, a netip.Addr) {
	set := e.routers[m]
	if set == nil {
		set = map[netip.Addr]bool{}
		e.routers[m] = set
	}
	if len(set) < maxRouted {
		set[a] = true
	}
	h := e.byMAC[m]
	if h == nil {
		if h = e.newHost("mac:" + m.String()); h == nil {
			return
		}
		h.addMAC(m)
		h.zone = model.ZoneL2
		e.byMAC[m] = h
	}
	h.router = true
}

// Process folds one packet into the topology.
func (e *Engine) Process(r dissect.Record) {
	e.total.add(r.Length)
	e.current = r.TS
	e.hear(r.SrcMAC, r.TS)
	e.account(r)
	if len(e.forgotten) > 0 {
		if s := r.SrcMAC.String(); len(s) > 0 {
			if _, ok := e.forgotten[s]; ok {
				e.forgotten[s] = true
			}
		}
	}
	if e.started.IsZero() {
		e.started = r.TS
	}
	if r.OnLink && r.SrcIP.Is6() && !local(r.SrcIP) && r.SrcIP.IsGlobalUnicast() {
		e.proveOnLink(r.SrcIP)
	}

	// ARP proves the sender is on this segment even for public ranges.
	if r.OnLink && r.SrcIP.Is4() && !r.SrcIP.IsUnspecified() && !local(r.SrcIP) &&
		e.byIP[r.SrcIP] == nil && r.SrcMAC.IsUnicast() {
		if h := e.byMAC[r.SrcMAC]; h != nil {
			e.addIP(h, r.SrcIP)
		}
	}

	var src, dst *host
	switch r.Proto {
	case dissect.ProtoARP:
		// A request's target may not exist, so only the sender creates a node.
		src = e.endpoint(r.SrcIP, r.SrcMAC)
		if dst = e.byIP[r.DstIP]; dst == nil || r.DstIP == r.SrcIP {
			dst = e.endpoint(netip.Addr{}, dissect.MAC{0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
		}
	default:
		src = e.endpoint(r.SrcIP, r.SrcMAC)
		dst = e.endpoint(r.DstIP, r.DstMAC)
	}
	e.applyHints(r, src, dst)
	e.attribute(r, src, dst)
	if src == nil {
		return
	}
	src.add(r.Length)
	src.last = r.TS
	if dst == nil || dst == src {
		return
	}
	dst.add(r.Length)
	// Being a destination does not prove a host is alive, but it keeps the node
	// around for as long as its flow.
	dst.last = r.TS

	client, server, port, forward := orient(r, src.id, dst.id)
	k := flowKey{client, server, r.Proto, port}
	f := e.flows[k]
	if f == nil {
		// The first packet may have oriented the pair the other way.
		if g := e.flows[flowKey{server, client, r.Proto, port}]; g != nil {
			f, forward = g, !forward
		}
	}
	if f == nil {
		if len(e.flows) >= e.cfg.MaxFlows {
			e.dropped++
			return
		}
		e.seq++
		f = &flow{id: "f" + strconv.Itoa(e.seq), src: client, dst: server, proto: r.Proto, port: port}
		e.flows[k] = f
	}
	f.add(r.Length)
	f.last = r.TS
	dir := 0
	if forward {
		f.fwdBytes += uint64(r.Length)
	} else {
		f.revBytes += uint64(r.Length)
		dir = 1
	}
	f.winDir[dir].pkts++
	f.winDir[dir].bytes += uint64(r.Length)
}

// orient decides which side is the server so that replies share the edge.
func orient(r dissect.Record, src, dst string) (client, server string, port uint16, forward bool) {
	if r.Proto != dissect.ProtoTCP && r.Proto != dissect.ProtoUDP {
		return src, dst, 0, true
	}
	toDst := true
	switch {
	case r.SYN:
		toDst = !r.ACK
	case (knownService(r.DstPort) != "") != (knownService(r.SrcPort) != ""):
		toDst = knownService(r.DstPort) != ""
	default:
		toDst = r.DstPort <= r.SrcPort
	}
	if toDst {
		return src, dst, r.DstPort, true
	}
	return dst, src, r.SrcPort, false
}

func (e *Engine) applyHints(r dissect.Record, src, dst *host) {
	for _, h := range r.Hints {
		switch h.Kind {
		case dissect.HintDNSServer:
			if src != nil {
				src.dns = true
			}
		case dissect.HintMDNS:
			if src != nil {
				src.mdns = true
			}
		case dissect.HintDHCPServer:
			if src != nil {
				src.dhcp = true
			}
		case dissect.HintSelfName:
			if src != nil {
				src.setName(h.Name, 4)
			}
		case dissect.HintSNI:
			e.learnName(h.Addr, h.Name, 2)
		case dissect.HintName:
			// mDNS .local answers are more specific than public DNS names.
			rank := 1
			if r.SrcPort == 5353 {
				rank = 3
			}
			e.learnName(h.Addr, h.Name, rank)
		}
	}
}

func (e *Engine) learnName(a netip.Addr, name string, rank int) {
	// A name for an address elsewhere says where someone went. mDNS (rank 3)
	// only ever announces neighbours.
	if rank < 3 && !e.cfg.SiteNames && e.zoneFor(a) == model.ZoneWAN {
		return
	}
	n := e.names[a]
	if n == nil {
		if len(e.names) >= dnsNameLimit {
			delete(e.names, e.named[0])
			e.named = e.named[1:]
		}
		n = &nameHint{}
		e.names[a] = n
		e.named = append(e.named, a)
	}
	if rank >= n.rank {
		n.name, n.rank = name, rank
	}
	if !slices.Contains(n.all, name) {
		if len(n.all) >= maxNames {
			n.all = n.all[1:]
		}
		n.all = append(n.all, name)
	}
	if h := e.byIP[a]; h != nil && h.zone != model.ZoneMulticast {
		h.setName(name, rank)
	}
}

// namesOf lists what a node's addresses have been called, without repeats.
func (e *Engine) namesOf(h *host) []string {
	var out []string
	for _, a := range h.ips {
		if n := e.names[a]; n != nil {
			for _, name := range n.all {
				if len(out) < maxNames && !slices.Contains(out, name) {
					out = append(out, name)
				}
			}
		}
	}
	return out
}

func (h *host) role() model.Role {
	switch {
	case h.zone == model.ZoneMulticast:
		return model.RoleMulticast
	case h.router:
		return model.RoleGateway
	case h.dns:
		return model.RoleDNS
	case h.zone == model.ZoneWAN:
		return model.RoleWAN
	case h.mdns:
		return model.RoleMDNS
	case len(h.ips) > 0:
		return model.RoleLAN
	}
	return model.RoleUnknown
}

// Tick advances the clock to now: it updates rates, prunes stale state and
// returns the visible snapshot with this interval's bursts. A zero or backwards
// step (paused replay) leaves rates untouched and emits no bursts.
func (e *Engine) Tick(now time.Time) model.Snapshot {
	dt := 0.0
	if !e.lastTick.IsZero() {
		dt = now.Sub(e.lastTick).Seconds()
	}
	if e.lastTick.IsZero() || dt > 0 {
		e.lastTick = now
	}
	s := model.Snapshot{Type: "snapshot", Epoch: e.epoch, Bursts: []model.BurstEvent{},
		Hosts: []model.HostNode{}, Flows: []model.FlowEdge{}, Subnets: []model.SubnetCluster{}}
	if !now.IsZero() {
		s.Time = float64(now.UnixMilli()) / 1000
	}
	if dt > 0 {
		e.total.tick(dt)
	}
	idle := func(t time.Time) float64 { return round(max(0, now.Sub(t).Seconds())) }

	degree := map[string]int{}
	for k, f := range e.flows {
		if now.Sub(f.last) > e.cfg.FlowTTL {
			delete(e.flows, k)
			continue
		}
		if dt > 0 {
			f.tick(dt)
			for dir, w := range f.winDir {
				if w.pkts == 0 {
					continue
				}
				// Log scale: 100 B/s is barely visible, 10 MB/s saturates.
				in := (math.Log10(float64(w.bytes)/dt+1) - 2) / 5
				s.Bursts = append(s.Bursts, model.BurstEvent{EdgeID: f.id, Direction: [2]string{"forward", "reverse"}[dir],
					Intensity: math.Round(min(1, max(0.05, in))*100) / 100, Category: category(f.proto, f.port)})
			}
			f.winDir = [2]struct{ pkts, bytes uint64 }{}
		}
		degree[f.src]++
		degree[f.dst]++
		s.Flows = append(s.Flows, model.FlowEdge{ID: f.id, SrcNode: f.src, DstNode: f.dst, Protocol: f.proto, Port: f.port,
			Service: knownService(f.port), Category: category(f.proto, f.port), Counters: f.counters(),
			FwdBytes: f.fwdBytes, RevBytes: f.revBytes, Idle: idle(f.last)})
		if f.port != 0 && f.revBytes > 0 { // a reply proves the service exists
			if h := e.hosts[f.dst]; h != nil && h.zone != model.ZoneMulticast && len(h.services) < 12 {
				h.services[serviceLabel(f.proto, f.port)] = true
			}
		}
	}

	if !now.IsZero() && !e.held {
		e.listen(now)
		if e.listened.Mark(SlotOf(now)) {
			e.unsaved = true
		}
		s.Learning = e.checkDevices(now)
		e.checkRules(now, e.flushUsage(now))
		if e.learned {
			e.dropStale(now)
		}
		if e.cfg.Programs != nil {
			if e.progSince.IsZero() {
				e.progSince, e.progDirty = now, true
			}
			e.savePrograms(now, false)
		}
	}
	e.saveDevices()
	s.Devices, s.DeviceCount = e.deviceList(now), len(e.known)
	s.Alerts = append([]model.Alert{}, e.alerts...)
	if len(s.Alerts) > 0 {
		idx := e.sameIndex()
		for i, a := range s.Alerts {
			if a.Away == 0 && a.Rule == "" {
				s.Alerts[i].Same = e.sameAs(idx, a.MAC, now)
			}
		}
	}

	zones := map[string]*model.SubnetCluster{}
	for id, h := range e.hosts {
		if dt > 0 {
			h.tick(dt)
		}
		// A router stays: it is the structural hub even when momentarily quiet.
		if degree[id] == 0 && !h.router && now.Sub(h.last) > e.cfg.HostTTL {
			e.remove(h)
			continue
		}
		n := model.HostNode{ID: id, Hostname: h.name, SubnetID: e.displayZone(h), Role: h.role(),
			Counters: h.counters(), Idle: idle(h.last)}
		for _, m := range h.macs {
			n.MACs = append(n.MACs, m.String())
		}
		if len(h.macs) > 0 && h.zone != model.ZoneMulticast && e.cfg.OUI != nil {
			n.Vendor = e.cfg.OUI(h.macs[0])
		}
		for _, ip := range h.ips {
			n.IPs = append(n.IPs, ip.String())
		}
		// One name that is already the host's name adds nothing.
		if h.zone != model.ZoneMulticast {
			if names := e.namesOf(h); len(names) > 1 || (len(names) == 1 && names[0] != h.name) {
				n.Names = names
			}
		}
		for svc := range h.services {
			n.Services = append(n.Services, svc)
		}
		if h.dhcp {
			n.Services = append(n.Services, "dhcp-server")
		}
		slices.Sort(n.Services)
		for _, m := range n.MACs {
			if h.zone != model.ZoneWAN && h.zone != model.ZoneMulticast && n.Label == "" {
				n.Label = e.labels[m]
			}
			n.NewDevice = n.NewDevice || e.fresh[m]
		}
		if h.zone == model.ZoneWAN && e.cfg.Owner != nil && len(h.ips) > 0 {
			if o, ok := e.cfg.Owner(h.ips[0]); ok {
				n.ASN, n.Org, n.Country = o.ASN, o.Org, o.Country
			}
		}
		s.Hosts = append(s.Hosts, n)

		z := zones[n.SubnetID]
		if z == nil {
			kind := "lan"
			if n.SubnetID == model.ZoneWAN || n.SubnetID == model.ZoneMulticast || n.SubnetID == model.ZoneL2 {
				kind = n.SubnetID
			}
			z = &model.SubnetCluster{ID: n.SubnetID, Kind: kind}
			zones[n.SubnetID] = z
		}
		z.Members++
		z.Packets += n.Packets
		z.Bytes += n.Bytes
		z.PPS = round(z.PPS + n.PPS)
		z.BPS = round(z.BPS + n.BPS)
	}
	for _, z := range zones {
		s.Subnets = append(s.Subnets, *z)
	}
	s.Programs = e.programList(now, dt)
	s.Totals = model.Totals{Counters: e.total.counters(), Hosts: len(e.hosts), Flows: len(e.flows), Dropped: e.dropped}

	// Busiest first, with ID tie-breaks so output is deterministic.
	slices.SortFunc(s.Flows, func(a, b model.FlowEdge) int {
		return cmp.Or(cmp.Compare(b.BPS, a.BPS), cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.ID, b.ID))
	})
	slices.SortFunc(s.Hosts, func(a, b model.HostNode) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.ID, b.ID))
	})
	slices.SortFunc(s.Subnets, func(a, b model.SubnetCluster) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(s.Bursts, func(a, b model.BurstEvent) int {
		return cmp.Or(cmp.Compare(b.Intensity, a.Intensity), cmp.Compare(a.EdgeID, b.EdgeID), cmp.Compare(a.Direction, b.Direction))
	})
	s.Hosts = s.Hosts[:min(len(s.Hosts), maxViewHosts)]
	s.Flows = s.Flows[:min(len(s.Flows), maxViewFlows)]
	s.Bursts = s.Bursts[:min(len(s.Bursts), maxBursts)]
	return s
}

// displayZone places link-only stations (such as a router never seen using its
// own address) with the dominant LAN.
func (e *Engine) displayZone(h *host) string {
	if h.zone == model.ZoneL2 && h.router {
		return e.defaultZone()
	}
	if h.zone == "" {
		return e.defaultZone()
	}
	return h.zone
}

func (e *Engine) remove(h *host) {
	delete(e.hosts, h.id)
	for _, ip := range h.ips {
		if e.byIP[ip] == h {
			delete(e.byIP, ip)
		}
	}
	for _, m := range h.macs {
		if e.byMAC[m] == h {
			delete(e.byMAC, m)
		}
	}
}
