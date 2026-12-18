package updaters

// Internal tests (package updaters): the Gate checks are unexported. The
// package's TestMain (main_test.go, package updaters_test) runs them under
// testenv.Run too; this file imports nothing of testenv, which would cycle.

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Enzord758/archmaid/internal/rootlauncher"
)

func editorSpec(t *testing.T, id string) Spec {
	t.Helper()
	for _, s := range editorUpdaters {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no %s in editorUpdaters", id)
	return Spec{}
}

func TestEditorUpdatersTable(t *testing.T) {
	script := filepath.Join(t.TempDir(), "update_plugins")
	os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755)
	env := DetectEnv{Home: "/home/u", Stat: func(p string) (fs.FileInfo, error) {
		if strings.HasSuffix(p, "/bin/update_plugins") {
			return os.Stat(script)
		}
		return os.Stat(p)
	}}
	want := map[string]struct {
		argv, gate string
		env        []string
		bins       []string
	}{
		"npm-global":        {argv: "npm update --location=global", gate: "npm root -g", bins: []string{"npm"}},
		"pnpm-global":       {argv: "pnpm update --global", gate: "pnpm root --global", bins: []string{"pnpm"}},
		"vscode":            {argv: "code --update-extensions", gate: "code --version", env: []string{"VSCODE_IPC_HOOK_CLI="}, bins: []string{"code"}},
		"vscode-insiders":   {argv: "code-insiders --update-extensions", gate: "code-insiders --version", env: []string{"VSCODE_IPC_HOOK_CLI="}, bins: []string{"code-insiders"}},
		"vscodium":          {argv: "codium --update-extensions", gate: "codium --version", env: []string{"VSCODE_IPC_HOOK_CLI="}, bins: []string{"codium"}},
		"vscodium-insiders": {argv: "codium-insiders --update-extensions", gate: "codium-insiders --version", env: []string{"VSCODE_IPC_HOOK_CLI="}, bins: []string{"codium-insiders"}},
		"tmux-tpm":          {argv: "/home/u/.config/tmux/plugins/tpm/bin/update_plugins all", env: []string{"GIT_TERMINAL_PROMPT=0"}, bins: []string{"tmux"}},
	}
	var got []string
	for _, s := range editorUpdaters {
		got = append(got, s.ID)
		w, ok := want[s.ID]
		if !ok {
			t.Errorf("unexpected entry %s", s.ID)
			continue
		}
		if s.Root != RootNone || s.SudoByName || !s.Default || s.Risk == "" || s.Verified == "" || !s.Net {
			t.Errorf("%s: Root/SudoByName/Default/Risk/Verified/Net: %+v", s.ID, s)
		}
		cmds := s.Commands(env, Config{})
		if len(cmds) != 1 {
			t.Fatalf("%s: %d commands", s.ID, len(cmds))
		}
		c := cmds[0]
		if strings.Join(c.Argv, " ") != w.argv || !slices.Equal(c.Env, w.env) || c.Timeout <= 0 || len(c.OKExit) != 0 {
			t.Errorf("%s: %+v, want argv %q env %v", s.ID, c, w.argv, w.env)
		}
		if bad := rootlauncher.Find(c.Argv); bad != "" {
			t.Errorf("%s: root launcher %q in %v", s.ID, bad, c.Argv)
		}
		var bins []string
		for _, r := range s.Detect {
			bins = append(bins, r.Bins()...)
		}
		if !slices.Equal(bins, w.bins) {
			t.Errorf("%s: Detect binaries %v, want %v", s.ID, bins, w.bins)
		}
		if (s.Gate == nil) != (w.gate == "") {
			t.Errorf("%s: Gate presence", s.ID)
		}
		if s.Gate != nil {
			if strings.Join(s.Gate.Argv, " ") != w.gate || !s.Gate.Pred.ExitOK || s.Gate.Check == nil {
				t.Errorf("%s: gate %+v", s.ID, s.Gate)
			}
			if bad := rootlauncher.Find(s.Gate.Argv); bad != "" {
				t.Errorf("%s: root launcher %q in the gate", s.ID, bad)
			}
		}
		// The same refusal a custom entry gets when updaters.json is read.
		if err := (Config{Custom: []CustomUpdater{{ID: "x", Argv: c.Argv}}}).Validate(); err != nil {
			t.Errorf("%s: %v", s.ID, err)
		}
	}
	if len(got) != len(want) {
		t.Errorf("entries %v", got)
	}
}

// owners fakes ownership by path prefix (the longest prefix wins).
func owners(uid int, m map[string]int) ownerFS {
	f := realOwnerFS
	f.UID = uid
	f.Owner = func(p string, _ fs.FileInfo) (int, bool) {
		best, owner := -1, 0
		for pre, o := range m {
			if (p == pre || strings.HasPrefix(p, pre+"/")) && len(pre) > best {
				best, owner = len(pre), o
			}
		}
		return owner, best >= 0
	}
	return f
}

// noSuchDir is a folder name no machine has under /usr/lib.
const noSuchDir = "archmaid-test-no-such-dir"

func TestGlobalDirCheck(t *testing.T) {
	const me, root = 1000, 0
	// resolve first: the temp dir itself may sit behind a symlink (/tmp).
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mine, theirs := filepath.Join(base, "mine"), filepath.Join(base, "rootowned")
	for _, d := range []string{filepath.Join(mine, "lib", "node_modules"), filepath.Join(theirs, "lib", "node_modules"), filepath.Join(base, "ro")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.Chmod(filepath.Join(base, "ro"), 0o500)
	// A symlink in the user's own tree to the root-owned directory.
	os.Symlink(filepath.Join(theirs, "lib", "node_modules"), filepath.Join(mine, "lib", "link"))
	os.Symlink(filepath.Join(base, "nowhere"), filepath.Join(mine, "lib", "dangling"))
	fsx := owners(me, map[string]int{base: me, theirs: root})
	check := globalDirCheck(fsx, "npm", "set a user prefix (npm config set prefix ~/.local)")

	for _, c := range []struct {
		name, out string
		run       bool
		reason    string
	}{
		{"user-owned, exists", filepath.Join(mine, "lib", "node_modules") + "\n", true, ""},
		{"user-owned, not created yet", filepath.Join(mine, "lib", "a", "b", "node_modules"), true, ""},
		{"root-owned", filepath.Join(theirs, "lib", "node_modules") + "\n", false, "is owned by root; set a user prefix (npm config set prefix ~/.local) to let archmaid update it"},
		{"root-owned, not created yet", filepath.Join(theirs, "lib", "new", "node_modules"), false, "owned by root"},
		{"symlink to a root-owned dir reported user-owned", filepath.Join(mine, "lib", "link") + "\n", false, "is a link to " + filepath.Join(theirs, "lib", "node_modules") + " (owned by root); point it at a folder you own"},
		{"below the symlink", filepath.Join(mine, "lib", "link", "pkg"), false, "owned by root"},
		{"dangling symlink", filepath.Join(mine, "lib", "dangling"), false, "cannot be checked"},
		{"a parent that is the user's", filepath.Join(base, "mine") + "\n", true, ""},
		{"not writable", filepath.Join(base, "ro") + "\n", false, "not a writable directory"},
		{"noise, then the path", "npm notice new version\n" + filepath.Join(mine, "lib") + "\n", true, ""},
		{"empty", "\n", false, "absolute"},
		{"relative", "node_modules\n", false, "absolute"},
	} {
		run, why := check(c.out)
		if run != c.run || (c.reason != "" && !strings.Contains(why, c.reason)) || (run && why != "") || (!run && why == "") {
			t.Errorf("%s: run=%v reason=%q", c.name, run, why)
		}
	}

	// Not a directory, owned by the user.
	f := filepath.Join(mine, "file")
	os.WriteFile(f, nil, 0o644)
	if run, why := check(f); run || !strings.Contains(why, "writable directory") {
		t.Errorf("a file: run=%v %q", run, why)
	}
	// Another user's, not root's.
	other := owners(me, map[string]int{base: 2000})
	if run, why := globalDirCheck(other, "pnpm", "point PNPM_HOME at your own dir")(mine); run || !strings.Contains(why, "another user") || !strings.Contains(why, "PNPM_HOME") {
		t.Errorf("another user: run=%v %q", run, why)
	}
	// Under /usr is a skip even when the (fake) owner is the user, and a
	// symlink from the user's own tree into /usr resolves to it.
	usr := owners(me, map[string]int{"/": me})
	if run, why := globalDirCheck(usr, "npm", "h")("/usr/lib/node_modules"); run || !strings.Contains(why, "under /usr") {
		t.Errorf("/usr: run=%v %q", run, why)
	}
	os.Symlink("/usr/lib", filepath.Join(mine, "usrlink"))
	// The advice differs: the prefix is set, a link leads out of the user's
	// tree, so no set-a-prefix hint (#339). A plain /usr path keeps it.
	for _, tool := range []string{"npm", "pnpm"} {
		// A folder under the link that exists on no machine, so the nearest
		// existing target is /usr/lib itself (/usr/lib/node_modules exists
		// wherever nodejs is installed, as in the test VM).
		dir := filepath.Join(mine, "usrlink", noSuchDir, "node_modules")
		run, why := globalDirCheck(usr, tool, "HINT")(dir)
		want := "global " + tool + " dir " + dir + " is a link to /usr/lib (root's); point it at a folder you own"
		if run || why != want {
			t.Errorf("symlink into /usr: run=%v %q, want %q", run, why, want)
		}
		if _, why := globalDirCheck(usr, tool, "HINT")("/usr/lib/node_modules"); !strings.Contains(why, "under /usr, root's; HINT to let archmaid") {
			t.Errorf("plain /usr lost its hint: %q", why)
		}
	}
	// A link to a directory of another owner: the same wording, with the owner.
	os.Mkdir(filepath.Join(mine, "otherdir"), 0o755)
	os.Symlink(filepath.Join(mine, "otherdir"), filepath.Join(mine, "otherlink"))
	oth := owners(me, map[string]int{filepath.Join(mine, "otherdir"): 0})
	if _, why := globalDirCheck(oth, "npm", "HINT")(filepath.Join(mine, "otherlink")); !strings.Contains(why, "is a link to ") || !strings.Contains(why, "owned by root") || strings.Contains(why, "HINT") {
		t.Errorf("link to a root-owned dir: %q", why)
	}
}

// The real owner lookup: a temp dir of this test is ours; /usr never is.
func TestGlobalDirCheckRealOwner(t *testing.T) {
	check := globalDirCheck(realOwnerFS, "npm", "set a user prefix (npm config set prefix ~/.local)")
	d := t.TempDir()
	if run, why := check(filepath.Join(d, "lib", "node_modules")); !run {
		t.Errorf("own temp dir: %q", why)
	}
	if run, why := check("/usr/lib/node_modules"); run || why == "" {
		t.Errorf("/usr/lib/node_modules: run=%v %q", run, why)
	}
	link := filepath.Join(d, "to-usr")
	os.Symlink("/usr/lib", link)
	if run, why := check(filepath.Join(link, noSuchDir, "node_modules")); run || !strings.Contains(why, "is a link to /usr/lib (root's); point it at a folder you own") || strings.Contains(why, "set a user prefix") {
		t.Errorf("symlink to /usr/lib: run=%v %q", run, why)
	}
	// A root-owned directory outside /usr (the filesystem root is on any
	// machine): skipped for its owner, not its place.
	if os.Geteuid() != 0 {
		if run, why := check("/lib-does-not-exist/node_modules"); run || !strings.Contains(why, "owned by root") {
			t.Errorf("under /: run=%v %q", run, why)
		}
	}
}

func TestNpmAndPnpmGatesEval(t *testing.T) {
	d, _ := filepath.EvalSymlinks(t.TempDir())
	for _, id := range []string{"npm-global", "pnpm-global"} {
		g := *editorSpec(t, id).Gate
		if run, why := g.Eval(1, ""); run || !strings.Contains(why, "exit 1") {
			t.Errorf("%s: a failing probe must skip: %v %q", id, run, why)
		}
		if run, why := g.Eval(0, "/usr/lib/node_modules\n"); run || why == "" {
			t.Errorf("%s: /usr must skip: %v", id, run)
		}
		if run, why := g.Eval(0, filepath.Join(d, "lib", "node_modules")+"\n"); !run || why != "" {
			t.Errorf("%s: a user-owned dir must run: %v %q", id, run, why)
		}
	}
}

func TestVersionGate(t *testing.T) {
	g := *editorSpec(t, "vscode").Gate
	for _, c := range []struct {
		out    string
		run    bool
		reason string
	}{
		{"1.86.0\nabcdef\nx64\n", true, ""},
		{"1.99.3\n", true, ""},
		{"2.0.0\n", true, ""},
		{"1.87.0-insider\nabc\n", true, ""},
		{"1.85.2\nabc\nx64\n", false, "older than 1.86"},
		{"0.9.0\n", false, "older than"},
		{"1.9.0\n", false, "older than"},
		{"", false, "did not print a version"},
		{"Usage: code\n", false, "did not print a version"},
	} {
		run, why := g.Eval(0, c.out)
		if run != c.run || (c.reason != "" && !strings.Contains(why, c.reason)) {
			t.Errorf("%q: run=%v %q", c.out, run, why)
		}
	}
	if run, _ := g.Eval(1, "1.90.0\n"); run {
		t.Error("a failing --version must skip")
	}
}

func TestTpmScriptSearch(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{}
	e := DetectEnv{Home: home, Getenv: func(k string) string { return env[k] }, Stat: os.Stat}
	mk := func(dir string, mode os.FileMode) string {
		p := filepath.Join(dir, "bin", "update_plugins")
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("#!/bin/sh\n"), mode)
		os.Chmod(p, mode)
		return p
	}
	if _, ok := tpmScript(e); ok {
		t.Fatal("nothing installed")
	}
	legacy := mk(filepath.Join(home, ".tmux", "plugins", "tpm"), 0o755)
	if got, _ := tpmScript(e); got != legacy {
		t.Errorf("~/.tmux: %s", got)
	}
	xdg := mk(filepath.Join(home, ".config", "tmux", "plugins", "tpm"), 0o755)
	if got, _ := tpmScript(e); got != xdg {
		t.Errorf("the XDG place comes before ~/.tmux: %s", got)
	}
	custom := t.TempDir()
	viaEnv := mk(filepath.Join(custom, "tpm"), 0o755)
	env["TMUX_PLUGIN_MANAGER_PATH"] = custom + "/" // tpm's own value ends in a slash
	if got, _ := tpmScript(e); got != viaEnv {
		t.Errorf("$TMUX_PLUGIN_MANAGER_PATH comes first: %s", got)
	}
	env["TMUX_PLUGIN_MANAGER_PATH"] = "relative/plugins"
	if got, _ := tpmScript(e); got != xdg {
		t.Errorf("a relative $TMUX_PLUGIN_MANAGER_PATH is ignored: %s", got)
	}
	env["TMUX_PLUGIN_MANAGER_PATH"] = ""
	os.Chmod(xdg, 0o644)
	if got, _ := tpmScript(e); got != legacy {
		t.Errorf("a script that is not executable is skipped: %s", got)
	}
	os.Remove(legacy)
	os.Remove(xdg)
	if _, ok := tpmScript(e); ok {
		t.Error("no executable script left")
	}
}

func TestEditorDiscovery(t *testing.T) {
	bin, home := t.TempDir(), t.TempDir()
	for _, b := range []string{"npm", "pnpm", "tmux", "code", "codium"} {
		os.WriteFile(filepath.Join(bin, b), []byte("#!/bin/sh\n"), 0o755)
	}
	e := DetectEnv{Path: bin, Home: home, Getenv: func(string) string { return "" }, Stat: os.Stat}
	on := map[string]bool{}
	for _, f := range Discover(e, Config{}) {
		if f.Enabled {
			on[f.Spec.ID] = true
		}
	}
	for _, id := range []string{"npm-global", "pnpm-global", "vscode", "vscodium"} {
		if !on[id] {
			t.Errorf("%s not found", id)
		}
	}
	for _, id := range []string{"vscode-insiders", "vscodium-insiders", "tmux-tpm"} {
		if on[id] {
			t.Errorf("%s found without its binary or tpm", id)
		}
	}
	p := filepath.Join(home, ".tmux", "plugins", "tpm", "bin", "update_plugins")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755)
	tpmRow := func() Found {
		for _, f := range Discover(e, Config{}) {
			if f.Spec.ID == "tmux-tpm" {
				return f
			}
		}
		return Found{}
	}
	// tpm is installed but no tmux.conf loads it: a skip with a reason, not
	// a row that fails with tpm's FATAL (#339).
	if f := tpmRow(); f.Enabled || f.Detected || f.Reason != "tpm is not loaded by a tmux.conf" {
		t.Errorf("tpm without a tmux.conf: %+v", f)
	}
	conf := filepath.Join(home, ".tmux.conf")
	os.WriteFile(conf, []byte("set -g mouse on\n# run '~/.tmux/plugins/tpm/tpm'\nset -g @plugin 'tmux-plugins/tmux-sensible'\n"), 0o644)
	if f := tpmRow(); f.Enabled || f.Reason != "tpm is not loaded by a tmux.conf" {
		t.Errorf("a tmux.conf that does not mention tpm (a comment does not count): %+v", f)
	}
	os.WriteFile(conf, []byte("set -g @plugin 'tmux-plugins/tpm'\n"), 0o644)
	if f := tpmRow(); !f.Enabled {
		t.Errorf("tmux-tpm with ~/.tmux.conf: %+v", f)
	}
	os.Remove(conf)
	xdg := filepath.Join(home, "xdgcfg")
	os.MkdirAll(filepath.Join(xdg, "tmux"), 0o755)
	os.WriteFile(filepath.Join(xdg, "tmux", "tmux.conf"), []byte("run '~/.tmux/plugins/tpm/tpm'\n"), 0o644)
	if f := tpmRow(); f.Enabled {
		t.Errorf("an XDG_CONFIG_HOME nobody set: %+v", f)
	}
	e.Getenv = func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return xdg
		}
		return ""
	}
	if f := tpmRow(); !f.Enabled {
		t.Errorf("tmux-tpm with $XDG_CONFIG_HOME/tmux/tmux.conf: %+v", f)
	}
	e.Getenv = func(string) string { return "" }
	os.RemoveAll(xdg)
	os.MkdirAll(filepath.Join(home, ".config", "tmux"), 0o755)
	os.WriteFile(filepath.Join(home, ".config", "tmux", "tmux.conf"), []byte("run '~/.tmux/plugins/tpm/tpm'\n"), 0o644)
	if f := tpmRow(); !f.Enabled {
		t.Errorf("tmux-tpm with ~/.config/tmux/tmux.conf: %+v", f)
	}
	// tmux without tpm is not enough, and tpm without tmux is not either.
	os.Remove(filepath.Join(bin, "tmux"))
	for _, f := range Discover(e, Config{}) {
		if f.Spec.ID == "tmux-tpm" && f.Detected {
			t.Error("tpm without tmux")
		}
	}
}
