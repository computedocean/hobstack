// Package agentnames holds the funny names proposed for new agents (one per line in names.txt; the same
// list as static/js/agent-names.js, kept equal by a test). The wizard's analyst picks its names from it.
package agentnames

import (
	_ "embed"
	"math/rand/v2"
	"strings"
)

//go:embed names.txt
var raw string

// All returns every name, in the file's order.
func All() []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		if n := strings.TrimSpace(line); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// Pick returns up to n random names that are not in taken (compared without case).
func Pick(n int, taken []string) []string {
	used := map[string]bool{}
	for _, t := range taken {
		used[strings.ToLower(strings.TrimSpace(t))] = true
	}
	var free []string
	for _, name := range All() {
		if !used[strings.ToLower(name)] {
			free = append(free, name)
		}
	}
	rand.Shuffle(len(free), func(i, j int) { free[i], free[j] = free[j], free[i] })
	if len(free) > n {
		free = free[:n]
	}
	return free
}
