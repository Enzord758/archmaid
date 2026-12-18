package actions

import (
	"context"
	"slices"
	"testing"

	"github.com/Enzord758/archmaid/internal/aurhelper"
	"github.com/Enzord758/archmaid/internal/logstore"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/steps"
	"github.com/Enzord758/archmaid/internal/sysbin"
)

func updateStepOf(t *testing.T, id string, env Env) steps.Step {
	t.Helper()
	a, ok := ByID(id)
	if !ok {
		t.Fatalf("no action %q", id)
	}
	var found []steps.Step
	for _, s := range a.Steps(env) {
		if s.ID == steps.IDUpdate {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s: %d update steps, want 1", id, len(found))
	}
	return found[0]
}

// TestUpdateArgvPerHelper: the system update is the AUR helper's -Syu with
// every menu that could wait for input switched off, or `sudo pacman -Syu`
// without a helper; the same in Full Cleanup and in Update system, under
// sudo and under polkit, with the colour switch last (none under NO_COLOR).
func TestUpdateArgvPerHelper(t *testing.T) {
	// The helpers' programs are pinned on the command line, after the menu
	// flags (privilege.HelperPins, with the sudo given by Env.HelperSudo).
	const sudo = "/run/user/1000/archmaid/wrap/wrapper"
	yayPins, _ := privilege.HelperPins("yay", sudo)
	paruPins, _ := privilege.HelperPins("paru", sudo)
	yay := append([]string{"yay", "-Syu", "--noconfirm", "--cleanmenu=false", "--diffmenu=false", "--editmenu=false"}, yayPins...)
	paru := append([]string{"paru", "-Syu", "--noconfirm", "--skipreview", "--noupgrademenu"}, paruPins...)
	pacman := []string{"sudo", "pacman", "-Syu", "--noconfirm"}
	for _, c := range []struct {
		name   string
		helper aurhelper.Helper
		want   []string
	}{
		{"yay", aurhelper.Helper{Name: aurhelper.Yay}, yay},
		{"paru", aurhelper.Helper{Name: aurhelper.Paru}, paru},
		{"no helper", aurhelper.Helper{}, pacman},
	} {
		for _, noColour := range []string{"", "1"} {
			t.Setenv("NO_COLOR", noColour)
			want := slices.Clone(c.want)
			if noColour == "" {
				want = append(want, "--color", "always")
			}
			for _, id := range []string{IDFullCleanup, IDUpdate, IDTopgrade} {
				for _, polkit := range []bool{false, true} {
					env := testEnv(true)
					env.Polkit = polkit
					env.PlanOrphans = func(context.Context) (steps.OrphanPlan, error) { return testPlan, nil }
					env.AURHelper = func() aurhelper.Helper { return c.helper }
					env.HelperSudo = func() string { return sudo }
					s := updateStepOf(t, id, env)
					if !slices.Equal(s.Argv, want) {
						t.Errorf("%s/%s polkit=%v NO_COLOR=%q: argv %q, want %q", c.name, id, polkit, noColour, s.Argv, want)
					}
					if !s.NeedsPriv || s.Verb != "" || s.Run != nil || s.Env != nil || !s.AlwaysLog ||
						s.Category != logstore.Update || s.Title != "Updating system…" || s.LogLabel != "System updated" {
						t.Errorf("%s/%s polkit=%v: step %+v", c.name, id, polkit, s)
					}
				}
			}
		}
	}
}

// TestUpdateStepKeepsItsPlace: the audit is directly in front of it, and
// under polkit it stays where it was, right after the audit and ahead of the
// orphan probe and the helper's one root call; hyprpm stays last.
func TestUpdateStepKeepsItsPlace(t *testing.T) {
	for _, polkit := range []bool{false, true} {
		env := testEnv(true)
		env.Polkit = polkit
		env.PlanOrphans = func(context.Context) (steps.OrphanPlan, error) { return testPlan, nil }
		a, _ := ByID(IDFullCleanup)
		got := ids(a.Steps(env))
		if len(got) < 4 || got[0] != steps.IDAURAudit || got[1] != steps.IDUpdate || got[len(got)-1] != steps.IDHyprpm {
			t.Errorf("polkit=%v: queue %v, want audit, update ... hyprpm", polkit, got)
		}
		if polkit && got[2] != steps.IDOrphansProbe {
			t.Errorf("polkit: queue %v, want the orphan probe right after the update", got)
		}
		up, _ := ByID(IDUpdate)
		if got := ids(up.Steps(env)); !slices.Equal(got, []string{steps.IDAURAudit, steps.IDUpdate}) {
			t.Errorf("Update system: %v", got)
		}
	}
}

// TestTopgradeIsAnAliasOfUpdate: old callers (the DMS widget, last-run.json
// records, a front end that still starts it) name the action "topgrade":
// ByID finds the update action, whose own ID is the new one, so a run that
// is started with the old name is recorded with the new.
func TestTopgradeIsAnAliasOfUpdate(t *testing.T) {
	if IDUpdate != "update" || IDTopgrade != "topgrade" {
		t.Fatalf("ids: %q %q", IDUpdate, IDTopgrade)
	}
	old, ok := ByID(IDTopgrade)
	if !ok || old.ID != IDUpdate || old.Label != "Update system" || old.Steps == nil {
		t.Fatalf("ByID(topgrade) = %+v, %v", old, ok)
	}
	nu, _ := ByID(IDUpdate)
	if nu.Label != old.Label || nu.Gate != old.Gate {
		t.Errorf("the alias is a different action: %+v vs %+v", old, nu)
	}
	if Canonical(IDTopgrade) != IDUpdate || Canonical(IDUpdate) != IDUpdate || Canonical(IDFullCleanup) != IDFullCleanup || Canonical("") != "" {
		t.Error("Canonical resolves wrongly")
	}
	for _, a := range Menu {
		if a.ID == IDTopgrade {
			t.Errorf("the alias is a menu entry: %+v", a)
		}
	}
}

// TestUpdatePinsAndDefaultSudo: the pins carry exactly the given sudo; without
// Env.HelperSudo it is sysbin's (made absolute for a test or e2e build's bare
// name); no helper, no pins.
func TestUpdatePinsAndDefaultSudo(t *testing.T) {
	env := testEnv(true)
	env.AURHelper = func() aurhelper.Helper { return aurhelper.Helper{Name: aurhelper.Yay} }
	got := updateStepOf(t, IDUpdate, env).Argv
	if i := slices.Index(got, "--sudo"); i < 0 || got[i+1] != "/usr/bin/"+sysbin.Sudo || got[i+2] != "--sudoflags" || got[i+3] != "-A" {
		t.Errorf("default pins: %q", got)
	}
	env.HelperSudo = func() string { return "" } // asks for nothing: the default
	if got2 := updateStepOf(t, IDUpdate, env).Argv; !slices.Equal(got, got2) {
		t.Errorf("empty HelperSudo: %q vs %q", got2, got)
	}
	env.HelperSudo = func() string { return "/x/sudo" }
	if got := updateStepOf(t, IDUpdate, env).Argv; got[slices.Index(got, "--sudo")+1] != "/x/sudo" {
		t.Errorf("given sudo: %q", got)
	}
	env.AURHelper = func() aurhelper.Helper { return aurhelper.Helper{} }
	if got := updateStepOf(t, IDUpdate, env).Argv; slices.Contains(got, "--sudo") {
		t.Errorf("no helper, yet pins: %q", got)
	}
}

// TestUpdatePinsNFlagWithoutAskpass: with no askpass wired up the helper's sudo
// is pinned to -n (fails cleanly without a ticket), never -A, which would
// fall back to a graphical askpass program sudo.conf names; with one, -A.
func TestUpdatePinsNFlagWithoutAskpass(t *testing.T) {
	for _, noAskpass := range []bool{false, true} {
		for _, helper := range []string{aurhelper.Yay, aurhelper.Paru} {
			env := testEnv(true)
			env.AURHelper = func() aurhelper.Helper { return aurhelper.Helper{Name: helper} }
			env.HelperNoAskpass = func() bool { return noAskpass }
			s := updateStepOf(t, IDUpdate, env)
			i := slices.Index(s.Argv, "--sudoflags")
			want := "-A"
			if noAskpass {
				want = "-n"
			}
			if i < 0 || s.Argv[i+1] != want {
				t.Errorf("%s noAskpass=%v: %q, want --sudoflags %s", helper, noAskpass, s.Argv, want)
			}
		}
	}
}
