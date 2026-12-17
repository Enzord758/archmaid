package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestGUISettingsCards: the Settings cards (P8 row 15). Choose… applies
// the Launcher's folder as a typed one is; the log card asks for the state
// dir. Nothing is opened for real (the harness's recordLauncher).
func TestGUISettingsCards(t *testing.T) {
	needDisplay(t)
	home, cfg, state, typed, chosen := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	rep, _ := child(t, "settings", "HOME="+home, "XDG_CONFIG_HOME="+cfg, "ARCHMAID_GUI_STATE="+state,
		"ARCHMAID_GUI_DL="+typed, "ARCHMAID_GUI_CHOOSE="+chosen)

	if len(rep.DlErrors) != 3 || !strings.Contains(rep.DlErrors[0], "home") || rep.DlErrors[1] != "" || rep.DlErrors[2] != "" {
		t.Errorf("folder errors %q: want home refused, then the typed and the chosen folder kept", rep.DlErrors)
	}
	if want := fmt.Sprintf("dry=true downloads=%q", chosen); len(rep.DriverOpts) != 2 || rep.DriverOpts[1] != want {
		t.Errorf("drivers %q, want the run's with %s", rep.DriverOpts, want)
	}
	want := []string{"choose " + typed, "folder " + state}
	if !slices.Equal(rep.Launched, want) {
		t.Errorf("launched\n%q\nwant\n%q", rep.Launched, want)
	}
	// The About line names the build: no link-time version in a test
	// binary, so the VCS stamp or "unknown" follows the prefix.
	if !strings.HasPrefix(rep.About, "About: archmaid ") || len(rep.About) <= len("About: archmaid ") {
		t.Errorf("About line %q", rep.About)
	}
	if rep.Problem != "" {
		t.Errorf("problem %q", rep.Problem)
	}
}
