# Privilege of the system update without topgrade (#325, v1.1.0 round 1)

Security note for dropping topgrade. The update step becomes
`<yay|paru> -Syu --noconfirm ...`, or `sudo pacman -Syu --noconfirm` with no
AUR helper. Written from the code at `70d6b9c` plus this round's commits; the
helpers' sources are cited where a claim rests on them (yay v13.1.0, paru
v2.2.1, read through `gh api`, never run).

## Conclusion

1. The sudo chain shrinks from topgrade → yay → sudo to yay → sudo. Nothing
   widens: topgrade is out of `keptCallers` and out of the sudo argv map, and
   with it go its `topgrade.toml` (`[commands]`, `pre_commands`, `sudo_command`)
   and its other ~100 steps that inherited `SUDO_ASKPASS`.
2. The kept password and the askpass still answer yay and paru when they start
   sudo as its parent, in the TUI (sudo wrapper first on PATH) and in the GUI
   (no tty, `SUDO_ASKPASS`). Tests: `TestRequesterChain` (a direct yay → sudo
   chain is `["/usr/bin/yay"]` and answered; topgrade, alone or above a
   helper, is not), `TestPeerVerifyAURHelpers`, the Driver's
   `TestKeepOnlyTheUpdateHelper`.
3. `SUDO_ASKPASS` and the sudo wrapper still go only to a `NeedsPriv` step: the
   update step. User-level updaters (Dev 2's registry) must be `NeedsPriv=false`;
   `Sudo.Env(false)` then strips `SUDO_ASKPASS` and adds no wrapper dir, and the
   Driver hangs up any askpass connection while no `NeedsPriv` step runs.
4. The config guard now covers what matters with yay called directly (below);
   yay 13's Lua keys are snake_case, which the old guard did not match at all,
   and `SudoLoop = args` in paru.conf runs `sudo args` from paru. Residual: a
   hostile `init.lua` is code, so the scan is a heuristic.
5. `sudo pacman -Syu` with no helper: sudo is the step's child, so the chain is
   empty and the kept password never answers it (same as every sudo step).
   One askpass dialog per run in the GUI, none widened. Do not add sudo to
   `keptCallers`; if one dialog is too many in the GUI, give the update a
   helper verb under polkit instead.

## What changed in privilege code

| Where | Change |
|---|---|
| `privilege.go` `program()` | `case "topgrade"` removed: a step named topgrade is no longer mapped to `sysbin.Topgrade` (runs by name, off the absolute-path rule). |
| `askpass.go` `keptCallers` | `/usr/bin/topgrade` removed; `/usr/bin/paru` and `/usr/bin/yay` stay. |
| `configguard.go` | topgrade.toml scan removed; yay/paru keys extended (below). |
| `driver/pathguard.go` | topgrade.toml case removed from `configTool`. |
| `sysbin.Topgrade` | **kept, and kept in `All()`**, until integration: `internal/testenv`'s `TestSysbinDefaultsAbsolute` requires the declarations and `All()` to match, and `actions/topgradeflag.go` (Dev 1) still execs it. The lead deletes the variable, its `All()` entry, run.sh's `-X Topgrade=` and testenv's expectation together. |

Integration order matters: with only this round merged, the old topgrade step
would run from PATH and the GUI's kept password would not answer it (topgrade is
no kept caller). Land it with Dev 1's step change.

## The sudo path, step by step

- **TUI.** The update step is `NeedsPriv`: `Sudo.Env(true)` sets `SUDO_ASKPASS`
  to the askpass wrapper and puts the sudo wrapper dir first on PATH.
  yay and paru start sudo by name (yay `sudobin` default `sudo`, paru `[bin] Sudo`
  default `sudo`), so they find the wrapper, which execs `/usr/bin/sudo -A` by
  absolute path. sudo's parent is still the helper, so `Request.Verify` walks
  helper → step child and the chain is `[yay]`. `-n`/`-A`/`-S` given by the
  helper itself are respected by the wrapper (`sudowrap.go`).
- **GUI.** No wrapper (the child has no controlling tty, `Detach`): sudo falls
  back to `SUDO_ASKPASS` when no tty is present. Same chain, same
  `KeptMayAnswer`: `[yay]` or `[paru]`, one kept password per run.
- **Build scripts.** A PKGBUILD's `build()` that runs sudo has the chain
  `[bash, makepkg, yay]`: the user's dialog names it, never the kept password
  (unchanged; `TestKeepOnlyTheUpdateHelper`).
- **yay's sudo loop** (`sudo -v` in the background) has yay as parent: answered,
  and it can only ask for `-v`.
- **No helper.** `sudo -A pacman -Syu --noconfirm`: `Sudo.Command` adds `-A`
  (`-n` without askpass). Verify's chain starts at sudo's caller, and sudo's
  caller is archmaid's step child == sudo itself, so the chain is empty and
  `KeptMayAnswer` is false: the user's dialog, as for every sudo step.

## "Under polkit only topgrade asks for a password" (HANDOVER landmine)

The landmine says: under polkit the only step with the askpass is the one that
runs sudo through a helper's own sudo; `yay -Sc --aur` gets none. With yay as the
step's program the statement becomes "only the update step asks" and nothing is
wider:

- The set of steps with the askpass is unchanged in size: exactly one,
  `IDTopgrade`'s successor (`NeedsPriv`). `yay -Sc --aur --noconfirm` stays
  without it.
- What inherits `SUDO_ASKPASS` shrinks: before, topgrade and every updater it ran
  (cargo, pip, npm, vim, ... and `pre_commands`); now yay, makepkg, the PKGBUILD
  build and sudo only. The accepted residual "whatever topgrade runs as its own
  child with sudo gets the kept password" disappears.
- **User-level updaters get no askpass.** The rule needs two things from the
  registry: every entry is `NeedsPriv=false` (assert it in a test over
  `updaters.All()`), and none runs through `sudo`. `Sudo.Command(argv, false)`
  then strips any inherited `SUDO_ASKPASS` and adds no wrapper dir
  (`TestSudoCommandEnvCarriesAskpassOnlyWhenPrivileged`,
  `TestUserLevelUpdatersGetNoAskpass`). A non-priv step that starts sudo anyway
  finds the real sudo and, in the TUI, the terminal hold; that is the existing
  behaviour for every non-priv step and not made worse.
- The GUI's polkit-agent path (`org.archmaid.helper.*` only) is untouched.

## Config guard: what yay and paru read, now that yay is called directly

Scanned when a step that gets the askpass starts; any non-default value turns the
kept password off for the run (the PATH guard's twin).

| Tool | Keys (source) | Why |
|---|---|---|
| paru | `Sudo`, `SudoFlags`, `Pacman`, `PacmanConf`, `Include` (already guarded) | the program/arguments sudo runs; pacman as root |
| paru | `SudoLoop = args` (**new**; `src/config.rs`, `src/install.rs sudo_loop`) | paru runs `sudo <flags> <args>` every 250 s: any argv as root with paru as parent |
| paru | `Makepkg`, `Git`, `Gpg`, `Pkgctl`, `Bat` (**new**; `[bin]`, man/paru.conf.5) | programs paru starts as the user, with sudo's parent == paru if one is `sudo` itself |
| paru | `PreBuildCommand` (**new**; `sh -c`, man) | a command run per build, can exec sudo directly |
| yay json | `sudobin`, `sudoflags`, `pacmanbin`, `pacmanconf` (already) + `makepkgbin`, `gitbin`, `gpgbin` (**new**; `pkg/settings/config.go` json tags) | same reasons |
| yay Lua | the same keys in **snake_case** `sudo_bin`, `sudo_flags`, `pacman_bin`, `pacman_conf`, `makepkg_bin`, `git_bin`, `gpg_bin` (**fix**: the old pattern `sudobin` never matched v13's `lua:"sudo_bin"` tags) | init.lua overlays config.json (`doc/lua.md`) |
| yay Lua | `os.execute`, `io.popen`, `package.loadlib` anywhere in `init.lua` or a Lua file beside it (`*.lua`, `*/*.lua`, `*/*/init.lua`) (**new**; `doc/lua.md`: full Lua stdlib, `require()` from the config dir) | Lua that starts a program runs it as yay's direct child, and `sh -c 'sudo ...'` is sudo with parent yay: a kept caller |

Values are compared per key (`keyDefaults`): the bare name or `/usr/bin` path of
that program, `-A`/`--askpass` for `SudoFlags`, `-v` for `SudoLoop`; empty is
always the default. Before, one pool of "system values" let `Pacman = sudo`
pass. `Editor`, `Pager` and `FileManager` are not scanned because the update
runs with the review menus closed (the flags below), so they never start.

**Residual risk (accepted, same class as topgrade.toml before).** The files are
the owner's own config, writable by the same uid; the guard catches the plants a
build script of an earlier run would plausibly make, in text. A hostile
`init.lua` can compute a key's name or reach `os.execute` indirectly; Lua is code
and the scan is not a parser. A sound close would be to run the update with
`XDG_CONFIG_HOME` pointing at a private directory (the user's yay options are
then lost), or CLI overrides (`--sudo`, `--pacman`, `--makepkg`, `--git`,
`--gpg`; yay's CLI wins over init.lua per `doc/lua.md`), which cover the keys but
not Lua that runs a program. Not done this round; the lead decides.

## The update must not be able to ask

A step cannot be answered (stdin is `/dev/null`, no tty), so an unanswered menu is
a hang or an error. `--noconfirm` is necessary but not sufficient:

- **yay v13.1.0** (`pkg/text/input.go` `GetInput`, `pkg/menus/menu.go`): a menu
  reads stdin unless a predetermined answer is set or `--noconfirm`; a configured
  `answerdiff`/`answerclean`/`answeredit` beats the empty answer `--noconfirm`
  gives, and `All` opens the pager. So the argv closes the menus itself:
  `--cleanmenu=false --diffmenu=false --editmenu=false` (doc/yay.8; the CLI wins
  over init.lua, doc/lua.md), plus `--noconfirm`. The shim is strict on exactly
  these (the `--answer*` forms are not accepted).
- **paru v2.2.1** (`src/install.rs` `review()`, `src/upgrade.rs`, man/paru.8):
  `--noconfirm` skips only the file-manager review's "Accept changes?"; the
  default review still pipes PKGBUILD diffs through a pager, so `--skipreview`;
  and the upgrade menu needs `--noupgrademenu`.
- `sudo pacman -Syu`: `--noconfirm`.

The e2e shim enforces exactly these (`cmd/archmaid/e2e/shim.sh`,
`sysupgrade_check`): exit 97 and a `SHIM_FAIL` log line (which fails any tape)
when one is missing; `SHIM_ASKS=<name>` proves a step cannot be answered (exit
98 if it reads data from stdin or `/dev/tty`).
