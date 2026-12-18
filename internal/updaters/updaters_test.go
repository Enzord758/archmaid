package updaters_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	. "github.com/Enzord758/archmaid/internal/updaters"
)

var kebab = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func TestRegistryTable(t *testing.T) {
	want := []string{"flatpak-user", "flatpak-system", "oh-my-zsh", "dms-plugins", "git-repos", "gh-extensions"}
	var got []string
	seen := map[string]bool{}
	f := newFake(t)
	f.dmsPlugin(t, "alpha", true)
	env := f.detect()
	// A stat that also finds tpm's script (an executable temp file) wherever
	// it is looked for, so tmux-tpm's Build has something to build from.
	script := filepath.Join(t.TempDir(), "update_plugins")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env.Stat = func(p string) (fs.FileInfo, error) {
		if strings.HasSuffix(p, "/bin/update_plugins") {
			return os.Stat(script)
		}
		return os.Stat(p)
	}
	cfg := Config{GitRepos: []string{"/r"}}
	for _, s := range Registry {
		if !slices.Contains(want, s.ID) {
			continue // v1.2.0 groups: registry_lang_test.go and the editors' own table
		}
		got = append(got, s.ID)
		if !kebab.MatchString(s.ID) || seen[s.ID] {
			t.Errorf("%q: not kebab-case or duplicate", s.ID)
		}
		seen[s.ID] = true
		if s.Title == "" || s.Category == "" || s.Verified == "" || s.Risk == "" || !s.Default {
			t.Errorf("%s: Title/Category/Verified/Risk/Default unset", s.ID)
		}
		if len(s.Detect) == 0 {
			t.Errorf("%s: no detection", s.ID)
		}
		cmds := s.Commands(env, cfg)
		if len(cmds) == 0 {
			t.Errorf("%s: no commands", s.ID)
		}
		var bins []string
		for _, r := range s.Detect {
			bins = append(bins, r.Bins()...)
		}
		for _, c := range cmds {
			if len(c.Argv) == 0 {
				t.Errorf("%s: a skip row where the fixture has only a git plugin", s.ID)
				continue
			}
			if c.Timeout <= 0 {
				t.Errorf("%s: no timeout", s.ID)
			}
			// An absolute argv[0] is a script a Hook found (tpm's), not a PATH program.
			if !filepath.IsAbs(c.Argv[0]) && !slices.Contains(bins, c.Argv[0]) {
				t.Errorf("%s: argv[0] %q is not a Detect binary %v", s.ID, c.Argv[0], bins)
			}
			base := filepath.Base(c.Argv[0])
			for _, bad := range []string{"sudo", "su", "pkexec", "doas", "run0", "pkttyagent"} {
				if base == bad {
					t.Errorf("%s: privileged argv %v", s.ID, c.Argv)
				}
			}
			if s.Root == RootSudo || s.SudoByName {
				t.Errorf("%s: v1.1.0 entries use no sudo", s.ID)
			}
			if strings.Contains(strings.Join(c.Argv, " "), "-c ") {
				t.Errorf("%s: shell string in argv %v", s.ID, c.Argv)
			}
		}
	}
	// The v1.1.0 core comes first; the v1.2.0 groups' own tests name theirs.
	if len(got) < len(want) || !slices.Equal(got[:len(want)], want) {
		t.Errorf("registry ids = %v, want %v first", got, want)
	}
	// Root is justified in registry.go's comments: only flatpak-system is Polkit.
	for _, s := range Registry {
		if (s.Root == RootPolkit) != (s.ID == "flatpak-system") {
			t.Errorf("%s: Root = %v", s.ID, s.Root)
		}
	}
}

func TestRegistryArgvExact(t *testing.T) {
	env := DetectEnv{Home: "/home/u", Getenv: func(k string) string {
		if k == "ZSH" {
			return "/opt/omz"
		}
		return ""
	}}
	cfg := Config{GitRepos: []string{"/r/a", "~/b"}}
	// a real home for the DMS plugins folder: two git plugins, one by manifest id
	fk := newFake(t)
	fk.dmsPlugin(t, "alpha", true)
	fk.dmsPlugin(t, "dankKDEConnect", true)
	fk.writeManifest(t, "dankKDEConnect", `{"id":"dankKDEConnect-id"}`)
	dmsEnv := fk.detect()
	cases := map[string][]struct {
		argv string
		ok   []int
		env  []string
	}{
		"flatpak-user":   {{argv: "flatpak update --user -y"}},
		"flatpak-system": {{argv: "flatpak update --system -y"}},
		"oh-my-zsh":      {{argv: "zsh /opt/omz/tools/upgrade.sh", ok: []int{0, 80}, env: []string{"ZSH=/opt/omz"}}},
		"dms-plugins":    {{argv: "dms plugins update alpha"}, {argv: "dms plugins update dankKDEConnect-id"}},
		"git-repos": {
			{argv: "git -C /r/a pull --ff-only --recurse-submodules", env: []string{"GIT_TERMINAL_PROMPT=0"}},
			{argv: "git -C /home/u/b pull --ff-only --recurse-submodules", env: []string{"GIT_TERMINAL_PROMPT=0"}},
		},
		"gh-extensions": {{argv: "gh extension upgrade --all"}},
	}
	for id, w := range cases {
		s, ok := ByID(id)
		if !ok {
			t.Fatalf("no %s", id)
		}
		cmds := s.Commands(env, cfg)
		if id == "dms-plugins" {
			cmds = s.Commands(dmsEnv, cfg)
		}
		if len(cmds) != len(w) {
			t.Fatalf("%s: %d cmds, want %d", id, len(cmds), len(w))
		}
		for i, c := range cmds {
			if strings.Join(c.Argv, " ") != w[i].argv || !slices.Equal(c.Env, w[i].env) || !slices.Equal(c.OKExit, w[i].ok) {
				t.Errorf("%s[%d] = %+v, want %+v", id, i, c, w[i])
			}
		}
	}
	omz, _ := ByID("oh-my-zsh")
	c := omz.Commands(env, cfg)[0]
	if !c.OK(80) || !c.OK(0) || c.OK(1) {
		t.Error("omz OKExit")
	}
	if (Cmd{}).OK(1) || !(Cmd{}).OK(0) {
		t.Error("default OKExit is {0}")
	}
	if g, _ := ByID("git-repos"); len(g.Commands(env, Config{})) != 0 {
		t.Error("git-repos with no repos must have no commands")
	}
	if _, ok := ByID("nope"); ok {
		t.Error("ByID(nope)")
	}
}

func TestGateEval(t *testing.T) {
	dms, _ := ByID("dms-plugins")
	gh, _ := ByID("gh-extensions")
	if dms.Gate == nil || gh.Gate == nil {
		t.Fatal("dms-plugins and gh-extensions have gates")
	}
	for _, c := range []struct {
		g      Gate
		exit   int
		out    string
		run    bool
		reason string
	}{
		{*dms.Gate, 0, "Usage:\n  dms plugins update [plugin-id] [flags]\n\nFlags:\n  -a, --all", true, ""},
		{*dms.Gate, 0, "Usage:\n  dms plugins update [name]", false, "[plugin-id]"},
		// --all alone does not prove the per-plugin form, the parent's help neither
		{*dms.Gate, 0, "Usage: dms plugins update --all", false, "[plugin-id]"},
		{*dms.Gate, 0, "Usage:\n  dms plugins [command]\n  update  Update a plugin", false, "[plugin-id]"},
		{*dms.Gate, 1, "dms plugins update [plugin-id]", true, ""}, // dms gate has no ExitOK: help may exit non-zero
		{*gh.Gate, 0, "", true, ""},
		{*gh.Gate, 1, "", false, "exit 1"},
		{Gate{Argv: []string{"x"}, Pred: Pred{ExitOK: true, StdoutHas: "y"}}, 0, "n", false, `does not mention y`},
		{Gate{Argv: []string{"x"}}, 5, "", true, ""},
	} {
		run, why := c.g.Eval(c.exit, c.out)
		if run != c.run || (c.reason != "" && !strings.Contains(why, c.reason)) || (run && why != "") {
			t.Errorf("%v exit %d out %q: run=%v reason=%q", c.g.Argv, c.exit, c.out, run, why)
		}
	}
}

// fake builds a PATH of one dir with executables, a HOME and an env.
type fake struct {
	bin, home string
	env       map[string]string
}

func newFake(t *testing.T, bins ...string) *fake {
	t.Helper()
	f := &fake{bin: t.TempDir(), home: t.TempDir(), env: map[string]string{}}
	for _, b := range bins {
		if err := os.WriteFile(filepath.Join(f.bin, b), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *fake) mkdir(t *testing.T, rel string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(f.home, rel), 0o755); err != nil {
		t.Fatal(err)
	}
}

// dmsPlugin makes a plugin folder of the DMS plugins folder: a git checkout
// (.git inside) or a plain folder.
func (f *fake) dmsPlugin(t *testing.T, name string, git bool) {
	t.Helper()
	d := filepath.Join(".config", "DankMaterialShell", "plugins", name)
	if git {
		d = filepath.Join(d, ".git")
	}
	f.mkdir(t, d)
}

func (f *fake) writeManifest(t *testing.T, name, body string) {
	t.Helper()
	p := filepath.Join(f.home, ".config", "DankMaterialShell", "plugins", name, "plugin.json")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *fake) detect() DetectEnv {
	return DetectEnv{Path: f.bin, Home: f.home, Getenv: func(k string) string { return f.env[k] }, Stat: os.Stat}
}

func find(t *testing.T, fs []Found, id string) Found {
	t.Helper()
	for _, f := range fs {
		if f.Spec.ID == id {
			return f
		}
	}
	t.Fatalf("no %s in discovery", id)
	return Found{}
}

func TestDiscoverNothingInstalled(t *testing.T) {
	f := newFake(t)
	for _, d := range Discover(f.detect(), Config{}) {
		if d.Detected || d.Enabled || d.Reason == "" {
			t.Errorf("%s: %+v", d.Spec.ID, d)
		}
	}
}

func TestDiscoverCases(t *testing.T) {
	f := newFake(t, "flatpak", "zsh", "dms", "git", "gh")
	f.mkdir(t, ".local/share/flatpak/app")
	f.mkdir(t, ".oh-my-zsh/tools")
	os.WriteFile(filepath.Join(f.home, ".oh-my-zsh/tools/upgrade.sh"), nil, 0o644)
	f.mkdir(t, ".local/share/gh/extensions")
	f.dmsPlugin(t, "alpha", true)
	got := Discover(f.detect(), Config{GitRepos: []string{"/r"}})
	for _, id := range []string{"flatpak-user", "oh-my-zsh", "dms-plugins", "git-repos", "gh-extensions"} {
		if d := find(t, got, id); !d.Detected || !d.Enabled || d.Reason != "" {
			t.Errorf("%s: %+v", id, d)
		}
	}
	// system flatpak looks at /var/lib/flatpak, absent from the fake stat:
	sys := find(t, got, "flatpak-system")
	if sys.Detected || !strings.Contains(sys.Reason, "/var/lib/flatpak") {
		t.Errorf("flatpak-system: %+v", sys)
	}
	// git-repos off with an empty list
	if d := find(t, Discover(f.detect(), Config{}), "git-repos"); d.Detected || !strings.Contains(d.Reason, "git_repos") {
		t.Errorf("git-repos empty: %+v", d)
	}
}

func TestDiscoverFlatpakNothingInstalled(t *testing.T) {
	f := newFake(t, "flatpak")
	f.mkdir(t, ".local/share/flatpak/db") // present but no app/runtime
	if d := find(t, Discover(f.detect(), Config{}), "flatpak-user"); d.Detected {
		t.Errorf("no app or runtime: %+v", d)
	}
	f.mkdir(t, ".local/share/flatpak/runtime")
	if d := find(t, Discover(f.detect(), Config{}), "flatpak-user"); !d.Detected {
		t.Errorf("runtime dir: %+v", d)
	}
	f.env["XDG_DATA_HOME"] = filepath.Join(f.home, "data")
	if d := find(t, Discover(f.detect(), Config{}), "flatpak-user"); d.Detected {
		t.Errorf("XDG_DATA_HOME moves the lookup: %+v", d)
	}
}

func TestDiscoverOMZEnvAndMissingScript(t *testing.T) {
	f := newFake(t, "zsh")
	f.mkdir(t, ".oh-my-zsh") // no tools/upgrade.sh
	if d := find(t, Discover(f.detect(), Config{}), "oh-my-zsh"); d.Detected {
		t.Errorf("no upgrade.sh: %+v", d)
	}
	zsh := t.TempDir()
	os.MkdirAll(filepath.Join(zsh, "tools"), 0o755)
	os.WriteFile(filepath.Join(zsh, "tools/upgrade.sh"), nil, 0o644)
	f.env["ZSH"] = zsh
	d := find(t, Discover(f.detect(), Config{}), "oh-my-zsh")
	if !d.Detected {
		t.Fatalf("$ZSH: %+v", d)
	}
	if a := d.Spec.Commands(f.detect(), Config{})[0].Argv[1]; a != filepath.Join(zsh, "tools", "upgrade.sh") {
		t.Errorf("argv %s", a)
	}
	f.env["ZSH"] = "relative" // ignored, like XDG paths
	if d := find(t, Discover(f.detect(), Config{}), "oh-my-zsh"); d.Detected {
		t.Errorf("relative $ZSH falls back to ~/.oh-my-zsh: %+v", d)
	}
}

func TestPathRules(t *testing.T) {
	f := newFake(t, "tool")
	e := f.detect()
	f.mkdir(t, "d")
	f.env["V"] = "d"
	os.WriteFile(filepath.Join(f.bin, "noexec"), nil, 0o644)
	for _, c := range []struct {
		r  Rule
		ok bool
	}{
		{Bin("tool"), true}, {Bin("noexec"), false}, {Bin("missing"), false}, {Bin("a/b"), false}, {Bin(""), false},
		{AnyBin("missing", "tool"), true}, {AnyBin("x", "y"), false},
		{Path("~/d"), true}, {Path("~/nope"), false}, {Path("~/$V"), true},
		{NotPath("~/d"), false}, {NotPath("~/nope"), true},
		{Hook("h", func(DetectEnv, Config) (bool, string) { return true, "" }), true},
	} {
		if ok, why := c.r.Check(e, Config{}); ok != c.ok || (!ok && why == "") {
			t.Errorf("%+v: ok=%v why=%q", c.r, ok, why)
		}
	}
	// relative and empty PATH entries are skipped
	rel := DetectEnv{Path: ":rel:" + f.bin, Stat: os.Stat}
	if !rel.HasBin("tool") {
		t.Error("absolute entry after relative ones")
	}
	// zero-value seams fall back to the os
	zero := DetectEnv{Path: f.bin, Home: f.home}
	if !zero.HasBin("tool") || !zero.Exists("~/d") || zero.DataHome() != filepath.Join(f.home, ".local/share") {
		t.Error("zero DetectEnv")
	}
	if r := (Rule{}); func() bool { ok, _ := r.Check(e, Config{}); return ok }() {
		t.Error("zero rule must not hold")
	}
	if NewDetectEnv().Stat == nil {
		t.Error("NewDetectEnv")
	}
}

func TestEnabledLogic(t *testing.T) {
	f := newFake(t, "dms", "gh")
	f.mkdir(t, ".local/share/gh/extensions")
	f.dmsPlugin(t, "alpha", true)
	got := Discover(f.detect(), Config{Disabled: []string{"dms-plugins"}, Enabled: []string{"dms-plugins", "gh-extensions"}})
	if d := find(t, got, "dms-plugins"); !d.Detected || d.Enabled {
		t.Errorf("disabled wins: %+v", d)
	}
	if d := find(t, got, "gh-extensions"); !d.Enabled {
		t.Errorf("%+v", d)
	}
}

func TestDiscoverCustom(t *testing.T) {
	f := newFake(t, "mytool")
	cfg := Config{Custom: []CustomUpdater{
		{ID: "mine", Argv: []string{"mytool", "up"}, Timeout: "2m"},
		{ID: "other", Title: "Other", Argv: []string{"x"}, DetectBin: "mytool"},
		{ID: "abs", Argv: []string{"/nonexistent/z"}},
		{ID: "bad id", Argv: []string{"x"}}, // skipped
	}}
	got := Discover(f.detect(), cfg)
	m := find(t, got, "mine")
	if !m.Detected || !m.Enabled || !m.Spec.Custom || m.Spec.Root != RootNone || m.Spec.Title != "mine" {
		t.Errorf("%+v", m)
	}
	if c := m.Spec.Cmds[0]; c.Timeout != 2*time.Minute || strings.Join(c.Argv, " ") != "mytool up" {
		t.Errorf("%+v", c)
	}
	if o := find(t, got, "other"); !o.Detected || o.Spec.Title != "Other" || o.Spec.Cmds[0].Timeout != DefaultTimeout {
		t.Errorf("%+v", o)
	}
	if a := find(t, got, "abs"); a.Detected {
		t.Errorf("%+v", a)
	}
	if len(got) != len(Registry)+3 {
		t.Errorf("%d found", len(got))
	}
}

func TestBinaries(t *testing.T) {
	got := Binaries()
	for _, b := range []string{"flatpak", "zsh", "dms", "git", "gh"} {
		if !slices.Contains(got, b) {
			t.Errorf("missing %s in %v", b, got)
		}
	}
	if !slices.IsSorted(got) || len(slices.Compact(slices.Clone(got))) != len(got) {
		t.Errorf("not sorted unique: %v", got)
	}
}

func TestRootString(t *testing.T) {
	if RootNone.String() != "none" || RootPolkit.String() != "polkit" || RootSudo.String() != "sudo" {
		t.Error("Root.String")
	}
}

// compile-time check that the seam type is what tests think it is.
var _ func(string) (fs.FileInfo, error) = DetectEnv{}.Stat

func BenchmarkDiscover(b *testing.B) {
	root := b.TempDir()
	var dirs []string
	for i := 0; i < 12; i++ {
		d := filepath.Join(root, "bin"+string(rune('a'+i)))
		os.MkdirAll(d, 0o755)
		dirs = append(dirs, d)
	}
	for _, n := range []string{"flatpak", "zsh", "git", "gh"} {
		os.WriteFile(filepath.Join(dirs[len(dirs)-1], n), nil, 0o755)
	}
	env := DetectEnv{Path: strings.Join(dirs, ":"), Home: root, Getenv: func(string) string { return "" }, Stat: os.Stat}
	cfg := Config{GitRepos: []string{"/r"}}
	b.ReportAllocs()
	for b.Loop() {
		Discover(env, cfg)
	}
}

// TestEnvOverrideNone: with ARCHMAID_UPDATERS=none the real environment has
// an empty PATH, so no binary is found whatever the machine has, and
// without it PATH is the process's.
func TestEnvOverrideNone(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "flatpak"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv(EnvOverride, "")
	if !NewDetectEnv().HasBin("flatpak") {
		t.Error("without the override the PATH is not searched")
	}
	t.Setenv(EnvOverride, "none")
	if NewDetectEnv().HasBin("flatpak") {
		t.Error("with the override a binary was found")
	}
}

// TestGateReasonCarriesTheToolsMessage: a failing probe's first non-empty
// line (stderr, else stdout) is in the reason, cleaned of escapes and control
// characters and capped (#339).
func TestGateReasonCarriesTheToolsMessage(t *testing.T) {
	g := Gate{Argv: []string{"pnpm", "root", "--global"}, Pred: Pred{ExitOK: true}}
	long := strings.Repeat("é", 400)
	for _, c := range []struct {
		name, out, errOut, want string
	}{
		{"stderr", "", " ERR_PNPM_GLOBAL_BIN_DIR_NOT_IN_PATH  Unable to find the global bin directory\nrun \"pnpm setup\"\n", `"pnpm root --global" failed (exit 1): ERR_PNPM_GLOBAL_BIN_DIR_NOT_IN_PATH Unable to find the global bin directory`},
		{"first non-empty", "", "\n \n\tsecond\nthird", `: second`},
		{"stdout when stderr is empty", "usage: x\n", "  \n", `failed (exit 1): usage: x`},
		{"stderr before stdout", "from out", "from err", `: from err`},
		{"nothing", "", "", `"pnpm root --global" failed (exit 1)`},
		{"ansi and controls", "", "\x1b[31mERR\x1b[0m \x1b]0;title\x07bad\x00\r\x08\u202e!\n", `: ERR bad!`},
		{"cap", "", long, "…"},
	} {
		run, why := g.EvalErr(1, c.out, c.errOut)
		if run || !strings.HasSuffix(why, c.want) && !strings.Contains(why, c.want) {
			t.Errorf("%s: run=%v %q, want %q", c.name, run, why, c.want)
		}
		for _, r := range why {
			if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == 0x202e {
				t.Errorf("%s: control %q in %q", c.name, r, why)
			}
		}
		if n := len([]rune(why)); n > 200 {
			t.Errorf("%s: reason of %d runes", c.name, n)
		}
	}
	// exit 0 is untouched, and stderr never reaches a passing Gate's reason
	if run, why := g.EvalErr(0, "", "warning"); !run || why != "" {
		t.Errorf("a passing probe: %v %q", run, why)
	}
	// the existing Gates read well
	vs := Gate{Argv: []string{"code", "--version"}, Pred: Pred{ExitOK: true}}
	if _, why := vs.EvalErr(127, "", "code: command not found\n"); why != `"code --version" failed (exit 127): code: command not found` {
		t.Errorf("vscode: %q", why)
	}
	dms := Gate{Argv: []string{"dms", "plugins", "update", "--help"}, Pred: Pred{StdoutHas: "x"}}
	if _, why := dms.EvalErr(1, "no", "boom"); why != `"dms plugins update --help" does not mention x` {
		t.Errorf("dms: %q", why)
	}
}
