package main

import (
	"os"
	"path/filepath"
	"strings"

	"wirewake/internal/engine"
)

const rulesFile = "rules.txt"

// ruleNames are the extra alerts, in the order the page lists them.
var ruleNames = []string{"newbusy", "usage", "night", "program"}

// loadRules reads the switched-on rules, one name a line. A missing file has none.
func loadRules(dir string) engine.Rules {
	var r engine.Rules
	if dir == "" {
		return r
	}
	data, _ := os.ReadFile(filepath.Join(dir, rulesFile))
	for _, line := range strings.Fields(string(data)) {
		setRule(&r, line, true)
	}
	return r
}

// setRule turns a rule on or off by name; it reports whether the name is one.
func setRule(r *engine.Rules, name string, on bool) bool {
	switch name {
	case "newbusy":
		r.NewBusy = on
	case "usage":
		r.Usage = on
	case "night":
		r.Night = on
	case "program":
		r.Program = on
	default:
		return false
	}
	return true
}

// saveRules writes the rules that are on.
func saveRules(dir string, r engine.Rules) error {
	if dir == "" {
		return nil
	}
	var b strings.Builder
	for _, n := range ruleNames {
		var t engine.Rules
		setRule(&t, n, true)
		if (t.NewBusy && r.NewBusy) || (t.Usage && r.Usage) || (t.Night && r.Night) || (t.Program && r.Program) {
			b.WriteString(n + "\n")
		}
	}
	return writeFile(filepath.Join(dir, rulesFile), b.String())
}
