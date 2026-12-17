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
| `sysbin.Topgrade` | **deleted at integration** (lead, with #324 and #325 together): the variable, its `All()` entry and run.sh's `-X Topgrade=` are gone; nothing execs topgrade any more. |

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

# Round 2 (#326): the boundary for user-level updaters

Sources: sudo 1.9.17p2 (`src/ttyname.c`, `plugins/sudoers/timestamp.c`,
sudoers(5) `timestamp_type`, sudoers_timestamp(5)), flatpak 1.18.6 (`app/flatpak-main.c`,
`app/flatpak-polkit-agent-text-listener.c`, polkit action file on this machine),
yay v13.1.0 (`pkg/settings/parser/parser.go`, `doc/yay.8`, `doc/lua.md`), paru v2.2.1
(`man/paru.8`, `src/config.rs`). All read, never run.

## Q1. A sudo ticket outliving the root steps

**Facts.**

- The default `timestamp_type` is `tty` (sudoers(5)). A ticket record is keyed
  on: the user, the **controlling terminal's device number**, the **session id**
  and the **start time of the session leader** (`timestamp.c:398-410` writes
  `sid`, `ttydev`, `start_time`; `:887-889` rejects a record whose `sid`
  differs; sudoers_timestamp(5)).
- The terminal is **not** taken from stdin/stdout/stderr. `get_process_ttyname`
  reads field 7 (`tty_nr`) of `/proc/self/stat` (`ttyname.c:245-291`). A step
  child with stdin `/dev/null` and its output on a pipe (`proc.go`: `Stdin` nil,
  `cmd.Stdout, cmd.Stderr = pw, pw`) still has archmaid's controlling terminal
  and session, because the TUI never calls setsid (TestNoSetsid).
- Therefore **in the TUI every descendant of every step, `/usr/bin/sudo` by
  absolute path included, reuses the primed ticket without a prompt** for as
  long as it lives (`timestamp_timeout`, default 5 min, extended by the
  keep-alive `sudo -n -v`). `CheckSudo` (proc.go) only forces `-n`/`-A`; both
  succeed with a ticket. The config refusal, the argv[0] check and
  `RootLauncher` below are accident guards; none of them is a boundary.
- **GUI.** `Detach` is `Setsid`: no controlling terminal, so `tty_nr` is 0 and
  the record becomes `TS_PPID` (sudoers(5): "If no terminal is present, the
  behavior is the same as ppid"): keyed on the **parent pid and its start
  time**. `Authenticate`'s `sudo -S -v` is a child of the archmaid-gui process,
  so a ticket exists, for sudo processes whose parent is archmaid-gui. A step
  child's grandchildren (`sh -c`, `timeout`, anything that forks) have another
  parent and do not match. What does match: a step whose argv *is* sudo, or
  that execs it without forking (`env sudo ...`, `nice`, `ionice`, `nohup`).
  So the GUI exposure is narrower, but exactly the one a custom `[[updater]]`
  `env sudo ...` hits.
- `sudo -k` disables the record (`timestamp.c:880-884`, `TS_DISABLED`) for the
  same key, so it works from the GUI process too (the same parent pid as
  Authenticate's sudo). `timestamp_type=global` is disabled by `-k` too.
  `NOPASSWD` is outside archmaid's reach and out of scope.

**Options.**

| | |
|---|---|
| (i-a) updaters before the credentials are primed | rejected: priming is up front by design (one password prompt per run, owner's rule), the update step needs it first, and an order that puts the slow network updaters before the system update is not what the owner wants |
| (i-b) all root steps, then `sudo -k`, then the updaters | **chosen as the boundary**. After `-k` there is no ticket in the TUI or the GUI; a sudo then needs a password and gets none silently. The hyprpm lesson (queues.go) is respected by placing the drop *after* hyprpm, the last root step, which drops the ticket itself on exit; `DropTicket` is the TUI's exit rule already (M1), only earlier |
| (ii) a refusing `sudo`/`doas`/`pkexec`/`su`/`run0` first on PATH, no `SUDO_ASKPASS` | **chosen as the second layer** (`DenyDir`, `Sudo.UserEnv`). Stops the by-name case with a message; never prompts. An absolute `/usr/bin/sudo` bypasses it, which is why it cannot be the boundary |
| (iii) `RootLauncher(argv)` refusing a step whose argv starts a root program (also behind `env`, `nice`, `timeout`, `sh -c`) | **chosen as the third layer**: a clean error for a custom `[[updater]]`; text only |
| drop the root steps' askpass earlier | already so: only the `NeedsPriv` step has it |

**Decision.** The queue order is: system update, any other root step, hyprpm
last, `DropTicket`, then the user-level updaters; each updater runs with
`Sudo.UserCommand` (no `SUDO_ASKPASS`, the refusing dir first on `PATH`,
`RootLauncher` checked). The GUI also wipes the kept password before the
first updater (nothing after it can use it).

**Residual risk.**

- A tool that runs `/usr/bin/sudo` after the drop asks for a password:
  in the TUI a setuid sudo can still open `/dev/tty` (ttyguard's hold does not
  bind root), so it draws a prompt on the terminal under the UI. A malicious
  updater could dress that up to phish the owner's password; archmaid cannot
  stop a setuid binary from asking. In the GUI it fails (no terminal; sudo.conf
  `Path askpass`, if the machine sets one, is a graphical prompt, not archmaid's).
  Accepted: the same trust as running the updater at all, now with no silent root.
- Another process of the same user (a different terminal) with its own
  ticket is untouched, as before.
- A user-level updater that fails *before* the drop is not run at all, so
  no updater starts while a ticket is live. Dev 1 must assert it (checklist).

## Q2. flatpak-system and its polkit text agent

**Facts.**

- `install_polkit_agent()` (`flatpak-main.c:599-660`) runs for every command except
  `enter`, `run`, `build` and `history` (`:843-849`), **unconditionally**: no `isatty`
  anywhere, no dependency on `--noninteractive` or `-y` (`update` accepts
  `--noninteractive`, which only affects its own questions and appstream output).
- It creates a text listener whose `initable_init` does `tty_name = ctermid(NULL)`
  (always `/dev/tty`) and `fopen(tty_name, "r+")`
  (`flatpak-polkit-agent-text-listener.c:135-149`). Failure there means no agent
  (`g_info("Failed to create polkit agent listener")`) and flatpak goes on.
  The agent is registered with `fallback = TRUE`, so a graphical agent of the
  session wins.
- So the question is not "which fd is a tty" but "can the process open
  `/dev/tty`". **GUI**: the child has no controlling terminal: `ENXIO`, no agent.
  **TUI**: the child shares the terminal, and `internal/ttyguard` holds it in
  exclusive mode (`TIOCEXCL`), so a non-root `open` fails with `EBUSY`
  (HANDOVER "No step child may open the TUI's terminal"; `TestStepCannotReadTheTerminal`
  proves it for a step reading `/dev/tty`). flatpak runs as the user, so with the
  hold in place **no text agent starts and no password prompt can appear on the tty**.
  Without the hold (a terminal the TUI did not hold, or `Hold` failed) the agent
  starts and flatpak prompts on `/dev/tty` itself.
- What authorization flatpak then needs: `org.freedesktop.Flatpak.app-update`,
  `runtime-update`, `update-remote`, `appstream-update`, `metadata-update` are
  `allow_active=yes` in `/usr/share/polkit-1/actions/org.freedesktop.Flatpak.policy`: an update
  in the owner's active local session needs **no authentication**. `runtime-install` /
  `app-install` (an update that pulls a new runtime) are `auth_admin_keep`: they go to the
  session's graphical agent (a dialog on the desktop, not the tty) or, with none, fail
  with "not authorized". Over ssh (`allow_any`: `auth_admin`) the step fails fast.
- `FLATPAK_SYSTEM_HELPER_ON_SESSION` skips the agent, but it talks to a session helper
  that does not exist here: not usable. `FLATPAK_FORCE_TEXT_AUTH=1` only changes the
  fallback flag; archmaid must never set it.

**Decision.** Keep flatpak-system, `Root Polkit`, run as the user, **no
`--noninteractive`** (it does not help and drops information), and gate it on the
hold: in the TUI the step runs only when `ttyguard` holds the controlling terminal
(`ttyguard.Exclusive`), otherwise it is skipped with the reason "the terminal is
not held, flatpak could ask for a password on it". The GUI needs no gate. No
system flatpak is not required in the TUI: with the hold it is safe, and the owner's
real case (active session, signed update) needs no password at all.

**Residual risk.** A TUI run whose stdin is a different terminal than the controlling
one (`archmaid < /dev/pts/3`) holds the wrong tty: the gate must compare the held
device with `/proc/self/stat` field 7 or simply skip; Dev 1 decides how, the test
below pins it. A kernel that did not apply `TIOCEXCL` to `/dev/tty` opens would
let the agent start: the e2e shim opens `/dev/tty` in the tape (checklist) to catch it.

## Q3. CLI pins instead of (only) the text guard

**Facts.**

- yay: `--sudo`, `--sudoflags`, `--pacman`, `--config` (the pacman config file),
  `--makepkg`, `--git`, `--gpg` exist (doc/yay.8:184-236, 459-487), and
  "any command-line flag you pass still wins over `init.lua`" (doc/lua.md:3). The
  parser takes the next argument as the value of an option that has one, even one
  that starts with `-` (`parser.go:588-590`: `--sudoflags -A` works).
- paru: the same names (man/paru.8:310-400: `--sudo`, `--sudoflags`, `--makepkg`,
  `--pacman`, `--pacman-conf`, `--git`, `--gpg`); `--config` is the pacman config
  (`src/args.rs` passes it through). paru reads `paru.conf` first and the
  arguments after (`config.rs: Config::new` then `parse_args`).
- Not covered by any flag: yay's `init.lua` code (`os.execute`, `io.popen`), paru's
  `PreBuildCommand`, `Include`, `SudoLoop = args` (config only). paru's `PARU_CONF`
  can point at a private file, but that drops the user's `Devel`, `BottomUp` etc.
- sudo pin and the TUI's wrapper: an absolute `/usr/bin/sudo` as `--sudo` would
  **bypass** the PATH wrapper (sudowrap.go) and let sudo ask on the terminal when
  there is no ticket, so in the TUI the pin must be the wrapper's absolute path.

**Decision: yes, pin.** It closes the program keys (`sudo`, `sudoflags`, `pacman`,
`pacmanconf`, `makepkg`, `git`, `gpg`) without reading text, and the guard no longer
has to be right about spelling for those. The guard stays for what flags cannot cover
(Lua code, `PreBuildCommand`, `Include`, `SudoLoop = args`). `privilege.HelperPins`
builds the argv:

```
--sudo <S> --sudoflags -A --pacman /usr/bin/pacman --config /etc/pacman.conf \
--makepkg /usr/bin/makepkg --git /usr/bin/git --gpg /usr/bin/gpg    (paru: + --pacman-conf /usr/bin/pacman-conf)
```

`<S>` = `<Server.SudoDir()>/sudo` in the TUI, `sysbin.Sudo` in the GUI.

**What breaks.** doas users (archmaid primes a sudo ticket and uses sudo for
everything else: not supported before either), a custom `makepkg` or `pacman`
wrapper (powerpill, a ccache wrapper), a pacman.conf elsewhere than
`/etc/pacman.conf`: their settings are silently ignored for this one step. The guard
still reports and turns the kept password off for such a config (unchanged), so the
user sees something; narrowing it for pinned keys is the lead's call (it would stop
punishing a custom `makepkg` that the pins already neutralise). `makepkg.conf` is
the user's and stays (it is sourced by makepkg as the user, whose sudo would have
makepkg as parent and be refused as a kept caller).

**Residual risk.** The pins are flags nobody has run here: the e2e shim must accept
them and the VM tester must run one real `yay`/`paru -Syu` with them (checklist).
Lua code and `PreBuildCommand` remain the heuristic's job (accepted, as above).

## Requirements for Dev 1 (wiring)

Helpers are in `internal/privilege`: `NewDenyDir`, `DenyDir.Path/Close`,
`Sudo.DenyDir`, `Sudo.UserEnv`, `Sudo.UserCommand`, `RootLauncher`/`ErrRootLauncher`,
`UserEnv`, `HelperPins`, and the existing `DropTicket`.

- [ ] **Deny dir.** The TUI and the GUI create one `privilege.NewDenyDir(runtimeDir or "")` per
  session (before the first updater), set `Sudo.DenyDir = d.Path()`, `defer d.Close()`.
  It exists even when askpass is off (no `XDG_RUNTIME_DIR`).
- [ ] **Every registry step** (`Root` None or Polkit, `Custom` included) is built with
  `Sudo.UserCommand(argv)`, never `Command(argv, false)`; an `ErrRootLauncher` becomes the step's
  failure with that text (a custom `[[updater]]` named `sudo` is refused here and, earlier,
  when the config is read). `NeedsPriv=false`; `SudoByName` must be false for every
  registry entry (assert in a test over `updaters.Registry`).
- [ ] **Order.** system update, all other root steps, hyprpm last, then one
  `DropTicket` step (TUI and GUI), then the updaters. No `NeedsPriv` step after the first updater
  (assert in the queue test). A failed or skipped system update skips the updaters; the drop
  still happens.
- [ ] **Drop.** The drop runs even when the queue ends early (a user abort) and is idempotent;
  the Driver's keep-alive `Refresh` stops at the drop. GUI: wipe `KeptPassword` right after it.
- [ ] **Test (the boundary).** With the fake runner / fake sudo: after the drop `Sudo.Probe`
  is false and a user-level step's `Spec.Env` has no `SUDO_ASKPASS`, no `SudoDir`, and `DenyDir`
  first on `PATH`; a real shell step in the e2e tape that runs `sudo -n true` by name ends
  with exit 126 and the deny message, not a prompt (`SHIM_ASKS` stays silent).
- [ ] **flatpak-system gate (TUI).** Skip with the reason above unless `ttyguard` holds the
  controlling terminal; no `--noninteractive`, no `FLATPAK_FORCE_TEXT_AUTH`. e2e: a shim
  `flatpak` that opens `/dev/tty` must get `EBUSY` in the TUI tape and `ENXIO` in the GUI tape.
- [ ] **Pins.** The update step's argv is
  `yay -Syu --noconfirm --cleanmenu=false --diffmenu=false --editmenu=false` +
  `HelperPins("yay", S)` (paru: `... --noupgrademenu` + `HelperPins("paru", S)`), `S` as above.
  The e2e shim's `sysupgrade_check` must accept exactly these and fail (97) when one is missing
  or has another value (TUI: the wrapper path). `sudo pacman -Syu --noconfirm` (no helper) has none.
- [ ] **Live check (VM tester).** One real `yay -Syu` and one `paru -Syu` with the pins in the VM
  (does the helper accept `--sudoflags -A` and `--config`; does the TUI prompt stay in
  archmaid's popup), and one `flatpak update --system -y` in the TUI with the system flatpak
  installed (no tty prompt, exit 0).
