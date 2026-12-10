package engine

import (
	"net/netip"
	"slices"
	"time"

	"wirewake/internal/dissect"
	"wirewake/internal/model"
)

// Programs finds which program on this computer owns a connection. It is given
// the two ends of a packet and says which program, and which end is this
// computer. Where nothing is known it returns "".
type Programs interface {
	Program(proto string, a, b netip.AddrPort) (name string, aIsLocal bool)
}

const (
	maxPrograms  = 48
	maxPeers     = 12
	programIdle  = 10 * time.Minute // a program quiet this long leaves the list
	programShown = 16
)

// progUse is what one program has done since Wirewake started.
type progUse struct {
	name     string
	up, down uint64
	winBytes uint64
	bps      float64
	last     time.Time
	peers    []string // host IDs, newest last
}

// attribute counts a packet toward the program that owns it, if this computer
// owns it. remote is the node at the far end.
func (e *Engine) attribute(r dissect.Record, src, dst *host) {
	if e.cfg.Programs == nil || src == nil || dst == nil || r.SrcPort == 0 || r.DstPort == 0 ||
		(r.Proto != dissect.ProtoTCP && r.Proto != dissect.ProtoUDP) {
		return
	}
	name, aLocal := e.cfg.Programs.Program(r.Proto, netip.AddrPortFrom(r.SrcIP, r.SrcPort), netip.AddrPortFrom(r.DstIP, r.DstPort))
	if name == "" {
		return
	}
	p := e.progs[name]
	if p == nil {
		if len(e.progs) >= maxPrograms {
			return
		}
		p = &progUse{name: name}
		e.progs[name] = p
	}
	remote := dst
	if aLocal {
		p.up += uint64(r.Length)
	} else {
		p.down += uint64(r.Length)
		remote = src
	}
	e.recordProgram(name, r.TS, uint64(r.Length))
	p.winBytes += uint64(r.Length)
	p.last = r.TS
	if remote.zone != model.ZoneMulticast {
		if i := slices.Index(p.peers, remote.id); i >= 0 {
			p.peers = slices.Delete(p.peers, i, i+1)
		} else if len(p.peers) >= maxPeers {
			p.peers = p.peers[1:]
		}
		p.peers = append(p.peers, remote.id)
	}
}

// programList is the busiest programs, with rates brought up to now. Peers that
// have left the map are dropped from each.
func (e *Engine) programList(now time.Time, dt float64) []model.Program {
	if e.cfg.Programs == nil {
		return nil
	}
	out := make([]model.Program, 0, len(e.progs))
	for name, p := range e.progs {
		if now.Sub(p.last) > programIdle {
			delete(e.progs, name)
			continue
		}
		if dt > 0 {
			p.bps += (float64(p.winBytes)/dt - p.bps) * 0.5
			if p.bps < 1 {
				p.bps = 0
			}
			p.winBytes = 0
		}
		p.peers = slices.DeleteFunc(p.peers, func(id string) bool { return e.hosts[id] == nil })
		out = append(out, model.Program{Name: name, Up: p.up, Down: p.down, BPS: round(p.bps),
			Idle: idleSeconds(now, p.last), Peers: slices.Clone(p.peers)})
	}
	slices.SortFunc(out, func(a, b model.Program) int {
		switch {
		case a.Up+a.Down != b.Up+b.Down:
			if a.Up+a.Down > b.Up+b.Down {
				return -1
			}
			return 1
		case a.Name < b.Name:
			return -1
		}
		return 1
	})
	return out[:min(len(out), programShown)]
}

func idleSeconds(now, t time.Time) float64 { return round(max(0, now.Sub(t).Seconds())) }
