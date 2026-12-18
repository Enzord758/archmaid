package updaters

import (
	"path/filepath"
	"sort"
)

// Registry is the compiled-in list: the v1.1.0 core below, then the
// language toolchains (registry_lang.go) and the editors and terminal tools
// (registry_editors.go, registry_tier2.go), in that order. A new tool is one Spec literal in the
// file of its group plus a row in the table test; the testenv traps and the
// Settings list follow from Registry.
var Registry = joinSpecs(coreUpdaters, langUpdaters, editorUpdaters, tier2Updaters)

// joinSpecs concatenates the groups into one new slice (no group's backing
// array is shared with Registry).
func joinSpecs(groups ...[]Spec) []Spec {
	var all []Spec
	for _, g := range groups {
		all = append(all, g...)
	}
	return all
}

// coreUpdaters are the v1.1.0 entries.
//
// Sources: T = topgrade-rs/topgrade tag v18.0.0 (docs/design/topgrade-replacement.md
// "Sources and conventions"), checked 2026-12-17.
var coreUpdaters = []Spec{
	{
		ID: "flatpak-user", Title: "Flatpak user apps", Category: "Packages",
		Detect: []Rule{Bin("flatpak"), Hook("flatpak apps or runtimes installed (user)", flatpakInstalled(false))},
		Cmds:   []Cmd{{Argv: []string{"flatpak", "update", "--user", "-y"}, Timeout: DefaultTimeout}},
		// Root None: a user installation needs no privilege.
		Root: RootNone, Net: true, Default: true, Risk: RiskLow,
		Verified: "T/src/steps/os/linux.rs:938-990 (flatpak update --user -y; -y because topgrade ran with --yes, T/src/config.rs:1357)",
	},
	{
		ID: "flatpak-system", Title: "Flatpak system apps", Category: "Packages",
		Detect: []Rule{Bin("flatpak"), Hook("flatpak apps or runtimes installed (system)", flatpakInstalled(true))},
		Cmds:   []Cmd{{Argv: []string{"flatpak", "update", "--system", "-y"}, Timeout: DefaultTimeout}},
		// Root Polkit: flatpak itself asks polkit (org.freedesktop.Flatpak.app-update);
		// archmaid starts it as the user and never uses sudo for it (topgrade
		// uses sudo only with [flatpak] use_sudo, linux.rs:960-966).
		Root: RootPolkit, Net: true, Default: true, Risk: RiskLow,
		Verified: "T/src/steps/os/linux.rs:938-990 (flatpak update --system -y; polkit, not sudo: linux.rs:960-966)",
	},
	{
		ID: "oh-my-zsh", Title: "Oh My Zsh", Category: "Shell",
		Detect: []Rule{Bin("zsh"), Hook("Oh My Zsh directory ($ZSH or ~/.oh-my-zsh)", func(e DetectEnv, _ Config) (bool, string) {
			if e.Exists(filepath.Join(OMZDir(e), "tools", "upgrade.sh")) {
				return true, ""
			}
			return false, filepath.Join(OMZDir(e), "tools", "upgrade.sh") + " does not exist"
		})},
		Build: func(e DetectEnv, _ Config) []Cmd {
			dir := OMZDir(e)
			return []Cmd{{
				Argv: []string{"zsh", filepath.Join(dir, "tools", "upgrade.sh")},
				Env:  []string{"ZSH=" + dir},
				// 80 is upgrade.sh's "already up to date".
				OKExit: []int{0, 80}, Timeout: DefaultTimeout,
			}}
		},
		// Root None: it rebases the user's own ~/.oh-my-zsh checkout.
		Root: RootNone, Net: true, Default: true, Risk: RiskMedium,
		Verified: "T/src/steps/zsh.rs:174-245 (zsh $ZSH/tools/upgrade.sh, exit 80 ok: zsh.rs:238-245); omz tools/upgrade.sh (master, read 2026-12-17)",
	},
	{
		ID: "dms-plugins", Title: "DMS plugins", Category: "Desktop",
		Detect: []Rule{Bin("dms"), Hook("a git-checkout plugin in the DMS plugins folder", dmsPluginsDetect)},
		// One `dms plugins update <id>` per plugin (dmsplugins.go): --all stops
		// at a hand-made plugin ("repository does not exist"). The Gate proves
		// the installed dms has the per-plugin form: cobra prints the Use
		// string "update [plugin-id]" in the usage line.
		Gate:  &Gate{Argv: []string{"dms", "plugins", "update", "--help"}, Pred: Pred{StdoutHas: "dms plugins update [plugin-id]"}},
		Build: dmsPluginsBuild,
		// Root None: plugins live under ~/.config/DankMaterialShell.
		Root: RootNone, Net: true, Default: true, Risk: RiskMedium,
		Verified: "T/src/steps/os/linux.rs:1077-1094; DMS core/cmd/dms/commands_common.go (pluginsUpdateCmd: Use \"update [plugin-id]\"), core/internal/plugins/manager.go (resolve, updateFound), read 2026-12-18",
	},
	{
		ID: "git-repos", Title: "Git repositories", Category: "Shell",
		Detect: []Rule{Bin("git"), Hook("git_repos configured", func(_ DetectEnv, cfg Config) (bool, string) {
			if len(cfg.GitRepos) > 0 {
				return true, ""
			}
			return false, "no repositories configured (git_repos in updaters.json)"
		})},
		Build: func(e DetectEnv, cfg Config) []Cmd {
			var out []Cmd
			for _, r := range cfg.GitRepos {
				out = append(out, Cmd{
					Argv:    []string{"git", "-C", e.Expand(r), "pull", "--ff-only", "--recurse-submodules"},
					Env:     []string{"GIT_TERMINAL_PROMPT=0"},
					Timeout: DefaultTimeout,
					Label:   r,
				})
			}
			return out
		},
		// Root None. No guessed paths (topgrade's predefined list is not
		// copied): only the repos the user lists.
		Root: RootNone, Net: true, Default: true, Risk: RiskMedium,
		Verified: "T/src/steps/git.rs:31-104,410-440 (git pull --ff-only --recurse-submodules, stdin /dev/null)",
	},
	{
		ID: "gh-extensions", Title: "GitHub CLI extensions", Category: "Packages",
		Detect: []Rule{Bin("gh"), Hook("gh extensions folder", func(e DetectEnv, _ Config) (bool, string) {
			d := filepath.Join(e.DataHome(), "gh", "extensions")
			if e.Exists(d) {
				return true, ""
			}
			return false, d + " does not exist"
		})},
		// topgrade probes `gh extensions list` (exit 0) and skips otherwise.
		Gate: &Gate{Argv: []string{"gh", "extension", "list"}, Pred: Pred{ExitOK: true}},
		Cmds: []Cmd{{Argv: []string{"gh", "extension", "upgrade", "--all"}, Timeout: DefaultTimeout}},
		// Root None: user-level extensions under ~/.local/share/gh.
		Root: RootNone, Net: true, Default: true, Risk: RiskLow,
		Verified: "T/src/steps/generic.rs:1961-1976 (probe 1963-1971, gh extension upgrade --all)",
	},
}

// ByID returns the registry entry with that id.
func ByID(id string) (Spec, bool) {
	for _, s := range Registry {
		if s.ID == id {
			return s, true
		}
	}
	return Spec{}, false
}

// OMZDir is Oh My Zsh's folder: $ZSH when absolute, else ~/.oh-my-zsh.
func OMZDir(e DetectEnv) string {
	if z := e.getenv("ZSH"); filepath.IsAbs(z) {
		return z
	}
	return filepath.Join(e.Home, ".oh-my-zsh")
}

// flatpakInstalled: an app or runtime folder exists in the installation
// (stat only; the folders do not exist until something is installed).
func flatpakInstalled(system bool) func(DetectEnv, Config) (bool, string) {
	return func(e DetectEnv, _ Config) (bool, string) {
		base := "/var/lib/flatpak"
		if !system {
			base = filepath.Join(e.DataHome(), "flatpak")
		}
		for _, d := range []string{"app", "runtime"} {
			if e.Exists(filepath.Join(base, d)) {
				return true, ""
			}
		}
		return false, "no Flatpak app or runtime installed in " + base
	}
}

// Binaries are the binary names the registry uses: every argv[0] and every
// Detect binary, sorted and unique. internal/testenv traps them.
func Binaries() []string {
	seen := map[string]bool{}
	var out []string
	add := func(n string) {
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, s := range Registry {
		for _, r := range s.Detect {
			for _, b := range r.Bins() {
				add(b)
			}
		}
		if s.Gate != nil {
			add(s.Gate.Argv[0])
		}
		for _, c := range s.Cmds {
			add(c.Argv[0])
		}
	}
	// Build-made argv: probe with an empty env and one repo.
	for _, s := range Registry {
		if s.Build != nil {
			for _, c := range s.Build(DetectEnv{Home: "/h"}, Config{GitRepos: []string{"/r"}}) {
				if len(c.Argv) > 0 {
					add(c.Argv[0])
				}
			}
		}
	}
	sortStrings(out)
	return out
}

func sortStrings(s []string) { sort.Strings(s) }
