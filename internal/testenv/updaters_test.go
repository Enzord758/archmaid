package testenv

import (
	"slices"
	"testing"

	"github.com/Enzord758/archmaid/internal/updaters"
)

// TestEveryUpdaterBinaryTrapped: a registry entry's binary is trapped the
// moment the entry exists, unless UpdaterAllowed names it with a reason.
func TestEveryUpdaterBinaryTrapped(t *testing.T) {
	for _, b := range updaters.Binaries() {
		reason, allowed := UpdaterAllowed[b]
		trapped := slices.Contains(Trapped, b)
		switch {
		case allowed && trapped:
			t.Errorf("%s is both allowlisted and trapped", b)
		case allowed && reason == "":
			t.Errorf("%s is allowlisted without a reason", b)
		case !allowed && !trapped:
			t.Errorf("%s (registry binary) is neither trapped nor allowlisted", b)
		}
	}
	for b := range UpdaterAllowed {
		if !slices.Contains(updaters.Binaries(), b) {
			t.Errorf("allowlist entry %s is not a registry binary any more", b)
		}
	}
	for _, b := range []string{"flatpak", "dms", "gh"} {
		if !slices.Contains(Trapped, b) {
			t.Errorf("%s must be trapped", b)
		}
	}
}
