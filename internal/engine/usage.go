package engine

import (
	"fmt"
	"math"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wirewake/internal/dissect"
	"wirewake/internal/model"
)

// UsageHours is how long each device's hourly traffic is kept.
const UsageHours = 7 * 24

// HourUse is the traffic to and from a device in one clock hour.
type HourUse struct {
	Hour  int64 // Unix hours
	Bytes uint64
}

// Usage is a device's traffic by the hour, oldest first.
type Usage []HourUse

// HourOf is the hour a moment falls in.
func HourOf(t time.Time) int64 { return t.Unix() / 3600 }

// Add counts traffic in an hour and forgets what is more than a week older.
func (u *Usage) Add(hour int64, n uint64) {
	i := sort.Search(len(*u), func(i int) bool { return (*u)[i].Hour >= hour })
	if i < len(*u) && (*u)[i].Hour == hour {
		(*u)[i].Bytes += n
	} else {
		*u = slices.Insert(*u, i, HourUse{hour, n})
	}
	cut := (*u)[len(*u)-1].Hour - UsageHours
	for len(*u) > 0 && (*u)[0].Hour <= cut {
		*u = (*u)[1:]
	}
}

// At is the traffic in one hour.
func (u Usage) At(hour int64) uint64 {
	if i := sort.Search(len(u), func(i int) bool { return u[i].Hour >= hour }); i < len(u) && u[i].Hour == hour {
		return u[i].Bytes
	}
	return 0
}

// String is "hour:bytes,hour:bytes", for the saved list.
func (u Usage) String() string {
	parts := make([]string, len(u))
	for i, h := range u {
		parts[i] = strconv.FormatInt(h.Hour, 10) + ":" + strconv.FormatUint(h.Bytes, 10)
	}
	return strings.Join(parts, ",")
}

// ParseUsage reads String's output, ignoring anything it cannot make sense of.
func ParseUsage(text string) Usage {
	var u Usage
	for _, part := range strings.Split(text, ",") {
		h, b, ok := strings.Cut(part, ":")
		hour, err1 := strconv.ParseInt(h, 10, 64)
		n, err2 := strconv.ParseUint(b, 10, 64)
		if ok && err1 == nil && err2 == nil && hour > 0 {
			u.Add(hour, n)
		}
	}
	return u
}

// Rules are the extra alerts the user can switch on. All are off at first.
type Rules struct {
	NewBusy bool // a new device sends a lot to the internet soon after it appears
	Usage   bool // a watched device is far busier than usual
	Night   bool // a device that is quiet overnight is not
	Program bool // a program uses the network for the first time
}

// The limits behind the rules. They are deliberately plain, and not settings.
const (
	newWindow     = 10 * time.Minute // "soon after it appears"
	newBusyBytes  = 256 << 10        // sent to the internet in that time
	usageFactor   = 5                // times its usual traffic
	usageFloor    = 20 << 20         // bytes this hour, below which nothing is busy
	usageMinHours = 12               // hours of history needed to know what is usual
	usageAfter    = 10 * time.Minute // into the hour before judging it
	nightEnds     = 6                // o'clock; the night starts at midnight
	nightQuiet    = 2 << 20          // bytes in a night that count as quiet
	nightNoisy    = 5 << 20          // bytes so far tonight that are not
	nightMinSeen  = 3                // nights watched before "usually quiet" means anything
)

// Cool-downs, so that one cause is one alert.
var cooldown = map[string]time.Duration{"newbusy": 24 * time.Hour, "usage": 6 * time.Hour, "night": 8 * time.Hour}

// SetRules changes which extra alerts are on. Call it on the engine goroutine.
func (e *Engine) SetRules(r Rules) { e.rules = r }

type tally struct {
	bytes, ext uint64 // all traffic, and what was with the internet
	age        int    // ticks it has waited for its device to be known
}

// account counts a packet toward the devices on either end of it.
func (e *Engine) account(r dissect.Record) {
	add := func(m dissect.MAC, other netip.Addr) {
		if !m.IsUnicast() {
			return
		}
		t := e.use[m]
		if t == nil {
			if len(e.use) >= maxKnown {
				return
			}
			t = &tally{}
			e.use[m] = t
		}
		t.bytes += uint64(r.Length)
		if other.IsValid() && e.zoneFor(other) == model.ZoneWAN {
			t.ext += uint64(r.Length)
		}
	}
	add(r.SrcMAC, r.DstIP)
	add(r.DstMAC, r.SrcIP)
}

// flushUsage moves what was counted since the last tick into each device's
// hours, and returns the devices that moved.
func (e *Engine) flushUsage(now time.Time) []string {
	var touched []string
	hour := HourOf(now)
	for m, t := range e.use {
		k := e.known[m.String()]
		if k == nil {
			if t.age++; t.age > 50 { // not a device that will be known
				delete(e.use, m)
			}
			continue
		}
		if t.bytes > 0 {
			k.Usage.Add(hour, t.bytes)
			e.unsaved = true
		}
		if !k.First.IsZero() && now.Sub(k.First) <= newWindow {
			e.external[k.MAC] += t.ext // only a young device's first minutes matter
		}
		touched = append(touched, k.MAC)
		delete(e.use, m)
	}
	slices.Sort(touched)
	return touched
}

func (e *Engine) zone() *time.Location {
	if e.cfg.Zone != nil {
		return e.cfg.Zone
	}
	return time.Local
}

// listenedHour reports that the program was listening at some time in the hour.
func (e *Engine) listenedHour(hour int64) bool {
	per := int64(time.Hour / SlotLength)
	for n := hour * per; n < (hour+1)*per; n++ {
		if e.listened.Has(n) {
			return true
		}
	}
	return false
}

// checkRules raises the extra alerts that are on, for devices that just moved.
func (e *Engine) checkRules(now time.Time, touched []string) {
	if e.rules == (Rules{}) {
		return
	}
	raise := func(rule string, k *Known, detail string) {
		key := rule + ":" + k.MAC
		if last, ok := e.fired[key]; ok && now.Sub(last) < cooldown[rule] {
			return
		}
		e.fired[key] = now
		e.dirty = true
		var hostID string
		var random bool
		if hw, err := net.ParseMAC(k.MAC); err == nil && len(hw) == 6 {
			for id, h := range e.hosts {
				if slices.Contains(h.macs, dissect.MAC(hw)) {
					hostID = id
					break
				}
			}
			random = hw[0]&2 != 0
		}
		e.alert(model.Alert{Time: unix(now), HostID: hostID, MAC: k.MAC, Random: random, Rule: rule, Detail: detail})
	}
	for _, mac := range touched {
		k := e.known[mac]
		if k == nil {
			continue
		}
		if e.rules.NewBusy && !k.First.IsZero() && now.Sub(k.First) <= newWindow && e.external[mac] >= newBusyBytes {
			raise("newbusy", k, fmt.Sprintf("Sent %s to the internet in its first %d minutes.", BytesText(e.external[mac]), int(newWindow.Minutes())))
		}
		if e.rules.Usage && k.Watch {
			e.checkUsage(now, k, raise)
		}
		if e.rules.Night {
			e.checkNight(now, k, raise)
		}
	}
}

func (e *Engine) checkUsage(now time.Time, k *Known, raise func(string, *Known, string)) {
	hour := HourOf(now)
	cur := k.Usage.At(hour)
	elapsed := now.Sub(time.Unix(hour*3600, 0))
	if elapsed < usageAfter || cur < usageFloor {
		return
	}
	var sum float64
	var n int
	for _, h := range k.Usage {
		if h.Hour < hour && h.Bytes > 0 {
			sum += float64(h.Bytes)
			n++
		}
	}
	if n < usageMinHours {
		return
	}
	usual, projected := sum/float64(n), float64(cur)*3600/elapsed.Seconds()
	if projected >= usageFactor*usual {
		raise("usage", k, fmt.Sprintf("About %s an hour right now, %d times its usual %s.",
			BytesText(uint64(projected)), int(math.Round(projected/usual)), BytesText(uint64(usual))))
	}
}

func (e *Engine) checkNight(now time.Time, k *Known, raise func(string, *Known, string)) {
	loc := e.zone()
	lt := now.In(loc)
	if lt.Hour() >= nightEnds {
		return
	}
	midnight := time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, loc)
	var tonight uint64
	for h := HourOf(midnight); h <= HourOf(now); h++ {
		tonight += k.Usage.At(h)
	}
	if tonight < nightNoisy {
		return
	}
	// Quiet means most of the nights watched in the past week were.
	var watched, quiet int
	for d := 1; d <= 7; d++ {
		start := HourOf(midnight.AddDate(0, 0, -d))
		var bytes uint64
		seen := 0
		for h := start; h < start+nightEnds; h++ {
			bytes += k.Usage.At(h)
			if e.listenedHour(h) {
				seen++
			}
		}
		if seen >= nightEnds-2 {
			watched++
			if bytes < nightQuiet {
				quiet++
			}
		}
	}
	if watched >= nightMinSeen && quiet*4 >= watched*3 {
		raise("night", k, fmt.Sprintf("Moved %s overnight. It is usually quiet then.", BytesText(tonight)))
	}
}

// BytesText is a size in words the page also uses: powers of 1000.
func BytesText(n uint64) string {
	f, unit := float64(n), "B"
	for _, u := range []string{"kB", "MB", "GB", "TB"} {
		if f < 1000 {
			break
		}
		f /= 1000
		unit = u
	}
	if unit == "B" || f >= 100 {
		return fmt.Sprintf("%.0f %s", f, unit)
	}
	return fmt.Sprintf("%.1f %s", f, unit)
}
