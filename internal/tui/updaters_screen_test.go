package tui

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Enzord758/archmaid/internal/updaters"
)

// updatersRig gives the screen its own config file and machine: a PATH with
// flatpak, dms, git and mytool (no gh, no zsh), user and system Flatpak
// installed, so flatpak-user, flatpak-system (asks polkit), dms-plugins and
// the custom entry are found.
type updatersRig struct {
	t    *testing.T
	cfg  string
	home string
}

func newUpdatersRig(t *testing.T, config string) *updatersRig {
	t.Helper()
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	sys := filepath.Join(home, "sysflatpak")
	for _, d := range []string{bin, sys, filepath.Join(home, ".local/share/flatpak/app"), filepath.Join(home, ".config/DankMaterialShell/plugins/alpha/.git")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"flatpak", "dms", "git", "mytool"} {
		if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r := &updatersRig{t: t, cfg: filepath.Join(home, "updaters.json"), home: home}
	if config != "" {
		if err := os.WriteFile(r.cfg, []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	op, od := updatersPath, updatersDetect
	updatersPath = func() string { return r.cfg }
	updatersDetect = func() updaters.DetectEnv {
		return updaters.DetectEnv{Path: bin, Home: home, Getenv: func(string) string { return "" },
			Stat: func(p string) (fs.FileInfo, error) {
				if p == "/var/lib/flatpak/app" {
					return os.Stat(sys)
				}
				return os.Stat(p)
			}}
	}
	t.Cleanup(func() { updatersPath, updatersDetect = op, od })
	return r
}

func (r *updatersRig) open() model {
	r.t.Helper()
	next, _ := sizedModel().openUpdaters()
	return next.(model)
}

func pressKeys(m model, keys ...string) model {
	for _, k := range keys {
		m = update(m, key(k))
	}
	return m
}

func typed(m model, s string) model {
	for _, r := range s {
		m = update(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return m
}

func (r *updatersRig) saved() updaters.Config {
	r.t.Helper()
	c, err := updaters.Load(r.cfg)
	if err != nil {
		r.t.Fatal(err)
	}
	return c
}

const upCustom = `{"custom":[{"id":"mine","title":"My tool","argv":["mytool","up"]}],"git_repos":["~/src/a"]}`

func TestUpdatersGolden(t *testing.T) {
	viewGolden(t, newUpdatersRig(t, upCustom).open())
}

func TestUpdatersNotInstalledUnfoldedGolden(t *testing.T) {
	r := newUpdatersRig(t, upCustom)
	m := r.open()
	for m.updaters.rows[m.updaters.cursor].kind != upMissing {
		m = pressKeys(m, "down")
	}
	viewGolden(t, pressKeys(m, "enter"))
}

func TestUpdatersInvalidConfigGolden(t *testing.T) {
	viewGolden(t, newUpdatersRig(t, `{"disabled": [`).open())
}

// TestUpdatersRowsAndTags: grouped by category, a risk tag on every row,
// "asks polkit" on flatpak-system only, "custom" on the user's entry, the
// undetected ones in a collapsed group that unfolds with the reason.
func TestUpdatersRowsAndTags(t *testing.T) {
	r := newUpdatersRig(t, upCustom)
	m := r.open()
	v := m.View()
	for _, want := range []string{"Packages", "Desktop", "Flatpak user apps", "Flatpak system apps", "DMS plugins", "My tool", "[low]", "[medium]", "Not installed (", "Repositories to pull", "~/src/a"} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q:\n%s", want, v)
		}
	}
	for _, l := range strings.Split(v, "\n") {
		has := func(s string) bool { return strings.Contains(l, s) }
		if has("asks polkit") != has("Flatpak system apps") {
			t.Errorf("polkit tag on the wrong row: %q", l)
		}
		if has(" custom") != has("My tool") {
			t.Errorf("custom tag on the wrong row: %q", l)
		}
	}
	if strings.Contains(v, "Oh My Zsh") || strings.Contains(v, "GitHub CLI") {
		t.Errorf("not installed updaters listed while folded:\n%s", v)
	}
	var missing int
	for _, f := range m.updaters.found {
		if !f.Detected && f.Spec.ID != "git-repos" {
			missing++
		}
	}
	if missing == 0 || !strings.Contains(v, fmt.Sprintf("Not installed (%d)", missing)) {
		t.Errorf("want the group to count %d:\n%s", missing, v)
	}
}

// TestUpdatersToggleSavesBothKinds: an updater on by default is switched off
// through "disabled", an opt-in one on through "enabled"; the file changes
// only on s.
func TestUpdatersToggleSavesBothKinds(t *testing.T) {
	r := newUpdatersRig(t, `{"enabled":[]}`)
	m := r.open()
	var userRow int
	for i, row := range m.updaters.rows {
		if row.kind == upUpdater && row.found.Spec.ID == "flatpak-user" {
			userRow = i
		}
	}
	m.updaters.cursor = userRow
	m = pressKeys(m, " ")
	if !strings.Contains(m.View(), "(unsaved)") || !strings.Contains(m.View(), "[ ] Flatpak user apps") {
		t.Fatalf("not switched off:\n%s", m.View())
	}
	if c := r.saved(); len(c.Disabled) != 0 {
		t.Fatalf("written before s: %+v", c)
	}
	m = pressKeys(m, "s")
	if c := r.saved(); len(c.Disabled) != 1 || c.Disabled[0] != "flatpak-user" {
		t.Fatalf("saved %+v", c)
	}
	if !strings.Contains(m.View(), "Saved.") || strings.Contains(m.View(), "(unsaved)") {
		t.Errorf("after save:\n%s", m.View())
	}
	m = pressKeys(m, " ") // on again: out of the list
	m = pressKeys(m, "s")
	if c := r.saved(); len(c.Disabled) != 0 {
		t.Errorf("still disabled: %+v", c)
	}
}

// TestUpdatersOptInGoesThroughEnabled uses an opt-in spec of the registry.
func TestUpdatersOptInGoesThroughEnabled(t *testing.T) {
	var optIn string
	for _, s := range updaters.Registry {
		if !s.Default {
			optIn = s.ID
		}
	}
	if optIn == "" {
		t.Skip("no opt-in updater in the registry")
	}
	var u updatersState
	f := updaters.Found{Spec: updaters.Spec{ID: optIn, Default: false}, Detected: true}
	u.toggle(f)
	if len(u.cfg.Enabled) != 1 || u.cfg.Enabled[0] != optIn || len(u.cfg.Disabled) != 0 {
		t.Errorf("%+v", u.cfg)
	}
}

// TestUpdatersCustomIsReadOnly: space on a custom row changes nothing.
func TestUpdatersCustomIsReadOnly(t *testing.T) {
	r := newUpdatersRig(t, upCustom)
	m := r.open()
	for i, row := range m.updaters.rows {
		if row.kind == upUpdater && row.found.Spec.Custom {
			m.updaters.cursor = i
		}
	}
	before := m.updaters.cfg
	m = pressKeys(m, " ")
	if got := m.updaters.cfg; len(got.Disabled) != len(before.Disabled) || m.updaters.dirty {
		t.Errorf("custom row toggled: %+v", got)
	}
	if !strings.Contains(m.View(), "edited in updaters.json") {
		t.Errorf("no note:\n%s", m.View())
	}
	m = pressKeys(m, "s")
	if c := r.saved(); len(c.Disabled) != 0 || len(c.Custom) != 1 {
		t.Errorf("saved %+v", c)
	}
}

// TestUpdatersGitRepos: add by typed path (keys that mean something else on
// the screen are plain text then), a refused path leaves the list alone, x
// removes, and s writes the list.
func TestUpdatersGitRepos(t *testing.T) {
	r := newUpdatersRig(t, "")
	m := r.open()
	m = pressKeys(m, "a")
	m = typed(m, "~/src/q x")
	m = pressKeys(m, "enter")
	if got := m.updaters.cfg.GitRepos; len(got) != 1 || got[0] != "~/src/q x" {
		t.Fatalf("repos %q", got)
	}
	m = pressKeys(m, "a")
	m = typed(m, "relative/dir")
	m = pressKeys(m, "enter")
	if len(m.updaters.cfg.GitRepos) != 1 || !strings.Contains(m.View(), "Not added") {
		t.Errorf("a relative path was accepted:\n%s", m.View())
	}
	m = pressKeys(m, "a")
	m = typed(m, "~/src/q x")
	m = pressKeys(m, "enter")
	if len(m.updaters.cfg.GitRepos) != 1 || !strings.Contains(m.View(), "already listed") {
		t.Errorf("duplicate:\n%s", m.View())
	}
	m = pressKeys(m, "a", "esc")
	if m.updaters.adding {
		t.Error("esc did not cancel")
	}
	m = pressKeys(m, "s")
	if c := r.saved(); len(c.GitRepos) != 1 {
		t.Fatalf("saved %+v", c)
	}
	for i, row := range m.updaters.rows {
		if row.kind == upRepo {
			m.updaters.cursor = i
		}
	}
	m = pressKeys(m, "x", "s")
	if c := r.saved(); len(c.GitRepos) != 0 {
		t.Errorf("not removed: %+v", c)
	}
}

// TestUpdatersInvalidConfigWritesNothing: a malformed file is shown as the
// error; no key writes over it; fixing the file and r recovers.
func TestUpdatersInvalidConfigWritesNothing(t *testing.T) {
	bad := `{"disabled": ["x",]}`
	r := newUpdatersRig(t, bad)
	m := r.open()
	if v := m.View(); !strings.Contains(v, "updaters.json is invalid") {
		t.Fatalf("no error shown:\n%s", v)
	}
	m = pressKeys(m, "a", "s", " ", "enter", "x")
	if b, _ := os.ReadFile(r.cfg); string(b) != bad {
		t.Errorf("the file changed: %q", b)
	}
	if err := os.WriteFile(r.cfg, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m = pressKeys(m, "r")
	if strings.Contains(m.View(), "invalid") || m.updaters.err != nil {
		t.Errorf("not recovered:\n%s", m.View())
	}
}

// TestUpdatersRescan: a tool installed meanwhile shows up on r.
func TestUpdatersRescan(t *testing.T) {
	r := newUpdatersRig(t, "")
	m := r.open()
	if strings.Contains(m.View(), "GitHub CLI") {
		t.Fatal("gh found before it is installed")
	}
	bin := filepath.Join(r.home, "bin")
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(r.home, ".local/share/gh/extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	m = pressKeys(m, "r")
	if !strings.Contains(m.View(), "Scanned again.") {
		t.Errorf("no note:\n%s", m.View())
	}
}

// TestUpdatersReachableFromTheMenu: the menu entry opens the screen, esc goes
// back.
func TestUpdatersReachableFromTheMenu(t *testing.T) {
	newUpdatersRig(t, "")
	m := sizedModel()
	for menu()[m.cursor].ID != idUpdaters {
		m = pressKeys(m, "down")
	}
	m = pressKeys(m, "enter")
	if m.screen != screenUpdaters {
		t.Fatalf("screen %v", m.screen)
	}
	if m = pressKeys(m, "esc"); m.screen != screenMenu {
		t.Errorf("esc: %v", m.screen)
	}
}
