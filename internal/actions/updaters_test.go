package actions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/logstore"
	"github.com/Enzord758/archmaid/internal/steps"
	"github.com/Enzord758/archmaid/internal/updaters"
)

// updaterRig is a scratch machine for the updater steps: a PATH folder of
// empty executables (detection only stats), a home with the folders flatpak
// and Oh My Zsh look for, a config, and a recording fake probe.
type updaterRig struct {
	t      *testing.T
	bin    string
	home   string
	cfg    updaters.Config
	cfgErr error
	probe  map[string]struct {
		exit int
		out  string
		err  error
	}
	probed [][]string
}

func newUpdaterRig(t *testing.T, bins ...string) *updaterRig {
	t.Helper()
	r := &updaterRig{t: t, bin: t.TempDir(), home: t.TempDir()}
	for _, b := range bins {
		r.install(b)
	}
	return r
}

func (r *updaterRig) install(name string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *updaterRig) mkdir(rel string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Join(r.home, rel), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *updaterRig) env() Env {
	e := testEnv(false)
	e.Updaters = &UpdaterSource{
		Detect: func() updaters.DetectEnv {
			return updaters.DetectEnv{Path: r.bin, Home: r.home, Getenv: func(string) string { return "" }, Stat: os.Stat}
		},
		Config: func() (updaters.Config, error) { return r.cfg, r.cfgErr },
		Probe: func(_ context.Context, argv []string) (int, string, error) {
			r.probed = append(r.probed, argv)
			p, ok := r.probe[strings.Join(argv, " ")]
			if !ok {
				return 0, "", nil
			}
			return p.exit, p.out, p.err
		},
	}
	return e
}

func updaterIDs(q []steps.Step) []string {
	var out []string
	for _, s := range q {
		if strings.HasPrefix(s.ID, "updater") {
			out = append(out, s.ID)
		}
	}
	return out
}

func stepByID(t *testing.T, q []steps.Step, id string) steps.Step {
	t.Helper()
	for _, s := range q {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no step %q in %v", id, ids(q))
	return steps.Step{}
}

// TestUpdatersRunAfterTheUpdateInBothQueues: the detected, enabled updaters
// are steps right behind the system update, in Update system and in Full
// Cleanup (sudo and polkit), grouped by category, with nothing else moved.
func TestUpdatersRunAfterTheUpdateInBothQueues(t *testing.T) {
	r := newUpdaterRig(t, "flatpak", "gh", "git")
	r.mkdir(".local/share/flatpak/app")
	r.mkdir(".local/share/gh/extensions")
	r.cfg = updaters.Config{GitRepos: []string{"/repo/a", "/repo/b"}}
	want := []string{"updater-flatpak-user", "updater-gh-extensions-gate", "updater-git-repos-1", "updater-git-repos-2"}
	for _, polkit := range []bool{false, true} {
		env := r.env()
		env.Polkit = polkit
		env.PlanOrphans = func(context.Context) (steps.OrphanPlan, error) { return testPlan, nil }
		for _, id := range []string{IDUpdate, IDTopgrade, IDFullCleanup} {
			a, _ := ByID(id)
			q := a.Steps(env)
			if got := updaterIDs(q); !slices.Equal(got, want) {
				t.Errorf("%s polkit=%v: updater steps %v, want %v", id, polkit, got, want)
			}
			u := slices.IndexFunc(q, func(s steps.Step) bool { return s.ID == steps.IDUpdate })
			if u < 0 || !slices.Equal(ids(q[u+1:u+1+len(want)]), want) {
				t.Errorf("%s polkit=%v: updaters are not right behind the update: %v", id, polkit, ids(q))
			}
			if id == IDFullCleanup && polkit {
				// the root helper's consecutive steps stay consecutive
				for i, s := range q {
					if s.Combine != "" && i+1 < len(q) && q[i+1].Combine == "" && i+1 != len(q)-1 {
						t.Errorf("combined steps are no longer consecutive: %v", ids(q))
					}
				}
			}
		}
	}
	a, _ := ByID(IDUpdate)
	if got := ids(a.Steps(r.env())); got[0] != steps.IDAURAudit || got[1] != steps.IDUpdate || len(got) != 2+len(want) {
		t.Errorf("Update system: %v", got)
	}
	// no source: no updater steps at all, the queue is what it was
	if got := ids(a.Steps(testEnv(false))); !slices.Equal(got, []string{steps.IDAURAudit, steps.IDUpdate}) {
		t.Errorf("Env.Updaters nil: %v", got)
	}
}

// TestUpdaterStepsAreUserLevel: no updater step is NeedsPriv or SudoByName, so
// the Driver gives it no askpass and no sudo wrapper, flatpak-system (Root
// Polkit) included; each is in the Update category, bounded by a Timeout and
// logged on success.
func TestUpdaterStepsAreUserLevel(t *testing.T) {
	r := newUpdaterRig(t, "flatpak", "zsh", "dms", "gh", "git")
	r.mkdir(".local/share/flatpak/app")
	r.mkdir(".oh-my-zsh/tools")
	r.mkdir(".local/share/gh/extensions")
	if err := os.WriteFile(filepath.Join(r.home, ".oh-my-zsh/tools/upgrade.sh"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r.cfg = updaters.Config{GitRepos: []string{"~/code"}, Custom: []updaters.CustomUpdater{{ID: "mine", Argv: []string{"git", "-C", "x", "gc"}}}}
	q := UpdaterSteps(r.env())
	if len(q) < 6 {
		t.Fatalf("only %v", ids(q))
	}
	for _, s := range q {
		if s.NeedsPriv || s.SudoByName || s.Verb != "" || s.Combine != "" || s.Asks() {
			t.Errorf("%s: asks for privilege: %+v", s.ID, s)
		}
		if s.Category != logstore.Update || s.Title == "" || s.LogLabel == "" {
			t.Errorf("%s: category/title/label: %+v", s.ID, s)
		}
		if s.Run == nil && (s.Timeout <= 0 || !s.AlwaysLog || len(s.Argv) == 0) {
			t.Errorf("%s: timeout %v alwayslog %v argv %v", s.ID, s.Timeout, s.AlwaysLog, s.Argv)
		}
		for _, e := range s.Env {
			if strings.HasPrefix(e, "SUDO_ASKPASS") {
				t.Errorf("%s: env %v", s.ID, s.Env)
			}
		}
		if len(s.Argv) > 0 && slices.Contains([]string{"sudo", "su", "pkexec"}, s.Argv[0]) {
			t.Errorf("%s: argv %v", s.ID, s.Argv)
		}
	}
	// the polkit one (detected by /var/lib/flatpak, so built from its Spec)
	// is the plain flatpak argv, no askpass
	spec, _ := updaters.ByID("flatpak-system")
	sys := specSteps(spec, spec.Commands(updaters.DetectEnv{}, updaters.Config{}), nil)
	if len(sys) != 1 || !slices.Equal(sys[0].Argv, []string{"flatpak", "update", "--system", "-y"}) || sys[0].Asks() {
		t.Errorf("flatpak-system: %+v", sys)
	}
}

// TestUpdaterCmdFieldsReachTheStep: OKExit, Env and Timeout of each Cmd,
// the Label of a multi-Cmd Spec in its title, and the default timeout.
func TestUpdaterCmdFieldsReachTheStep(t *testing.T) {
	r := newUpdaterRig(t, "zsh", "git")
	r.mkdir(".oh-my-zsh/tools")
	if err := os.WriteFile(filepath.Join(r.home, ".oh-my-zsh/tools/upgrade.sh"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r.cfg = updaters.Config{GitRepos: []string{"/r/one", "/r/two"},
		Custom: []updaters.CustomUpdater{{ID: "slowpoke", Argv: []string{"git", "x"}, Timeout: "90s"}}}
	q := UpdaterSteps(r.env())
	omz := stepByID(t, q, "updater-oh-my-zsh")
	if !slices.Contains(omz.OKExit, 80) || !slices.Contains(omz.Env, "ZSH="+filepath.Join(r.home, ".oh-my-zsh")) || omz.Timeout != updaters.DefaultTimeout {
		t.Errorf("oh-my-zsh: OKExit %v env %v timeout %v", omz.OKExit, omz.Env, omz.Timeout)
	}
	g2 := stepByID(t, q, "updater-git-repos-2")
	if g2.Title != "Updating Git repositories (/r/two)…" || g2.LogLabel != "Git repositories (/r/two) updated" ||
		!slices.Contains(g2.Env, "GIT_TERMINAL_PROMPT=0") || !slices.Equal(g2.Argv[:3], []string{"git", "-C", "/r/two"}) {
		t.Errorf("git repo 2: %+v", g2)
	}
	if s := stepByID(t, q, "updater-slowpoke"); s.Timeout != 90*time.Second || s.Title != "Updating slowpoke…" {
		t.Errorf("custom: %+v", s)
	}
	// a Cmd with no timeout and no label, several of them: numbered, default timeout
	multi := specSteps(updaters.Spec{ID: "m", Title: "Multi"}, []updaters.Cmd{{Argv: []string{"a"}}, {Argv: []string{"b"}}}, nil)
	if len(multi) != 2 || multi[1].ID != "updater-m-2" || multi[1].Title != "Updating Multi (2/2)…" || multi[1].Timeout != updaters.DefaultTimeout {
		t.Errorf("multi: %+v", multi)
	}
}

// TestUpdaterGate: the probe runs only when the updater is about to run; a
// yes puts the command step right behind it, a no (any of its reasons) ends
// the gate step Skipped with the reason and there is no command step.
func TestUpdaterGate(t *testing.T) {
	r := newUpdaterRig(t, "dms")
	probe := "dms plugins update --help"
	type p = struct {
		exit int
		out  string
		err  error
	}
	for _, c := range []struct {
		name     string
		probe    p
		wantSkip string
	}{
		{"mentions --all", p{0, "usage: --all", nil}, ""},
		{"an old dms", p{0, "usage: nothing", nil}, "does not mention --all"},
		{"cannot run", p{0, "", errors.New("exec format error")}, "could not run: exec format error"},
	} {
		r.probe = map[string]p{probe: c.probe}
		r.probed = nil
		q := UpdaterSteps(r.env())
		if len(r.probed) != 0 {
			t.Fatalf("%s: the probe ran while the queue was built: %v", c.name, r.probed)
		}
		if got := updaterIDs(q); !slices.Equal(got, []string{"updater-dms-plugins-gate"}) {
			t.Fatalf("%s: %v", c.name, got)
		}
		gate := q[0]
		if gate.Run == nil || len(gate.Argv) != 0 || gate.NeedsPriv {
			t.Fatalf("%s: gate step %+v", c.name, gate)
		}
		res := gate.Run(context.Background(), steps.Env{})
		if len(r.probed) != 1 || !slices.Equal(r.probed[0], strings.Fields(probe)) {
			t.Errorf("%s: probed %v", c.name, r.probed)
		}
		if c.wantSkip == "" {
			if res.Skip != "" || res.Err != nil || res.InsertNext == nil ||
				!slices.Equal(res.InsertNext.Argv, []string{"dms", "plugins", "update", "--all"}) || res.InsertNext.ID != "updater-dms-plugins" {
				t.Errorf("%s: %+v", c.name, res)
			}
		} else if !strings.Contains(res.Skip, c.wantSkip) || res.InsertNext != nil || res.Err != nil {
			t.Errorf("%s: %+v, want skip %q", c.name, res, c.wantSkip)
		}
	}
}

// TestUpdaterGateTimeout: a probe that outlives the Gate's timeout is a skip
// that says so, never a hang.
func TestUpdaterGateTimeout(t *testing.T) {
	g := updaters.Gate{Argv: []string{"dms", "x"}, Pred: updaters.Pred{ExitOK: true}, Timeout: 20 * time.Millisecond}
	spec := updaters.Spec{ID: "slow", Title: "Slow", Gate: &g}
	src := &UpdaterSource{Probe: func(ctx context.Context, _ []string) (int, string, error) {
		<-ctx.Done()
		return 0, "", ctx.Err()
	}}
	q := specSteps(spec, []updaters.Cmd{{Argv: []string{"dms", "y"}}}, src)
	res := q[0].Run(context.Background(), steps.Env{})
	if !strings.Contains(res.Skip, "timed out after 20ms") {
		t.Errorf("%+v", res)
	}
}

// TestUpdaterDryRun: the gate step starts nothing in a dry run; it lists the
// probe and puts the command step (its argv) behind itself.
func TestUpdaterDryRun(t *testing.T) {
	r := newUpdaterRig(t, "dms")
	r.probe = map[string]struct {
		exit int
		out  string
		err  error
	}{"dms plugins update --help": {1, "", nil}} // would skip in a real run
	q := UpdaterSteps(r.env())
	res := q[0].Run(context.Background(), steps.Env{DryRun: true})
	if len(r.probed) != 0 || res.Skip != "" || res.InsertNext == nil || !strings.Contains(res.Output, "would check: dms plugins update --help") ||
		!slices.Equal(res.InsertNext.Argv, []string{"dms", "plugins", "update", "--all"}) {
		t.Errorf("dry run: probed %v, %+v", r.probed, res)
	}
}

// TestUpdaterDisabledAndUndetected: off in updaters.json, not installed or
// not detected: no step. An opt-in switched on by "enabled" would run (the
// registry has none yet, so a custom updater stands in: it is Default).
func TestUpdaterDisabledAndUndetected(t *testing.T) {
	r := newUpdaterRig(t, "flatpak", "gh")
	r.mkdir(".local/share/flatpak/runtime")
	r.mkdir(".local/share/gh/extensions")
	r.cfg = updaters.Config{Disabled: []string{"flatpak-user", "gh-extensions"}}
	if got := updaterIDs(UpdaterSteps(r.env())); len(got) != 0 {
		t.Errorf("disabled updaters ran: %v", got)
	}
	r.cfg = updaters.Config{}
	if got := updaterIDs(UpdaterSteps(r.env())); !slices.Equal(got, []string{"updater-flatpak-user", "updater-gh-extensions-gate"}) {
		t.Errorf("enabled: %v", got)
	}
}

// TestUpdatersConfigError: a malformed updaters.json never trims the user's
// choices: no updater runs and a visible skipped step says why.
func TestUpdatersConfigError(t *testing.T) {
	r := newUpdaterRig(t, "flatpak")
	r.mkdir(".local/share/flatpak/app")
	r.cfgErr = errors.New("/x/updaters.json: invalid character '}'")
	q := UpdaterSteps(r.env())
	if len(q) != 1 || q[0].ID != IDUpdatersConfig || q[0].Run == nil || q[0].Category != logstore.Update {
		t.Fatalf("%v", ids(q))
	}
	res := q[0].Run(context.Background(), steps.Env{})
	if res.Skip != "updaters.json is invalid: /x/updaters.json: invalid character '}'" || res.Err != nil {
		t.Errorf("%+v", res)
	}
	// and the queue still has the system update ahead of it
	a, _ := ByID(IDUpdate)
	if got := ids(a.Steps(r.env())); !slices.Equal(got, []string{steps.IDAURAudit, steps.IDUpdate, IDUpdatersConfig}) {
		t.Errorf("queue: %v", got)
	}
}

// TestUpdaterSudoSpecRefused: a Spec that wanted sudo (none does) is never
// built into a step that would start it without an askpass; a Gate with
// several commands (not supported) the same.
func TestUpdaterSudoSpecRefused(t *testing.T) {
	cmds := []updaters.Cmd{{Argv: []string{"x"}}}
	q := specSteps(updaters.Spec{ID: "rooty", Title: "Rooty", Root: updaters.RootSudo}, cmds, nil)
	if len(q) != 1 || q[0].Argv != nil || q[0].NeedsPriv || !strings.Contains(q[0].Run(context.Background(), steps.Env{}).Skip, "sudo") {
		t.Errorf("%+v", q)
	}
	g := updaters.Gate{Argv: []string{"x"}}
	q = specSteps(updaters.Spec{ID: "g", Title: "G", Gate: &g}, append(cmds, cmds...), nil)
	if len(q) != 1 || q[0].Argv != nil || q[0].Run(context.Background(), steps.Env{}).Skip == "" {
		t.Errorf("%+v", q)
	}
	if q := specSteps(updaters.Spec{ID: "e"}, nil, nil); q != nil {
		t.Errorf("no commands: %+v", q)
	}
}

// TestRegistryFitsTheStepShape: what the queue builder relies on holds for
// every built-in updater: no sudo, a Gate only with one command.
func TestRegistryFitsTheStepShape(t *testing.T) {
	env := updaters.DetectEnv{Home: "/h"}
	for _, s := range updaters.Registry {
		cmds := s.Commands(env, updaters.Config{GitRepos: []string{"/r", "/s"}})
		if s.Root == updaters.RootSudo || s.SudoByName {
			t.Errorf("%s: wants sudo", s.ID)
		}
		if s.Gate != nil && len(cmds) != 1 {
			t.Errorf("%s: a Gate with %d commands", s.ID, len(cmds))
		}
	}
}

// TestPlaceUpdaters: right behind the update; a queue with no update step
// (or no updaters) is left alone.
func TestPlaceUpdaters(t *testing.T) {
	q := []steps.Step{{ID: "a"}, {ID: steps.IDUpdate}, {ID: "b"}}
	u := []steps.Step{{ID: "u1"}, {ID: "u2"}}
	if got := ids(placeUpdaters(slices.Clone(q), u)); !slices.Equal(got, []string{"a", steps.IDUpdate, "u1", "u2", "b"}) {
		t.Errorf("%v", got)
	}
	if got := ids(placeUpdaters(q[:1], u)); !slices.Equal(got, []string{"a"}) {
		t.Errorf("%v", got)
	}
	if got := ids(placeUpdaters(q, nil)); len(got) != 3 {
		t.Errorf("%v", got)
	}
}
