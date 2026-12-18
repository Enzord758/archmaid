# topgrade's full step catalog and how archmaid would discover and run them (task #322)

Base: `5461ea6` (v1.0.3) plus the #321 study. Document only, no product code.
Written 2026-12-17.

## Question

The owner decided that archmaid replaces topgrade entirely. #321
(`docs/design/topgrade-replacement.md`) studied only the 11 steps that run on
this machine. archmaid must instead do what topgrade does: find which programs
are installed and update them, on any Arch machine. This document lists every
step topgrade has, says which can run on Arch, and proposes how archmaid would
discover and run them.

Already decided by the owner, not re-studied: the system update is `yay -Syu`
(or `paru -Syu`, or `pacman -Syu` with no AUR helper); topgrade's Self update
goes away with topgrade; Neovim, Claude Code and Claude Code Plugins are out
of scope.

Nothing was executed: no topgrade and none of the updaters or their tools,
not even `--version` or `--help`. "Here" facts come from `command -v`, `ls`
and `test -e` only.

## Method and sources

- Source: topgrade-rs/topgrade at tag `v18.0.0` (2026-12-06), read with
  read-only `gh api` GET calls (the tag exists; `git/trees/v18.0.0`). Files
  read in full or by function: `src/step.rs`, `src/steps/generic.rs`,
  `src/steps/os/{linux,unix,archlinux}.rs`, `src/steps/{node,go,containers,
  emacs,kakoune,toolbx,tmux,vim,zsh,git}.rs`, `src/steps/remote/vagrant.rs`,
  `src/{sudo,utils,config,main}.rs`, `CHANGELOG.md`, `config.example.toml`.
- Citations: `file:line` at the tag. Abbreviations for `src/steps/...`:
  **G** `generic.rs`, **L** `os/linux.rs`, **U** `os/unix.rs`, **A**
  `os/archlinux.rs`, **N** `node.rs`, **Z** `zsh.rs`, **V** `vim.rs`, **C**
  `containers.rs`, **Git** `git.rs`. `step.rs:22` is the enum, `step.rs:837`
  `default_steps()` the default list (every step in it runs unless disabled
  or its detection fails). A line number is the function's first line unless
  a range is given.
- "(guess)" marks something I did not verify in the source: the behaviour of
  the external tool itself (I read topgrade's call, not the tool).
- Detection in topgrade is `require("bin")` (`utils.rs:229`: binary on PATH,
  else `SkipStep` "Cannot find X in PATH") and `Path::require()`
  (`utils.rs:76`: path must exist). A skipped step is shown as skipped, not
  as failed. Many steps add a second gate by RUNNING the tool (`--help`,
  `--version`, `list`); those are called "probe" below, because archmaid
  would not run a tool just to discover it (Part 2).
- Elevation: topgrade asks `ctx.require_sudo()`, which picks the first of
  sudo, doas, gsudo, pkexec, run0, please it finds (`sudo.rs`, `SudoKind`).
  "root: sudo" below means that call.

## Part 1: the catalog

### 1.1 Counts

| | Variants of `Step` |
|---|---|
| Total in `step.rs:22` | **188** |
| Cannot run on Arch (1.2) | 22 (incl. 2 deprecated no-ops) |
| Arch-capable (1.3) | **166** |
| of those: owner-excluded (Claude Code, Claude Code Plugins; Neovim is inside `vim`) | 2 |
| of those: the system update (decided) | 1 (`system`, with `packer.nu` and Pi-hole inside it) |
| Tool binary present on this machine | 18 |
| of those: would run here (detection passes) | 11 |

Several variants run more than one named sub-step: `shell` 16 (zr, antibody,
antidote, antigen, zgenom, zplug, zinit, zi, zim, Oh My Zsh, Oh My Bash,
fisher, bash-it, Oh My Fish, fish-plug, fundle: `step.rs` `Shell` arm), `vim`
4 (vim, Neovim, The Ultimate vimrc, voom), `system` 3, `nix` 2, `go` 2,
`flatpak` 2 (user, system), `vagrant` 2 plus one per box. Counting those,
Arch has about 190 named sub-steps. Everything below is per variant (the id
is the `--only`/`--disable` name).

"Would run here" (11): `system`, `flatpak`, `shell` (Oh My Zsh only),
`dms_plugins`, `vim` (Neovim only), `github_cli_extensions`,
`github_cli_skills`, `git_repos`, `claude_code`, `claude_code_plugins`,
`lensfun`: the 11 of #321 plus the system update. Tool present but the step
skips or is off by default (7): `config_update` (pacdiff; skipped under `-y`),
`mandb` (off by default), `codex` (`/usr/bin/codex`, not under `~/.local/bin`),
`go` (go present, `go-global-update`/`gup` absent), `pip3` (python3 present,
`EXTERNALLY-MANAGED` exists in `/usr/lib/python3.14`), `gnome_shell_extensions`
(`gdbus` present, no GNOME Shell on the bus), `tmux` (tmux present, no tpm).

### 1.2 Steps that cannot run on Arch Linux (22)

| Id | Platform / reason |
|---|---|
| `chocolatey`, `microsoft_store`, `scoop`, `winget`, `wsl`, `wsl_update` | Windows |
| `macports`, `mas`, `microsoft_office`, `sparkle`, `xcodes` | macOS |
| `tailscale` | Windows and macOS only (`step.rs` cfg) |
| `audit` | FreeBSD and DragonFly |
| `pkg` | FreeBSD, DragonFly, OpenBSD, Termux |
| `pkgin` | NetBSD pkgsrc (`U:290`; compiled on unix, but the tool is another OS's) |
| `deb_get` | Debian/Ubuntu (`L:581`) |
| `pacstall` | Debian/Ubuntu pacscripts (`L:678`) |
| `toolbx` | Fedora Toolbx: runs `topgrade --only system` inside each toolbox (`toolbx.rs:64`), so it needs topgrade itself |
| `remotes` | runs topgrade over ssh on other hosts (topgrade-only) |
| `self_update` | topgrade's own update (decided: goes away) |
| `app_man`, `nix_helper` | deprecated, empty arms (`step.rs:14`, `DEPRECATED_STEPS`) |

### 1.3 Arch-capable steps (166)

Columns: **Detect** (what must exist), **Command** (argv and where),
**Root**, **Prompt** (can it ask, how topgrade avoids it; topgrade inherits
the terminal, archmaid does not have one), **Net**, **Risk** (what a failure
halfway or the step itself can do), **Here**.

Common to every row: topgrade runs the step as the user with stdio
inherited, and with `-y` passes only the flag listed (`config.yes(step)`,
`config.rs:1357`). A step that does not name a flag has none to pass.

#### A. Arch and system tools

| Id | Detect | Command (src) | Root | Prompt | Net | Risk | Here |
|---|---|---|---|---|---|---|---|
| `system` | AUR helper autodetect `A:305` (paru, yay, trizen, pikaur, pamac, aura, shelly, garuda-update, else pacman) | decided (`yay -Syu`). topgrade also runs `packer.nu` first (`L:724`: `nu`, `~/.local/share/nushell/packer`) and Pi-hole after (`L:1014`: `/opt/pihole/update.sh` + `pihole -up` through sudo) | sudo | `--noconfirm` with `-y` (`A:37`) | Y | the update itself | yes (yay) |
| `config_update` | `etc-update`, else `pacdiff` (+ `vim` unless `$DIFFPROG`) `L:1096` | `sudo pacdiff` (`L:1113`) | sudo | interactive by design; skipped when `-y` (`L:1098`) | N | merging `.pacnew` wrongly breaks a config | pacdiff, vim: skipped under -y |
| `pacdef` | `pacdef` `L:649` | `pacdef package sync` / `review` (older: `sync` / `review`; picked by `pacdef version`) | via pacdef (guess) | `--noconfirm` with -y | Y | syncs the machine to a group file: can REMOVE packages | no |
| `dkp_pacman` | `dkp-pacman` `L:1061` | `sudo dkp-pacman -Syu` (`-Scc` with cleanup) | sudo | `--noconfirm` (guess) | Y | devkitPro toolchains | no |
| `pkgfile` | `pkgfile` and `[pkgfile] enable` (default false, `config.rs:2249`) `L:694` | `sudo pkgfile --update` | sudo | none | Y | low | no |
| `mandb` | `mandb` and `[mandb] enable` (default false, `config.rs:1895`) `L:707` | `sudo mandb`, then `mandb --user-db` | sudo | none | N | low | mandb present, off |
| `restarts` | `needrestart`; skipped if a pacman/apt hook already runs it and `system` runs `L:869` | `sudo needrestart` | sudo | needrestart's own restart UI ("last because it prompts for restart", `step.rs`) | N | restarts services | no |
| `firmware` | `fwupdmgr`, not WSL `L:893` | `fwupdmgr refresh` (exit 2 ok); if `[firmware] upgrade` (default false, `config.rs:2017`) `fwupdmgr update [-y]` (exit 2 ok), else `fwupdmgr get-updates` plus a hint | none (fwupd asks polkit) | `-y` only with assume-yes | Y | a firmware flash can brick, needs AC and a reboot; default is check-only | no |

#### B. Cross-distro app and package managers

| Id | Detect | Command (src) | Root | Prompt | Net | Risk | Here |
|---|---|---|---|---|---|---|---|
| `flatpak` | `flatpak` `L:938` | `flatpak update --user -y`, `flatpak update --system -y`; with `--cleanup` also `uninstall --unused` | no (polkit); sudo only if `[flatpak] use_sudo` or `$SSH_CLIENT` (`L:960`) | `-y` | Y | low (ostree transaction) | present, nothing installed |
| `snap` | `snap` + `/var/snapd.socket` or `/run/snapd.socket` `L:992` | `sudo snap refresh` | sudo | none | Y | low | no |
| `soar` | `soar` `L:1004` | `soar sync`, `soar update`, `soar self update` | no | none (guess) | Y | `self update` may fight the AUR package (guess) | no |
| `lure` | `lure` `L:1121` | `lure [-i=false] up` | no (builds; asks pacman itself, guess) | `-i=false` with -y | Y | builds and installs packages | no |
| `pkgit` | `pkgit` `L:1276` | `pkgit -u` | no | none (guess) | Y | unknown tool (guess: small) | no |
| `am` | `am` or `appman` `L:624` | `am -u` (`-U` with -y), then `am [--assume-yes] reinstall` | no | `-U`, `--assume-yes` | Y | reinstalls AppImages | no |
| `app_manager` | `app-manager` `L:1260` | `app-manager --update-all` | no | none (guess) | Y | low | no |
| `gearlever` | `gearlever` or flatpak `it.mijorus.gearlever`; asks `--list-updates` first `L:1216` | `gearlever --update --all [-y]` (via `flatpak run` if flatpak) | no | `-y` | Y | AppImages replaced | no |
| `cpak` | `cpak` `L:1201` | `cpak self-update`, `cpak update [--non-interactive]` (`cpak gc --apply` with cleanup) | no | `--non-interactive` | Y | low | no |
| `brew_formula`, `brew_cask` | `brew` on PATH or `/home/linuxbrew` (`U:81`, `U:109`); cask needs brew >= 4.5.0 (probe `brew --version`, `U:425`) | `brew update`, `brew upgrade --formula`, `brew cleanup`/`autoremove` with cleanup; cask via `buo/cask-upgrade` or `brew upgrade --cask` (`U:379`, `U:414`) | none, or `sudo -Hu <owner>` if linuxbrew is another user's (`U:139`) | brew's own, `--yes` flag added (guess) | Y | runs last on purpose: `brew` ends with `sudo -k` and kills the sudo ticket (`step.rs` comment) | no |
| `nix` | `nix` (+ `nix-channel`, `nix-env` optional) `U:665`, `U:741` | `nix-channel --update`, `nix profile upgrade ...` or `nix-env --upgrade`; `nix upgrade-nix` (non-NixOS Linux) | sudo only when the profile is owned by another user | none (guess) | Y | rare on Arch | no |
| `guix` | `guix` `U:511` | `guix pull`, `guix package -u` | no | none (guess) | Y | rare on Arch | no |
| `home_manager` | `home-manager` or `nh` + a config `U:976` | `home-manager switch` (or `nh home switch`) | no | none | Y | applies the config; rare on Arch | no |
| `zerobrew` | `zb` `U:496` | `zb update`, `zb upgrade` (`zb gc` with cleanup) | no | none (guess) | Y | low | no |
| `bin` | `bin` `G:1934` | `bin update [--yes]` | no | `--yes` | Y | low | no |
| `stew` | `stew` `G:2034` | `stew upgrade --all` | no | none (guess) | Y | low | no |
| `install_release` | `install-release` `U:1186` | `install-release upgrade [-y]` | no | `-y` | Y | low | no |

#### C. Containers and virtual machines

| Id | Detect | Command (src) | Root | Prompt | Net | Risk | Here |
|---|---|---|---|---|---|---|---|
| `containers` | `docker` (default; `[containers] runtime`) `C:168` | probe `docker --help`; `docker image ls`; for each image `docker pull <repo:tag> [--platform ..]`; `system prune`/`image prune` only with cleanup | no (sudo if `[containers] use_sudo`) | none | Y (large) | re-pulling can replace a pinned local tag with a newer image; multi-GB | no |
| `distrobox` | `distrobox` `L:1036` | `distrobox upgrade --all` (or listed containers, `--root`) | no | none (guess) | Y | updates every box | no |
| `waydroid` | `waydroid`, `waydroid status` probe `L:1132` | `sudo waydroid upgrade` after a confirm; it STOPS the running container | sudo | asks the user itself (`L:1169`) | Y | stops a running Android container | no |
| `vagrant` | `vagrant` + config'd dirs `vagrant.rs:165`, `:226` | `vagrant box outdated --global`, `vagrant box update --box <b> --provider <p>`; `vagrant box prune` with cleanup; per-box `vagrant ssh -c <topgrade>` if configured | no | none | Y | boxes re-downloaded | no |
| `colima` | `colima` `G:2891` | `colima update` | no | none (guess) | Y | restarts the VM (guess) | no |

#### D. Services, security and admin

| Id | Detect | Command (src) | Root | Prompt | Net | Risk | Here |
|---|---|---|---|---|---|---|---|
| `certbot` | `certbot` `G:2049` | `sudo certbot renew` | sudo | none | Y | renews live TLS certs (server) | no |
| `clam_av_db` | `freshclam`; skipped if the systemd autoupdate unit is active `G:2061` | `freshclam`; if that fails, `sudo freshclam` | tries user, then sudo | none | Y | low | no |
| `crowdsec_hub` | `cscli` `G:1952` | `sudo cscli hub update`, `sudo cscli hub upgrade` | sudo | none | Y | changes firewall-parsing rules (server) | no |
| `adless` | `adless` `U:1145` | `sudo adless update` | sudo | none (guess) | Y | rewrites the blocklist | no |
| `auto_cpufreq` | `auto-cpufreq` resolved to `/usr/local/bin/auto-cpufreq` only (package-managed copies are skipped) `L:1182` | `sudo auto-cpufreq --update` | sudo | none | Y | self-replaces the binary | no |
| `lucid_link` | `lucid` `G:3300` | `sudo lucid update` | sudo | none | Y | proprietary client | no |
| `lensfun` | `lensfun-update-data` `G:2135` | `lensfun-update-data` (exit 1 = no newer: ok); sudo if `[lensfun] use_sudo` (default false) | no | none | Y (http) | writes `~/.local/share/lensfun/updates` | present |

#### E. Gaming

| Id | Detect | Command (src) | Root | Prompt | Net | Risk | Here |
|---|---|---|---|---|---|---|---|
| `protonup` | `protonup` `L:1024` | `protonup [--yes]` | no | `--yes` | Y | installs a new GE-Proton (large) | no (Steam present) |
| `protonplus` | `protonplus` or flatpak `com.vysp3r.ProtonPlus`; probes `invalidarg67` to find old versions `L:1282` | `protonplus update all` | no | none | Y | large downloads | no |

#### F. Desktop shell and DE add-ons

| Id | Detect | Command (src) | Root | Prompt | Net | Risk | Here |
|---|---|---|---|---|---|---|---|
| `dms_plugins` | `dms`; probe `dms plugins update --help` must contain `--all` `L:1077` (archmaid: `dms plugins update [plugin-id]`, #334) | `dms plugins update --all` (archmaid: `dms plugins update <id>` per git plugin, a skipped row per local one, #334) | no | none | Y | on a failed pull DMS deletes and re-clones the plugin repo (#321) | yes |
| `gnome_shell_extensions` | `gdbus` + `org.gnome.Shell.Extensions` among the session bus's activatable names `U:336` | `gdbus call --session --dest org.gnome.Shell.Extensions ... CheckForUpdates` (`U:364`), after a `ListActivatableNames` probe (`U:343`) | no | none | Y | low | gdbus, no GNOME Shell |
| `cinnamon_spices` | `cinnamon-spice-updater` `L:1268` | `cinnamon-spice-updater --update-all` | no | none (guess) | Y | low | no |
| `sera` | `sera` (KDE Plasma add-ons, `CHANGELOG`) `U:1155` | `sera upgrade` | no | none (guess) | Y | low | no |
| `hyprpm` | `hyprpm` `U:1129` | `hyprpm update` (runs last; drops the sudo ticket) | self-elevates by name | may ask sudo | Y | kills the ticket; archmaid passes `--disable hyprpm` today (`queues.go:53`) | no |
| `spicetify` | `spicetify` or `spicetify-cli` `G:1944` | `spicetify upgrade` | no | none | Y | patches the Spotify client | no |
| `yazi` | `ya` `G:2700` | `ya pkg upgrade` | no | none (guess) | Y | low | no |
| `atom` | `apm`; probe `apm --help` must say "atom" `G:290` | `apm upgrade --confirm=false` | no | `--confirm=false` | Y | Atom is unmaintained | no |

#### G. Language toolchains and version managers

| Id | Detect | Command (src) | Root | Prompt | Net | Risk | Here |
|---|---|---|---|---|---|---|---|
| `rustup` | `rustup` `G:353` | `rustup update [channels]` | no | none | Y | low (toolchain swap) | no |
| `cargo` | `cargo` (or `~/.cargo/bin/cargo`) + non-empty `~/.cargo/.crates.toml` + `cargo-install-update` else warns `G:54` | `cargo install-update --all [--git] [--locked]` (`cargo-cache -a` with cleanup) | no | none | Y (compiles) | long builds, may break installed tools | `~/.cargo` there, no `.crates.toml` |
| `rye` | `rye` `G:364` | `rye self update` | no | none (guess) | Y | low | no |
| `elan` | `elan`; probe `elan --version`, `elan self update` stderr "self-update is disabled" is a skip `G:371` | `elan self update`; `elan update` only for elan < 4.0.0 | no | none | Y | low | no |
| `juliaup` | `juliaup`; self update only if under `$HOME` `G:424` | `juliaup self update`, `juliaup update` (`gc` with cleanup) | no | none | Y | low | no |
| `julia` | `julia` `G:1997` | `julia [--startup-file=no] -e "using Pkg; Pkg.update()"` | no | none | Y | updates the global env | no |
| `choosenim` | `choosenim` `G:442` | `choosenim update self`, `choosenim update stable` | no | none | Y | low | no |
| `flutter` | `flutter` `G:108` | `flutter upgrade [--force]` | no | none | Y | moves the SDK channel | no |
| `dotnet` | `dotnet`; probe `dotnet tool list --global` `G:1695` | `dotnet tool update <pkg> --global` per tool | no | none | Y | low | no |
| `ghcup` | `ghcup` `G:1525` | `ghcup upgrade` | no | none (guess) | Y | low | no |
| `stack` | `stack`; skipped if `ghcup` exists `G:1511` | `stack upgrade` | no | none | Y | low | no |
| `opam` | `opam` `G:515` | `opam update`, `opam upgrade [--yes]` (`opam clean` with cleanup) | no | `--yes` | Y | upgrades all switches' packages | no |
| `zigup` | `zigup` `G:2437` | `zigup fetch <ver>`, `keep`, `clean` | no | none | Y | low | no |
| `zvm` | `zvm` `G:2405` | `zvm upgrade` | no | none (guess) | Y | low | no |
| `aqua` | `aqua`; probe `aqua --help` must say "aqua" (not JetBrains Aqua) `G:336` | `aqua update-aqua`; `aqua update --config $AQUA_GLOBAL_CONFIG` if set | no | none | Y | low | no |
| `asdf` | `asdf`; probe `asdf version` `U:936` | `asdf update` (exit 42 ok), `asdf plugin update --all` | no | none (guess) | Y | low | no |
| `mise` | `mise`; probes `mise doctor --json`, `mise --help` for self-update `G:3211` | `mise plugins update`; `mise self-update [--yes]` if supported; `mise upgrade [--yes]` (`mise prune` with cleanup); then `mise env --json` to refresh PATH | no | `--yes` | Y | upgrades every tool in every config (project-wide) | no |
| `pyenv` | `pyenv`, `$PYENV_ROOT` is a git checkout with `plugins/pyenv-update` `U:1025` | `pyenv update` | no | none (guess) | Y | low | no |
| `sdkman` | `~/.sdkman/bin/sdkman-init.sh` + `bash` `U:1058` | `bash` sourcing `sdkman-init.sh`, then `sdk selfupdate` (only if `sdkman_selfupdate_feature=true`), `sdk update`, `sdk upgrade` (`sdk flush` with cleanup) `U:1058-1090` | no | `sdk upgrade` may ask (guess; topgrade passes nothing) | Y | upgrades all candidates | no |
| `volta_packages` | `volta` `N:451` | `volta list --format=plain`, then `volta install <pkg>` each | no | none | Y | low | no |
| `deno` | `deno` under `~/.deno` only `N:437` | `deno upgrade [channel]` (version-gated: `deno -V`) | no | none | Y | low | no |
| `bun` | `bun` installed by the official script (`$BUN_INSTALL`, `~/.bun`) `G:2413` | `bun upgrade` | no | none | Y | low | no |
| `bun_packages` | `bun` + `~/.bun/install/global/package.json` `U:1096` | `bun -g update` | no | none | Y | low | no |
| `vcpkg` | `vcpkg`; root install if not under `/home` `G:534` | `vcpkg upgrade --no-dry-run` (sudo for a root install) | sudo if root-owned | none | Y | low | no |
| `conda` | `conda`; skipped if `auto_activate` is false (probe `conda config --show auto_activate`) `G:1263` | `conda update --all -n <env> [--yes]` per configured env; `conda clean --all` with cleanup | no | `--yes` | Y | `--all` can break the base env | no |
| `mamba` | `mamba` `G:1338` | `mamba update --all -n base [--yes]` | no | `--yes` | Y | as conda | no |
| `pixi` | `pixi`; probes `pixi --help`, `pixi self-update --help` `G:1311` | `pixi self-update` (if present), `pixi global update` | no | none | Y | low | no |
| `uv` | `uv`; probes `uv --version`, `uv self --help` `G:2278` | `uv self update` (only if self-update is built in; many errors handled `G:2350-2380`), `uv tool upgrade --all`, `uv python upgrade` (config), `uv cache prune` (cleanup) | no | none | Y | low | no |
| `poetry` | `poetry` installed by the official script (checks `poetry_env` in `sys.prefix` with a python probe) `G:2166` | `poetry self update` | no | none | Y | low | no |
| `haxelib` | `haxelib`; asks `haxelib config` for the dir `G:167` | `haxelib update` (sudo if the dir is not writable) | sudo if not writable | none | Y | low | no |
| `raco` | `raco` `G:1926` | `raco pkg update --all` | no | none (guess) | Y | low | no |
| `miktex` | `miktex` `G:1358` | `miktex packages update` | no | none | Y | low | no |
| `tlmgr` | `tlmgr` + `kpsewhich`; skipped when TeX Live is managed by the distro `G:1540` | `tlmgr update --self --all` (sudo if root-owned) | sudo if root-owned | none | Y | low | no |
| `typst` | `typst`; probe `typst info -f json` for self-update support `G:2724` | `typst update` | no | none | Y | low | no |
| `krew` | `kubectl-krew` `G:451` | `kubectl-krew upgrade` | no | none | Y | low | no |
| `helm` | `helm` `G:2012` | `helm repo update` | no | none | Y | refreshes the index only | no |
| `gcloud` | `gcloud` not under `/snap` `G:459` | `gcloud components update --quiet` (stderr "component manager is disabled" = skip, the distro-package case) | no | `--quiet` | Y | low | no |
| `platformio_core` | `pio` or `~/.platformio/penv/bin/pio` `G:2111` | `pio upgrade` | no | none | Y | low | no |
| `pre_commit_gc` | `pre-commit`, only with `--cleanup` `G:2154` | `pre-commit gc` | no | none | N | removes unused hook caches | no |
| `jetpack` | `jetpack` `G:499` | `jetpack global update` | no | none (guess) | Y | low | no |
| `rtcl` | `rupdate` `G:507` | `rupdate` | no | none (guess) | Y | low | no |
| `fossil` | `fossil` `G:212` | `fossil all sync` | no | none | Y | low | no |

#### H. Language package managers (global installs)

| Id | Detect | Command (src) | Root | Prompt | Net | Risk | Here |
|---|---|---|---|---|---|---|---|
| `go` | `go-global-update` and `gup`, on PATH or in `$(go env GOPATH)/bin` `go.rs:12`, `:21` | `go-global-update`; `gup update [--exclude ..]` | no | none | Y | recompiles Go tools | go present, both tools absent |
| `gem` | `gem` + `~/.gem` `G:119` | `gem update [--user-install]` (no flag under rbenv) | no | none | Y | updates every gem; may break a Ruby project's env | no |
| `ruby_gems` | `gem` + `~/.gem`; only for asdf/mise/rbenv/rvm Rubies, else sudo if the distro has no `operating_system.rb` `G:135` | `gem update --system` (sudo when needed) | sudo sometimes | none | Y | low | no |
| `composer` | `composer`; `composer global config home` must be under `$HOME` `G:1640` | `composer self-update` (sudo if needed), `composer global update`, `valet install` | sudo sometimes | none | Y | low | no |
| `node` | `npm`; global root must exist (`npm root -g`), if root-owned and not `[npm] use_sudo` the step SKIPS with a hint `N:360`, `:102-118`, `:319` | `npm update --location=global` (npm >= 8.11, else `-g`) (`N:90`) | sudo only with `[npm] use_sudo` | none | Y | on Arch the default prefix is `/usr`, so it normally skips | npm absent |
| `pnpm` | `pnpm`; same root rule `N:376` | `pnpm update --location=global`-style (`N:90`, variant `Pnpm`) | as npm | none | Y | low | no |
| `yarn` | `yarn` classic only (`yarn global dir`); Yarn 2+ skipped `N:416` | `yarn global upgrade` (`N:150`) | as npm | none | Y | low | no |
| `vite_plus` | `vp` `N:392` | `vp upgrade` (self), `vp update --global` (`N:291`) | as npm | none (guess) | Y | low | no |
| `pip3` | `python3 -m pip`; skipped when `EXTERNALLY-MANAGED` is set unless `global.break-system-packages=true`, and inside a venv `G:1365` | `python3 -m pip install --upgrade --user pip` (updates pip ONLY, not the packages) | no | none | Y | on Arch always skipped | python3 present, skips |
| `pipx` | `pipx`; probe `pipx --version` for `--quiet` (>= 1.4.0) `G:1232` | `pipx upgrade-all --include-injected [--quiet]` | no | none | Y | updates all venv'd apps | no |
| `pipxu` | `pipxu` `G:1256` | `pipxu upgrade --all` | no | none (guess) | Y | low | no |
| `pip_review`, `pip_review_local` | `pip-review`, only if `[python] enable_pip_review[_local]` (default off, `G:1459`, `:1475`) | `pip-review --auto` (`--local --auto`), exit 1 ok | no | none | Y | upgrades packages in the active env | no |
| `pipupgrade` | `pipupgrade`, only if enabled (default off) `G:1494` | `pipupgrade <[python] pipupgrade_arguments>` | no | `-y` is in the default args | Y | as pip-review | no |

#### I. Editors and IDEs

| Id | Detect | Command (src) | Root | Prompt | Net | Risk | Here |
|---|---|---|---|---|---|---|---|
| `vim` | four sub-steps `V:120`, `:141`, `:92`, `:156`. vim: `vim` + `~/.vimrc` or `~/.vim/vimrc`, not nvim. Neovim: `nvim` + `~/.config/nvim/init.lua/.vim`. Ultimate vimrc: `~/.vim_runtime` + git + python3. voom: `voom` | `vim -u <rc> -U NONE -V1 -nNesS <upgrade.vim>`; `nvim -u <rc> --headless -V1 -nS <upgrade.vim>`; for Ultimate vimrc `git reset --hard`, `git clean -d --force`, `git pull --rebase`, `python3 update_plugins.py`; `voom update` | no | headless; a plugin that asks hangs | Y | runs arbitrary plugin code; Ultimate vimrc `reset --hard` discards local edits; `lazy-lock.json` rewritten (#321) | nvim yes (out of scope), vim has no rc |
| `emacs` | `emacs` + init file; Doom (`~/.emacs.d/bin/doom` or `~/.config/emacs/bin/doom`) `emacs.rs:58-99` | `doom [--force] upgrade [--aot]`, else `emacs --batch --debug-init -l <init.el> --eval <upgrade>` | no | `--force` for doom with -y | Y | arbitrary elisp; slow | no |
| `kakoune` | `kak` `kakoune.rs:10` | `kak -ui dummy -e <upgrade.kak>` (output discarded) | no | none | Y | output hidden, failures invisible | no |
| `helix` | `hx` or `helix`, disambiguated from "hexdump hx" and HelixDB by `--help` probes `G:1897` | `hx --grammar fetch`, `hx --grammar build` | no | none | Y | compiles C grammars | no |
| `helix_db` | `helix` (HelixDB, not the editor) `G:1918` | `helix update` | no | none | Y | low | no |
| `micro` | `micro` `G:220` | `micro -plugin update` and a parse of its stdout (fails if neither "Nothing to install / update" nor "One or more plugins installed") | no | none | Y | topgrade parses the output | no |
| `bob` | `bob` (Neovim version manager) `G:2041` | `bob update --all` | no | none | Y | Neovim: out of scope | no |
| `vscode`, `vscode_insiders`, `vscodium`, `vscodium_insiders`, `cursor`, `windsurf`, `antigravity`, `antigravity_ide` | binary `code`, `code-insiders`, `codium`, `codium-insiders`, `cursor`, `windsurf`, `antigravity`, `antigravity-ide`; not WSL; probe `<bin> --version` must be >= 1.86; Antigravity 2.0 hub is skipped (`app.asar` check) `G:790-957` | `<bin> [--profile <p>] --update-extensions`; optional removal of `.obsolete` extension dirs when `[vscode] cleanup_obsolete_extensions` and the editor is not running (`G:724`) | no | none | Y | low (extensions only) | no |
| `jetbrains_toolbox` | `~/.local/share/JetBrains/Toolbox` + a Toolbox binary or desktop file `G:2476` | its own `jetbrains-toolbox-updater` code path (drives the Toolbox app; removes the download cache with cleanup) | no | none | Y | drives a GUI app | no |
| `android_studio`, `jetbrains_aqua`, `jetbrains_clion`, `jetbrains_datagrip`, `jetbrains_dataspell`, `jetbrains_gateway`, `jetbrains_goland`, `jetbrains_idea`, `jetbrains_mps`, `jetbrains_phpstorm`, `jetbrains_pycharm`, `jetbrains_rider`, `jetbrains_rubymine`, `jetbrains_rustrover`, `jetbrains_webstorm` | the IDE launcher (`clion`, `goland`, `idea`/`idea-ultimate`, `pycharm`, `webstorm`, `studio`/`android-studio`, ...) `G:2534-2700`; skipped if the IDE is running | `<ide> update` (plugins), output checked | no | none (guess) | Y | needs the IDE closed | no |
| `zed` | `zed` under `~/.local/bin` only (standalone install), `zed --version` probe `L:1308` | downloads `https://zed.dev/install.sh` and pipes it to `sh` with `ZED_CHANNEL` set (`L:1360-1376`) | no | none | Y | runs a downloaded script | no (pacman zed skips) |

#### J. Shells, dotfiles and CLI add-ons

| Id | Detect | Command (src) | Root | Prompt | Net | Risk | Here |
|---|---|---|---|---|---|---|---|
| `shell` | `zsh`/`bash`/`fish` plus a framework dir per sub-step (below) | 16 sub-steps | no | see rows | Y | see rows | zsh + `~/.oh-my-zsh` |
| (`shell`) Oh My Zsh | `zsh` + `$ZSH` or `~/.oh-my-zsh` `Z:174` | `zsh $ZSH/tools/upgrade.sh` (exit 80 = up to date: ok) (`Z:238`) | no | none | Y | rebases the checkout in `~/.oh-my-zsh` | yes |
| (`shell`) zr, antibody, antidote, antigen, zgenom, zplug, zinit, zi, zim | `zsh` + `zr`, `antibody`, `~/.antidote`, `~/antigen.zsh`, `~/.zgenom`, `~/.zplug`, `$ZINIT_HOME`, `~/.zi`, `$ZIM_HOME` `Z:30-171` | `zsh -i -c '<cmd>'`: `zr +update`; `antibody update` (plain); `antidote update`; `antigen selfupdate ; antigen update`; `zgenom selfupdate && zgenom update`; `zplug update`; `zinit self-update && zinit update --all`; `zi self-update && zi update --all`; `zimfw upgrade && zimfw update` | no | interactive zsh with no tty (changelog: "stop the zsh probe suspending topgrade") | Y | sources the user's `.zshrc` | no |
| (`shell`) Oh My Bash, bash-it | `~/.oh-my-bash`, `~/.bash_it` `U:245`, `U:255` | `bash <update script>`; bash-it's `update` | no | none (guess) | Y | low | no |
| (`shell`) fisher, Oh My Fish, fish-plug, fundle | `fish` + `fisher`, `~/.local/share/omf`, `plug.fish`, `fundle` `U:202-332` | `fish -c 'fisher update'`, `omf update`, `plug update`, `fundle self-update && fundle update` | no | none | Y | low | no |
| `tmux` | tpm: `$TMUX_PLUGIN_MANAGER_PATH/tpm`, `~/.config/tmux/plugins/tpm`, `~/.tmux/plugins/tpm` `tmux.rs:18` | `<tpm>/bin/update_plugins all` | no | none | Y | low | tmux, no tpm |
| `tpack` | `tpack` `tmux.rs:43` | `tpack update all` | no | none | Y | low | no |
| `atuin` | `atuin-update` `U:1137` | `atuin-update` | no | none | Y | low | no |
| `sheldon` | `sheldon` `G:198` | `sheldon [--non-interactive] lock --update` | no | `--non-interactive` | Y | low | no |
| `pearl` | `pearl` `U:1018` | `pearl update` | no | none (guess) | Y | low | no |
| `getnf` | `getnf` `G:190` | `getnf -U` | no | none | Y | low | no |
| `tldr` | `tldr` `G:1532` | `tldr --update` | no | none | Y | low | no |
| `yadm` | `yadm` `U:928` | `yadm pull` | no | none | Y | pulls into `$HOME`: can conflict with local edits | no |
| `chezmoi` | `chezmoi` + `chezmoi source-path` exists `G:1580` | `chezmoi update [--exclude=encrypted]` | no | none | Y | pulls AND applies to `$HOME` | no |
| `rcm` | `rcup` `U:1115` | `rcup -v` | no | none | N | re-links dotfiles | no |
| `maza` | `maza` `U:1122` | `maza update` | no | none (guess) | Y | low | no |
| `myrepos` | `mr` + `~/.mrconfig` `G:1601` | `mr --directory $HOME checkout`, then `mr --directory $HOME update` | no | none | Y | pulls every repo | no |
| `git_repos` | `git` + at least one repo from the predefined paths and `git_repos` globs `Git:31-104` | per repo, in parallel: `git pull --ff-only --recurse-submodules` (stdin `/dev/null`), then `git log --oneline <old>..<new>` (`Git:410-440`) | no | stdin closed; no `GIT_TERMINAL_PROMPT` set | Y | ff-only never loses commits; a dirty tree makes git refuse | yes (`~/dotfiles`) |
| `falconf` | `falconf` `G:2883` | `falconf sync` | no | none (guess) | Y | applies a config | no |

#### K. AI and developer CLIs

| Id | Detect | Command (src) | Root | Prompt | Net | Risk | Here |
|---|---|---|---|---|---|---|---|
| `claude_code`, `claude_code_plugins` | `claude` `G:2748`, `G:2756` | owner-excluded (see #321) | no | none | Y | out of scope | yes |
| `codex` | `codex` under `~/.local/bin` only `G:2847` | `codex update` | no | none | Y | low | `/usr/bin/codex`: skips |
| `opencode` | `opencode`; `~/.opencode/bin` probe `opencode -v` `G:2946` | `opencode upgrade` (script installs only), `opencode plugin update` | no | none | Y | low | no |
| `cursor_agent` | `cursor-agent` `G:2899` | `cursor-agent update` | no | none | Y | low | no |
| `hermes_agent` | `hermes` `G:3284` | `hermes update` | no | none | Y | low | no |
| `antigravity_cli` | `agy` `G:3292` | `agy update` | no | none | Y | low | no |
| `lerd` | `lerd` under `~/.local/bin` `G:2864` | `lerd update` | no | none | Y | low | no |
| `pi` | `pi`; probe `pi update --help` for `--self`/`--extensions` `G:1196` | `pi update --self` (skipped by env/homebrew), `pi update --extensions`, or plain `pi update` | no | none | Y | low | no |
| `skills` | `~/.agents/.skill-lock.json` (or `$XDG_STATE_HOME/skills/`) + `skills` or `npx` `G:2907` | `skills update --global`, else `npx --yes skills update --global` (also pnpx, bunx, `yarn dlx`) | no | `--yes` for npx | Y | **downloads and runs an npm package unpinned** | no |
| `github_cli_extensions` | `gh`; probe `gh extensions list` exit 0 `G:1961` | `gh extension upgrade --all` | no | none | Y | low | yes (none installed) |
| `github_cli_skills` | `gh`; probe `gh skill --help` exit 0 `G:1979` | `gh skill update --all` | no | `--all` | Y | low | yes (all skipped) |
| `ollama` | `ollama`; server must answer `ollama list`, else it may start `ollama serve` for the step `G:3045` | `ollama list`, `ollama pull <model>` for each model | no | none | Y (huge) | multi-GB downloads; replaces local models | no |
| `powershell` | `pwsh` (PowerShell Core) with `Update-Module` `G:1764` | `pwsh -Command <Update-Module ...>` (`G:1789`) | no for pwsh | `Confirm=$false`, `AcceptLicense` with -y | Y | low | no |

#### L. Mechanism

| Id | What it is | Command (src) | Here |
|---|---|---|---|
| `custom_commands` | the user's `[commands]` table in `topgrade.toml` | `$SHELL -c '<command>'` (`-i` if `[misc] ... interactive`) `G:1619` | none (config empty) |

### 1.4 What the catalog says

- **Almost everything is user-level.** Only a short list needs root:
  `system`, `config_update`, `dkp_pacman`, `pkgfile`, `mandb`, `restarts`,
  `snap`, `waydroid`, `certbot`, `clam_av_db`, `crowdsec_hub`, `adless`,
  `auto_cpufreq`, `lucid_link`, and conditionally `vcpkg`, `tlmgr`,
  `haxelib`, `ruby_gems`, `composer`, `node`/`pnpm`/`yarn`/`vite_plus`
  (root-owned global prefix), `nix`, `brew`. `flatpak --system` and
  `firmware` are not in this list: they do not use sudo, they ask polkit.
- **Detection is mostly a PATH lookup**, often with a path test next to it
  (`~/.gem`, a framework dir). Roughly one step in six adds a probe that runs
  the tool (`--help`,
  `--version`, `list`, `doctor`); those exist because the tools' CLIs
  changed (e.g. `elan update` removed in 4.0, `pipx --quiet` from 1.4,
  `dms plugins update --all`).
- **Many steps are "installed by a package manager, so skip".** topgrade
  learned that a tool installed by pacman updates through pacman: Codex and
  Zed (only under `~/.local/bin`), auto-cpufreq (only `/usr/local/bin`),
  Bun and Poetry (official script only), Deno (`~/.deno`), uv self update,
  mise self update, Tailscale. On Arch this rule removes most of the
  self-update steps; archmaid should copy it, because the system update
  (`yay -Syu`) already updates every packaged tool.
- **Interactive risk is low.** Only `config_update`, `restarts`, `waydroid`
  and the zsh `-i` sub-steps need a terminal or a person; the rest take
  `-y`-style flags or none.

## Part 2: how archmaid would discover and run them

### 2.1 Fit with the architecture

Read for this: `internal/steps/steps.go` (a `Step` is `ID`, `Argv` or `Run`,
`Env`, `NeedsPriv`, `SudoByName`, `Category`), `internal/actions/queues.go:190`
(`topgradeSteps` is the model: audit gate, one `Argv` step), `internal/sysbin`
(absolute paths, only for the privileged tools and topgrade, yay, paru),
`internal/testenv/testenv.go:84` (`Mutators` list: tools trapped by name),
`cmd/archmaid/e2e/shim.sh` (one script, symlinked under each command's name),
`internal/proc` (plain children, no `Setsid` in the TUI, `Detach` + process
group in the GUI) and HANDOVER's landmines (below).

The step queue stays as it is. An updater becomes one or more ordinary
`steps.Step` values, built from a table.

### 2.2 The registry

**Where.** A new leaf package `internal/updaters` (stdlib only, no UI, like
`sysbin`) holding `Spec` and the table `Registry`. A leaf so that `testenv`,
the e2e harness and `internal/actions` can all import it, and so that one
list drives the discovery, the queue, the traps and the shims.

**One entry** (Go values, compiled in; not a file the user can edit, see
below):

| Field | Meaning |
|---|---|
| `ID` | stable, `kebab-case`, never reused (`flatpak-user`, `rustup`, `oh-my-zsh`); keys config, logs, tests |
| `Title`, `Category` | list text and group (Packages, Toolchains, Editors, Shell, Desktop, Containers, Admin, Gaming, AI) |
| `Detect` | all must hold: `Bin(name)` (file on PATH), `AnyBin(names...)`, `Path(p)` (`~` and `$VAR` expanded, exists), `NotPath`, `Env` check; nothing that starts a process |
| `Gate` | optional run-time check, run as the step's first (in-process) part: an argv plus a predicate (`ExitOK`, `StdoutHas("--all")`). Result: run, or skip with a reason. Replaces topgrade's `--help` probes |
| `Cmds` | one or more argv, each with `Env`, `OKExit` (accepted exit codes, e.g. OMZ 80, lensfun 1, fwupdmgr 2), `Timeout` |
| `Root` | `None` (default), `Polkit` (the tool asks polkit itself, e.g. flatpak system, fwupdmgr), `Sudo` (needs the sudo path) |
| `SudoByName` | the tool may start sudo by name (maps to the existing `Step.SudoByName`) |
| `Net` | needs the network (skip on metered or offline later) |
| `Default` | on when detected, or opt-in (high-risk and surprising ones) |
| `Risk` | `low`/`medium`/`high`, shown in the list |
| `Verified` | tool, version and date the argv was last checked, plus the source it came from (topgrade `file:line` here) |

Entries that share a shape come from a template (one `vscodeLike(bin, title)`
gives code, codium, cursor and the rest). A named hook (a Go function in the
same file) handles the few detections no data rule can express: Oh My Zsh's
`$ZSH` lookup, flatpak "any app or runtime installed", npm "global root is
user-writable" (that one is a Gate: `npm root -g` plus a stat).

**What stays out of the table.** No shell strings (`sh -c`), no output
parsing (topgrade's Claude plugin step parses two JSON documents; its
Ollama step parses `ollama list`), no steps that drive another program's GUI
(JetBrains Toolbox), no steps that download and execute a script (Zed). A
tool that cannot be described as "argv plus exit codes" is not a registry
entry.

**How a new tool is added.** One `Spec` literal in
`internal/updaters/registry.go`, one row in the table test (it asserts
unique id, argv[0] equals a name in `Detect`, `Timeout` set, `Root` justified
in a comment, no `sudo`/`su`/`pkexec` in any argv), and one line in the
catalog doc. Nothing else: the testenv trap list, the e2e shim symlinks and
the Settings list are all generated from `Registry`.

**User-defined updaters.** topgrade's `[commands]` becomes a `[[updater]]`
list in archmaid's config (id, title, argv, optional `detect_bin`, timeout):
user level only, argv with no shell, never root, `sudo`/`su`/`pkexec`
refused at load. They appear in the same list, tagged "custom". This is the
escape hatch for tools the registry does not know.

### 2.3 Discovery: when, how cheap, what the user sees

**When.** At startup in the background (one goroutine, results cached for the
process), when the Update page or Settings opens, on a "Rescan" button, and
once more when a run starts (so a tool installed a minute ago is picked up).
Never on a timer.

**Cost.** `Detect` only does `stat`: a PATH lookup is one `stat` per PATH
directory (about 10-15), so 190 entries are about 2,000-3,000 `stat` calls
and a few dozen path tests, a few milliseconds. No process is started.
Probes (`--help`, `--version`) do not run at discovery; they are the `Gate`
and run only when the updater is about to run. This matters for three
reasons: archmaid never starts an arbitrary user-PATH program just to open
a page; a hung tool (`docker --help` with a dead daemon) cannot stall the UI;
and tests never reach a real tool at all during a scan.

**PATH.** Detection and the run use the user's PATH, as topgrade does: the
tools live in `~/.cargo/bin`, `~/.local/bin`, `~/.bun/bin`. That is safe here
only because no password reaches these children. The existing rule holds
(HANDOVER, "SUDO_ASKPASS goes only to steps that use sudo"): user-level
updaters get no askpass and no kept password; the registry has no way to
give one to a `Root: None` entry. `sysbin` stays what it is (privileged
tools by absolute path); the updaters are not added to it.

**What the user sees** (GUI Settings and TUI Settings, one list from the same
data):

| State | Shown as |
|---|---|
| detected, on | switch on, risk tag, "root" tag if any |
| detected, off (user or default) | switch off |
| not detected | dimmed row "Not installed", in a collapsed "Not installed (N)" group, never removed from the list |
| gate said no at run time | after a run: row "Skipped: global npm prefix is owned by root" (the reason string is the Gate's) |
| ran | Done / Failed with the exit code, in the Run page's checklist like any step |

The per-updater on/off is stored in the settings store as ids
(`updaters.disabled`, `updaters.enabled` for opt-in ones); the default is
"on if detected and `Default`". The Run page lists exactly the enabled and
detected ones before it starts, so nothing runs that the list did not show.

### 2.4 Running them

`internal/actions/updaters.go` turns the enabled and detected `Spec`s into
`steps.Step`s, after the system update, grouped by category in registry
order, each with `Category: logstore.<new Update category>`. Needed changes
to the step model, each small and each with its own test:

- `Step.OKExit []int` (accepted exit codes): OMZ 80, lensfun 1, fwupdmgr 2,
  pip-review 1. Does not exist today (#321 said the same).
- `Step.Timeout time.Duration`, enforced by the Driver's context: SIGINT,
  then `KillGrace`, then kill. In the GUI the child leads its own process
  group (`proc.KillGroup`), so a hung `npm` and its node children die
  together. In the TUI children share archmaid's process group and
  `TestNoSetsid` forbids changing that, so only the direct child is signalled
  and a grandchild can survive; `WaitDelay` already bounds how long its pipe
  is read. That residual risk is accepted for user-level tools and noted.
  Default timeout 10 min; toolchains that compile (cargo, helix grammars)
  30 min.
- A failure of an independent updater must not end the run. Today a failing
  step ends the queue (`queues.go:42`, "a failed step must end the run"),
  right for the system update, wrong for 15 unrelated updaters. Needs a
  `ContinueOnFail` flag (exact shape to be decided with the engine's
  owner; I did not read `internal/engine`).
- A run-time "skipped with reason" outcome from a Gate (the `Skipped` state
  exists for declined confirms, `steps.go:226`; a Gate would use it with a
  reason string).

### 2.5 Root steps

archmaid has two ways to be root and both are fixed on purpose: the GUI's
polkit root helper takes a closed list of verbs (`steps.go:261-284`:
paccache, remove-orphans, pkg-install, full-cleanup, ...), each with its own
plan and hash; the TUI's `sudo -A` wrapper and the kept password only
answer for `topgrade`, `paru` and `yay` (`privilege.keptCallers`). Adding a
root updater through either door widens the most security-sensitive code.
Proposal:

| Kind | Entries | How |
|---|---|---|
| Tool asks polkit itself | `flatpak --system`, `firmware` (check only) | run as the user, like `flatpak update --system -y` today inside topgrade; needs a polkit agent in the session (the GUI is in one; over ssh it fails fast, it does not hang) |
| Needs sudo, runs unattended | `pkgfile`, `mandb`, `dkp_pacman`, `snap`, `certbot`, `clam_av_db`, `crowdsec_hub`, `adless`, `lucid_link`, `auto_cpufreq`, `tlmgr`/`vcpkg`/`haxelib`/`ruby_gems`/`composer` (root-owned installs) | **not in v1.1.0.** If wanted later: one generic helper verb is the wrong shape (it would be "run this argv as root"); each entry needs its own verb with fixed argv, or runs through the TUI's sudo wrapper only (never the GUI), and the kept-password allowlist grows by that binary. The owner decides per tool |
| Interactive | `config_update`, `restarts`, `waydroid` | excluded: need a person at a terminal. archmaid's own health and `.pacnew` features are the place for them |
| Firmware apply | `firmware` with `upgrade` | never unattended. archmaid shows "N firmware updates available" (`fwupdmgr get-updates`, exit 0 = updates, 2 = none) and the user applies them |

`system` itself keeps the existing privilege path (`yay`/`paru` with the kept
password; pacman through the root helper where it does today): that is the
owner's decided design, not studied here.

### 2.6 Safety and tests

- **Every binary trapped and shimmable, automatically.** `testenv` imports
  `updaters` and adds `updaters.Binaries()` (every `argv[0]` and every
  `Detect` binary) to what it traps, so a new entry is trapped the moment it
  exists, and a test that reaches the real `rustup` or `code` fails the
  package like a real `topgrade` does today. Exceptions need a reason:
  `git`, `bash`, `zsh` and `python3` are legitimately used by tests and
  product code; their entries' argv are asserted without being started.
  `TestEveryUpdaterBinaryTrapped` (or listed in a small allowlist).
- **E2E.** `cmd/archmaid/e2e/run.sh` symlinks the shim under each registry
  binary name (the names come from a generated list that a test keeps in
  step, in the manner of `scripts/sysbinvals`). `shim.sh` gets one generic
  branch: log argv, exit with `SHIM_EXIT_<name>` (default 0), optionally print
  `SHIM_OUT_<name>`. Tapes: discovery with a chosen set of shims on PATH
  (listed, not-installed rows), a run, a failing updater that does not stop
  the next, a timeout, an updater whose shim waits for input (below).
- **Nothing may block on a prompt.** stdin is `/dev/null` (as today); the GUI
  child has no controlling terminal (`Detach`); the TUI child shares the
  terminal, so `internal/ttyguard` is the backstop. Per entry `Env` sets the
  tool's own no-prompt switch where one exists (`GIT_TERMINAL_PROMPT=0`,
  `PIP_NO_INPUT=1`, `CI=1` for tools that honour it (guess), `-y` and
  friends in argv). An e2e shim mode `SHIM_ASKS=<name>` makes the shim read
  stdin and `/dev/tty` and fail the tape if either gives data: that proves
  the step cannot be answered and cannot hang. Every Cmd also has a
  `Timeout`, so a prompt that gets past all of this still ends.
- **Nothing runs by accident in a test.** A test cannot reach an updater
  except through the queue; the queue's tests use the existing fake runner.
- **Dry run.** `--dryrun` lists detected updaters and their argv, starts
  nothing (as the other steps).

### 2.7 Maintenance: the risk we take over

topgrade's own CHANGELOG at the tag (2025-11-10 to 2026-12-06 = 40 releases in
13 months) shows what "keeping up" costs:

| Count | What |
|---|---|
| 362 changelog bullets: 110 Added, 131 Fixed, 111 Other | about 28 per month |
| about 39 | steps added (about 3 new tools a month) |
| about 114 | scoped fixes (`*(tool)*`) |
| about 60 (my reading of the list, not an exact count) | of those are a reaction to a tool changing or to a tool's setup being detected wrongly (nix and mise about 7 each, wsl, brew, claude, jetbrains, zsh/antidote, elan 4.0, uv, pi, opencode, vscode version format, tailscale, sheldon option order, rubygems, ...) |

So a reaction fix per tool is about 0.03 per tool and month; at 20 tools that
is one every two months, at 190 it is about 5 a month. That is why the
proposal is a short list:

1. **Argv only, no parsing.** The entries that cost topgrade the most were the
   ones that read a tool's output (Claude plugins, mise, pip3, uv, ollama).
2. **Prefer path detection to probes**, and skip "managed by the package
   manager" copies: fewer moving parts, and a distro-packaged tool is
   already updated by the system update.
3. **`Verified` on every entry** (tool version and date), and a VM check:
   `scripts/updaters-check` (VM only, owner-approved, not run on the host)
   installs or finds each tier-1 tool and greps its own `--help` for the
   subcommand and flag in the entry. Run before each release with the VM CI
   (`run.sh ci`).
4. **A CLI break must not look like a failure of the update.** An updater
   that exits 2 with "unknown command" / "unexpected argument" in stderr is
   shown as "Skipped: this tool's command changed, update archmaid", not as a
   red failure; and the row says which version it was last verified with.
5. **topgrade's repo is the changelog we read.** One release note scan per
   archmaid release (grep the tier-1 tools in topgrade's CHANGELOG) costs
   minutes; this is already how #321 and this study were done.
6. **The user's escape hatch** (`[[updater]]`) means a missing tool is a
   config line, not a release.

## Part 3: recommendation

### 3.1 Tiers

Basis: how common the tool is on an Arch desktop (the owner's machine, plus
what an Arch developer typically has), risk, and cost (a one-line argv with a
path-detectable install is cheap; a probe, parsing or root is not).

**Tier 1, v1.1.0 (support first), 18 entries**

| Id | Why |
|---|---|
| `flatpak-user`, `flatpak-system` | the most common non-pacman updater on Arch; two argv, `-y`, no root of its own |
| `oh-my-zsh` | most common zsh framework; present here; `zsh $ZSH/tools/upgrade.sh`, exit 80 ok |
| `dms-plugins` | the owner's desktop shell; present here; one argv per git plugin (not `--all`, #334) + a `--help` Gate |
| `git-repos` | present here (`~/dotfiles`); `git pull --ff-only`; list is a config key; `GIT_TERMINAL_PROMPT=0` |
| `rustup` | very common among Arch developers; one argv |
| `cargo-update` | very common; needs `cargo-install-update`; long, opt-in default |
| `npm-global`, `pnpm-global` | very common; on Arch the global prefix is root-owned, so the main value is the explicit "skipped" with the reason; Gate `npm root -g` |
| `pipx` | the Arch-recommended way to install Python CLIs (pip is externally managed); one argv |
| `uv-tools` | uv is now common; `uv tool upgrade --all` only (no self update: pacman owns it) |
| `mise` | popular version manager; `mise upgrade --yes`; self update dropped |
| `tmux-tpm` | common; one path-detected script |
| `vscode`, `vscodium` (+ the two insiders, one template) | very common; `<bin> --update-extensions`; a version Gate (>= 1.86) |
| `gh-extensions` | cheap, path-detected (`~/.local/share/gh/extensions`, guess: gh's own data dir), no probe |

(The 18 count: flatpak x2, oh-my-zsh, dms-plugins, git-repos, rustup,
cargo-update, npm, pnpm, pipx, uv-tools, mise, tmux-tpm, vscode, vscode
insiders, vscodium, vscodium insiders, gh-extensions.)

**Tier 2, later** (each is cheap or common but has a probe, a caveat or a
decision to make)

| Group | Ids | What holds them back |
|---|---|---|
| Toolchains | `go` (go-global-update, gup), `gem`, `bun`, `bun_packages`, `deno`, `volta_packages`, `yarn`, `asdf`, `pyenv`, `sdkman`, `ghcup`, `stack`, `opam`, `juliaup`, `julia`, `elan`, `dotnet`, `flutter`, `composer`, `conda`, `mamba`, `pixi`, `poetry`, `helm`, `krew`, `typst`, `zigup`, `zvm` | rarer on Arch, or a probe each, or a self-update rule to copy |
| Shell and dotfiles | `zinit`, `zplug`, `antidote`, `antigen`, `zgenom`, `zi`, `zim`, `zr`, `antibody` (the `shell` sub-steps that need `zsh -i`), Oh My Bash, bash-it, fisher, Oh My Fish, `tpack`, `sheldon`, `atuin`, `getnf`, `tldr` | interactive zsh with no tty is the risk topgrade kept fixing; test it once, then add the lot |
| Dotfile managers | `chezmoi`, `yadm`, `rcm`, `myrepos` | `chezmoi update` and `rcup` APPLY to `$HOME`: needs a confirm, not a silent default |
| Editors | `helix`, `emacs`/doom, `micro`, `kakoune`, `cursor`, `windsurf`, `antigravity`, `antigravity_ide` | slow or opaque (grammar builds, elisp), or AI IDEs with the Antigravity hub check |
| Desktop | `gnome_shell_extensions`, `cinnamon_spices`, `sera`, `spicetify`, `yazi` | DE-specific; each is one argv once the DE is known |
| Containers | `distrobox`, `vagrant` | fine, but pulls images: opt-in |
| Gaming | `protonup`, `protonplus` | Steam is here, the tools are not; cheap |
| Root, report only | `firmware` (check, never apply) | a "firmware updates available" line; see 2.5 |
| AI CLIs | `codex`, `opencode`, `cursor_agent`, `hermes_agent`, `antigravity_cli`, `lerd`, `pi`, `gh-skills` | young CLIs that update themselves; one argv each when asked for |
| Misc small | `lensfun`, `lure`, `soar`, `bin`, `stew`, `install_release`, `cpak`, `am`, `gearlever`, `app_manager`, `zerobrew`, `maza`, `pearl`, `jetpack`, `rtcl`, `fossil`, `raco`, `haxelib`, `miktex`, `platformio_core` | niche; add on request, each one a `Spec` literal |

**Excluded, with the reason**

| Ids | Reason |
|---|---|
| everything in 1.2 | cannot run on Arch, or needs topgrade itself |
| `claude_code`, `claude_code_plugins`, Neovim (in `vim`), `bob` | owner decision (out of scope) |
| `vim` plugin script, `emacs` batch upgrade, `kakoune`, `vim` Ultimate vimrc | run arbitrary plugin or elisp code headless; one of them does `git reset --hard`; output hidden |
| `zed` | downloads and pipes a script to `sh`; the pacman package updates through the system update |
| `skills` | `npx --yes skills update` runs an unpinned npm package |
| `containers` (docker pull of every image) | can replace pinned local tags, multi-GB; the user's own compose does this |
| `ollama` | multi-GB pulls, parses `ollama list`, may start a server |
| `config_update`, `restarts`, `waydroid` | interactive or stops a running container |
| `jetbrains_*`, `android_studio`, `jetbrains_toolbox` | need the IDE closed; drive a GUI; the IDEs update through Toolbox or the AUR |
| `pip3`, `pip_review*`, `pipupgrade` | pip is externally managed on Arch (skipped there), or upgrades a global env |
| `pacdef` | removes packages to match a file: not an updater |
| `hyprpm` | drops the sudo ticket; already disabled in the run today (`queues.go:53`) |
| `snap`, `certbot`, `crowdsec_hub`, `clam_av_db`, `adless`, `lucid_link`, `auto_cpufreq`, `pihole`, `dkp_pacman`, `pkgfile`, `mandb`, `needrestart` | root, server or niche: only through a per-tool decision (2.5) |
| `nix`, `guix`, `home_manager`, `brew_*` | not Arch's way; revisit on request |
| `custom_commands` | replaced by `[[updater]]` (2.2) |
| `powershell`, `atom`, `colima`, `pre_commit_gc` | dead or niche on Arch; `pre_commit_gc` is cleanup, not update |

### 3.2 Size

Rough, for the registry, discovery, the Settings lists and the 18 tier-1
entries (Go; tests count lines of `_test.go`, scripts and tapes). Based on
#321's own figures (about 40-60 lines and 60-80 test lines per step) and
on how much of this is shared code.

| Part | Product lines | Test lines |
|---|---|---|
| `internal/updaters`: `Spec`, detection, Gates, discovery, templates | 350 | 300 |
| the 18 entries (about 12 lines each; the vscode four are one template) | 220 | 250 (one table row per entry, a temp-dir detection case each) |
| `internal/actions/updaters.go`: Spec to Step, order, category | 120 | 150 |
| `steps.Step`: `OKExit`, `Timeout`, `ContinueOnFail`, Gate skip; Driver/engine | 150 | 200 |
| config: enabled/disabled ids, `[[updater]]`, validation | 120 | 120 |
| GUI Settings list and discovery state (headless GUI tests) | 350 | 200 |
| TUI Settings list | 250 | 150 |
| `testenv` (generated trap list), `shim.sh`, `run.sh`, tapes | 80 | 200 |
| **Total** | **about 1,650** | **about 1,550** |

Plus about 150 lines of docs (HANDOVER landmines, TESTING recipe,
CHANGELOG). The error bar is plus or minus 30 %. About 6 dev-days for one dev,
plus one VM live run.

### 3.3 One release or two

**Split it.** The risky part is not the 18 entries, it is the infrastructure
and the removal of topgrade (the system update through `yay -Syu`, the kept
password's allowlist, the audit gate, the Full Cleanup order that has
topgrade in it: HANDOVER "Full Cleanup's order", "Under polkit only topgrade
asks for a password"). That needs a live VM run on its own.

- **v1.1.0: replace topgrade, with parity for this machine.** The registry,
  discovery, the Settings lists, the step-model changes, the system update
  as decided, and the entries that cover what ran here: `flatpak-user`,
  `flatpak-system`, `oh-my-zsh`, `dms-plugins`, `git-repos` (and the
  `gh-extensions` row, which is free). About 60 % of the lines above. After
  it, a machine with these tools updates as it did under topgrade, minus the
  steps #321 dropped.
- **v1.2.0: the rest of tier 1** (`rustup`, `cargo-update`, `npm`, `pnpm`,
  `pipx`, `uv-tools`, `mise`, `tmux-tpm`, the vscode family). They are
  table rows plus tests; the only new code is the npm Gate and the VS Code
  version Gate. About 25 % of the lines. Low risk because it adds no
  privilege path.
- **Tier 2 on request**, one `Spec` literal and a test row each.

If the owner wants one release, it is the same work in one branch; the
reason to split is only that v1.1.0's live VM run then covers the privilege
change and nothing else, and every later release is data.

## Open items for the lead

- Confirm `ContinueOnFail` against the engine (I did not read
  `internal/engine`): the proposal needs a failed independent step not to
  end the queue.
- The settings store's format for `updaters.*` and `[[updater]]` was not
  read; it is the existing store's job.
- Which of the tier-2 root entries (if any) the owner wants, and by which
  door (2.5): a per-tool helper verb, or the TUI's sudo wrapper only.
- `Verified` data needs the VM: `scripts/updaters-check` would run tools, so
  only in `~/archmaid-vmtest`, only by the VM tester, never on the host.
