package updaters

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// DetectEnv is everything detection may look at. Tests give it a fake PATH,
// HOME and stat; nothing in it starts a process.
type DetectEnv struct {
	Path   string                            // the PATH to search
	Home   string                            // $HOME
	Getenv func(string) string               // environment lookup
	Stat   func(string) (fs.FileInfo, error) // os.Stat (follows symlinks)

	// Folder reads (nil means the os one). Detection only reads folders, for
	// the DMS plugins and uv tools (SubDirs); it never starts a process.
	ReadDir      func(string) ([]os.DirEntry, error)
	ReadFile     func(string) ([]byte, error)
	EvalSymlinks func(string) (string, error)
}

// EnvOverride, set to "none", makes the real environment see no program on
// PATH, so nothing is detected: for the tests (internal/testenv sets it), so
// they never meet the updaters the machine happens to have (a $ZSH, a dms).
// Like ARCHMAID_AUR_HELPER, it changes nothing about what is run.
const EnvOverride = "ARCHMAID_UPDATERS"

// NewDetectEnv is the process's real environment (with EnvOverride "none",
// one with an empty PATH).
func NewDetectEnv() DetectEnv {
	if os.Getenv(EnvOverride) == "none" {
		return DetectEnv{Home: os.Getenv("HOME"), Getenv: os.Getenv, Stat: os.Stat}
	}
	return DetectEnv{
		Path: os.Getenv("PATH"), Home: os.Getenv("HOME"),
		Getenv: os.Getenv, Stat: os.Stat,
	}
}

func (e DetectEnv) getenv(k string) string {
	if e.Getenv == nil {
		return ""
	}
	return e.Getenv(k)
}

func (e DetectEnv) stat(p string) (fs.FileInfo, error) {
	if e.Stat == nil {
		return os.Stat(p)
	}
	return e.Stat(p)
}

// HasBin reports whether name is an executable file in one of the PATH
// directories (one stat per directory). Empty and relative entries are
// skipped.
func (e DetectEnv) HasBin(name string) bool {
	if name == "" || strings.Contains(name, "/") {
		return false
	}
	for _, d := range filepath.SplitList(e.Path) {
		if !filepath.IsAbs(d) {
			continue
		}
		if fi, err := e.stat(filepath.Join(d, name)); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return true
		}
	}
	return false
}

// Expand resolves a leading "~" (to Home) and $VAR / ${VAR} (through Getenv).
func (e DetectEnv) Expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		p = e.Home + p[1:]
	}
	return os.Expand(p, e.getenv)
}

// Exists reports whether p (expanded) exists.
func (e DetectEnv) Exists(p string) bool {
	_, err := e.stat(e.Expand(p))
	return err == nil
}

// SubDirs returns the names of the visible (not dot-named) subfolders of p
// (expanded), or nil when p cannot be read. uv-tools uses it: a uv tools
// folder holds one folder per tool and a ".lock" file.
func (e DetectEnv) SubDirs(p string) []string {
	rd := e.ReadDir
	if rd == nil {
		rd = os.ReadDir
	}
	ents, err := rd(e.Expand(p))
	if err != nil {
		return nil
	}
	var out []string
	for _, d := range ents {
		if d.IsDir() && !strings.HasPrefix(d.Name(), ".") {
			out = append(out, d.Name())
		}
	}
	return out
}

// DataHome is $XDG_DATA_HOME, or ~/.local/share when unset or relative.
func (e DetectEnv) DataHome() string {
	if d := e.getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(e.Home, ".local", "share")
}

// ConfigHome is $XDG_CONFIG_HOME, or ~/.config when unset or relative.
func (e DetectEnv) ConfigHome() string {
	if d := e.getenv("XDG_CONFIG_HOME"); filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(e.Home, ".config")
}

// Rule is one detection condition.
type Rule struct {
	kind  string
	names []string
	name  string // hook name, for reasons and docs
	hook  func(DetectEnv, Config) (bool, string)
}

// Bin: name is on PATH.
func Bin(name string) Rule { return Rule{kind: "bin", names: []string{name}} }

// AnyBin: at least one of names is on PATH.
func AnyBin(names ...string) Rule { return Rule{kind: "anybin", names: names} }

// Path: p (with ~ and $VAR) exists.
func Path(p string) Rule { return Rule{kind: "path", names: []string{p}} }

// NotPath: p (with ~ and $VAR) does not exist.
func NotPath(p string) Rule { return Rule{kind: "notpath", names: []string{p}} }

// Hook is a named Go check for what data cannot express. fn returns whether
// the rule holds and, when not, the reason. It may only stat.
func Hook(name string, fn func(DetectEnv, Config) (bool, string)) Rule {
	return Rule{kind: "hook", name: name, hook: fn}
}

// Check evaluates the rule; reason is set when it does not hold.
func (r Rule) Check(e DetectEnv, cfg Config) (bool, string) {
	switch r.kind {
	case "bin":
		if e.HasBin(r.names[0]) {
			return true, ""
		}
		return false, r.names[0] + " is not on PATH"
	case "anybin":
		for _, n := range r.names {
			if e.HasBin(n) {
				return true, ""
			}
		}
		return false, "none of " + strings.Join(r.names, ", ") + " is on PATH"
	case "path":
		if e.Exists(r.names[0]) {
			return true, ""
		}
		return false, r.names[0] + " does not exist"
	case "notpath":
		if !e.Exists(r.names[0]) {
			return true, ""
		}
		return false, r.names[0] + " exists"
	case "hook":
		return r.hook(e, cfg)
	}
	return false, "unknown rule"
}

// Bins are the binary names the rule looks for.
func (r Rule) Bins() []string {
	if r.kind == "bin" || r.kind == "anybin" {
		return r.names
	}
	return nil
}

// Found is one updater's discovery result.
type Found struct {
	Spec     Spec
	Detected bool
	Enabled  bool   // Detected, and on by Default or by the config, and not disabled
	Reason   string // why it is not detected ("" when it is)
}

// Discover checks every registry entry and every custom updater in cfg
// against env. It only stats: a few milliseconds for the whole list, no
// process.
func Discover(env DetectEnv, cfg Config) []Found {
	specs := append([]Spec{}, Registry...)
	for _, c := range cfg.CustomSpecs() {
		// A custom entry with a built-in's id replaces it, in its place and
		// in its category, so it never runs twice.
		if i := slices.IndexFunc(specs, func(s Spec) bool { return s.ID == c.ID }); i >= 0 {
			c.Category, c.Replaces = specs[i].Category, true
			specs[i] = c
			continue
		}
		specs = append(specs, c)
	}
	dis, en := idSet(cfg.Disabled), idSet(cfg.Enabled)
	out := make([]Found, 0, len(specs))
	for _, s := range specs {
		f := Found{Spec: s, Detected: true}
		for _, r := range s.Detect {
			if ok, why := r.Check(env, cfg); !ok {
				f.Detected, f.Reason = false, why
				break
			}
		}
		f.Enabled = f.Detected && !dis[s.ID] && (s.Default || en[s.ID])
		out = append(out, f)
	}
	return out
}

func idSet(ids []string) map[string]bool {
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}
