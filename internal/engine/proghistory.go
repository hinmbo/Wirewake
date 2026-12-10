package engine

import (
	"slices"
	"strings"
	"time"

	"wirewake/internal/model"
)

const (
	maxKnownPrograms = 256
	// programLearn is how long the list of programs only grows quietly, since
	// at first every program that has not happened to talk yet looks new.
	programLearn  = 24 * time.Hour
	programSaveIn = 5 * time.Minute
	weekShown     = 12
)

// KnownProgram is a program on this computer that has used the network, with
// its traffic by the hour for the past week.
type KnownProgram struct {
	Name        string
	First, Last time.Time
	Usage       Usage
}

// ProgramWeek is one program's traffic over the past seven days.
type ProgramWeek struct {
	Name  string
	Bytes uint64
	Last  time.Time
}

// recordProgram adds traffic to a program's history, and raises the alert if
// this is the first time it has been seen and that alert is on.
func (e *Engine) recordProgram(name string, ts time.Time, n uint64) {
	kp := e.kprogs[name]
	if kp == nil {
		if len(e.kprogs) >= maxKnownPrograms {
			return
		}
		kp = &KnownProgram{Name: name, First: ts}
		e.kprogs[name] = kp
		if e.rules.Program && e.learned && !e.held && !e.progSince.IsZero() && ts.Sub(e.progSince) >= programLearn {
			e.alert(model.Alert{Time: unix(ts), Program: name})
		}
	}
	kp.Last = ts
	kp.Usage.Add(HourOf(ts), n)
	e.progDirty = true
}

// savePrograms hands the list to the caller now and then, or at once if force.
func (e *Engine) savePrograms(now time.Time, force bool) {
	if !e.progDirty || e.cfg.SavePrograms == nil || (!force && !e.progSaved.IsZero() && now.Sub(e.progSaved) < programSaveIn) {
		return
	}
	list := make([]KnownProgram, 0, len(e.kprogs))
	for _, kp := range e.kprogs {
		list = append(list, KnownProgram{Name: kp.Name, First: kp.First, Last: kp.Last, Usage: slices.Clone(kp.Usage)})
	}
	slices.SortFunc(list, func(a, b KnownProgram) int { return strings.Compare(a.Name, b.Name) })
	e.progDirty, e.progSaved = false, now
	e.cfg.SavePrograms(list, e.progSince)
}

// dropStalePrograms forgets programs not heard from for as long as devices are
// kept, so a renamed or removed one does not stay for ever.
func (e *Engine) dropStalePrograms(now time.Time) {
	for name, kp := range e.kprogs {
		if !kp.Last.IsZero() && now.Sub(kp.Last) > e.cfg.ForgetAfter {
			delete(e.kprogs, name)
			e.progDirty = true
		}
	}
}

// ProgramWeek is the programs by what they moved in the past seven days,
// busiest first. Call it on the engine goroutine.
func (e *Engine) ProgramWeek() []ProgramWeek {
	cut := HourOf(e.current) - UsageHours
	var out []ProgramWeek
	for _, kp := range e.kprogs {
		var total uint64
		for _, h := range kp.Usage {
			if h.Hour > cut {
				total += h.Bytes
			}
		}
		if total > 0 {
			out = append(out, ProgramWeek{Name: kp.Name, Bytes: total, Last: kp.Last})
		}
	}
	slices.SortFunc(out, func(a, b ProgramWeek) int {
		if a.Bytes != b.Bytes {
			if a.Bytes > b.Bytes {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out[:min(len(out), weekShown)]
}
