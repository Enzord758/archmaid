package updaters

import (
	"path/filepath"
	"time"
)

// langUpdaters are the language toolchains and their package managers
// (v1.2.0: rustup, cargo-update, pipx, uv-tools, mise). See Registry.
//
// All five run as the user (Root None) and are found by PATH, the same PATH
// the run uses: a tool that lives only in ~/.cargo/bin or ~/.local/bin is
// detected when the shell put that folder on archmaid's PATH, and is shown as
// "not installed" otherwise (the run could not start it either). Nothing in
// this file reads a tool's output or starts a process at discovery.
//
// Sources: T = topgrade-rs/topgrade tag v18.0.0, src/steps/generic.rs (G),
// checked 2026-12-18; upstream docs as named per entry.
var langUpdaters = []Spec{
	{
		ID: "rustup", Title: "Rust toolchains (rustup)", Category: "Languages",
		Detect: []Rule{Bin("rustup")},
		// A pacman-owned rustup (/usr/bin/rustup) is fine to run as the user:
		// it only swaps the toolchains under ~/.rustup, and its own
		// self-update is compiled out, so `rustup update` never touches
		// /usr. Toolchain downloads are a few hundred MB: 20 min.
		Cmds: []Cmd{{Argv: []string{"rustup", "update"}, Timeout: 20 * time.Minute}},
		Root: RootNone, Net: true, Default: true, Risk: RiskLow,
		Verified: "T/src/steps/generic.rs:353-362 (rustup update [channels]; archmaid passes no channels: every installed toolchain); rustup book, 'rustup update'",
	},
	{
		ID: "cargo-update", Title: "Cargo installed tools (cargo-update)", Category: "Languages",
		Detect: []Rule{Bin("cargo"), Bin("cargo-install-update")},
		Cmds:   []Cmd{{Argv: []string{"cargo", "install-update", "-a"}, Timeout: time.Hour}},
		// Opt-in (Default false): every installed crate that has a newer
		// version is recompiled from source, which takes minutes to an hour
		// and can break a tool whose new release needs a newer compiler or
		// different features. Hence the hour; turn it on in Settings.
		Root: RootNone, Net: true, Default: false, Risk: RiskMedium,
		Verified: "T/src/steps/generic.rs:54-100 (cargo install-update --all); cargo-update README ('-a, --all'; opt-in here: it compiles)",
	},
	{
		ID: "pipx", Title: "pipx apps", Category: "Languages",
		Detect: []Rule{Bin("pipx")},
		// No --quiet (pipx >= 1.4 only): leaving it out needs no version
		// probe, and an up-to-date app prints one line.
		Cmds: []Cmd{{Argv: []string{"pipx", "upgrade-all", "--include-injected"}, Timeout: 15 * time.Minute}},
		Root: RootNone, Net: true, Default: true, Risk: RiskMedium,
		Verified: "T/src/steps/generic.rs:1232-1254 (pipx upgrade-all --include-injected [--quiet >= 1.4.0]); pipx docs, 'pipx upgrade-all'",
	},
	{
		ID: "uv-tools", Title: "uv tools", Category: "Languages",
		Detect: []Rule{Bin("uv"), Hook("uv tools installed ($UV_TOOL_DIR or ~/.local/share/uv/tools)", func(e DetectEnv, _ Config) (bool, string) {
			d := uvToolDir(e)
			if len(e.SubDirs(d)) > 0 {
				return true, ""
			}
			return false, "no uv tool installed in " + d
		})},
		// Only the tools: `uv self update` is not run (pacman owns uv).
		Cmds: []Cmd{{Argv: []string{"uv", "tool", "upgrade", "--all"}, Timeout: 15 * time.Minute}},
		Root: RootNone, Net: true, Default: true, Risk: RiskLow,
		Verified: "T/src/steps/generic.rs:2380-2386 (uv tool upgrade --all); uv docs, 'Tools' (UV_TOOL_DIR, $XDG_DATA_HOME/uv/tools)",
	},
	{
		ID: "mise", Title: "mise tools (every tool in every config)", Category: "Languages",
		Detect: []Rule{Bin("mise")},
		// Opt-in (Default false) and High risk: `mise upgrade` bumps every
		// tool named in every config mise sees (the global config and each
		// project's mise.toml / .tool-versions it loads from the working
		// folder), within the version prefixes written there, and installs
		// the new versions (Node, Python or Ruby may compile). Nothing is
		// pruned and mise does not update itself (pacman owns it). A user who
		// pins with prefixes ("node 20") is safe; one on "latest" moves.
		Cmds: []Cmd{{Argv: []string{"mise", "upgrade", "--yes"}, Timeout: 30 * time.Minute}},
		Root: RootNone, Net: true, Default: false, Risk: RiskHigh,
		Verified: "T/src/steps/generic.rs:3211-3250 (mise upgrade [--yes]; self-update and prune dropped); mise docs, 'mise upgrade'",
	},
}

// uvToolDir is uv's tools folder: $UV_TOOL_DIR when absolute (uv's own
// override), else $XDG_DATA_HOME/uv/tools, else ~/.local/share/uv/tools.
func uvToolDir(e DetectEnv) string {
	if d := e.getenv("UV_TOOL_DIR"); filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(e.DataHome(), "uv", "tools")
}
