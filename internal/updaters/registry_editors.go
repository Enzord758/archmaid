package updaters

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

// editorUpdaters are the editors' extensions, the JavaScript package
// managers' global installs and the terminal tools (v1.2.0: npm-global,
// pnpm-global, tmux-tpm, the VS Code family). See Registry.
//
// Sources: N = topgrade-rs/topgrade tag v18.0.0 src/steps/node.rs, T =
// src/steps/tmux.rs, G = src/steps/generic.rs (docs/design/topgrade-catalog.md);
// npm/cli, pnpm.io docs, tmux-plugins/tpm and microsoft/vscode read through
// `gh api` on 2026-12-18. Every entry is Root None: it runs as the user behind
// the ticket drop, and none of them has a sudo path (docs/design/update-privilege.md,
// Round 4).
var editorUpdaters = append([]Spec{
	{
		ID: "npm-global", Title: "npm global packages", Category: "Toolchains",
		Detect: []Rule{Bin("npm")},
		// `npm root -g` is the directory `npm update -g` writes in. On Arch
		// the default prefix is /usr, so this usually skips, with the hint:
		// that is the expected value (never sudo).
		Gate: &Gate{
			Argv: []string{"npm", "root", "-g"}, Pred: Pred{ExitOK: true},
			Check: globalDirCheck(realOwnerFS, "npm", "set a user prefix (npm config set prefix ~/.local)"),
		},
		Cmds: []Cmd{{Argv: []string{"npm", "update", "--location=global"}, Timeout: DefaultTimeout}},
		// Root None: a user-owned prefix only (the Gate); a root-owned one is
		// skipped, as topgrade does without [npm] use_sudo.
		Root: RootNone, Net: true, Default: true, Risk: RiskMedium,
		Verified: "N:90,:102-118,:319,:360 (npm update --location=global, npm >= 8.11; npm root -g, root-owned = skip); npm/cli config: project .npmrc cannot set prefix",
	},
	{
		ID: "pnpm-global", Title: "pnpm global packages", Category: "Toolchains",
		Detect: []Rule{Bin("pnpm")},
		Gate: &Gate{
			Argv: []string{"pnpm", "root", "--global"}, Pred: Pred{ExitOK: true},
			Check: globalDirCheck(realOwnerFS, "pnpm", "point PNPM_HOME at a directory of your own (pnpm setup)"),
		},
		Cmds: []Cmd{{Argv: []string{"pnpm", "update", "--global"}, Timeout: DefaultTimeout}},
		// Root None: PNPM_HOME is the user's by default; the Gate applies the
		// same root rule as npm's.
		Root: RootNone, Net: true, Default: true, Risk: RiskMedium,
		Verified: "N:376 (same root rule); pnpm.io docs/cli/update.md (--global, -g) and root.md (pnpm root [-g]); topgrade passes -g",
	},
	{
		ID: "tmux-tpm", Title: "tmux plugins (tpm)", Category: "Shell",
		Detect: []Rule{Bin("tmux"), Hook("tmux plugin manager (tpm) with bin/update_plugins", func(e DetectEnv, _ Config) (bool, string) {
			if _, ok := tpmScript(e); !ok {
				return false, "no tpm/bin/update_plugins in $TMUX_PLUGIN_MANAGER_PATH/tpm, ~/.config/tmux/plugins/tpm or ~/.tmux/plugins/tpm"
			}
			// update_plugins exits 1 with "Tmux Plugin Manager not configured
			// in tmux.conf" when no config loads tpm: a skip, not a failed row.
			if !tmuxConfMentionsTpm(e) {
				return false, "tpm is not loaded by a tmux.conf"
			}
			return true, ""
		})},
		Build: func(e DetectEnv, _ Config) []Cmd {
			script, ok := tpmScript(e)
			if !ok {
				return nil
			}
			return []Cmd{{
				Argv: []string{script, "all"},
				// The script sets it for its own git calls; the tool's own
				// no-prompt switch, in case a tpm version stops doing so.
				Env: []string{"GIT_TERMINAL_PROMPT=0"}, Timeout: DefaultTimeout,
			}}
		},
		// Root None: git pulls into the user's own plugin folders. No tmux
		// server is needed: the script runs `tmux start-server; show-environment`
		// itself (tpm scripts/helpers/plugin_functions.sh), which reads the
		// user's tmux.conf as the user.
		Root: RootNone, Net: true, Default: true, Risk: RiskLow,
		Verified: "T:18 (<tpm>/bin/update_plugins all); tmux-plugins/tpm bin/update_plugins, scripts/update_plugin.sh, scripts/helpers/plugin_functions.sh (master, 2026-12-18)",
	},
},
	vscodeLike("vscode", "code", "Visual Studio Code"),
	vscodeLike("vscode-insiders", "code-insiders", "Visual Studio Code Insiders"),
	vscodeLike("vscodium", "codium", "VSCodium"),
	vscodeLike("vscodium-insiders", "codium-insiders", "VSCodium Insiders"),
)

// vscodeMin is the oldest VS Code with --update-extensions (topgrade's probe,
// G:790-957).
var vscodeMin = [2]int{1, 86}

// vscodeLike is the template of the VS Code family: `<bin> --update-extensions`
// behind a version Gate. The flag is a CLI-only one (src/vs/code/node/cli.ts
// shouldSpawnCliProcess): the launcher script runs cli.js under
// ELECTRON_RUN_AS_NODE, so no window opens and it does not attach to a running
// instance. Arch's `code` (Code - OSS) and the AUR's visual-studio-code-bin
// install the same /usr/bin/code script and CLI.
func vscodeLike(id, bin, title string) Spec {
	return Spec{
		ID: id, Title: title + " extensions", Category: "Editors",
		Detect: []Rule{Bin(bin)},
		Gate: &Gate{
			Argv: []string{bin, "--version"}, Pred: Pred{ExitOK: true},
			Check: versionAtLeast(bin, vscodeMin),
		},
		Cmds: []Cmd{{
			Argv: []string{bin, "--update-extensions"},
			// bin/code hands the call to a running terminal's remote-cli when
			// VSCODE_IPC_HOOK_CLI is set (archmaid started from VS Code's own
			// terminal); an empty value takes the plain CLI path.
			Env: []string{"VSCODE_IPC_HOOK_CLI="}, Timeout: DefaultTimeout,
		}},
		// Root None: extensions live under ~/.vscode*, ~/.config/Code*.
		Root: RootNone, Net: true, Default: true, Risk: RiskLow,
		Verified: "G:790-957 (<bin> --update-extensions, --version >= 1.86); microsoft/vscode resources/linux/bin/code.sh, src/vs/code/node/cli.ts:35-45, src/vs/platform/environment/node/argv.ts:133 (2026-12-18)",
	}
}

var versionRe = regexp.MustCompile(`^v?(\d+)\.(\d+)`)

// versionAtLeast is a Gate Check: the first line of stdout starts with
// MAJOR.MINOR and it is at least min.
func versionAtLeast(bin string, min [2]int) func(string) (bool, string) {
	return func(stdout string) (bool, string) {
		first, _, _ := strings.Cut(strings.TrimSpace(stdout), "\n")
		m := versionRe.FindStringSubmatch(strings.TrimSpace(first))
		if m == nil {
			return false, fmt.Sprintf("%s --version did not print a version (%q)", bin, first)
		}
		maj, _ := strconv.Atoi(m[1])
		mn, _ := strconv.Atoi(m[2])
		if maj < min[0] || (maj == min[0] && mn < min[1]) {
			return false, fmt.Sprintf("%s %d.%d is older than %d.%d, which has --update-extensions", bin, maj, mn, min[0], min[1])
		}
		return true, ""
	}
}

// tpmScript is tpm's bin/update_plugins: in $TMUX_PLUGIN_MANAGER_PATH/tpm
// (when absolute), ~/.config/tmux/plugins/tpm or ~/.tmux/plugins/tpm, the
// first that has an executable one (stat only, like topgrade's tmux.rs:18).
func tpmScript(e DetectEnv) (string, bool) {
	var dirs []string
	if p := e.getenv("TMUX_PLUGIN_MANAGER_PATH"); filepath.IsAbs(p) {
		dirs = append(dirs, filepath.Join(p, "tpm"))
	}
	dirs = append(dirs,
		filepath.Join(e.Home, ".config", "tmux", "plugins", "tpm"),
		filepath.Join(e.Home, ".tmux", "plugins", "tpm"))
	for _, d := range dirs {
		s := filepath.Join(d, "bin", "update_plugins")
		if fi, err := e.stat(s); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return s, true
		}
	}
	return "", false
}

// tmuxConfs are the user configuration files tmux loads, in its own order
// (tmux.h TMUX_CONF, the man page's FILES: ~/.tmux.conf,
// $XDG_CONFIG_HOME/tmux/tmux.conf, ~/.config/tmux/tmux.conf; every one that
// exists is loaded, and /etc/tmux.conf is the system's).
func tmuxConfs(e DetectEnv) []string {
	out := []string{filepath.Join(e.Home, ".tmux.conf")}
	if x := e.getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
		out = append(out, filepath.Join(x, "tmux", "tmux.conf"))
	}
	return append(out, filepath.Join(e.Home, ".config", "tmux", "tmux.conf"))
}

// tmuxConfMentionsTpm reports whether a tmux config has a line that is not a
// comment and mentions tpm (`run '~/.tmux/plugins/tpm/tpm'`, `set -g @plugin
// 'tmux-plugins/tpm'`). A read only; `source-file` includes are not followed
// (a config split over files shows as "not loaded": the row says so, and
// nothing runs).
func tmuxConfMentionsTpm(e DetectEnv) bool {
	for _, p := range tmuxConfs(e) {
		b, err := e.readFile(p)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimSpace(l)
			if !strings.HasPrefix(l, "#") && strings.Contains(l, "tpm") {
				return true
			}
		}
	}
	return false
}

// ownerFS is what globalDirCheck looks at: tests give it a fake owner.
type ownerFS struct {
	UID   int                                           // the user archmaid runs as
	Eval  func(string) (string, error)                  // filepath.EvalSymlinks
	Lstat func(string) (fs.FileInfo, error)             // os.Lstat
	Owner func(path string, fi fs.FileInfo) (int, bool) // the owner of a stat result
}

var realOwnerFS = ownerFS{
	UID:  -1, // the effective uid, read when the check runs
	Eval: filepath.EvalSymlinks, Lstat: os.Lstat,
	Owner: func(_ string, fi fs.FileInfo) (int, bool) {
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return 0, false
		}
		return int(st.Uid), true
	},
}

// globalDirCheck is the Gate Check of npm and pnpm: the global directory the
// probe printed must be one the user owns and can write, and must not be
// under /usr. It resolves symlinks FIRST and stats the resolved path, so a
// symlink in the user's home to /usr/lib/node_modules is judged as the
// root-owned directory it is. A directory that does not exist yet (npm makes
// <prefix>/lib/node_modules on the first install) is judged by its nearest
// existing parent, the one npm would have to write in.
func globalDirCheck(f ownerFS, tool, hint string) func(string) (bool, string) {
	return func(stdout string) (bool, string) {
		lines := strings.Split(strings.TrimSpace(stdout), "\n")
		dir := strings.TrimSpace(lines[len(lines)-1])
		if dir == "" || !filepath.IsAbs(dir) {
			return false, fmt.Sprintf("%s did not print an absolute global directory (%q)", tool, dir)
		}
		uid := f.UID
		if uid < 0 {
			uid = os.Geteuid()
		}
		real, at, fi, err := nearestExisting(f, filepath.Clean(dir))
		if err != nil {
			return false, fmt.Sprintf("global %s dir %s cannot be checked: %v", tool, dir, err)
		}
		// linked: the path (or a part of it that exists) leads somewhere else.
		// Then a set-a-prefix hint is wrong: the prefix is set, and a link
		// points it at a place that is not the user's.
		linked := real != at
		note := ""
		if real != dir && !linked {
			note = " (resolved: " + real + ")"
		}
		if real == "/usr" || strings.HasPrefix(real, "/usr/") {
			if linked {
				return false, fmt.Sprintf("global %s dir %s is a link to %s (root's); point it at a folder you own", tool, dir, real)
			}
			return false, fmt.Sprintf("global %s dir %s is under /usr, root's; %s to let archmaid update it%s", tool, dir, hint, note)
		}
		owner, ok := f.Owner(real, fi)
		if !ok {
			return false, fmt.Sprintf("the owner of global %s dir %s cannot be read%s", tool, dir, note)
		}
		if owner != uid {
			who := "another user"
			if owner == 0 {
				who = "root"
			}
			if linked {
				return false, fmt.Sprintf("global %s dir %s is a link to %s (owned by %s); point it at a folder you own", tool, dir, real, who)
			}
			return false, fmt.Sprintf("global %s dir %s is owned by %s; %s to let archmaid update it%s", tool, dir, who, hint, note)
		}
		if !fi.IsDir() || fi.Mode().Perm()&0o200 == 0 {
			return false, fmt.Sprintf("global %s dir %s is not a writable directory%s", tool, dir, note)
		}
		return true, ""
	}
}

// nearestExisting resolves p's symlinks and returns the resolved path, the
// existing path it resolved (p or a parent of it) and its stat, walking up to the nearest parent that exists. A symlink that leads
// nowhere is an error, not a reason to look at its parent.
func nearestExisting(f ownerFS, p string) (string, string, fs.FileInfo, error) {
	for {
		fi, err := f.Lstat(p)
		switch {
		case err == nil:
			real, err := f.Eval(p)
			if err != nil {
				return "", "", nil, err
			}
			fi, err = f.Lstat(real)
			if err != nil {
				return "", "", nil, err
			}
			return real, p, fi, nil
		case errors.Is(err, fs.ErrNotExist):
			parent := filepath.Dir(p)
			if parent == p {
				return "", "", nil, err
			}
			p = parent
		default:
			return "", "", nil, err
		}
	}
}
