package driver

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/logstore"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/steps"
	"github.com/Enzord758/archmaid/internal/updaters"
)

// The updater steps through the real Driver with scripted updaters on PATH:
// a failing updater ends its own step and the next one runs; OKExit, a
// timeout, a skipped gate and the output in the log behave as for any step.
func TestUpdaterStepsThroughTheDriver(t *testing.T) {
	bin := t.TempDir()
	script := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script("zsh", "echo omz \"$ZSH\" \"$SUDO_ASKPASS\"; exit 80\n")               // OKExit {0, 80}
	script("git", "echo git \"$@\"; case \"$*\" in *bad*) exit 3;; esac\n")       // fails on /bad
	script("dms", "echo dms \"$@\"\n")                                            // gate says no: its help has no `update [plugin-id]`
	script("gh", "echo gh \"$@\"; case \"$*\" in *hang*) exec sleep 30;; esac\n") // hangs: timeout
	home := t.TempDir()
	for _, d := range []string{".oh-my-zsh/tools", ".local/share/gh/extensions", ".config/DankMaterialShell/plugins/alpha/.git"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".oh-my-zsh/tools/upgrade.sh"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SUDO_ASKPASS", "/must/not/reach/updaters")
	cfg := updaters.Config{GitRepos: []string{"/bad", "/good"},
		Custom: []updaters.CustomUpdater{{ID: "hangs", Argv: []string{"gh", "hang"}, Timeout: "1s"}}}
	env := actions.Env{Updaters: &actions.UpdaterSource{
		Detect: func() updaters.DetectEnv {
			return updaters.DetectEnv{Path: bin, Home: home, Getenv: func(string) string { return "" }, Stat: os.Stat}
		},
		Config: func() (updaters.Config, error) { return cfg, nil },
	}}
	ups := append([]steps.Step{shStep(steps.IDUpdate, "true")}, actions.UpdaterSteps(env)...)
	r := newRig(t, engine.Options{}, Deps{KillGrace: 200 * time.Millisecond}, actions.Action{ID: "q", Label: "q",
		Steps: func(actions.Env) []steps.Step { return ups }})
	at := time.Now()
	evs := r.run("q", yes)
	if time.Since(at) > 20*time.Second {
		t.Fatalf("took %v", time.Since(at))
	}
	dones := stepDones(evs)
	for id, want := range map[string]steps.Status{
		"updater-oh-my-zsh":        steps.OK,      // exit 80 is accepted
		"updater-git-repos-1":      steps.Failed,  // exit 3
		"updater-git-repos-2":      steps.OK,      // the failure above did not stop it
		"updater-dms-plugins-gate": steps.Skipped, // this dms has no per-plugin form
		"updater-gh-extensions":    steps.OK,
		"updater-hangs":            steps.Failed, // timed out
	} {
		if got := dones[id]; got.Status != want {
			t.Errorf("%s: %+v, want %v (all: %v)", id, got, want, dones)
		}
	}
	if d := dones["updater-hangs"]; !strings.Contains(d.Err, "timed out after 1s") {
		t.Errorf("gh timeout: %+v", d)
	}
	if _, ran := dones["updater-dms-plugins"]; ran {
		t.Error("the skipped updater's command step exists")
	}
	if !slices.Contains(allOutput(evs, "updater-oh-my-zsh"), "omz "+home+"/.oh-my-zsh") {
		t.Errorf("omz output %v: ZSH set and no SUDO_ASKPASS expected", allOutput(evs, "updater-oh-my-zsh"))
	}
	log, err := r.log.Read(logstore.Update)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"OK: Oh My Zsh updated", "FAIL: Git repositories (/bad) update failed", "OK: Git repositories (/good) updated",
		"SKIP: DMS plugins checked", "OK: GitHub CLI extensions updated", "FAIL: hangs update failed"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	// #332: each updater's entry starts with its command line, never its env.
	if n := strings.Count(log, "\n$ "); n < 4 {
		t.Errorf("the log has %d command lines, want one per updater command:\n%s", n, log)
	}
	for _, bad := range []string{"SUDO_ASKPASS", "ZSH=", "password"} {
		if strings.Contains(log, bad) {
			t.Errorf("the log mentions %q:\n%s", bad, log)
		}
	}
}

// TestDMSPluginsPerPluginThroughTheDriver (#334): with a dms that has the
// per-plugin form, the gate inserts one step per git plugin and a skipped row
// for the hand-made one; the run has no failure, dms was started with
// `plugins update alpha` only and never with --all.
func TestDMSPluginsPerPluginThroughTheDriver(t *testing.T) {
	bin, home := t.TempDir(), t.TempDir()
	calls := filepath.Join(t.TempDir(), "calls")
	dms := "#!/bin/sh\necho \"$@\" >> " + calls + "\ncase \"$*\" in *--help*) echo '  dms plugins update [plugin-id] [flags]';; *--all*) exit 9;; esac\n"
	if err := os.WriteFile(filepath.Join(bin, "dms"), []byte(dms), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, d := range []string{"alpha/.git", "wallPicker"} {
		if err := os.MkdirAll(filepath.Join(home, ".config/DankMaterialShell/plugins", d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env := actions.Env{Updaters: &actions.UpdaterSource{
		Detect: func() updaters.DetectEnv {
			return updaters.DetectEnv{Path: bin, Home: home, Getenv: func(string) string { return "" }, Stat: os.Stat}
		},
		Config: func() (updaters.Config, error) { return updaters.Config{}, nil },
	}}
	ups := append([]steps.Step{shStep(steps.IDUpdate, "true")}, actions.UpdaterSteps(env)...)
	r := newRig(t, engine.Options{}, Deps{KillGrace: 200 * time.Millisecond}, actions.Action{ID: "q", Label: "q",
		Steps: func(actions.Env) []steps.Step { return ups }})
	dones := stepDones(r.run("q", yes))
	for id, want := range map[string]steps.Status{
		"updater-dms-plugins-gate": steps.OK,
		"updater-dms-plugins-1":    steps.OK,      // alpha
		"updater-dms-plugins-2":    steps.Skipped, // wallPicker, left alone
	} {
		if got := dones[id]; got.Status != want {
			t.Errorf("%s: %+v, want %v (all: %v)", id, got, want, dones)
		}
	}
	got, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "plugins update --help\nplugins update alpha\n" {
		t.Errorf("dms was started with:\n%s", got)
	}
	log, err := r.log.Read(logstore.Update)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"OK: DMS plugins (alpha) updated", "SKIP: DMS plugins (wallPicker) updated", "a local plugin (not a git checkout), left alone"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
}

func allOutput(evs []engine.Event, id string) []string {
	var out []string
	for _, ev := range evs {
		if c, ok := ev.(engine.OutputChunk); ok && c.ID == id {
			out = append(out, c.Lines...)
		}
	}
	return out
}

// fakeSudoRig puts a sudo on PATH that keeps its "ticket" in a file: -n -v
// succeeds while the file exists, -k removes it, and every call is logged.
func fakeSudoRig(t *testing.T) (ticket, calls string) {
	t.Helper()
	dir := t.TempDir()
	ticket, calls = filepath.Join(dir, "ticket"), filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$*\" >> '" + calls + "'\ncase \"$*\" in\n" +
		"\"-k\") rm -f '" + ticket + "' ;;\n\"-n -v\") [ -f '" + ticket + "' ] ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ticket, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return ticket, calls
}

func sudoCalls(t *testing.T, calls string) []string {
	t.Helper()
	b, _ := os.ReadFile(calls)
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(b)), "\n", " | "))
}

// TestTicketDropBoundary: root step, then the drop step, then a user-level
// step that tries `sudo -n true` by name. After the drop the Driver's Probe
// finds no ticket, the user-level step gets no SUDO_ASKPASS and the refusing
// sudo (exit 126, no prompt), the drop ran once, and the kept password is gone.
func TestTicketDropBoundary(t *testing.T) {
	ticket, calls := fakeSudoRig(t)
	t.Setenv("SUDO_ASKPASS", "/must/not/reach/updaters")
	dd, err := privilege.NewDenyDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dd.Close()
	tool := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho askpass=[$SUDO_ASKPASS]\nsudo -n true\necho sudo-rc=$?\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := shStep("root", "test -f "+ticket+" && echo had-ticket")
	root.NeedsPriv = true
	drop := steps.Step{ID: steps.IDDropTicket, Title: "dropping…", LogLabel: "dropped",
		Run: func(context.Context, steps.Env) steps.Result { return steps.Result{Output: "dropped"} }}
	user := steps.Step{ID: "user", Title: "user…", LogLabel: "user", Argv: []string{tool}, UserLevel: true, AlwaysLog: true}
	priv := privilege.Sudo{DenyDir: dd.Path()}
	r := newRig(t, engine.Options{}, Deps{Priv: priv}, action("q", root, drop, user))
	evs := r.run("q", yes)
	dones := stepDones(evs)
	for _, id := range []string{"root", "drop-ticket", "user"} {
		if dones[id].Status != steps.OK {
			t.Errorf("%s: %+v", id, dones[id])
		}
	}
	out := strings.Join(allOutput(evs, "user"), "\n")
	if !strings.Contains(out, "askpass=[]") || !strings.Contains(out, "sudo is refused") || !strings.Contains(out, "sudo-rc=126") {
		t.Errorf("user-level output:\n%s", out)
	}
	if priv.Probe(context.Background()) {
		t.Error("Probe finds a ticket after the drop")
	}
	if _, err := os.Stat(ticket); err == nil {
		t.Error("the ticket file is still there")
	}
	var k int
	for _, c := range sudoCalls(t, calls) {
		if c == "-k" {
			k++
		}
	}
	if k != 1 {
		t.Errorf("sudo -k ran %d times (%v), want once: the end of the run does not drop twice", k, sudoCalls(t, calls))
	}
}

// TestTicketDroppedWhenTheQueueEndsEarly: a queue that used root and has no
// drop step of its own (it ended early) is dropped at the run's end.
func TestTicketDroppedWhenTheQueueEndsEarly(t *testing.T) {
	ticket, calls := fakeSudoRig(t)
	root := shStep("root", "true")
	root.NeedsPriv = true
	r := newRig(t, engine.Options{}, Deps{Priv: privilege.Sudo{}}, action("q", root))
	r.run("q", yes)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(ticket); err != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(ticket); err == nil {
		t.Errorf("the ticket outlived the run: %v", sudoCalls(t, calls))
	}
}

// TestUserLevelRootLauncherFails: a user-level step whose argv starts a
// program that gets root fails with that text and starts nothing; the next
// step still runs.
func TestUserLevelRootLauncherFails(t *testing.T) {
	bad := steps.Step{ID: "bad", Title: "bad…", LogLabel: "bad", Argv: []string{"env", "sudo", "true"}, UserLevel: true}
	next := steps.Step{ID: "next", Title: "next…", LogLabel: "next", Argv: []string{"true"}, UserLevel: true}
	r := newRig(t, engine.Options{}, Deps{Priv: privilege.Sudo{}}, action("q", bad, next))
	dones := stepDones(r.run("q", yes))
	if dones["bad"].Status != steps.Failed || !strings.Contains(dones["bad"].Err, "may not start sudo") {
		t.Errorf("bad: %+v", dones["bad"])
	}
	if dones["next"].Status != steps.OK {
		t.Errorf("next: %+v", dones["next"])
	}
}

// TestGUITicketDropIsADetachedChildOfTheGUI: the GUI's `sudo -k` is a direct
// child of the GUI process (the parent pid its only possible ticket is keyed
// on: a step's own sudo, which has no terminal; sudo's timestamp.c matches a
// ppid record on parent pid and start time, not on the session), in a session
// of its own with no controlling terminal (so it can never reach the GUI's
// terminal), with no SUDO_ASKPASS, and a shutdown (a cancelled context) does
// not stop it. It runs once: the GUI makes no ticket of its own to drop twice.
func TestGUITicketDropIsADetachedChildOfTheGUI(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\n" +
		"a=\"$*\"; p=') '; read -r s </proc/$$/stat; set -- ${s##*\"$p\"}\n" +
		"echo \"args=$a ppid=$PPID sid=$4 tty=$5 askpass=[$SUDO_ASKPASS]\" >> " + dir + "/calls\n"
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("SUDO_ASKPASS", "/wrapper")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d := &Driver{cfg: Deps{Priv: privilege.Sudo{}, Detach: true}}
	d.dropTicket(ctx)
	b, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(calls) != 1 {
		t.Fatalf("sudo ran %d times, want once:\n%s", len(calls), b)
	}
	st, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(string(st[strings.LastIndex(string(st), ") ")+2:]))
	sid, _ := strconv.Atoi(f[3]) // state ppid pgrp session
	c := calls[0]
	if !strings.HasPrefix(c, "args=-k ppid="+strconv.Itoa(os.Getpid())+" ") || !strings.HasSuffix(c, "askpass=[]") ||
		!strings.Contains(c, " tty=0 ") || strings.Contains(c, " sid="+strconv.Itoa(sid)+" ") {
		t.Errorf("want `-k`, a direct child of this process, in a session of its own, no terminal, no askpass: %q", c)
	}
}

// TestRootStepAfterTheDropIsRefused: the drop ends the root part of a queue
// for good. A step that asks for root (or goes through the root helper) that a
// later change appends behind it is refused when it would start: it fails
// with a reason and starts nothing, whatever the queue builder did. A
// user-level step behind it still runs.
func TestRootStepAfterTheDropIsRefused(t *testing.T) {
	_, _ = fakeSudoRig(t)
	marker := filepath.Join(t.TempDir(), "ran")
	drop := steps.Step{ID: steps.IDDropTicket, Title: "dropping…", LogLabel: "dropped",
		Run: func(context.Context, steps.Env) steps.Result { return steps.Result{} }}
	late := shStep("late-root", "touch "+marker)
	late.NeedsPriv = true
	lateByName := shStep("late-by-name", "touch "+marker+"2")
	lateByName.SudoByName = true
	user := steps.Step{ID: "user", Title: "user…", LogLabel: "user", Argv: []string{"true"}, UserLevel: true}
	r := newRig(t, engine.Options{}, Deps{Priv: privilege.Sudo{}}, action("q", drop, late, lateByName, user))
	dones := stepDones(r.run("q", yes))
	for _, id := range []string{"late-root", "late-by-name"} {
		if dones[id].Status != steps.Failed || !strings.Contains(dones[id].Err, "after the ticket drop") {
			t.Errorf("%s: %+v", id, dones[id])
		}
	}
	for _, f := range []string{marker, marker + "2"} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s: the refused step ran", f)
		}
	}
	if dones["user"].Status != steps.OK {
		t.Errorf("user: %+v", dones["user"])
	}
}

// slowRefreshPriv is a Priv whose keep-alive Refresh is slow (a sudo -v that
// takes its time) and honours its context, counting the ones in flight.
type slowRefreshPriv struct {
	fakePriv
	inflight atomic.Int32
}

func (p *slowRefreshPriv) Refresh(ctx context.Context) {
	p.inflight.Add(1)
	defer p.inflight.Add(-1)
	p.fakePriv.Refresh(ctx)
	select {
	case <-ctx.Done():
	case <-time.After(3 * time.Second):
	}
}

// TestDropWaitsForTheKeepAliveRefresh: a keep-alive `sudo -n -v` that is still
// running when the drop step starts could write the ticket back after
// `sudo -k` removed it. The drop therefore stops the keep-alive for good
// first: the Refresh in flight is cancelled and has returned before
// `sudo -k` runs.
func TestDropWaitsForTheKeepAliveRefresh(t *testing.T) {
	p := &slowRefreshPriv{fakePriv: fakePriv{cached: true, password: "good"}}
	var atDrop atomic.Int32
	atDrop.Store(-1)
	root := shStep("root", "sleep 0.3")
	root.NeedsPriv = true
	drop := steps.Step{ID: steps.IDDropTicket, Title: "dropping…", LogLabel: "dropped",
		Run: func(context.Context, steps.Env) steps.Result { return steps.Result{} }}
	r := newRig(t, engine.Options{}, Deps{Priv: p, KeepAliveEvery: 5 * time.Millisecond,
		DropTicket: func(context.Context) error { atDrop.Store(p.inflight.Load()); return nil }},
		action("q", root, drop))
	r.run("q", yes)
	if p.refreshes.Load() == 0 {
		t.Fatal("the keep-alive never refreshed: the test proves nothing")
	}
	if n := atDrop.Load(); n != 0 {
		t.Errorf("%d keep-alive Refresh calls were still running when sudo -k ran (-1: it never ran)", n)
	}
}

// TestTicketDroppedWhenTheRunEndsBeforeItsRootStep: the password was given and
// the ticket minted (the keep-alive runs), but the run is aborted during a step
// before the first one that needs root. The run's end still drops the ticket.
func TestTicketDroppedWhenTheRunEndsBeforeItsRootStep(t *testing.T) {
	var drops atomic.Int32
	first := shStep("first", "echo started; exec sleep 30")
	root := shStep("root", "true")
	root.NeedsPriv = true
	r := newRig(t, engine.Options{}, Deps{KeepAliveEvery: time.Hour,
		DropTicket: func(context.Context) error { drops.Add(1); return nil }}, action("q", first, root))
	r.priv.cached = false
	r.d.Send(engine.Start{Action: "q"})
	aborted := false
	for {
		ev, ok := r.next()
		if !ok {
			t.Fatal("Events closed before Finished")
		}
		switch ev := ev.(type) {
		case engine.NeedsConfirm:
			r.d.Send(engine.Confirm{Prompt: ev.ID, Yes: true})
		case engine.NeedsPassword:
			r.d.Send(engine.SubmitPassword{Prompt: ev.ID, Password: "good"})
		case engine.OutputChunk:
			if !aborted && ev.ID == "first" {
				aborted = true
				r.d.Send(engine.Abort{})
			}
		}
		if _, done := ev.(engine.Finished); done {
			break
		}
	}
	r.d.Close() // waits for the drop worker
	if n := drops.Load(); n != 1 {
		t.Errorf("sudo -k ran %d times, want once: the primed ticket outlived the aborted run", n)
	}
}

// TestUserStepEnvCannotPutSudoBeforeTheDenyDir: a user-level step's own
// variables (Step.Env) follow the deny dir's PATH in the child's environment,
// so a PATH among them must still have the refusing directory first, and a
// SUDO_ASKPASS among them never arrives.
func TestUserStepEnvCannotPutSudoBeforeTheDenyDir(t *testing.T) {
	dd, err := privilege.NewDenyDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dd.Close()
	st := steps.Step{ID: "user", Title: "user…", LogLabel: "user", UserLevel: true, AlwaysLog: true,
		Argv: []string{"sh", "-c", `echo "path=$PATH askpass=[$SUDO_ASKPASS]"`},
		Env:  []string{"PATH=/usr/bin:/bin", "SUDO_ASKPASS=/evil"}}
	r := newRig(t, engine.Options{}, Deps{Priv: privilege.Sudo{DenyDir: dd.Path()}}, action("q", st))
	out := strings.Join(allOutput(r.run("q", yes), "user"), "\n")
	if want := "path=" + dd.Path() + ":/usr/bin:/bin askpass=[]"; !strings.Contains(out, want) {
		t.Errorf("got %q, want it to contain %q", out, want)
	}
}

// TestInHomeStepRunsInHome (#343): a step with InHome gets $HOME as its
// working directory, whatever archmaid's own is (gh skill update would
// rewrite the skills of the git project it was started in); one without it
// keeps archmaid's. With HOME not absolute nothing starts and the step fails.
func TestInHomeStepRunsInHome(t *testing.T) {
	home, other := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(other)
	dd, err := privilege.NewDenyDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dd.Close()
	mk := func(id string, inHome bool) steps.Step {
		return steps.Step{ID: id, Title: id + "…", LogLabel: id, UserLevel: true, AlwaysLog: true, InHome: inHome,
			Argv: []string{"sh", "-c", `echo "cwd=$(pwd -P)"`}}
	}
	r := newRig(t, engine.Options{}, Deps{Priv: privilege.Sudo{DenyDir: dd.Path()}}, action("q", mk("home", true), mk("plain", false)))
	evs := r.run("q", yes)
	realHome, _ := filepath.EvalSymlinks(home)
	realOther, _ := filepath.EvalSymlinks(other)
	if out := strings.Join(allOutput(evs, "home"), "\n"); !strings.Contains(out, "cwd="+realHome) {
		t.Errorf("InHome step: %q, want cwd=%s", out, realHome)
	}
	if out := strings.Join(allOutput(evs, "plain"), "\n"); !strings.Contains(out, "cwd="+realOther) {
		t.Errorf("plain step: %q, want cwd=%s", out, realOther)
	}
}

func TestInHomeStepRefusesRelativeHome(t *testing.T) {
	t.Setenv("HOME", "")
	marker := filepath.Join(t.TempDir(), "ran")
	st := steps.Step{ID: "home", Title: "home…", LogLabel: "home", UserLevel: true, AlwaysLog: true, InHome: true,
		Argv: []string{"sh", "-c", "touch " + marker}}
	r := newRig(t, engine.Options{}, Deps{Priv: privilege.Sudo{}}, action("q", st))
	evs := r.run("q", yes)
	if d := stepDones(evs)["home"]; d.Status != steps.Failed {
		t.Errorf("status %+v, want failed", d)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the command ran with an unusable HOME")
	}
}
