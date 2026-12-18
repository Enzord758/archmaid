package updaters

import "time"

// tier2Updaters are the updaters found on the owner's machine in the v1.3.0
// pass (#341): the Lensfun database, Go tools (gup) and the GitHub CLI's
// skills. Category "Other" is new: none of them is a package manager, a
// language toolchain or an editor.
//
// Sources: G = topgrade-rs/topgrade tag v18.0.0 src/steps/generic.rs, GO =
// src/steps/go.rs (docs/design/topgrade-catalog.md); /usr/bin/lensfun-update-data
// (lensfun 0.3.4) and its Python module, nao1215/gup and cli/cli (trunk, gh
// 2.108.0) read through `gh api` on 2026-12-18. Every entry is Root None.
var tier2Updaters = []Spec{
	{
		ID: "lensfun", Title: "Lensfun lens database", Category: "Other",
		Detect: []Rule{Bin("lensfun-update-data")},
		// Run as a user the script stores the update in
		// $XDG_DATA_HOME/lensfun/updates (~/.local/share/lensfun/updates),
		// not in /var/lib/lensfun-updates, and the library reads it from
		// there: no root is needed. Exit 1 is "no newer database", a success;
		// 3 is "no location responsive" (network), a failure.
		Cmds: []Cmd{{Argv: []string{"lensfun-update-data"}, OKExit: []int{0, 1}, Timeout: DefaultTimeout}},
		Root: RootNone, Net: true, Default: true, Risk: RiskLow,
		Verified: "/usr/bin/lensfun-update-data:39-41 (exit 0 updated, 1 no newer database, 3 no location responsive), :51-55 (non-root: lensfun.user_local_db_path/updates), lensfun/__init__.py:19-22 ($XDG_DATA_HOME or ~/.local/share, + /lensfun), :56-57 (the library reads that folder); G:2132-2151 (EXIT_CODE_WHEN_NO_UPDATE = 1 is success; use_sudo is topgrade's option, archmaid never uses it)",
	},
	{
		ID: "go-tools", Title: "Go tools (gup)", Category: "Other",
		Detect: []Rule{Bin("gup")},
		// gup only: it updates what `go install` put in $GOBIN with the
		// build it recorded, and has no prompt. `go` alone is not enough:
		// plain `go install` binaries have no updater. topgrade also runs
		// go-global-update (a second tool for the same job); one is enough.
		Cmds: []Cmd{{Argv: []string{"gup", "update"}, Timeout: 30 * time.Minute}},
		// Off: it rebuilds every binary in $GOBIN from source.
		Root: RootNone, Net: true, Default: false, Risk: RiskMedium,
		Verified: "GO:11-35 (go-global-update and gup update, with --exclude from config); nao1215/gup internal/cmd/update.go (Update binaries installed by 'go install'; no prompt, flags -n -e -j -q)",
	},
	{
		ID: "gh-skills", Title: "GitHub CLI skills", Category: "Packages",
		Detect: []Rule{Bin("gh")},
		// topgrade's probe: `gh skill` exists only in gh >= 2.90.0.
		Gate: &Gate{Argv: []string{"gh", "skill", "--help"}, Pred: Pred{ExitOK: true}},
		// InHome (#343): gh scans the skills folders of the current directory's
		// git root (or the directory itself outside git) as well as the
		// user's, and rewrites what it finds there: started from a project
		// that has checked-in skills, it would update those. In $HOME the
		// project and user folders are the same ones.
		Cmds: []Cmd{{Argv: []string{"gh", "skill", "update", "--all"}, InHome: true,
			Env: []string{"GH_PROMPT_DISABLED=1", "GIT_TERMINAL_PROMPT=0"}, Timeout: DefaultTimeout}},
		// Root None: skills live under the user's agent folders (and the
		// current project's). --all never prompts, and with no installed
		// skills the command prints a note and exits 0.
		Root: RootNone, Net: true, Default: true, Risk: RiskLow,
		Verified: "G:1979-1994 (probe gh skill --help, gh skill update --all); cli/cli pkg/cmd/skills/skills.go:19 (`skill`, alias skills), pkg/cmd/skills/update/update.go:79-148 (--all updates without prompting; non-interactive without --all is an error), :577-601 (scans the agents' user and project dirs; the project dir is the git toplevel of the cwd, or the cwd itself outside git: installer.go ResolveGitRoot, hence InHome); first in gh v2.90.0",
	},
}
