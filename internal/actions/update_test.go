package actions

import (
	"context"
	"slices"
	"testing"

	"github.com/Enzord758/archmaid/internal/aurhelper"
	"github.com/Enzord758/archmaid/internal/logstore"
	"github.com/Enzord758/archmaid/internal/steps"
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
	yay := []string{"yay", "-Syu", "--noconfirm", "--cleanmenu=false", "--diffmenu=false", "--editmenu=false"}
	paru := []string{"paru", "-Syu", "--noconfirm", "--skipreview", "--noupgrademenu"}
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
