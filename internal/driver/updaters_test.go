package driver

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/logstore"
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
	script("dms", "echo dms \"$@\"\n")                                            // gate says no: no --all
	script("gh", "echo gh \"$@\"; case \"$*\" in *hang*) exec sleep 30;; esac\n") // hangs: timeout
	home := t.TempDir()
	for _, d := range []string{".oh-my-zsh/tools", ".local/share/gh/extensions"} {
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
	ups := actions.UpdaterSteps(env)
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
		"updater-dms-plugins-gate": steps.Skipped, // this dms does not know --all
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
	for _, want := range []string{"OK: Oh My Zsh updated", "FAIL: Git repositories (/bad) updated", "OK: Git repositories (/good) updated",
		"SKIP: DMS plugins checked", "OK: GitHub CLI extensions updated", "FAIL: hangs updated"} {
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
