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
	"github.com/Enzord758/archmaid/internal/privilege"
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

// dmsPlugin makes a plugin of the DMS plugins folder: a git checkout, or a
// plain folder made by hand.
func (r *updaterRig) dmsPlugin(name string, git bool) {
	r.t.Helper()
	d := filepath.Join(".config", "DankMaterialShell", "plugins", name)
	if git {
		d = filepath.Join(d, ".git")
	}
	r.mkdir(d)
}

func (r *updaterRig) env() Env {
	e := testEnv(false)
	e.Updaters = &UpdaterSource{
		Detect: func() updaters.DetectEnv {
			return updaters.DetectEnv{Path: r.bin, Home: r.home, Getenv: func(string) string { return "" }, Stat: os.Stat}
		},
		Config: func() (updaters.Config, error) { return r.cfg, r.cfgErr },
		Probe: func(_ context.Context, argv []string) (int, string, string, error) {
			r.probed = append(r.probed, argv)
			p, ok := r.probe[strings.Join(argv, " ")]
			if !ok {
				return 0, "", "", nil
			}
			return p.exit, p.out, "", p.err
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
	want := []string{"updater-flatpak-user", "updater-gh-extensions-gate", "updater-gh-skills-gate", "updater-git-repos-1", "updater-git-repos-2"}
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
			// the tail: the one ticket drop, then the updaters; nothing that
			// needs root (or can start sudo by name) after the drop, and the
			// drop comes after hyprpm and every root step
			d := slices.IndexFunc(q, func(s steps.Step) bool { return s.ID == steps.IDDropTicket })
			if d < 0 || !slices.Equal(ids(q[d+1:]), want) || len(all(q, steps.IDDropTicket)) != 1 {
				t.Errorf("%s polkit=%v: want the drop, then %v: %v", id, polkit, want, ids(q))
				continue
			}
			for i, s := range q {
				if i > d && (s.Asks() || s.Verb != "" || s.Combine != "") {
					t.Errorf("%s polkit=%v: %s needs root after the ticket drop", id, polkit, s.ID)
				}
				if i < d && s.UserLevel {
					t.Errorf("%s polkit=%v: user-level %s before the drop", id, polkit, s.ID)
				}
			}
			if u := slices.IndexFunc(q, func(s steps.Step) bool { return s.ID == steps.IDUpdate }); u < 0 || u > d {
				t.Errorf("%s polkit=%v: the update is not before the drop", id, polkit)
			}
			if id == IDFullCleanup && polkit {
				// the root helper's one call stays consecutive
				first, last := -1, -1
				for i, s := range q {
					if s.Combine != "" {
						if first < 0 {
							first = i
						}
						last = i
					}
				}
				if first < 0 || last-first+1 != len(q[first:last+1]) || slices.ContainsFunc(q[first:last+1], func(s steps.Step) bool { return s.Combine == "" }) {
					t.Errorf("combined steps are no longer consecutive: %v", ids(q))
				}
			}
		}
	}
	a, _ := ByID(IDUpdate)
	if got := ids(a.Steps(r.env())); got[0] != steps.IDAURAudit || got[1] != steps.IDUpdate || got[2] != steps.IDDropTicket || len(got) != 3+len(want) {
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
	r.dmsPlugin("alpha", true)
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
	r.dmsPlugin("alpha", true)
	r.dmsPlugin("beta", true)
	r.dmsPlugin("wallPicker", false)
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
		{"has the per-plugin form", p{0, "Usage:\n  dms plugins update [plugin-id] [flags]", nil}, ""},
		{"an old dms (--all only)", p{0, "Usage:\n  dms plugins update --all", nil}, "does not mention dms plugins update [plugin-id]"},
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
			// one gate, then the three steps of the folder in name order: alpha,
			// beta, and wallPicker's skipped row
			ins := res.Inserted()
			if res.Skip != "" || res.Err != nil || len(ins) != 3 ||
				!slices.Equal(ins[0].Argv, []string{"dms", "plugins", "update", "alpha"}) || ins[0].ID != "updater-dms-plugins-1" ||
				!slices.Equal(ins[1].Argv, []string{"dms", "plugins", "update", "beta"}) || ins[1].Title != "Updating DMS plugins (beta)…" ||
				ins[2].Run == nil || len(ins[2].Argv) != 0 || ins[2].ID != "updater-dms-plugins-3" {
				t.Errorf("%s: %+v", c.name, res)
			}
			if sk := ins[2].Run(context.Background(), steps.Env{}); sk.Err != nil || !strings.Contains(sk.Skip, "a local plugin (not a git checkout), left alone") {
				t.Errorf("%s: the local plugin's row: %+v", c.name, sk)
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
	src := &UpdaterSource{Probe: func(ctx context.Context, _ []string) (int, string, string, error) {
		<-ctx.Done()
		return 0, "", "", ctx.Err()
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
	r.dmsPlugin("alpha", true)
	r.probe = map[string]struct {
		exit int
		out  string
		err  error
	}{"dms plugins update --help": {1, "", nil}} // would skip in a real run
	q := UpdaterSteps(r.env())
	res := q[0].Run(context.Background(), steps.Env{DryRun: true})
	if len(r.probed) != 0 || res.Skip != "" || res.InsertNext == nil || !strings.Contains(res.Output, "would check: dms plugins update --help") ||
		!slices.Equal(res.InsertNext.Argv, []string{"dms", "plugins", "update", "alpha"}) {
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
	r.cfg = updaters.Config{Disabled: []string{"flatpak-user", "gh-extensions", "gh-skills"}}
	if got := updaterIDs(UpdaterSteps(r.env())); len(got) != 0 {
		t.Errorf("disabled updaters ran: %v", got)
	}
	r.cfg = updaters.Config{}
	if got := updaterIDs(UpdaterSteps(r.env())); !slices.Equal(got, []string{"updater-flatpak-user", "updater-gh-extensions-gate", "updater-gh-skills-gate"}) {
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
	if got := ids(a.Steps(r.env())); !slices.Equal(got, []string{steps.IDAURAudit, steps.IDUpdate, steps.IDDropTicket, IDUpdatersConfig}) {
		t.Errorf("queue: %v", got)
	}
}

// TestUpdaterSudoSpecRefused: a Spec that wanted sudo (none does) is never
// built into a step that would start it without an askpass.
func TestUpdaterSudoSpecRefused(t *testing.T) {
	cmds := []updaters.Cmd{{Argv: []string{"x"}}}
	q := specSteps(updaters.Spec{ID: "rooty", Title: "Rooty", Root: updaters.RootSudo}, cmds, nil)
	if len(q) != 1 || q[0].Argv != nil || q[0].NeedsPriv || !strings.Contains(q[0].Run(context.Background(), steps.Env{}).Skip, "sudo") {
		t.Errorf("%+v", q)
	}
	if q := specSteps(updaters.Spec{ID: "e"}, nil, nil); q != nil {
		t.Errorf("no commands: %+v", q)
	}
}

// TestRegistryFitsTheStepShape: what the queue builder relies on holds for
// every built-in updater: no sudo (a Gate with several commands is fine: the
// gate step inserts them all).
func TestRegistryFitsTheStepShape(t *testing.T) {
	for _, s := range updaters.Registry {
		if s.Root == updaters.RootSudo || s.SudoByName {
			t.Errorf("%s: wants sudo", s.ID)
		}
	}
}

// TestFinishQueue: the drop of the sudo ticket, then the updaters, at the end.
func TestFinishQueue(t *testing.T) {
	q := []steps.Step{{ID: "a"}, {ID: steps.IDUpdate}}
	u := []steps.Step{{ID: "u1"}, {ID: "u2"}}
	if got := ids(finishQueue(slices.Clone(q), u)); !slices.Equal(got, []string{"a", steps.IDUpdate, steps.IDDropTicket, "u1", "u2"}) {
		t.Errorf("%v", got)
	}
	if got := ids(finishQueue(slices.Clone(q), nil)); !slices.Equal(got, []string{"a", steps.IDUpdate}) {
		t.Errorf("no updaters, no drop step (the Driver drops at the run end): %v", got)
	}
	d := dropTicketStep()
	if d.NeedsPriv || d.Asks() || d.Run == nil || d.Category != logstore.Update {
		t.Errorf("%+v", d)
	}
	if r := d.Run(context.Background(), steps.Env{DryRun: true}); !strings.Contains(r.Output, "would drop") {
		t.Errorf("dry run: %+v", r)
	}
	if r := d.Run(context.Background(), steps.Env{}); r.Err != nil || r.Skip != "" || r.Output != "" {
		t.Errorf("%+v", r)
	}
}

func all(q []steps.Step, id string) []steps.Step {
	var out []steps.Step
	for _, s := range q {
		if s.ID == id {
			out = append(out, s)
		}
	}
	return out
}

// TestUpdatersNeedTheUpdateAndRunAsTheUser: every updater step is UserLevel,
// requires the system update, and needs no root, over the whole registry and
// a custom entry; none may name sudo (a custom one is refused at load).
func TestUpdatersNeedTheUpdateAndRunAsTheUser(t *testing.T) {
	r := newUpdaterRig(t, "flatpak", "zsh", "dms", "gh", "git", "mytool")
	r.dmsPlugin("alpha", true)
	r.mkdir(".local/share/flatpak/app")
	r.mkdir(".oh-my-zsh/tools")
	r.mkdir(".local/share/gh/extensions")
	if err := os.WriteFile(filepath.Join(r.home, ".oh-my-zsh/tools/upgrade.sh"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r.cfg = updaters.Config{GitRepos: []string{"/r"}, Custom: []updaters.CustomUpdater{{ID: "mine", Argv: []string{"mytool", "up"}}}}
	q := UpdaterSteps(r.env())
	if len(q) < 6 {
		t.Fatalf("%v", ids(q))
	}
	// the gate steps insert their command step: build those too
	for _, s := range q {
		if s.Run != nil && strings.HasSuffix(s.ID, "-gate") {
			res := s.Run(context.Background(), steps.Env{DryRun: true})
			if res.InsertNext == nil {
				t.Fatalf("%s inserts nothing", s.ID)
			}
			q = append(q, res.Inserted()...)
		}
	}
	for _, s := range q {
		if s.ID == IDUpdatersConfig {
			continue
		}
		if s.Argv != nil && (!s.UserLevel || s.RequiresOK != steps.IDUpdate || s.NeedsPriv || s.SudoByName || s.Verb != "") {
			t.Errorf("%s: %+v", s.ID, s)
		}
		if s.Run != nil && s.RequiresOK != "" && s.RequiresOK != steps.IDUpdate {
			t.Errorf("%s: requires %q", s.ID, s.RequiresOK)
		}
	}
	// a custom updater that is sudo never reaches a queue: Load refuses it
	if err := (updaters.Config{Custom: []updaters.CustomUpdater{{ID: "x", Argv: []string{"sudo", "ls"}}}}).Validate(); err == nil {
		t.Error("a custom updater named sudo was accepted")
	}
}

// TestPolkitUpdaterNeedsTheHeldTerminal: in the TUI (TTYHeld set) an updater
// whose tool asks polkit itself runs only when the terminal is held, and is
// skipped with a reason otherwise; with the GUI (no TTYHeld) there is no
// gate. flatpak runs with neither --noninteractive nor FLATPAK_FORCE_TEXT_AUTH.
func TestPolkitUpdaterNeedsTheHeldTerminal(t *testing.T) {
	spec, _ := updaters.ByID("flatpak-system")
	cmds := spec.Commands(updaters.DetectEnv{}, updaters.Config{})
	held := false
	tui := &UpdaterSource{TTYHeld: func() bool { return held }}
	q := specSteps(spec, cmds, tui)
	if len(q) != 1 || q[0].ID != "updater-flatpak-system-gate" || q[0].Run == nil {
		t.Fatalf("TUI: %v", ids(q))
	}
	res := q[0].Run(context.Background(), steps.Env{})
	if !strings.Contains(res.Skip, "terminal is not held") || res.InsertNext != nil {
		t.Errorf("not held: %+v", res)
	}
	held = true
	res = q[0].Run(context.Background(), steps.Env{})
	if res.Skip != "" || res.InsertNext == nil || res.InsertNext.ID != "updater-flatpak-system" {
		t.Fatalf("held: %+v", res)
	}
	next := *res.InsertNext
	if !next.UserLevel || next.NeedsPriv || slices.Contains(next.Argv, "--noninteractive") || next.Env != nil {
		t.Errorf("the flatpak step: %+v", next)
	}
	for _, e := range next.Env {
		if strings.Contains(e, "FLATPAK_FORCE_TEXT_AUTH") {
			t.Errorf("env %v", next.Env)
		}
	}
	if dry := q[0].Run(context.Background(), steps.Env{DryRun: true}); dry.InsertNext == nil || !strings.Contains(dry.Output, "terminal is held") {
		t.Errorf("dry run: %+v", dry)
	}
	gui := specSteps(spec, cmds, &UpdaterSource{})
	if len(gui) != 1 || gui[0].ID != "updater-flatpak-system" || gui[0].Run != nil {
		t.Errorf("GUI: %v", ids(gui))
	}
}

// TestEveryRegistrySpecIsAUserStep: over the whole registry, with and without
// the TUI's terminal gate, whatever Build gives: no step needs privilege or
// may start sudo by name, every step is user-level and needs the system
// update, and none is argv[0] sudo (the refusing dir and the root launcher
// check catch the rest at run time).
func TestEveryRegistrySpecIsAUserStep(t *testing.T) {
	cfg := updaters.Config{GitRepos: []string{"/a", "/b"}}
	home := newUpdaterRig(t)
	home.dmsPlugin("alpha", true)
	home.dmsPlugin("wallPicker", false)
	for _, s := range updaters.Registry {
		cmds := s.Commands(updaters.DetectEnv{Home: home.home, Getenv: func(string) string { return "" }}, cfg)
		for _, src := range []*UpdaterSource{{}, {TTYHeld: func() bool { return true }}} {
			q := specSteps(s, cmds, src)
			for i := 0; i < len(q); i++ {
				st := q[i]
				if st.Run != nil && strings.HasSuffix(st.ID, "-gate") {
					q = append(q, st.Run(context.Background(), steps.Env{DryRun: true}).Inserted()...)
					continue
				}
				if st.ID == IDUpdatersConfig || st.Run != nil {
					continue // a skipped explanation row
				}
				if st.NeedsPriv || st.SudoByName || st.Verb != "" || !st.UserLevel || st.RequiresOK != steps.IDUpdate {
					t.Errorf("%s: %+v", s.ID, st)
				}
				if filepath.Base(st.Argv[0]) == "sudo" || s.SudoByName {
					t.Errorf("%s runs sudo: %q", s.ID, st.Argv)
				}
			}
		}
	}
}

// TestGateProbeRunsAsAUserLevelProgram: the real Probe runs a Gate's argv with
// Source.UserEnv (the refusing sudo directory first on PATH, no askpass),
// like the updaters' own commands, not with archmaid's environment.
func TestGateProbeRunsAsAUserLevelProgram(t *testing.T) {
	t.Setenv("SUDO_ASKPASS", "/must/not/reach/the/probe")
	deny := t.TempDir()
	src := &UpdaterSource{UserEnv: func() []string {
		return privilege.UserEnv(os.Environ(), deny)
	}}
	exit, out, _, err := src.probe(context.Background(), []string{"sh", "-c", `echo "$PATH [$SUDO_ASKPASS]"`})
	if err != nil || exit != 0 || !strings.HasPrefix(out, deny+":") || !strings.Contains(out, " []") {
		t.Errorf("probe: exit %d, %q, %v", exit, out, err)
	}
	// without it (a test's source) the environment is archmaid's less the askpass
	exit, out, _, err = (&UpdaterSource{}).probe(context.Background(), []string{"sh", "-c", `echo "[$SUDO_ASKPASS]"`})
	if err != nil || exit != 0 || strings.TrimSpace(out) != "[]" {
		t.Errorf("default probe: exit %d, %q, %v", exit, out, err)
	}
}

// #332: a failed updater was logged "FAIL: Failing updater updated": the
// success label. The step carries a failure label of its own.
func TestUpdaterCmdStepHasAFailureLabelThatIsNotTheSuccessOne(t *testing.T) {
	for _, c := range []updaters.Cmd{{Argv: []string{"x"}}, {Argv: []string{"x"}, Label: "user"}} {
		st := cmdStep(updaters.Spec{ID: "t", Title: "Tool"}, c, 0, 1)
		if st.FailLabel == "" || st.FailLabel == st.LogLabel || strings.HasSuffix(st.FailedLabel(), " updated") ||
			!strings.Contains(st.FailedLabel(), "Tool") || !strings.Contains(st.FailedLabel(), "failed") {
			t.Errorf("label %q, failure label %q", st.LogLabel, st.FailedLabel())
		}
	}
}

// #332: the system update and every updater command log their command line
// (the pins were visible only in ps); the argv holds no env and no secret.
func TestUpdateAndUpdaterStepsLogTheirArgv(t *testing.T) {
	up := updateStep(Env{})
	cmd := cmdStep(updaters.Spec{ID: "t", Title: "Tool"}, updaters.Cmd{Argv: []string{"x"}, Env: []string{"SECRET_TOKEN=abc"}}, 0, 1)
	for _, st := range []steps.Step{up, cmd} {
		if !st.LogArgv {
			t.Errorf("%s does not log its argv", st.ID)
		}
		for _, a := range st.Argv {
			if strings.Contains(a, "SECRET_TOKEN") || strings.Contains(strings.ToLower(a), "password") {
				t.Errorf("%s argv carries %q", st.ID, a)
			}
		}
	}
}

// TestCustomEntryWithABuiltInIDRunsOnce: a custom entry named like a built-in
// replaces it: one rustup step, running the custom argv.
func TestCustomEntryWithABuiltInIDRunsOnce(t *testing.T) {
	r := newUpdaterRig(t, "rustup")
	r.cfg = updaters.Config{Custom: []updaters.CustomUpdater{{ID: "rustup", Argv: []string{"rustup", "update", "stable"}}}}
	q := UpdaterSteps(r.env())
	var n int
	for _, s := range q {
		if s.ID == "updater-rustup" {
			n++
			if !slices.Equal(s.Argv, []string{"rustup", "update", "stable"}) {
				t.Errorf("argv %v", s.Argv)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d rustup steps in %v", n, updaterIDs(q))
	}
}

// TestGateProbeKeepsStderr: the real Probe returns the failing tool's stderr
// (bounded), and the Gate step's skip carries its first line (#339).
func TestGateProbeKeepsStderr(t *testing.T) {
	src := &UpdaterSource{}
	argv := []string{"sh", "-c", `echo "ERR_X  it failed: run setup" >&2; echo out; exit 3`}
	exit, out, errOut, err := src.probe(context.Background(), argv)
	if err != nil || exit != 3 || out != "out\n" || !strings.Contains(errOut, "ERR_X") {
		t.Fatalf("probe: exit %d, %q, %q, %v", exit, out, errOut, err)
	}
	// a flood on stderr is bounded
	_, _, errOut, _ = src.probe(context.Background(), []string{"sh", "-c", `head -c 3000000 /dev/zero | tr '\0' x >&2; exit 1`})
	if len(errOut) > 1<<20 {
		t.Errorf("stderr is %d bytes", len(errOut))
	}
	g := updaters.Gate{Argv: []string{"sh", "x"}, Pred: updaters.Pred{ExitOK: true}}
	q := specSteps(updaters.Spec{ID: "t", Title: "T", Gate: &g}, []updaters.Cmd{{Argv: []string{"sh", "y"}}}, src)
	src.Probe = func(context.Context, []string) (int, string, string, error) {
		return 1, "", "ERR_PNPM_GLOBAL_BIN_DIR_NOT_IN_PATH  Unable to find\n", nil
	}
	res := q[0].Run(context.Background(), steps.Env{})
	if want := `"sh x" failed (exit 1): ERR_PNPM_GLOBAL_BIN_DIR_NOT_IN_PATH Unable to find`; res.Skip != want {
		t.Errorf("skip %q, want %q", res.Skip, want)
	}
}
