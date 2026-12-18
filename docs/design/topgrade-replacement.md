# Replacing topgrade's other steps (feasibility study, task #321)

Base: `5461ea6` (v1.0.3). Document only, no product code.

## Question

The owner is removing topgrade from archmaid. The system update becomes
`yay -Syu` (settled, not studied here), and topgrade's "Self update" goes with
topgrade. This study asks about the other 11 steps topgrade ran on the
owner's machine in the last run (2026-12-17 18:36, topgrade-bin 18.0.0, all OK;
log `~/.local/state/archmaid/20261217-1835/topgrade.log`, read only):
can archmaid do them itself, what does it cost, and is each worth doing.

`~/.config/topgrade.toml` has only empty section headers, so these are topgrade
18's defaults with autodetection. Nothing in this study was executed: no
topgrade, flatpak, nvim, gh, claude, git pull, lensfun-update-data, dms, omz,
yay or pacman was started. "On this machine" facts come from `command -v`,
`ls`, `test -e` and from reading files (`/var/lib/pacman/local/*/desc`,
`~/.config/*`, the polkit policy file, the Python source of
`lensfun-update-data`).

## Sources and conventions

- `T/<file>:<line>` = topgrade-rs/topgrade at tag `v18.0.0`,
  `https://github.com/topgrade-rs/topgrade/blob/v18.0.0/<file>#L<line>`. The
  tag name `v18.0.0` was checked against the repo's tree listing.
- `CHANGELOG` = `https://github.com/topgrade-rs/topgrade/blob/v18.0.0/CHANGELOG.md`.
- `omz` = `https://github.com/ohmyzsh/ohmyzsh/blob/master/tools/upgrade.sh`
  (master, read 2026-12-17; no tag).
- `DMS` = `https://github.com/AvengeMedia/DankMaterialShell/blob/v2.1.2/core/...`.
  The installed package is `dux-shell-2.1.2-1.1` (URL
  `github.com/duxlabs-dev/dux-shell`); its Go import paths read
  `github.com/duxlabs-dev/dux-shell`, so the AvengeMedia v2.1.2 tree is the
  same code under its old name (inference from the import path, not checked
  against the other repo's tree).
- "Guess" marks something I did not verify in a source.

### What a step is in archmaid

`internal/steps/steps.go:17` `Step`: an `ID`, `Title`, `LogLabel`, either an
`Argv` run as a child (stdin `/dev/null`, stdout/stderr a pipe or, in the GUI,
a pty used only as output: `docs/design/run-pty.md`), or an in-process
`Run func`; optional `Env`, `NeedsPriv`, `Confirm`/`Optional`, `Category`
(log category). `internal/actions/queues.go:190` `topgradeSteps` is the model:
audit gate, then one `Argv` step. Tests: `cmd/archmaid/e2e/shim.sh` stands in
for every external command (logs its argv to `$SHIM_LOG`, canned output) and
`internal/testenv` traps the real tools (its list at `testenv.go:84` has
topgrade, yay, paru, pacman, systemctl, ... and would need the new tool names
added so a test that reaches the real `flatpak`/`gh`/`claude`/`nvim` fails the
package). Anything that is "an argv plus a detection" is therefore testable the
usual way; anything that needs a real tool's behaviour (what `Lazy! sync`
does) is not.

Common to all 11 steps in topgrade: it runs them one after the other as the
user, with stdio inherited, stops on a failure only at its retry prompt (see
the last section), and a step whose detection fails is skipped silently
(`SkipStep`, `T/src/utils.rs:229` `require`: "Cannot find X in PATH"). None of
the 11 needs root from topgrade except flatpak system packages if
`flatpak.use_sudo` is set and lensfun if `lensfun.use_sudo` is set; both
default false (`T/src/config.rs:2026`, `:2108`), and the log shows lensfun
saying "root privileges needed ... updating user DB".

## The 11 steps

### 1. Flatpak User Packages and 2. Flatpak System Packages

**What topgrade does.** One function, two separators
(`T/src/steps/os/linux.rs:938-990`). Detection: `flatpak` on PATH
(`require("flatpak")`). Commands, `-y` because topgrade ran with `-y`
(`config.yes(Step::Flatpak)`, `T/src/config.rs:1357`):
`flatpak update --user -y`, then `flatpak update --system -y`. With
`--cleanup` (not passed by archmaid) it also runs
`flatpak uninstall --user|--system --unused -y`. System packages run through
sudo only if `[flatpak] use_sudo = true` or `$SSH_CLIENT` is set (lines
960-966); otherwise `flatpak` itself is run as the user and asks polkit. Skips:
only when `flatpak` is missing. No tty needed with `-y`.

**On this machine.** `/usr/bin/flatpak` present (`flatpak-1:1.18.6-1.1`). But no
Flatpak app or runtime is installed: `~/.local/share/flatpak` holds only `db`
and `repo`, `/var/lib/flatpak` only `appstream` and `repo`, no `app/` or
`runtime/` dir anywhere. The log shows "Nothing to update." twice and only an
appstream refresh for remote flathub.

**Can archmaid do it.** Yes, trivially: two `Argv` steps,
`flatpak update --user -y` and `flatpak update --system -y` (`--noninteractive`
is the long form; `-y` is what topgrade uses). No root: the polkit policy
installed here sets `org.freedesktop.Flatpak.app-update` and `runtime-update`
to `allow_active=yes` (`/usr/share/polkit-1/actions/org.freedesktop.Flatpak.policy`,
lines 151-221 and 225-295; the file's own comment says normal users need no
admin authentication to update), so no password is asked in an active local
session; over ssh (`allow_any=auth_admin`) it would ask polkit, which fails
without an agent rather than hanging on stdin (guess, from how flatpak talks to
polkit over D-Bus, not tested). Detection: run only if `LookPath("flatpak")`
and an `app` or `runtime` dir exists, else skip. Testable with a `flatpak` shim.

**Cost.** About 30-40 lines plus about 60 of tests, one shim case.
Maintenance: low; the two flags have been stable (CHANGELOG has only
separator-translation entries for this step, line 157). Risk: low; a failed
update leaves the previous deployment in place (flatpak's ostree transaction;
guess, general knowledge of flatpak).

**Recommendation: drop (revisit if Flatpak apps get installed).** Nothing is
installed, so the step is a no-op today; it is a 40-line addition if the owner
starts using Flatpak.

### 3. Oh My Zsh

**What topgrade does.** `T/src/steps/zsh.rs:174-245` `run_oh_my_zsh`.
Detection: `zsh` on PATH, and the directory `$ZSH` (or `~/.oh-my-zsh`) exists.
It also looks at `$ZSH_CUSTOM` (via `zsh -c 'test $ZSH_CUSTOM && echo -n
$ZSH_CUSTOM'`, only to collect git repos in the custom dir; the collected repos
are then not used for the update itself, they are removed from the list
again, line 237) and runs
`zsh $ZSH/tools/upgrade.sh`, treating exit code 80 ("already up to date") as
success (lines 238-245). Under ssh it additionally runs `zsh -ic 'print -rn --
${ZSH:?}'` to find `$ZSH`. No root, no tty needed.

What `tools/upgrade.sh` does (`omz`, lines 206-293): rewrites old git remote
URLs to https, sets a few `git config` values, turns on `rebase.autoStash`,
`git fetch`/`git pull --quiet --rebase origin master` (or, when a cooldown is
configured, fetches and `git merge --ff-only` to a commit older than N days:
`update_with_cooldown`, lines 244-257), checks out the branch, then prints the
logo and "Hooray!" (the log's output). It uses colour only when
stdout is a tty (`is_tty`, line 58); output into a pipe is plain.

**On this machine.** `zsh` present, `~/.oh-my-zsh` present and a git checkout
(`.git` there, mtime 2026-12-17 18:39 = this run). The owner's
`~/dotfiles/zsh/.zshrc` on Arch leaves `':omz:update'` at its default
(the `mode disabled` line at 45 is only in the NixOS branch; 68-71 are the
commented template), i.e. OMZ's own reminder at shell start is active.

**Can archmaid do it.** Yes: `Argv: {"zsh", "<ZSH>/tools/upgrade.sh"}`, success
on exit 0 or 80, with `ZSH` taken from the environment, else `~/.oh-my-zsh`.
archmaid has no `$ZSH` of its own when started from a launcher, so default
path only, plus a config key (guess: one string in archmaid's config). No
prompt can block it: stdin is `/dev/null` and the script reads nothing. A
failing `git pull --rebase` (local edits in `~/.oh-my-zsh`) is handled by the
autoStash setting and otherwise ends non-zero. Testable: a shim `zsh` plus a
temp `$ZSH/tools/upgrade.sh` file; the exit-80 mapping needs a small
Argv-exit-code option in `Step` (does not exist today; about 10 lines, or run
via an in-process `Run`).

**Cost.** About 40 lines plus tests. Maintenance: low for the call, but the
script is upstream's and has changed (new cooldown logic), it is run, not
parsed. Risk: low-medium; it rewrites the git remote and rebases the user's
`~/.oh-my-zsh` checkout, so local edits there can conflict (autoStash covers
the common case).

**Recommendation: archmaid does it, low priority** (or leave it to OMZ's own
reminder). It is cheap and safe; the reminder exists anyway.

### 4. DMS Plugins

**What topgrade does.** `T/src/steps/os/linux.rs:1077-1094`. Detection: `dms`
on PATH. Gate: it runs `dms plugins update --help` and skips the step unless
the help text contains `--all`. Then `dms plugins update --all`. No root, no
tty.

What `dms plugins update --all` does (`DMS core/cmd/dms/commands_common.go:54`
flag, `:610-661` `updateAllPluginsCLI`): lists installed plugins under
`~/.config/DankMaterialShell/plugins`, for each one asks the plugin registry
(`registry.List()`, a network fetch of the registry) and calls
`manager.Update`, which does a go-git pull of the plugin's repo clone under
`plugins/.repos/<hash>` (`DMS core/internal/plugins/manager.go:255-301`),
refuses plugins under `/etc/xdg/quickshell/dms-plugins` ("Skipping system
plugin", the log's `archmaid` line), and, **if the pull fails, deletes the
repo clone directory and clones it again** (lines 281-291). Failures are
collected and the command exits non-zero. A `--check` flag
(`commands_common.go:55`) reports updates without applying them.

**On this machine.** `/usr/bin/dms` present (package `dux-shell`). Plugins dir
has `cavaVisualizer`, `dankKDEConnect`, `dankLauncherKeys`, `wallPicker`
and a `.repos` dir. Note `dankKDEConnect` is a symlink into
`~/dotfiles/DankMaterialShell/.config/DankMaterialShell/plugins/.repos/...`,
inside the owner's dotfiles git repo (the repo's `.gitignore` excludes the
plugin clones, "DankMaterialShell's plugin manager clones plugin source ...
at runtime"). The log shows three plugins updated and the system `archmaid`
plugin skipped.

**Can archmaid do it.** (Changed in v1.1.1, #334: `--all` stops at the first plugin that fails, and a hand-made plugin with no `.git` fails with "repository does not exist", so archmaid runs `dms plugins update <id>` once per git plugin and shows one skipped row per local plugin; the Gate checks for the usage line `dms plugins update [plugin-id]`. What follows is the v1.1.0 plan.) Yes as one `Argv`: `dms plugins update --all`, after the
same `--help` gate (or, simpler, just run it and treat "unknown flag" as a
skip). No prompt: it is a plain cobra command with no reads from stdin that I
saw (I read the update path only, not every command in the file; guess for the
rest). Testable with a `dms` shim that prints canned lines. Alternative that
needs no `dms` call: archmaid is itself the DMS widget's plugin author, but it
cannot update the user's other plugins without reimplementing the registry and
lockfile logic; not worth it.

**Cost.** About 30 lines plus tests. Maintenance: medium; the step is new
(added in topgrade 17.17.0, 2026-11-17, CHANGELOG line 78) and the DMS CLI is
young (the `--all` gate exists because older `dms` lacked it). Risk: the
"delete the clone and re-clone" fallback can discard local work in a plugin
repo; for the owner's plugins that is installed code, not data, so low.

**Recommendation: archmaid does it.** It belongs next to archmaid's own DMS
widget, costs one argv, and the plugins are the owner's daily desktop.

### 5. Neovim

**What topgrade does.** `T/src/steps/vim.rs:141-152` `upgrade_neovim`.
Detection: `nvim` on PATH and `~/.config/nvim/init.vim` or `init.lua`
(`nvimrc`, line 27; else skip "No Neovim config found"). Command:
`nvim -u <init.lua> --headless -V1 -nS <tmpfile>` where `<tmpfile>` is
topgrade's embedded `upgrade.vim` (`T/src/steps/upgrade.vim`, read at the
tag). The script tries, in order: AstroNvim's `:AstroUpdate`, `vim.pack.update`
(nvim 0.12+), `MasonUpdate`, NeoBundle, `:PluginUpdate`, vim-plug,
dein, Paq, and for lazy.nvim `Lazy! sync | qa`, then packer's `PackerSync`,
else `quitall`. Output is swallowed unless it fails
(`upgrade()`, lines 55-76); on success topgrade prints "Plugins upgraded"
(the log's only line). No root; no tty (headless).

**On this machine.** `/usr/bin/nvim` (`neovim-0.13.0-1.1`). `~/.config/nvim`
is a symlink into `~/dotfiles/nvim/.config/nvim` (LazyVim: `init.lua`,
`lazy-lock.json`, `lazyvim.json`, `lua/`); plugins in
`~/.local/share/nvim/{lazy,mason}`. `lua/config/lazy.lua:34` has the lazy
update checker enabled with `notify = false`. Lazy sync (this is the
`Lazy! sync` branch) rewrites `lazy-lock.json` **inside the owner's
dotfiles repo**, and `~/.local/bin/dotfiles-autopush.sh` exists (I did not
read what it commits, only its header), so a headless sync can dirty
the repo. Whether `lazy-lock.json` is tracked or ignored I did not check
(`~/dotfiles/.gitignore` has no `lazy-lock` line).

**Can archmaid do it.** Technically yes, as an `Argv`
(`nvim --headless "+Lazy! sync" +qa`). It is the weakest candidate for
archmaid: it runs arbitrary plugin build hooks (treesitter compile, mason
installs) and plugin code from many third-party repos, headless, with no
way to answer a prompt (a plugin that asks via `vim.fn.input` would block
forever, hence a mandatory timeout), and changes the owner's tracked
lockfile. It cannot be tested with a shim beyond "argv was called"; the
behaviour that matters is nvim's. The `Lazy! sync` bang form being the
non-interactive/synchronous one is from lazy.nvim's documentation as I
remember it (`https://lazy.folke.io/usage`), not re-read here: guess.

**Cost.** About 20 lines for the argv, but a timeout and a lockfile policy
decision (commit the new lock? restore?) that is the owner's, not archmaid's.
Maintenance: topgrade's own script has grown 10 manager branches over time
and 4 vim changelog entries in 9 months (lines 80, 313, 334, 442); here only the
one lazy branch matters. Risk: highest of the 11: plugin updates can break the
editor, and `sync` changes tracked files.

**Recommendation: leave to the owner** (`:Lazy sync` / `:Lazy update` inside
nvim, where a broken update is visible and revertible via `lazy-lock.json` in
git). It is the one step where "unattended" is a downgrade.

### 6. GitHub CLI Extensions

**What topgrade does.** `T/src/steps/generic.rs:1961-1976`. Detection: `gh`
on PATH and `gh extensions list` exits 0 (probe, line 1963-1971; "GH failed"
= skip). Command: `gh extension upgrade --all`. No root, no tty (gh checks
its own `isatty`).

**On this machine.** `/usr/bin/gh` (`github-cli-2.108.0-1`), `~/.config/gh`
exists. The log says "no installed extensions found".

**Can archmaid do it.** Yes, one `Argv`, shimmable.

**Cost.** About 20 lines plus tests; interface stable.

**Recommendation: drop.** No extensions are installed; nothing to update.

### 7. GitHub CLI Skills

**What topgrade does.** `T/src/steps/generic.rs:1979-1995` (added in 17.14.0,
2026-10-19, CHANGELOG line 130). Detection: `gh` on PATH and `gh skill --help`
exits 0. Command: `gh skill update --all`. Per the `gh skill update` manual
(`https://cli.github.com/manual/gh_skill_update`), `--all` updates every
installed skill without asking, and skills without GitHub metadata are skipped
with a notice (an interactive run would ask for their source repository).

**On this machine.** The log shows six skills skipped for "no GitHub
metadata" (`arch-linux-triage`, `skill-creator`, `team-lead`, and three
workspace snapshots) and "All skills are up to date". The owner's skills live
in `~/.claude/skills` (checked with `ls`: about 20 dirs, hand-made or synced).

**Can archmaid do it.** Yes, one `Argv`, shimmable, never prompts with `--all`.

**Cost.** About 20 lines plus tests; the subcommand is new in gh and young.

**Recommendation: drop.** It updates nothing here (every skill is skipped for
lacking metadata).

### 8. Git repositories

**What topgrade does.** `T/src/steps/git.rs:31-104` builds a list of
repositories, `:410-507` pulls them. Detection: `git` on PATH, and at least one
repo found. With `use_predefined_git_repos` (default on) it checks fixed paths:
`~/.vim`, `~/.config/nvim` (when the Vim step runs), `~/.dotfiles`,
`~/.tmux`, `~/.emacs.d`/doom, `~/.config/{fish,openbox,bspwm,i3,sway}`,
the directory behind `~/.zshrc`, and user `git_repos` globs from the config
(none here). Each candidate is resolved with
`git rev-parse --show-toplevel` after `canonicalize`, so a symlink into another
repo counts as that repo; duplicates collapse (a `HashSet`). The oh-my-zsh
repo is removed from the list again (line 237 of zsh.rs, it is handled by
step 3). Repos without remotes are skipped. Each repo gets, in parallel,
`git pull --ff-only --recurse-submodules` with stdin `/dev/null`
(`:410-440`; `git fetch --recurse-submodules` when `git_fetch_only` is set),
then, if HEAD moved, `git --no-pager log --no-decorate --oneline <old>..<new>`.
No root, no tty. A failed pull prints "Failed pulling <repo>" and fails the
step.

**On this machine.** `git` present. Of the predefined paths only two exist, and
both are symlinks into one repo: `~/.zshrc -> dotfiles/zsh/.zshrc` and
`~/.config/nvim -> ../dotfiles/nvim/.config/nvim`, so the one repo is
`~/dotfiles` (remote `origin` =
`https://github.com/Enzord758/Arch-dotfiles.git`, read from `.git/config`).
The log's "Only updated repositories will be shown..." with nothing after it
means it was already current. The same repo is also written by
`~/.local/bin/dotfiles-autopush.sh`.

**Can archmaid do it.** Yes, as one `Argv` per configured repo:
`git -C <repo> pull --ff-only --recurse-submodules` with
`GIT_TERMINAL_PROMPT=0` (so an https remote that wants credentials fails
instead of asking) and `GIT_ASKPASS=true` (guess: belt and braces). The
repo list must be an archmaid config key, not topgrade's guessed paths
(`~/dotfiles` is not even one of them; it is only found through the symlinks).
`--ff-only` never creates a merge or loses local commits; a dirty tree that
the pull would overwrite makes git refuse. Testable with a real `git` and
temp repos (git is not a trapped tool), which is better than a shim.

**Cost.** About 60 lines plus about 80 of tests (the config key, a tiny repo
list, the ff-only failure case). Maintenance: low (stable git CLI). Risk: low
(ff-only), but note the interplay with `dotfiles-autopush.sh`: a pull on a
repo the autopush script has just committed to can fail non-ff (diverged), which
is then reported, not fixed.

**Recommendation: archmaid does it, optional** (config-listed repos; off when
none). Only useful if `~/dotfiles` is also pushed from another machine; if
not, drop.

### 9. Claude Code

**What topgrade does.** `T/src/steps/generic.rs:2748-2754` `run_claude_code`.
Detection: `claude` on PATH. Command: `claude update`. No root; no tty.

Claude Code's own docs
(`https://code.claude.com/docs/en/setup`, "Update Claude Code"): native
installations "automatically update in the background", on startup and
periodically; `claude update` is the manual way ("Claude Code is up to date
(x)" if current); `DISABLE_AUTOUPDATER=1` stops only the background check.

**On this machine.** `~/.local/bin/claude` (the native installer's launcher
location; `ls` of `~/.claude` shows it in use). The log: "Current version:
2.1.352 ... up to date", "@latest is at 2.1.351 (older than 2.1.352)".

**Can archmaid do it.** Yes, one `Argv` `claude update`; no prompt documented.
Shimmable.

**Cost.** About 20 lines. Maintenance: the command is stable. Risk: an update
while the owner has Claude Code sessions open (this machine runs archmaid
agents): the docs warn that a running session reads its own executable lazily
and the native installer keeps only the newest versions
(`setup`, "Install on network storage"), which is a documented risk only on
shared storage, so low here.

**Recommendation: drop.** Native Claude Code already updates itself in the
background; the owner's version was already at the newest.

### 10. Claude Code Plugins

**What topgrade does.** `T/src/steps/generic.rs:2754-2842`
`run_claude_code_plugins` (a separate step since 17.9.0, 2026-07-28, CHANGELOG
line 238). Detection: `claude` on PATH. Commands: `claude plugin marketplace
update`; `claude plugin marketplace list --json` (parsed as `[{name}]`);
`claude plugin list --json` written to a temp file, because the pipe form was
reported cut at 64 KiB (`#2062`, CHANGELOG line 98), parsed as
`[{id, scope, projectPath?}]`; then for each plugin whose id is
`<name>@<marketplace>` with a configured marketplace and whose
`projectPath` still exists:
`claude plugin update <id> --scope <scope>` (cwd = projectPath if set). Errors
are logged and the step fails at the end. No root; no tty.

**On this machine.** `~/.claude/plugins` has `known_marketplaces.json`,
`installed_plugins.json`, `marketplaces/`. The log: 3 marketplaces updated,
two plugins at the latest version (`clangd-lsp`, `tui-design`).

**Can archmaid do it.** Technically yes, as an in-process `Run` that shells
out and parses two JSON documents (about 100-150 lines with the 64 KiB
workaround), or more simply as a loop of `claude plugin update` over ids read
from `~/.claude/plugins/installed_plugins.json` (guess: format not read).
Not blocking (no prompt), shimmable, but the parsing is against a JSON schema
that is not a stable API.

**Cost.** About 120 lines plus 100 of tests. Maintenance: the highest of the
steps: 7 changelog entries in 9 months (17.0.0 added, 17.2.0 plugin updates,
17.3.0 non-user scopes, 17.9.0 split, 17.10.0 marketplace skip, 17.16.0 EOF/64 KiB,
17.17.0 deleted projects: CHANGELOG lines 425, 386, 368, 238, 223, 98, 83), each
a reaction to a change in Claude Code's CLI output. Risk: low for data (plugins
are installed code) but a plugin update changes behaviour of the
agents the team runs.

**Recommendation: leave to the owner** (`/plugin` inside Claude Code, or `claude
plugin update <name>`). It is the fastest-moving interface on the list and
archmaid would be chasing it for two plugins.

### 11. Lensfun's database update

**What topgrade does.** `T/src/steps/generic.rs:2132-2153`
`run_lensfun_update_data`. Detection: `lensfun-update-data` on PATH. Command:
`lensfun-update-data`, with exit code 1 ("no newer database found") treated as
success; with `[lensfun] use_sudo = true` it runs it through sudo (default
false, `T/src/config.rs:2108`). No tty.

What the tool does (read from `/usr/bin/lensfun-update-data`, a Python script,
lines 10-11, 30-56, 100-156): without root it prints "root privileges needed
for updating the system database" and updates the user DB in
`~/.local/share/lensfun/updates`; it reads `versions.json` from two mirrors,
and if newer, downloads `version_N.tar.bz2` and extracts it into
`updates/version_N` (it `rmtree`s that one directory first). Exit codes: 0
updated, 1 no newer database, 3 no mirror reachable (docstring lines 38-41).
Network over plain http.

**On this machine.** `/usr/bin/lensfun-update-data` present (`lensfun-1:0.3.4-6.1`),
dependent: `gegl` (from the pacman `desc` files; nothing else lists lensfun).
`~/.local/share/lensfun/updates/version_1` exists, last changed 2026-12-08.
Log: "No newer database was found".

**Can archmaid do it.** Yes: `Argv: {"lensfun-update-data"}`, exit 0 and 1 are
success, other codes fail. As the user, never prompts, shimmable (the shim
needs to be able to exit 1; the e2e shim does not yet have an exit-code knob:
about 5 lines in `shim.sh`). The repo has no such knob on `Step` either (same
Argv-exit-code option as step 3).

**Cost.** About 20 lines plus tests. Maintenance: very low (a 10-year-old
script). Risk: very low (writes one dir under `~/.local/share/lensfun`; plain
http means the tarball is not authenticated; this is as topgrade does it and
as the Arch package's own tool does it, but note it).

**Recommendation: drop.** Used by `gegl` only, updates a few times a year,
and the owner's GIMP/GEGL is not a lens-correction workflow (guess). If the
owner wants it, a monthly manual run is enough.

## Summary

| # | Step | Recommendation |
|---|------|----------------|
| 1 | Flatpak User Packages | drop (no apps installed; 30-line add-on if that changes) |
| 2 | Flatpak System Packages | drop (same) |
| 3 | Oh My Zsh | archmaid does it, low priority (one `zsh upgrade.sh`, exit 80 ok; OMZ's own reminder also exists) |
| 4 | DMS Plugins | archmaid does it (`dms plugins update --all`, fits the DMS widget) |
| 5 | Neovim | leave to the owner (arbitrary plugin code headless, rewrites the tracked `lazy-lock.json`) |
| 6 | GitHub CLI Extensions | drop (none installed) |
| 7 | GitHub CLI Skills | drop (all six skills skipped for no metadata) |
| 8 | Git repositories | archmaid does it, optional (`git pull --ff-only` on a configured list; only `~/dotfiles` here) |
| 9 | Claude Code | drop (native install updates itself) |
| 10 | Claude Code Plugins | leave to the owner (fastest-changing interface, two plugins) |
| 11 | Lensfun's database update | drop (gegl only, updates rarely) |

## Conclusion

**Yes, archmaid can fully replace topgrade for this owner, and the honest
answer is that it mostly does not need to.** Of the 11 steps, 6 were no-ops in
the last run or update themselves (flatpak x2: nothing installed, gh
extensions: none, gh skills: all skipped, Claude Code: self-updating, lensfun:
nothing newer and one dependent package); 2 are risky enough to stay with the
owner (Neovim, Claude plugins); 3 are cheap and worth doing (DMS plugins,
Oh My Zsh, Git repos).

Rough cost of the 3: three small steps, each an `Argv` plus a detection
(`LookPath` or path exists) and a skip when absent, about 130 lines of Go
and about 200 lines of tests (shim cases for `dms`, `zsh`, plus real `git` on
temp repos), one small addition to `internal/steps` (a set of accepted exit
codes, for OMZ's 80), and adding `dms`, `gh`, `claude`, `nvim`, `flatpak`,
`lensfun-update-data` to the `testenv` trap list so a test cannot reach them.
That is roughly one dev-day, in line with the other small steps. The
maintenance burden of those three is low: `git pull --ff-only` and
`dms plugins update --all` are one-liners and `upgrade.sh` is upstream's own
entry point. All three are user-level (no sudo, no polkit), so they could
run before or after the privileged part without keeping credentials alive.

Doing all 11 as topgrade does would be about 450 lines plus tests, and most
of the maintenance would be the Claude plugin JSON handling; I would not.

Two things the owner should decide, not archmaid:
- the Neovim lockfile: `lazy-lock.json` lives in the dotfiles repo that
  `dotfiles-autopush.sh` also writes, so an unattended sync dirties it;
- whether the dotfiles `git pull` matters (only with a second machine pushing).

Update 2026-12-17 (#322): the owner then decided that archmaid replaces
topgrade entirely, so the question is no longer only these 11 steps.
`docs/design/topgrade-catalog.md` lists all 188 topgrade v18.0.0 steps (22
cannot run on Arch, 166 can, 11 would run on this machine), proposes a
data-driven registry with stat-only discovery and a per-updater switch in
Settings, and sorts the Arch-capable steps into tiers: 18 for v1.1.0/v1.2.0,
the rest later or excluded. Its recommendations supersede the "drop" calls
above where the catalog's registry makes a step a one-line entry (flatpak,
gh extensions); the "leave to the owner" calls (Neovim, Claude plugins) stand.

## What archmaid loses with topgrade

Read from `T/src/main.rs` and `T/src/step.rs`; none of it is used by the owner's
config (empty `topgrade.toml`) except what is noted.

- **The summary.** topgrade prints a per-step OK/FAILED/SKIPPED list at the end
  (`main.rs:300`, the log's "Summary"). archmaid has its own Run page
  checklist and `last-run.json`, per step, so nothing is lost for the steps it
  keeps. It does lose the per-step *skipped because tool missing* line unless
  the new steps report their skips: a step that finds `dms` missing should
  appear as "skipped", not vanish (small decision in each step).
- **Retry and skip logic.** In `-y`/non-interactive runs topgrade stops at a
  failed step and asks retry/shell/quit unless `--no-ask-retry` (archmaid
  passes it, `topgradeflag.go`, `queues.go:203`), so archmaid already
  disabled that. Skipping a missing tool is the `SkipStep` rule above. Both
  vanish with no loss.
- **`--cleanup`.** Not used by archmaid's Run topgrade (`queues.go:203` has no
  `-c`); Full Cleanup does its cleanup itself.
- **`--disable hyprpm`** (`queues.go:53`): moot without topgrade; hyprpm is
  then simply not run, which is what the flag asked for.
- **pre/post commands, `[commands]`, `--only`/`--disable`, tmux, remote
  (ssh) mode, sudo-loop, many other steps** (cargo, npm, pip, rustup, ...):
  topgrade runs only what it detects and the log shows none of the others ran
  on this machine, so nothing is lost today. `topgrade` would pick up any
  tool the owner installs later (for example `cargo-install-update`, `npm -g`,
  `pipx`) and archmaid would not; that is the one real loss: the owner
  must then notice the new tool has no step. (The log shows every step topgrade
  ran; I checked only the 11 plus the two excluded ones.)
- **Self update.** Skipped by the brief.
- **`-y` assume-yes** is replaced by each tool's own non-interactive flag
  (`flatpak -y`, `gh skill update --all`): checked for the steps archmaid
  would run.
- **The topgrade config editor** (menu entry "Edit topgrade config", the
  `aurhelper` code that reads `arch_package_manager`) goes with it; that is
  the lead's removal list, not this study's.

Does it matter? The summary and retry logic are not worth keeping. The silent
pick-up of newly installed tools is the only real trade: topgrade is a
general "update everything" tool and archmaid would be an explicit list; for a
single-owner machine where the list is short and known, the explicit list is
preferable (no surprise steps, and each one testable with a shim).
