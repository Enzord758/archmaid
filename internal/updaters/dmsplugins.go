package updaters

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The DMS plugins updater runs one `dms plugins update <id>` per plugin that
// is a git checkout, and shows one skipped row for each plugin that is not
// (#334). `dms plugins update --all` stops with a nonzero exit at the first
// plugin that fails, and a hand-made plugin (a plain folder, no .git, no
// .meta) fails it with "repository does not exist": DMS (core/internal/
// plugins/manager.go, updateFound) pulls a standalone plugin in its own
// folder. So archmaid decides per plugin, from the folder alone: ReadDir,
// Stat, Readlink and one small plugin.json read; no process.
//
// DMS's lockfile (plugins.lock.json next to the plugins folder) is not read:
// DMS builds it from the same folders (a plugin with a manifest id and a git
// checkout or a .meta), so it adds no plugin this classification misses, and
// parsing a file whose format DMS owns would add a way to break.

// DMSPluginKind says what archmaid does with one entry of the plugins folder.
type DMSPluginKind int

const (
	// DMSUpdatable: a git checkout, or listed by a .meta: dms can update it.
	DMSUpdatable DMSPluginKind = iota
	// DMSLocal: a folder with no .git and no .meta: made by hand.
	DMSLocal
	// DMSUnusable: a link that cannot be followed, or a name dms is never
	// asked for (it could not be passed safely).
	DMSUnusable
)

// DMSPlugin is one plugin of the user's plugins folder.
type DMSPlugin struct {
	Name string // the entry's name in the folder
	ID   string // what `dms plugins update` is given (updatable ones)
	Kind DMSPluginKind
	Why  string // the reason shown for a plugin that is skipped
}

// safePluginID: a plugin id or folder name that may be an argv element. It
// cannot start with "-" (an option), and has no path separator or odd
// character.
var safePluginID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// DMSPluginsDir is DMS's user plugins folder:
// $XDG_CONFIG_HOME/DankMaterialShell/plugins, else ~/.config/....
func DMSPluginsDir(e DetectEnv) string {
	return filepath.Join(e.ConfigHome(), "DankMaterialShell", "plugins")
}

// DMSPlugins classifies the entries of the user's plugins folder, in name
// order. A missing or unreadable folder has none. Hidden entries (.repos
// among them) and *.meta files are not plugins; a plain file is not either.
// System plugins live outside this folder and are never listed.
func DMSPlugins(e DetectEnv) []DMSPlugin {
	dir := DMSPluginsDir(e)
	ents, err := e.readDir(dir)
	if err != nil {
		return nil
	}
	repos := ""
	if r, err := e.evalSymlinks(filepath.Join(dir, ".repos")); err == nil {
		repos = r
	}
	var out []DMSPlugin
	for _, ent := range ents {
		name := ent.Name()
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".meta") {
			continue
		}
		p := filepath.Join(dir, name)
		fi, err := e.stat(p) // follows a link
		if err != nil {
			out = append(out, DMSPlugin{Name: name, Kind: DMSUnusable, Why: "a link that cannot be followed (dangling or a loop), left alone"})
			continue
		}
		if !fi.IsDir() {
			continue
		}
		real, err := e.evalSymlinks(p)
		if err != nil {
			out = append(out, DMSPlugin{Name: name, Kind: DMSUnusable, Why: "a link that cannot be followed (dangling or a loop), left alone"})
			continue
		}
		id := name
		if m := manifestID(e, real); m != "" {
			id = m
		}
		switch {
		case !isGitCheckout(e, real, repos) && !e.Exists(p+".meta"):
			out = append(out, DMSPlugin{Name: name, Kind: DMSLocal, Why: "a local plugin (not a git checkout), left alone"})
		case !safePluginID.MatchString(id):
			out = append(out, DMSPlugin{Name: name, Kind: DMSUnusable, Why: fmt.Sprintf("the name %q is not a usable plugin id, left alone", id)})
		default:
			out = append(out, DMSPlugin{Name: name, ID: id, Kind: DMSUpdatable})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// isGitCheckout: real (the plugin folder with links resolved) or, when it
// lies inside a .repos/<hash> checkout, any folder from it up to and
// including that checkout, has a .git (a folder, or the file of a worktree).
func isGitCheckout(e DetectEnv, real, reposRoot string) bool {
	has := func(d string) bool { return e.Exists(filepath.Join(d, ".git")) }
	if has(real) {
		return true
	}
	if reposRoot == "" {
		return false
	}
	rel, err := filepath.Rel(reposRoot, real)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	// rel is <hash>[/sub/...]: look at each folder up to and including <hash>.
	hash := filepath.Join(reposRoot, strings.SplitN(rel, string(filepath.Separator), 2)[0])
	for d := filepath.Dir(real); d == hash || strings.HasPrefix(d, hash+string(filepath.Separator)); d = filepath.Dir(d) {
		if has(d) {
			return true
		}
		if d == hash {
			break
		}
	}
	return false
}

// manifestID is the "id" of dir/plugin.json, "" when there is none (a file of
// at most 1 MiB is read).
func manifestID(e DetectEnv, dir string) string {
	f, err := e.readFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		return ""
	}
	var m struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(f, &m) != nil {
		return ""
	}
	return strings.TrimSpace(m.ID)
}

func (e DetectEnv) readDir(p string) ([]os.DirEntry, error) {
	if e.ReadDir != nil {
		return e.ReadDir(p)
	}
	return os.ReadDir(p)
}

func (e DetectEnv) evalSymlinks(p string) (string, error) {
	if e.EvalSymlinks != nil {
		return e.EvalSymlinks(p)
	}
	return filepath.EvalSymlinks(p)
}

func (e DetectEnv) readFile(p string) ([]byte, error) {
	if e.ReadFile != nil {
		return e.ReadFile(p)
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 1<<20))
}

// dmsPluginsDetect: the folder has at least one plugin dms can update.
func dmsPluginsDetect(e DetectEnv, _ Config) (bool, string) {
	dir := DMSPluginsDir(e)
	local := 0
	for _, p := range DMSPlugins(e) {
		if p.Kind == DMSUpdatable {
			return true, ""
		}
		local++
	}
	if local > 0 {
		return false, fmt.Sprintf("no plugin in %s is a git checkout (%d local, left alone)", dir, local)
	}
	return false, "no plugins in " + dir
}

// dmsPluginsBuild: one `dms plugins update <id>` per updatable plugin and
// one skip row per plugin that is not.
func dmsPluginsBuild(e DetectEnv, _ Config) []Cmd {
	var out []Cmd
	for _, p := range DMSPlugins(e) {
		if p.Kind == DMSUpdatable {
			out = append(out, Cmd{Argv: []string{"dms", "plugins", "update", p.ID}, Timeout: DefaultTimeout, Label: p.Name})
		} else {
			out = append(out, Cmd{Label: p.Name, Skip: p.Why})
		}
	}
	return out
}
