package updaters_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	. "github.com/Enzord758/archmaid/internal/updaters"
)

// dmsTree builds the owner's shape (#334) under a home: the DMS folder is a
// link into a "dotfiles" folder, with a git plugin, two monorepo links into a
// .repos checkout (one with a .meta), a hand-made plugin, and the odd ones.
func dmsTree(t *testing.T) (home, plugins string) {
	t.Helper()
	root := t.TempDir()
	home = filepath.Join(root, "home")
	dots := filepath.Join(root, "dotfiles", "DankMaterialShell")
	plugins = filepath.Join(dots, "plugins")
	mk := func(p ...string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(p...), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(plugins, name)); err != nil {
			t.Fatal(err)
		}
	}
	file := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(plugins, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk(home, ".config")
	if err := os.Symlink(dots, filepath.Join(home, ".config", "DankMaterialShell")); err != nil {
		t.Fatal(err)
	}
	mk(plugins, "cavaVisualizer", ".git")
	mk(plugins, ".repos", "h1", ".git")
	mk(plugins, ".repos", "h1", "dankKDEConnect")
	mk(plugins, ".repos", "h1", "dankLauncherKeys", "src")
	mk(plugins, ".repos", "h2", "NoGit") // a checkout folder with no .git
	mk(plugins, "wallPicker")
	file("wallPicker/plugin.json", `{"id":"wallPicker"}`)
	link(filepath.Join(plugins, ".repos", "h1", "dankKDEConnect"), "dankKDEConnect")
	file("dankKDEConnect.meta", "repo=x\n")
	link(filepath.Join(".repos", "h1", "dankLauncherKeys"), "dankLauncherKeys") // relative link
	link(filepath.Join(plugins, ".repos", "h2", "NoGit"), "noGit")
	mk(plugins, "metaOnly") // a folder with a .meta and no .git
	file("metaOnly.meta", "repo=y\n")
	link(filepath.Join(plugins, "loopB"), "loopA")
	link(filepath.Join(plugins, "loopA"), "loopB")
	link(filepath.Join(plugins, "gone"), "dangling")
	mk(plugins, "-rf", ".git")   // a name that would be an option
	mk(plugins, "badId", ".git") // a manifest id that is a path
	file("badId/plugin.json", `{"id":"../x"}`)
	mk(plugins, "named", ".git") // the manifest id is what dms is asked for
	file("named/plugin.json", `{"id":"realId","name":"Named"}`)
	mk(plugins, "broken", ".git") // a manifest that is not JSON: the folder name
	file("broken/plugin.json", `{`)
	mk(plugins, "elsewhere") // a link out of the folder, to one with a .git above it only
	mk(root, "outside", "above", ".git")
	mk(root, "outside", "above", "plug")
	link(filepath.Join(root, "outside", "above", "plug"), "outsideLink")
	file("notes.txt", "a file is not a plugin")
	mk(plugins, ".hidden", ".git")
	return home, plugins
}

func dmsEnv(home string, env map[string]string) DetectEnv {
	return DetectEnv{Home: home, Getenv: func(k string) string { return env[k] }, Stat: os.Stat}
}

func TestDMSPluginsClassification(t *testing.T) {
	home, _ := dmsTree(t)
	got := map[string]DMSPlugin{}
	var names []string
	for _, p := range DMSPlugins(dmsEnv(home, nil)) {
		got[p.Name] = p
		names = append(names, p.Name)
	}
	if !slices.IsSorted(names) {
		t.Errorf("not in name order: %v", names)
	}
	for _, n := range []string{"notes.txt", ".repos", ".hidden", "dankKDEConnect.meta", "metaOnly.meta"} {
		if _, ok := got[n]; ok {
			t.Errorf("%s is not a plugin", n)
		}
	}
	updatable := map[string]string{
		"cavaVisualizer":   "cavaVisualizer",   // a folder with .git
		"dankKDEConnect":   "dankKDEConnect",   // a link into the .repos checkout, a .meta
		"dankLauncherKeys": "dankLauncherKeys", // a relative link; the .git is the checkout's, two levels up
		"metaOnly":         "metaOnly",         // a .meta alone
		"named":            "realId",           // the manifest id wins
		"broken":           "broken",           // a manifest that is not JSON
	}
	for n, id := range updatable {
		if p := got[n]; p.Kind != DMSUpdatable || p.ID != id || p.Why != "" {
			t.Errorf("%s: %+v, want updatable as %q", n, p, id)
		}
	}
	local := map[string]string{
		"wallPicker":  "a local plugin (not a git checkout), left alone",
		"noGit":       "a local plugin",
		"elsewhere":   "a local plugin",
		"outsideLink": "a local plugin", // a .git above the target is no checkout of its own
	}
	for n, why := range local {
		if p := got[n]; p.Kind != DMSLocal || !strings.Contains(p.Why, why) || p.ID != "" {
			t.Errorf("%s: %+v, want local %q", n, p, why)
		}
	}
	for n, why := range map[string]string{
		"loopA": "cannot be followed", "loopB": "cannot be followed",
		"dangling": "cannot be followed",
		"-rf":      "not a usable plugin id", "badId": `"../x" is not a usable plugin id`,
	} {
		if p := got[n]; p.Kind != DMSUnusable || !strings.Contains(p.Why, why) {
			t.Errorf("%s: %+v, want unusable %q", n, p, why)
		}
	}
	if len(got) != len(updatable)+len(local)+5 {
		t.Errorf("unexpected entries: %v", names)
	}
}

// TestDMSPluginsBuildOneCmdPerPlugin: an argv per updatable plugin, a skip row
// (no argv) for each other one, in name order; an id never starts with "-".
func TestDMSPluginsBuildOneCmdPerPlugin(t *testing.T) {
	home, _ := dmsTree(t)
	s, _ := ByID("dms-plugins")
	var argv []string
	skips := 0
	for _, c := range s.Commands(dmsEnv(home, nil), Config{}) {
		if len(c.Argv) == 0 {
			skips++
			if c.Skip == "" || c.Label == "" {
				t.Errorf("skip row without a reason or label: %+v", c)
			}
			continue
		}
		if len(c.Argv) != 4 || strings.Join(c.Argv[:3], " ") != "dms plugins update" || strings.HasPrefix(c.Argv[3], "-") || strings.ContainsAny(c.Argv[3], "/ \t\n") {
			t.Errorf("argv %q", c.Argv)
		}
		if c.Label == "" || c.Timeout <= 0 {
			t.Errorf("label/timeout: %+v", c)
		}
		argv = append(argv, c.Argv[3])
	}
	want := []string{"broken", "cavaVisualizer", "dankKDEConnect", "dankLauncherKeys", "metaOnly", "realId"}
	if !slices.Equal(argv, want) {
		t.Errorf("ids %v, want %v", argv, want)
	}
	if skips != 9 {
		t.Errorf("%d skip rows, want 9 (4 local, 2 loops, 1 dangling, 2 unusable)", skips)
	}
}

// TestDMSPluginsDiscovery: dms-plugins is detected when the folder has a
// plugin dms can update; with none, the reason says why (the Settings list
// shows it): no folder, an empty one, or only hand-made plugins.
func TestDMSPluginsDiscovery(t *testing.T) {
	f := newFake(t, "dms")
	reason := func() (bool, string) {
		d := find(t, Discover(f.detect(), Config{}), "dms-plugins")
		return d.Detected, d.Reason
	}
	if ok, why := reason(); ok || !strings.Contains(why, "no plugins in") {
		t.Errorf("no folder: %v %q", ok, why)
	}
	f.dmsPlugin(t, "wallPicker", false)
	if ok, why := reason(); ok || !strings.Contains(why, "no plugin") || !strings.Contains(why, "1 local") {
		t.Errorf("only a local plugin: %v %q", ok, why)
	}
	f.dmsPlugin(t, "cava", true)
	if ok, why := reason(); !ok || why != "" {
		t.Errorf("a git plugin: %v %q", ok, why)
	}
	d := find(t, Discover(f.detect(), Config{}), "dms-plugins")
	if !d.Enabled {
		t.Errorf("not on by default: %+v", d)
	}
}

// TestDMSPluginsFolderFollowsXDGConfigHome: $XDG_CONFIG_HOME when absolute,
// else ~/.config (a relative one is ignored, like XDG_DATA_HOME).
func TestDMSPluginsFolderFollowsXDGConfigHome(t *testing.T) {
	home := t.TempDir()
	if got := DMSPluginsDir(dmsEnv(home, nil)); got != filepath.Join(home, ".config/DankMaterialShell/plugins") {
		t.Errorf("default %s", got)
	}
	xdg := t.TempDir()
	if got := DMSPluginsDir(dmsEnv(home, map[string]string{"XDG_CONFIG_HOME": xdg})); got != filepath.Join(xdg, "DankMaterialShell/plugins") {
		t.Errorf("XDG %s", got)
	}
	if got := DMSPluginsDir(dmsEnv(home, map[string]string{"XDG_CONFIG_HOME": "rel"})); got != filepath.Join(home, ".config/DankMaterialShell/plugins") {
		t.Errorf("relative %s", got)
	}
	if err := os.MkdirAll(filepath.Join(xdg, "DankMaterialShell/plugins/p/.git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if ps := DMSPlugins(dmsEnv(home, map[string]string{"XDG_CONFIG_HOME": xdg})); len(ps) != 1 || ps[0].ID != "p" {
		t.Errorf("%+v", ps)
	}
	if ps := DMSPlugins(dmsEnv(home, nil)); len(ps) != 0 {
		t.Errorf("the home's folder does not exist: %+v", ps)
	}
}
