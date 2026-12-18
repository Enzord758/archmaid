package ui

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/downloads"
	"github.com/Enzord758/archmaid/internal/steps"
	"github.com/Enzord758/archmaid/internal/updaters"
)

// The Settings > Updaters card (#328), headless. Discovery runs against a
// fake machine under ARCHMAID_GUI_UPD_ROOT (a PATH of its own, its data
// home, and /var/lib/flatpak moved under it): no real tool is looked at or
// run. updaters.json is under a temp XDG_CONFIG_HOME.

func init() {
	covScenarios["cov-updaters"] = covUpdaters
	covScenarios["cov-updaters-bad"] = covUpdatersBad
	covOptions["cov-updaters"] = updatersFake
	covOptions["cov-updaters-bad"] = updatersFake
}

// updatersFake points discovery at the fake machine.
func updatersFake(o *Options, _ *report) {
	root := os.Getenv("ARCHMAID_GUI_UPD_ROOT")
	o.UpdatersEnv = func() updaters.DetectEnv {
		return updaters.DetectEnv{
			Path: filepath.Join(root, "bin"), Home: filepath.Join(root, "home"),
			Getenv: func(string) string { return "" },
			Stat: func(p string) (fs.FileInfo, error) {
				if strings.HasPrefix(p, "/var/lib/flatpak") {
					p = filepath.Join(root, p)
				}
				if !strings.HasPrefix(p, root) {
					return nil, fs.ErrNotExist // the real machine is never looked at
				}
				return os.Stat(p)
			},
		}
	}
	// An Env the Overview can plan from (#333): the hero's plan is built
	// from the same fake machine and the same updaters.json as the card.
	o.Engine.Env = actions.Env{
		AuditStep:       func() steps.Step { return steps.Step{ID: steps.IDAURAudit, Title: "Auditing AUR packages…"} },
		AuditReport:     func(context.Context) actions.Discovery { return actions.Notice{} },
		Downloads:       func() downloads.Options { return downloads.Options{} },
		DeleteDownloads: func(downloads.Plan) func(context.Context, steps.Env) steps.Result { return nil },
		LookPath:        func(string) (string, error) { return "", fs.ErrNotExist },
		Updaters: &actions.UpdaterSource{
			Detect: o.UpdatersEnv,
			Config: func() (updaters.Config, error) { return updaters.Load(updatersFile()) },
		},
	}
}

// heroPlan is the Overview's Full Cleanup plan as drawn, its step titles
// joined.
func heroPlan(w *Window) string {
	return strings.Join(labelsUnder(&w.heroSteps.Widget), "|")
}

// updatersMachine makes the fake machine: flatpak (user and system
// installations), dms, git and mytool on its PATH. oh-my-zsh and gh are not
// there.
func updatersMachine(t *testing.T) (root string) {
	t.Helper()
	root = t.TempDir()
	for _, n := range []string{"flatpak", "dms", "git", "mytool"} {
		p := filepath.Join(root, "bin", n)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 99\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"home/.local/share/flatpak/app", "var/lib/flatpak/app", "home/src/proj", "home/.config/DankMaterialShell/plugins/alpha/.git"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func writeUpdaters(t *testing.T, cfg, body string) string {
	t.Helper()
	p := filepath.Join(cfg, "archmaid", "updaters.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGUIUpdaters(t *testing.T) {
	root, cfg := updatersMachine(t), t.TempDir()
	writeUpdaters(t, cfg, `{"disabled":["dms-plugins"],"custom":[{"id":"my-tool","title":"My tool","argv":["mytool","up"]}]}`)
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(cfg, "archmaid"), 0o700) })
	covChild(t, "cov-updaters", "ARCHMAID_GUI_UPD_ROOT="+root, "XDG_CONFIG_HOME="+cfg, "HOME="+filepath.Join(root, "home"),
		"ARCHMAID_GUI_CHOOSE="+filepath.Join(root, "home", "src", "proj"), "ARCHMAID_GUI_STATE="+t.TempDir())
}

func TestGUIUpdatersMalformed(t *testing.T) {
	root, cfg := updatersMachine(t), t.TempDir()
	writeUpdaters(t, cfg, `{"nope": 1}`)
	covChild(t, "cov-updaters-bad", "ARCHMAID_GUI_UPD_ROOT="+root, "XDG_CONFIG_HOME="+cfg, "HOME="+filepath.Join(root, "home"),
		"ARCHMAID_GUI_STATE="+t.TempDir())
}

func updatersFile() string {
	return filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "archmaid", "updaters.json")
}

func covUpdaters(c *covEnv) {
	w := c.w
	c.quiet()
	u := w.set.upd
	load := func() updaters.Config {
		cfg, err := updaters.Load(updatersFile())
		c.ok(err == nil, "updaters.json: %v", err)
		return cfg
	}
	rowText := func(id string) string {
		if sw := u.sw[id]; sw != nil {
			return strings.Join(labelsUnder(&sw.Widget), "|")
		}
		return ""
	}
	waitDrawn := func(n int) func() bool { return func() bool { return u.drawn >= n } }
	waitScans := func(n int) func() bool { return func() bool { return u.scans >= n && u.drawn >= n } }
	repo := os.Getenv("ARCHMAID_GUI_CHOOSE")
	c.seqWhen(80,
		when{ready: waitDrawn(1), run: func() {
			// detected, on; the system one asks polkit
			c.ok(u.sw["flatpak-user"] != nil && u.sw["flatpak-user"].Active() && u.sw["flatpak-user"].Sensitive(), "flatpak-user not on")
			c.ok(u.sw["flatpak-system"] != nil && u.sw["flatpak-system"].Active(), "flatpak-system not on")
			c.ok(strings.Contains(rowText("flatpak-system"), "asks polkit") && !strings.Contains(rowText("flatpak-user"), "asks polkit"), "polkit tag: %q / %q", rowText("flatpak-system"), rowText("flatpak-user"))
			c.ok(strings.Contains(rowText("flatpak-user"), "low risk") && strings.Contains(rowText("dms-plugins"), "medium risk"), "risk tags: %q / %q", rowText("flatpak-user"), rowText("dms-plugins"))
			// detected, off (the file says so)
			c.ok(u.sw["dms-plugins"] != nil && !u.sw["dms-plugins"].Active() && u.sw["dms-plugins"].Sensitive(), "dms-plugins not off")
			// custom: shown read-only, tagged
			cu := u.sw["my-tool"]
			c.ok(cu != nil && cu.Active() && !cu.Sensitive() && strings.Contains(rowText("my-tool"), "custom"), "custom row: %v %q", cu != nil, rowText("my-tool"))
			// not installed: listed, in a collapsed group, with its reason, no switch
			c.ok(u.sw["oh-my-zsh"] == nil && u.sw["gh-extensions"] == nil, "a not installed updater has a switch")
			all := strings.Join(labelsUnder(&u.body.Widget), "|")
			// The machine has flatpak (two entries) and dms: every other registry entry is not installed.
			c.ok(strings.Contains(all, "Not installed ("+strconv.Itoa(len(updaters.Registry)-3)+")"), "the group says %q", all)
			for _, want := range []string{"Oh My Zsh", "GitHub CLI extensions", "Git repositories", "Not installed: "} {
				c.ok(strings.Contains(all, want), "%q is not listed: %s", want, all)
			}
			c.ok(!u.open, "the Not installed group starts open")
			c.ok(!u.banner.IsVisible(), "a banner for a good file: %q", u.banner.Text())
			// the Overview's plan lists what is on (#333)
			plan := heroPlan(w)
			c.ok(strings.Contains(plan, "Flatpak user apps") && !strings.Contains(plan, "DMS plugins"), "the hero plan at the start: %s", plan)
		}},
		when{run: func() { // switches save at once, and back
			u.sw["dms-plugins"].SetActive(true)
			c.ok(!slices.Contains(load().Disabled, "dms-plugins"), "dms-plugins still disabled: %v", load().Disabled)
			c.ok(strings.Contains(heroPlan(w), "DMS plugins"), "the hero plan lacks DMS plugins after its switch: %s", heroPlan(w))
			u.sw["flatpak-user"].SetActive(false)
			cfg := load()
			c.ok(slices.Equal(cfg.Disabled, []string{"flatpak-user"}) && len(cfg.Custom) == 1, "file after the toggles: %+v", cfg)
			c.ok(!strings.Contains(heroPlan(w), "Flatpak user apps"), "the hero plan keeps Flatpak user apps after its switch: %s", heroPlan(w))
		}},
		when{run: func() { // Add repository…: the folder dialog's answer is saved
			c.ok(u.add != nil && u.add.Sensitive(), "no Add repository button")
			u.add.Emit("clicked")
			c.ok(slices.Equal(load().GitRepos, []string{repo}), "repos in the file: %v", load().GitRepos)
			c.ok(u.repoRm[repo] != nil, "no Remove for %s", repo)
			u.add.Emit("clicked") // the same folder again
			c.ok(len(load().GitRepos) == 1 && strings.Contains(strings.Join(w.toasted, "|"), "already"), "a duplicate: %v %q", load().GitRepos, w.toasted)
		}},
		// Adding runs discovery again by itself, as Rescan does (#333).
		when{ready: waitScans(2), run: func() { // git-repos is detected once a repo is listed
			c.ok(u.sw["git-repos"] != nil && u.sw["git-repos"].Active(), "git-repos is not on after a repo was added")
			c.ok(strings.Contains(heroPlan(w), "Git repositories"), "the hero plan lacks the repository after Add: %s", heroPlan(w))
			u.repoRm[repo].Emit("clicked")
			c.ok(len(load().GitRepos) == 0, "repo not removed: %v", load().GitRepos)
			raw, _ := os.ReadFile(updatersFile())
			c.ok(!strings.Contains(string(raw), "git_repos"), "an empty list is written: %s", raw)
		}},
		// Removing the last repository drops the git-repos switch at once,
		// as the TUI does, with no Rescan (#333).
		when{ready: waitScans(3), run: func() {
			c.ok(u.sw["git-repos"] == nil, "git-repos is still shown after its last repository was removed")
			c.ok(!strings.Contains(heroPlan(w), "Git repositories"), "the hero plan keeps the repository after Remove: %s", heroPlan(w))
			// updaters.json edited by hand, then Rescan: the plan follows
			cfg := load()
			cfg.Disabled = append(cfg.Disabled, "dms-plugins")
			if err := updaters.Save(updatersFile(), cfg); err != nil {
				c.fail("%v", err)
			}
			c.ok(strings.Contains(heroPlan(w), "DMS plugins"), "the plan changed before the Rescan: %s", heroPlan(w))
			u.rescan.Emit("clicked")
		}},
		when{ready: waitScans(4), run: func() {
			c.ok(!strings.Contains(heroPlan(w), "DMS plugins"), "the hero plan keeps DMS plugins after a Rescan: %s", heroPlan(w))
		}},
		when{run: func() { // a failed save: a toast, the switch goes back
			dir := filepath.Dir(updatersFile())
			if err := os.Chmod(dir, 0o500); err != nil {
				c.fail("%v", err)
			}
			n := len(w.toasted)
			u.sw["flatpak-system"].SetActive(false)
			c.ok(len(w.toasted) == n+1 && strings.HasPrefix(w.toasted[n], "Couldn't save updaters.json"), "toasts %q", w.toasted[n:])
			c.ok(!slices.Contains(load().Disabled, "flatpak-system"), "the failed save changed the file")
		}},
		when{run: func() { // the switch went back (from an idle)
			c.ok(u.sw["flatpak-system"].Active(), "the switch stayed off after a failed save")
			if err := os.Chmod(filepath.Dir(updatersFile()), 0o700); err != nil {
				c.fail("%v", err)
			}
		}},
	)
}

func covUpdatersBad(c *covEnv) {
	w := c.w
	c.quiet()
	u := w.set.upd
	before, _ := os.ReadFile(updatersFile())
	c.seqWhen(80,
		when{ready: func() bool { return u.drawn >= 1 }, run: func() {
			c.ok(u.banner.IsVisible() && strings.Contains(u.banner.Text(), "nope"), "banner %q visible %v", u.banner.Text(), u.banner.IsVisible())
			c.ok(len(u.sw) > 0, "no list with a malformed file")
			for id, sw := range u.sw {
				c.ok(!sw.Sensitive(), "%s is sensitive", id)
			}
			c.ok(u.add != nil && !u.add.Sensitive(), "Add repository is sensitive")
			sw := u.sw["flatpak-user"]
			sw.SetActive(false) // as if a click got through: nothing is written, the switch goes back
			after, _ := os.ReadFile(updatersFile())
			c.ok(string(after) == string(before), "the file was written: %s", after)
		}},
		when{run: func() {
			c.ok(u.sw["flatpak-user"].Active(), "the switch changed")
			// fixed by hand, then Rescan
			if err := os.WriteFile(updatersFile(), []byte(`{}`), 0o600); err != nil {
				c.fail("%v", err)
			}
			u.rescan.Emit("clicked")
		}},
		when{ready: func() bool { return u.scans >= 2 && u.drawn >= 2 }, run: func() {
			c.ok(!u.banner.IsVisible(), "banner still up: %q", u.banner.Text())
			c.ok(u.sw["flatpak-user"].Sensitive() && u.add.Sensitive(), "still locked after the fix")
		}},
	)
}
