package main

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"wirewake/internal/engine"
	"wirewake/internal/procnet"
)

const programsFile = "programs.txt"

// sinceMark is the line giving when the list of programs was started.
const sinceMark = "# since "

// useKnownPrograms loads the programs seen before from path into cfg, and
// keeps the file updated. A line is a quoted program name, then first and last
// seen as Unix times, then its traffic by the hour.
func useKnownPrograms(cfg *engine.Config, path string) {
	if f, err := os.Open(path); err == nil {
		s := bufio.NewScanner(f)
		for s.Scan() {
			line := s.Text()
			if v, ok := strings.CutPrefix(line, sinceMark); ok {
				if t, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && t > 0 {
					cfg.ProgramsSince = time.Unix(t, 0)
				}
				continue
			}
			if kp, ok := parseProgram(line); ok {
				cfg.KnownPrograms = append(cfg.KnownPrograms, kp)
			}
		}
		f.Close()
	} else if !os.IsNotExist(err) {
		log.Printf("programs: %v", err)
	}
	cfg.SavePrograms = func(list []engine.KnownProgram, since time.Time) {
		if err := writeFile(path, formatPrograms(list, since)); err != nil {
			log.Printf("programs: %v", err)
		}
	}
}

func parseProgram(line string) (engine.KnownProgram, bool) {
	c := strings.Split(line, "\t")
	if len(c) < 3 {
		return engine.KnownProgram{}, false
	}
	name, err := strconv.Unquote(c[0])
	first, e1 := strconv.ParseInt(c[1], 10, 64)
	last, e2 := strconv.ParseInt(c[2], 10, 64)
	if err != nil || e1 != nil || e2 != nil || name == "" || name != procnet.Clean(name) {
		return engine.KnownProgram{}, false
	}
	kp := engine.KnownProgram{Name: name, First: time.Unix(first, 0), Last: time.Unix(last, 0)}
	if len(c) > 3 {
		kp.Usage = engine.ParseUsage(c[3])
	}
	return kp, true
}

func formatPrograms(list []engine.KnownProgram, since time.Time) string {
	var b strings.Builder
	if !since.IsZero() {
		fmt.Fprintf(&b, "%s%d\n", sinceMark, since.Unix())
	}
	for _, kp := range list {
		fmt.Fprintf(&b, "%s\t%d\t%d\t%s\n", strconv.Quote(kp.Name), kp.First.Unix(), kp.Last.Unix(), kp.Usage)
	}
	return b.String()
}
