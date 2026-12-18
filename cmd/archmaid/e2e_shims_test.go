package main

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Enzord758/archmaid/internal/updaters"
)

// shArray is run.sh's NAME=(a b c) array, with every later NAME+=(d e) line
// (one per ticket, so that parallel tasks never edit the same line).
func shArray(t *testing.T, script, name string) []string {
	t.Helper()
	ms := regexp.MustCompile(`(?m)^`+name+`\+?=\(([^)]*)\)`).FindAllStringSubmatch(script, -1)
	if ms == nil {
		t.Fatalf("run.sh has no %s=(...)", name)
	}
	var out []string
	for _, m := range ms {
		out = append(out, strings.Fields(m[1])...)
	}
	return out
}

// TestE2EUpdaterShimsMatchRegistry: every program the updater registry runs
// or looks for has a shim in the e2e harness (UPDATER_SHIMS, or SHIMMED for
// the ones it shares with the system update), and UPDATER_SHIMS names only
// registry programs: a tape's run never reaches the machine's own flatpak,
// git, dms, gh or zsh, and the list does not rot when the registry changes.
func TestE2EUpdaterShimsMatchRegistry(t *testing.T) {
	b, err := os.ReadFile("e2e/run.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(b)
	shimmed := shArray(t, script, "SHIMMED")
	var want []string
	for _, n := range updaters.Binaries() {
		if !slices.Contains(shimmed, n) {
			want = append(want, n)
		}
	}
	got := slices.Clone(shArray(t, script, "UPDATER_SHIMS"))
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("run.sh's UPDATER_SHIMS = %v, want the registry's programs not in SHIMMED: %v", got, want)
	}
}
