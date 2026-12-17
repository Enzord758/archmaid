package driver

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/engine"
)

// TestColourReachesTheChildren: a whole Full Cleanup on the real Driver
// (the GUI's polkit path, fullCleanupRig) starts the system update and the AUR
// cache step with --color always, as actions/colour.go asks, and sets no
// colour variable in archmaid's own environment; with NO_COLOR set neither
// child gets its switch. The yay shim colours its update line only when it
// got the switch (as yay does into a pipe), and that colour reaches the
// OutputChunk intact.
func TestColourReachesTheChildren(t *testing.T) {
	for _, noColour := range []string{"", "1"} {
		t.Run("NO_COLOR="+noColour, func(t *testing.T) {
			r, calls := fullCleanupRig(t, grantedStream(t))
			t.Setenv("NO_COLOR", noColour) // after the rig, which clears it
			dir := filepath.Dir(calls)
			yay := "#!/bin/sh\n" +
				"echo \"$*\" >> '" + filepath.Join(dir, "yay.log") + "'\n" +
				"case \" $* \" in *' -Syu '*) ;; *) echo yay cleaned; exit 0 ;; esac\n" +
				"case \" $* \" in *' --color always '*) printf '\\033[1;32mupdated\\033[0m\\n' ;; *) echo updated ;; esac\n"
			if err := os.WriteFile(filepath.Join(dir, "yay"), []byte(yay), 0o700); err != nil {
				t.Fatal(err)
			}
			evs := r.run(actions.IDFullCleanup, func(ev engine.Event) engine.Command {
				if c, ok := ev.(engine.NeedsConfirm); ok {
					return engine.Confirm{Prompt: c.ID, Yes: true}
				}
				return nil
			})

			wantUpd := "-Syu --noconfirm --cleanmenu=false --diffmenu=false --editmenu=false" + yayPins + " --color always"
			wantYay, wantLine := "-Sc --aur --noconfirm --color always", "\x1b[1;32mupdated\x1b[0m"
			if noColour != "" {
				wantUpd = "-Syu --noconfirm --cleanmenu=false --diffmenu=false --editmenu=false" + yayPins
				wantYay, wantLine = "-Sc --aur --noconfirm", "updated"
			}
			if got := readFileLines(t, filepath.Join(dir, "yay.log")); !slices.Equal(got, []string{wantUpd, wantYay}) {
				t.Errorf("yay ran %q, want %q", got, []string{wantUpd, wantYay})
			}
			var out []string
			for _, ev := range evs {
				if c, ok := ev.(engine.OutputChunk); ok {
					out = append(out, c.Lines...)
				}
			}
			if !slices.Contains(out, wantLine) {
				t.Errorf("output %q, want the update's %q", out, wantLine)
			}
			if v, set := os.LookupEnv("CLICOLOR_FORCE"); set {
				t.Errorf("archmaid's own environment has CLICOLOR_FORCE=%q", v)
			}
			if strings.Contains(strings.Join(pkexecCalls(t, calls), "\n"), "color") {
				t.Errorf("the root helper's call got a colour switch: %q", pkexecCalls(t, calls))
			}
		})
	}
}
