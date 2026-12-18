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
- **GUI** (corrected in Round 3 below: the GUI primes nothing, so only a sudo that a step is itself leaves a ticket). `Detach` is `Setsid`: no controlling terminal, so `tty_nr` is 0 and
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

# Round 3 (#329): review of the integrated wiring (v1.1.0)

Reviewed `git log 5461ea6..14cce05` against the decisions above, with sudo
1.9.17p2's `plugins/sudoers/timestamp.c` read from GitHub (never run). Each
finding below has a test that failed before its fix, in a commit ending
"(#329)".

## Findings

| # | Target | Severity | Verdict | Fix and test |
|---|---|---|---|---|
| 1 | Every updater step through `UserCommand` (TUI, GUI, dry run) | - | not a finding: only `cmdStep` makes `UserLevel` steps, `Driver.startStep` routes them to `userCommand`, the dry run builds the Spec the same way (`TestUserLevelRootLauncherFails`, `TestEveryRegistrySpecIsAUserStep`). One gap: the **gate probes** (`dms plugins update --help`, `gh extension list`) ran through `proc.Query` with archmaid's own PATH, no deny dir | low, confirmed: `UpdaterSource.UserEnv`, wired in the TUI (`userEnv`) and the GUI (`realdriver.env`); `TestGateProbeRunsAsAUserLevelProgram` |
| 2a | Queue order: only the queue builders kept root steps ahead of the drop; a root step appended later would have started after it (the test only reads today's queues) | medium (defence in depth), confirmed | `Driver.startStep` refuses a `NeedsPriv`/`SudoByName`/`Verb`/`Combine` step once the drop step has started: it fails with "cannot run after the ticket drop" and starts nothing; `TestRootStepAfterTheDropIsRefused` |
| 2b | The existing order test would catch a new root step at the end through `Asks()`/`Verb`/`Combine`, not an `Argv` step running `sudo` without `NeedsPriv`; now covered at run time by 2a and by `RootLauncher` | info | not changed |
| 3a | Drop vs the keep-alive: a `sudo -n -v` already running when the drop step started could write the ticket back after `sudo -k`; `setKeepAlive(false)` did not wait or cancel it | low-medium, confirmed | the Refresh gets its own context, cancelled at stop, and `setKeepAlive(false)` waits for it; `TestDropWaitsForTheKeepAliveRefresh` |
| 3b | Early end: the end-of-run drop ran only when a `NeedsPriv` step had *started*; an abort during the audit (before the update) left the primed ticket | low, confirmed | `rootRan` is set when the password is submitted and when the keep-alive starts; `TestTicketDroppedWhenTheRunEndsBeforeItsRootStep` |
| 3c | Cancel, window close, panic: not findings. Abort and `Close` end in `Finished` -> `dropAtEnd`, whose worker `Close` waits for (`TestTicketDroppedWhenTheQueueEndsEarly`); a panic stops the keep-alive (`TestSessionPanicStopsTheKeepAlive`), the kept password is wiped at the drop step, at `Finished` and at teardown | - | residual: the GUI's forced exit (second quit signal) skips `Close` and so the drop; the only ticket the GUI can have is ppid-keyed on its own pid and dies with the process |
| 3d | GUI `sudo -k` (Dev 1's open question) | - | not a finding, and the Q1 text above is corrected: see "The GUI drop" below. Pinned by `TestGUITicketDropIsADetachedChildOfTheGUI` (argv, parent pid, own session, no terminal, no askpass) |
| 4a | Deny dir: per session (`NewDenyDir` once in the TUI's `startAskpassServer` and the GUI's `Wiring.Start`), `os.MkdirTemp` 0700 with a 0700 `deny` folder and 0700 scripts, removed by `Close` (TUI `stopAskpassServer`, GUI `Close` and `CloseAskpass`); first on PATH only through `UserEnv`, which only `UserCommand` and the probes use; the askpass steps' PATH has the sudo wrapper, not it | - | not a finding (`TestDenyDirRefuses`, `denydir_test.go`) |
| 4b | A step's own variables (`Step.Env` -> `ExtraEnv`) come after `Spec.Env`, so a `PATH=` there replaced the deny dir's PATH. No registry or custom entry sets one today (custom has no env field), so unreachable now | low, confirmed | `Sudo.UserExtraEnv` keeps the deny dir first on any `PATH=` and drops `SUDO_ASKPASS=`; `TestUserStepEnvCannotPutSudoBeforeTheDenyDir` |
| 5 | `RootLauncher` bypasses | low-medium, confirmed | see "RootLauncher" below; `TestRootLauncherBypasses`, `TestConfigRefusals` |
| 6a | `HelperPins` order: the pins come right after the menu flags and before the colour flags; no config can add an argument, so no later arg overrides them (`TestUpdateArgvPerHelper`) | - | not a finding |
| 6b | `--sudoflags -A` was pinned even when no askpass is wired up (TUI without a runtime dir, GUI `NoAskpass`): `-A` then falls back to whatever graphical program sudo.conf names (a prompt that is not archmaid's) instead of failing as `-n` does | low, confirmed | `HelperPinsFlag`, `Env.HelperNoAskpass` (TUI: no askpass wrapper; GUI: no Server); `TestUpdatePinsNFlagWithoutAskpass`, the tui `askpass_test` |
| 6c | The e2e shim's `pins_check` accepted any absolute `.../sudo`, so the real `/usr/bin/sudo` (which bypasses the TUI's wrapper) passed, and accepted a later duplicate `--sudo`/`--makepkg` that the helper would honour (last wins) | low (test infrastructure), confirmed | `shim.sh` refuses any pin flag given twice, and the real sudo as `--sudo` when `SHIM_PINS_WRAPPER=1` (the e2e binary links a bare `sysbin.Sudo`, for which the server writes no sudo wrapper, so the tapes themselves pin `/usr/bin/sudo`: the wrapper path is pinned by `TestUpdateArgvPerHelper` and the tui `askpass_test`); `shim-selftest.sh` cases `pins-real-sudo`, `pins-duplicate-sudo`, `pins-duplicate-makepkg` |
| 7 | flatpak-system TUI gate: `terminalHeld` asked whether **stdin** is exclusive. `archmaid < /dev/pts/5` holds pts/5 and leaves the controlling terminal open: the gate passed and flatpak's text agent could prompt on the user's terminal | medium, confirmed | `terminalHeld` opens the controlling terminal (`/dev/tty`) as flatpak's agent does: EBUSY (held) or ENXIO (none) is held, any open that works is not; `TestTerminalHeldIsAboutTheControllingTerminal` |
| 8 | `aur_helper`: Go `Validate` refuses anything but `paru`/`yay`/empty (`TestAURHelperValidate`). The script reads it with sed and then `case paru\|yay`, so a value reaches `/usr/bin/$want` only as one of the two fixed names; a quote, newline, `yay; rm` or a nested `"x":"aur_helper"` string cannot add anything. One divergence: a duplicate key took the **first** (multi-line) where archmaid's reader takes the last | info, confirmed | the script takes the last pair and then checks the name; three new cases in `TestUpdatesScriptAURHelperChoice`. Residual: a nested `"aur_helper"` in a custom entry's object (which `Load` rejects as an unknown key) can still be read by the script instead of the top-level one; it can only choose between the two fixed helpers |
| 9 | `updaters.json` writes | - | not findings, now pinned: `Save` writes a temp file (`os.CreateTemp`, `O_EXCL`, 0600, same folder), syncs and renames, so a symlink at the target is replaced, never written through (`TestSaveReplacesASymlinkAndNeverFollowsIt`); concurrent TUI and GUI saves end with one whole file and no temp left (`TestConcurrentSavesNeverCorrupt`). An existing parent folder keeps its mode (only a missing one is made 0700). A GUI/TUI read-modify-write can lose the other's change (last write wins, by design) |
| 10 | git-repos | - | not findings: a repo is `git -C <path>` and `Validate` accepts only an absolute path or `~/...`, so it can never begin with `-` (`TestGitRepoPathsCannotBeOptions`); `GIT_TERMINAL_PROMPT=0` is set |

## The GUI drop (Dev 1's question), from sudo's source

`timestamp.c` (1.9.17p2): `ts_init_key` makes a **tty** record when the process
has a controlling terminal (`ctx->user.ttydev != NODEV`: key is the tty device
and the session leader's start time) and a **ppid** record when it has none
(key: parent pid and its start time). `timestamp_remove` (`sudo -k`) builds its
key the same way from the *invoking* sudo and disables the records
`ts_find_record` matches; `ts_match_record` compares the record type, then
the tty device or the ppid with the start times, and not the sid ("We don't
match on the sid", line 80).

- **Does a detached `sudo -k` (own session, parent pid the GUI process) remove
  a ticket keyed on the GUI's pid? Yes.** Both the ticket and the `-k` are
  terminal-less, so both are `TS_PPID` records with the GUI's pid and start
  time; the session difference does not matter.
- **Correction to Q1 above: the GUI makes no ticket of its own.** It runs
  `engine.AuthPolkit` (`realdriver.go`): no `Authenticate` (`sudo -S -v`), no
  keep-alive, no `Probe`. The only tickets that can exist are those a step's
  *own* sudo makes. With an AUR helper that sudo's parent is the helper (a
  ppid record keyed on a pid that is gone when the step ends: useless to
  anyone). With no helper (`sudo -A pacman -Syu`) the sudo is the step child
  and its parent is the GUI process: that record, keyed on the GUI's pid, is
  the one the later `sudo -k` must disable, since a user-level updater that
  execs sudo without forking (`env sudo`, `nice sudo`) would have the GUI as
  its parent too. That is what the drop does today; the detached form is also
  what must stay: an attached `sudo` in a GUI started from a shell would have
  the shell's controlling terminal (the GUI test `tty` rejects any sudo with
  one), which a `-k` never needs.
- A `-K` (remove all records) is not needed and would remove the owner's
  tickets in other terminals.

## RootLauncher (finding 5)

Confirmed bypasses, all fixed: `env -S 'sudo id'`, `env -Ssudo`,
`env --split-string=...`, `busybox su`/`sudo`, a backslash (`\sudo`), a launcher
behind a launcher (`timeout 5 env sh -c 'sudo id'`: the shell string was only
read when the shell was `argv[0]`), and the wrappers `setpriv`, `find -exec`,
`strace`, `ltrace`, `parallel`, `bwrap`, `chroot`, `runuser`, `ssh`. Already
caught and now pinned: `nice -n`, `ionice`, `chrt`, `setsid`, `stdbuf`, `flock`,
`xargs`, `bash -lc`, `zsh -c`, `/usr/bin/sudo`, `doas`, `run0`, `pkexec`. The
logic moved to `internal/rootlauncher` (a leaf both `privilege` and `updaters`
use, since `updaters` is imported by `testenv`), and `updaters.Validate` calls
it, so a custom updater that starts a root launcher is refused when the file is
read or saved, not only when it runs.

**Out of reach, by design:** a program that execs `sudo` inside (a script, a
Makefile, an interpreter's `-c`/`-e` string, `python -c`, `perl -e`), a
variable assembled from parts (`s=su; ${s}do`), a symlink or copy under
another name, `ssh host sudo ...` to a machine that is not this one. The
ticket drop is the boundary for all of them.

## Residuals (written down, not fixed)

1. **The drop is the boundary.** Layers 2 and 3 (deny dir, `RootLauncher`) are
   text and PATH. A tool that execs `/usr/bin/sudo` after the drop gets a
   password prompt, never a silent root; in the TUI that prompt is drawn on
   the terminal under the UI (a setuid sudo can open `/dev/tty` through the
   hold) and a malicious updater could dress it up. Same trust as running the
   updater at all.
2. **Deny dir on a `noexec` mount.** With no `XDG_RUNTIME_DIR` the deny dir is
   made under `os.TempDir()`. On a `noexec` `/tmp` the scripts cannot run, and
   a shell skips them and finds the real sudo (layer 2 silently off, layers 1
   and 3 stay). `/run/user/UID` is not `noexec` by default.
3. **A user's own startup files** (`.zshenv`, `BASH_ENV`, `ZDOTDIR`) run in the
   updater and can reorder PATH (Oh My Zsh's `upgrade.sh` runs `zsh`, which
   reads `~/.zshenv`). The first-on-PATH rule is for archmaid's environment, not
   for what the updater's shell later does to it.
4. **git-repos.** `git pull` in a user-chosen repo runs that repo's config and
   hooks as the user: `core.fsmonitor`, `core.sshCommand`, `core.hooksPath`,
   `post-merge`/`post-checkout`, `credential.helper`, aliases, and the owner's
   `GIT_ASKPASS`/`SSH_ASKPASS`. The repo's `.git/config` is not fetched from the
   remote, so only someone who can already write the owner's files can plant
   it; and archmaid cannot disable all of git's exec points without breaking
   normal repos. Accepted: same trust as the owner's own `git pull`. Not
   added: `-c core.fsmonitor=false -c core.hooksPath=/dev/null` (it would stop
   a legitimate hook and cover only two of many).
5. **GUI forced exit** (second quit signal) skips the drop (see 3c); harmless: the ticket is keyed on the GUI process, which is gone.
6. **The `aur_helper` script and `Load` disagree on nested keys** (finding 8),
   harmless: only paru or yay by fixed path either way.
7. **`updaters.json` is the owner's own file**: a custom entry is code run as
   the user by design. Anything able to write it can run commands as the owner
   without archmaid.
8. **A root-owned child of a pacman hook outlives "Stop and Quit" (GUI, live
   run item 6, #332).** The stop sends SIGINT to the step's process group and
   SIGKILL after the grace. As the user it cannot signal a root process, and
   `sudo` forwards a signal to its direct child only (pacman). paru, pacman,
   sudo and the GUI are gone within 4 s, but a pre-transaction hook's child
   (the test's `sleep 120`, root's, parent 1) keeps running until it ends.
   1.0.3 behaved the same with topgrade: the same Driver (`Detach`, the
   group's SIGINT then SIGKILL) over the same `sudo topgrade` child. Not
   changed on purpose: killing pacman mid-transaction is itself risky, so the
   stop is not made harder. The GUI's quit dialog says only "The running step
   is stopped; what it already changed stays changed." It does not warn that
   stopping pacman mid-transaction can leave the database or the installed
   files half done; that warning is an open item (HANDOVER), not implemented.

## VM checklist (one list: #326's open items and this round's), for Dev 5

Reset the VM first (`run.sh --reset`). Each item: steps, then the expected
result. Everything goes through `vm.sh`.

1. **Pins accepted (#326 Q3).** Install yay, run Update system from the TUI
   (a real `yay -Syu`), then once more after `pacman -R yay` and installing paru
   (`aur_helper` unset): both exit 0; the log shows the full argv with the
   `--sudo <runtime dir>/.../sudo --sudoflags -A --pacman /usr/bin/pacman
   --config /etc/pacman.conf --makepkg ... --gpg ...` pins (paru also
   `--pacman-conf`); the password popup is archmaid's, nothing is drawn on the
   terminal. Repeat in the GUI (`--sudo /usr/bin/sudo`): the polkit/askpass
   dialog appears once, the update succeeds.
2. **No askpass (#329 6b).** TUI with `XDG_RUNTIME_DIR` unset (so no askpass
   server) and a usable ticket: the update's argv has `--sudoflags -n` and the
   update still works while the ticket lives; with `timestamp_timeout=0` it
   fails cleanly ("no ticket" refusal before the run, or sudo: a password is
   required), never a prompt.
3. **Ticket drop, TUI (#326 Q1).** Update system with one detected updater (a
   custom `argv:["sh","-c"...]` is refused; use a script `mytool` that runs
   `sudo -n true` by name and `/usr/bin/sudo -n true`): by name exits 126 with
   the deny message; the absolute one fails with "a password is required" (exit
   1), never succeeds and never prompts on the terminal. `sudo -n true` in the
   same terminal afterwards also fails (ticket gone), before and after quitting.
4. **Ticket drop, GUI (#326 Q1 / Dev 1's question).** With **no AUR helper
   installed**, Update system in the GUI (`sudo -A pacman -Syu` as the step
   child) plus an updater script that runs `/usr/bin/sudo -n true` through
   `exec` (no fork: a script whose last line is `exec /usr/bin/sudo -n true`,
   so sudo's parent is the GUI process): the updater's sudo fails ("a password
   is required"), exit 1, no dialog. Do it from the desktop launcher and from a
   shell. The same run with the drop step made to do nothing (a local build
   without it, if the tester wants the contrast) succeeds silently: that
   proves the drop is what stops it.
5. **Early end.** TUI and GUI: start Update system, give the password, abort
   during the AUR audit (before the update starts). `sudo -n true` in that
   terminal (TUI) fails afterwards.
6. **Close mid-run (GUI).** Close the window during the update: the update's
   process group is gone and no sudo runs afterwards.
7. **Refusal after the drop.** Nothing to run in the VM (needs a code change);
   covered by `TestRootStepAfterTheDropIsRefused`.
8. **flatpak-system, TUI (#326 Q2).** `flatpak update --system -y` with the
   system flatpak installed: no tty prompt, exit 0. Then `archmaid < /dev/pts/N`
   where N is a second terminal's pts (so stdin is not the controlling
   terminal): the Flatpak system step is **skipped** with "the terminal is not
   held" (before the fix it ran).
9. **flatpak-system, GUI.** The step runs, no polkit text agent starts
   (`/dev/tty` open fails with ENXIO), exit 0.
10. **The pinned sudo is the wrapper (6c).** In the TUI's real run, read the
    update's argv at the head of its entry in the run log (`update.log`, the
    line `$ yay -Syu ... --sudo ...`; #332 added it, `steps.Step.LogArgv`:
    before, the argv was visible only in `ps`): `--sudo` is
    `$XDG_RUNTIME_DIR/archmaid-askpass-*/bin/sudo`, not `/usr/bin/sudo` (the e2e
    cannot show it: its binary has a bare sudo and no wrapper). The line holds
    the argv only, never the environment.
11. **e2e shim sanity.** `/dev/tty` open from a step gets EBUSY in the TUI tape
    and ENXIO in the GUI run (the e2e's `SHIM_TTY_PROBE`).
12. **Config guard still bites.** Put `Sudo = /bin/true` in `~/.config/paru/paru.conf`,
    run Update system: the pin overrides it (update works) and the kept
    password is off for the run (the guard's notice).
13. **paru/yay build with sudo.** One AUR package whose `build()` runs
    `sudo -n true`: the dialog names the build chain, not the kept password
    (unchanged behaviour, `TestKeepOnlyTheUpdateHelper`).

# Round 4 (#336): the editor, JavaScript and terminal updaters (v1.2.0)

`npm-global`, `pnpm-global`, `tmux-tpm`, `vscode`, `vscode-insiders`,
`vscodium`, `vscodium-insiders` (`internal/updaters/registry_editors.go`).
All Root None, none `SudoByName`, all built by `Sudo.UserCommand` behind the
ticket drop like every updater; their argv and Gate argv pass
`rootlauncher.Find` and `Config.Validate` (`TestEditorUpdatersTable`). Sources
read through `gh api`, nothing run: npm/cli (`workspaces/config/lib/index.js`,
`lib/commands/{prefix,root}.js`), pnpm.io (`cli/update.md`, `cli/root.md`),
tmux-plugins/tpm (`bin/update_plugins`, `scripts/update_plugin.sh`,
`scripts/helpers/*`), microsoft/vscode (`resources/linux/bin/code.sh`,
`src/vs/code/node/cli.ts`, `src/vs/platform/environment/node/argv.ts`),
topgrade v18.0.0 `node.rs`, `tmux.rs`.

## What the new Gate does

`Gate.Check` (additive field in `updaters.go`) judges the probe's stdout after
`Pred`. npm and pnpm probe `npm root -g` and `pnpm root --global`
(the directory the update writes in; `-g` for npm because topgrade's
`--location` needs npm >= 8.11) and `globalDirCheck` decides:

1. the last stdout line must be an absolute path;
2. **resolve first, stat second**: the nearest existing parent of the path (npm
   makes `lib/node_modules` on the first install) goes through
   `filepath.EvalSymlinks`, and the resolved path is what is stat'ed. A symlink
   in `$HOME` to `/usr/lib/node_modules` is therefore judged as the root-owned
   directory it is (`TestGlobalDirCheck`, real symlink to `/usr/lib` in
   `TestGlobalDirCheckRealOwner`); a dangling link is "cannot be checked", not
   a reason to look at its parent;
3. skip when the resolved path is `/usr` or under it, whoever owns it;
4. skip when its owner is not the effective uid ("owned by root" / "another
   user"), or it is not a directory with the owner's write bit.

A skip is a `Result.Skip` with the fix in it: "global npm dir /usr/lib/node_modules
is under /usr, root's; set a user prefix (npm config set prefix ~/.local) to let
archmaid update it". On Arch the default prefix is `/usr`, so this is the usual
result and the expected one. No path in this code starts sudo; topgrade's
`use_sudo` has no equivalent. Tape `update-editors-npm-root` (npm's root says
`/usr/lib/node_modules`: skipped with the reason, `npm update` never called,
and it fails when the check is removed); `update-editors-npm-user` (a prefix
in the scratch home: the update runs, `sudo` by name exits 126).

## Findings

| # | Area | Finding |
|---|---|---|
| 1 | npm config can redirect the prefix | npm reads the prefix from the command line, `NPM_CONFIG_PREFIX`/`npm_config_prefix`, `~/.npmrc` and the builtin `<prefix>/etc/npmrc`; **a project `.npmrc` cannot set it** (`@npmcli/config` logs "prefix cannot be changed from project config", index.js:749). The Gate probe and the update run in the same cwd with the same user env (`UserEnv`, #329) and the same files, so they agree unless a process of the user's own edits `~/.npmrc` or the env between them (seconds apart). That is the user; it is not a path to root (see residual 2). The argv is not pinned with `--prefix` because the value is only known at run time and `Cmd` is data |
| 2 | symlink tricks | resolved before stat (above). A swap after the Gate (the directory replaced by a symlink to a root-owned one) makes npm write through it as the user: EACCES, a failed row |
| 3 | `code --update-extensions` stays headless | `shouldSpawnCliProcess` (`cli.ts`) lists `update-extensions`, so the launcher script `bin/code` runs `ELECTRON_RUN_AS_NODE=1 <electron> cli.js "$@"`: a Node process, no window, no display, no attach to a running instance (it works on the extensions folder). Arch's `code` (Code - OSS) and the AUR's `visual-studio-code-bin` both install `/usr/bin/code` from the same `code.sh` (`@@APPNAME@@` is the binary name, `code`; VSCodium's is `codium`), and the flag is in the shared `argv.ts:133` |
| 4 | `VSCODE_IPC_HOOK_CLI` | `code.sh` hands the call to a VS Code terminal's `remote-cli` when that variable is set (archmaid started from inside VS Code's terminal). The Cmd sets it empty (`VSCODE_IPC_HOOK_CLI=`, last value wins) so the plain CLI runs. The Gate's `--version` probe cannot set it; with the hook the version may come from the remote CLI or fail, and the entry is skipped with the reason, never run wrongly |
| 5 | tpm and no tmux server | `bin/update_plugins` says tmux "does not need to be started": every helper calls `tmux start-server \; show-environment -g TMUX_PLUGIN_MANAGER_PATH`, which starts a server, **reads the user's `tmux.conf`** (that is where tpm sets the variable) and lets the server exit when it has no session. So no Gate for a running server is needed. It exits 1 with "Tmux Plugin Manager not configured in tmux.conf" when tpm is not loaded by the config. The script sets `GIT_TERMINAL_PROMPT=0` for its own git calls; the Cmd sets it too |
| 6 | argv is a script path | `tmux-tpm`'s argv[0] is `<tpm>/bin/update_plugins`, found by stat in three places (`$TMUX_PLUGIN_MANAGER_PATH` only when absolute). `Build` returns nothing when it is gone, so `updaters.Binaries()` (the traps and shims) never lists a path; `tmux` is a Detect binary, trapped and shimmed |
| 7 | traps and shims | `npm`, `pnpm`, `code`, `code-insiders`, `codium`, `codium-insiders` and `tmux` are in `updaters.Binaries()`, so `testenv` traps them (`TestEveryUpdaterBinaryTrapped`), and `UPDATER_SHIMS` has them (`TestE2EUpdaterShimsMatchRegistry`) |

## Residuals (written down, not fixed)

1. **Lifecycle scripts run as the user.** `npm update -g` runs updated
   packages' `preinstall`/`install`/`postinstall` scripts, and `pnpm update -g`
   its allowed build scripts, as the user, under the deny dir, with no ticket:
   exactly what the user's own `npm update -g` does. A malicious package that
   gets published can run code as the user; it cannot reach root (residual 1
   of Round 3 applies: a password prompt, never silent root). Mitigation left
   to the user: `ignore-scripts=true` in `~/.npmrc`, pnpm's `onlyBuiltDependencies`.
2. **Gate then run is not atomic.** The prefix is judged at probe time. A
   redirect between the probe and the update (an edit of `~/.npmrc`, a swapped
   symlink, `NPM_CONFIG_PREFIX` in a different env) can only move the update to
   a directory the user can write, or to one it cannot (a failed row); it cannot
   write a root-owned directory as root, because nothing here is root. The
   check explains and prevents a pointless failed run; the boundary is the
   drop, as everywhere.
3. **The probes themselves are npm and pnpm runs.** `npm root -g` starts
   `node` and reads the user's npm config, plugins aside; it runs behind the
   drop with the user env like the updaters. An unusual `.npmrc` entry
   (`script-shell`, a registry) in archmaid's cwd takes effect in the probe and
   the update alike. Same trust as running `npm` there.
4. **Owner and mode are not the whole story.** ACLs, a read-only mount or
   immutable bit are not looked at: such a directory passes the Gate and the
   update fails with EACCES/EROFS (one failed row). Group- or world-writable
   user directories pass too (they are the user's).
5. **tpm runs the user's tmux config and plugin code.** `tmux start-server`
   executes `run-shell` lines and plugins' scripts from `tmux.conf`, and each
   plugin update is `git pull` plus `git submodule update` in the plugin's
   folder, which runs the repository's config and hooks as the user (residual 4
   of Round 3, git-repos). A `tmux.conf` that starts a session leaves a
   detached tmux server running after the step ends: not stopped by archmaid.
6. **Extension updates are third-party code.** `--update-extensions` installs
   new versions of the user's extensions from the marketplace (Arch's Code - OSS
   build uses whatever gallery its `product.json` names); they run only when
   the editor is next started, at the user's rights, as an update from the
   editor's own UI would. Whether Code - OSS exits non-zero when the gallery is
   not configured is not verified (VM item 4).
7. **Version gate is textual.** `--version`'s first line must start with
   `MAJOR.MINOR`; a wrapper or fork that prints something else is skipped with
   "did not print a version". The `-insiders` builds share the numbering.

## VM checklist, for Dev 5

Reset the VM first (`run.sh --reset`); everything through `vm.sh`. The VM
has no AUR helper work to do here: Update system is the entry point; the
updaters run after the drop. Install `npm`, `pnpm`, `tmux`, `git`, `code` (the
repo `code` package) with `pacman -S`; `yay` for the AUR `visual-studio-code-bin`
and `vscodium-bin` if wanted.

1. **npm on Arch's default prefix.** `npm root -g` prints `/usr/lib/node_modules`.
   Update system (TUI): the row "npm global packages" is **skipped** with the
   `set a user prefix (npm config set prefix ~/.local)` reason, `npm update` is
   not in the log, no password dialog, run outcome ok. Same in the GUI.
2. **npm in a user prefix.** `npm config set prefix ~/.local`, `npm i -g cowsay`,
   then `npm i -g cowsay@1.5.0` (an older version), Update system: the row runs
   `npm update --location=global`, `cowsay` is newer, `update.log` starts the
   entry with `$ npm update --location=global`; `sudo -n true` afterwards still
   fails. A postinstall package that runs `sudo -n true` by name fails with the
   deny message (126).
3. **npm symlink.** `ln -s /usr/lib/node_modules ~/.local/lib/node_modules`
   (with the user prefix set): the row is skipped, "under /usr, root's ... (resolved: /usr/lib/node_modules)".
4. **code.** With the repo `code` installed and an extension installed with an
   old version (`code --install-extension <id>@<old>`), run Update system from a
   shell **and** from the desktop launcher (GUI): the row runs
   `code --update-extensions`, **no window opens**, it exits, the extension is
   newer. Run it also from VS Code's integrated terminal (`VSCODE_IPC_HOOK_CLI`
   set): same result. Note the exit status when the marketplace is not
   reachable (offline VM): a failed row with output, not a hang (the Timeout is
   10 minutes). Check `code --version`'s first line (must be a bare
   `1.xx.y`).
5. **codium / code-insiders.** Only if installed: the same, and that
   `visual-studio-code-bin` (AUR) and the repo `code` are never both listed
   (one `code` binary).
6. **pnpm.** `pnpm setup`, `pnpm add -g cowsay@1.5.0`, Update system: the row
   runs `pnpm update --global`. Without `PNPM_HOME` (a fresh VM): the row is
   skipped with `"pnpm root --global" failed (exit 1)` (the pnpm message is in
   the log): confirm the wording is understandable.
7. **tpm.** `git clone https://github.com/tmux-plugins/tpm ~/.tmux/plugins/tpm`,
   a `~/.tmux.conf` with `set -g @plugin 'tmux-plugins/tpm'`, one more plugin
   line and `run '~/.tmux/plugins/tpm/tpm'`, `tmux` once and `prefix + I`, quit
   tmux. Update system with **no tmux running**: the row runs
   `~/.tmux/plugins/tpm/bin/update_plugins all`, exits 0 and prints
   `update success`. Check `pgrep tmux` afterwards: nothing left over. With a
   `tmux.conf` that has `new-session -d` expect a detached server left behind
   (residual 5).
8. **Nothing asks.** In every item above, no password popup, no text on the
   terminal under the TUI, and `sudo -n true` fails after the run.

# Round 5 (#343): review of the Lensfun, Go tools and GitHub skills updaters (v1.3.0)

`lensfun`, `go-tools`, `gh-skills` (`internal/updaters/registry_tier2.go`,
#341). All Root None, none `SudoByName`, built behind the ticket drop like every
updater. Read, nothing run: `/usr/bin/lensfun-update-data` and the lensfun
Python module (0.3.4, Python 3.14 here), nao1215/gup `internal/cmd/update.go`,
`internal/goutil/{paths,goutil}.go`, cli/cli `pkg/cmd/skills/update/update.go`,
`internal/skills/installer/installer.go`, `internal/skills/registry/registry.go`
(through `gh api`).

## Findings

| # | Entry | Finding |
|---|---|---|
| 1 | gh-skills: dirs | `scanAllAgents` walks every agent host's project dir (`<gitRoot>/<ProjectDir>`: `.claude/skills`, the shared `.agents/skills`, ...) and user dir (`$HOME/<UserDir>`; `$CLAUDE_CONFIG_DIR/skills` for claude-code). `gitRoot` is `git rev-parse --show-toplevel` of the **current directory**, or the cwd itself when that fails (outside git). It writes (swaps in the new skill folder, with a backup) only to the skill folders it found that carry GitHub metadata and whose repository id still matches; skills without metadata are skipped under `--all` |
| 2 | gh-skills: cwd | **Fixed.** archmaid's cwd was inherited, so started from a project with checked-in skills (`.claude/skills/<x>` installed by `gh skill install`) the updater rewrote that project's files, and without git it treated any directory as a project. The Cmd now has `InHome`: the Driver starts the child with `$HOME` as cwd (a step with a non-absolute `$HOME` fails and starts nothing). In `$HOME` the project and user folders are the same set (gh scans each path once), also when `$HOME` is itself a git repo (toplevel = `$HOME`), so no no-git directory is needed. Tests: `TestInHomeStepRunsInHome`, `TestInHomeStepRefusesRelativeHome` (fail without the fix), the table in `registry_tier2_test.go` |
| 3 | gh-skills: prompts, auth | With `--all` no prompt is ever shown (the only `Prompter` call is for metadata-less skills, guarded by `canPrompt && !All`), and stdin is `/dev/null`. It uses the gh token the way any gh command does (API reads: repository, ref, tree, blobs); it writes no auth state and no config. The Cmd now also sets `GH_PROMPT_DISABLED=1` and `GIT_TERMINAL_PROMPT=0` (the git call is only `rev-parse`) as the other gh and git entries do |
| 4 | gh-skills: risk and default | Kept **Risk low, on by default**, a judgement call. What it fetches is only what the user already installed, from the repository recorded at install, refused when the repository id changed (rename hijack), pinned skills skipped. It is the same trust as `gh skill update` by hand and as the plugin/extension updaters (Round 4, residual 6): a skill is text an agent reads and may run, but it takes effect only when the user starts that agent. A one-line caveat in the README row is not needed; residual 1 records it |
| 5 | lensfun: privilege | As non-root (`os.geteuid() != 0`) the script prints "updating user DB" and uses `lensfun.user_local_db_path/updates` = `$XDG_DATA_HOME/lensfun/updates`; no sudo, no pkexec, no subprocess. It reads `/usr/share/lensfun`, `/usr/local/share/lensfun`, `/var/lib/lensfun-updates` (only to compare timestamps) and writes (`rmtree`, `makedirs`, extract, `timestamp.txt`) only below `.../updates/version_N` |
| 6 | lensfun: download | Plain **HTTP** (`http://lensfun.sourceforge.net/db/`, `http://wilson.bronger.org/lensfun-db/`), no checksum or signature; `versions.json` may name up to 50 more base URLs (any scheme urllib knows). Extraction is `tarfile.extractall(directory)` of a `bz2` stream. On Python 3.14 (this machine) the default extraction filter is `data`, which refuses absolute paths, `..` escapes and links outside the target, device files and setuid bits; on 3.12 and 3.13 it only warns, and older Pythons extract anything, so a hostile mirror or a man in the middle could write anywhere the user can. Upstream behaviour is not changed (residual 2) |
| 7 | go-tools | `gup update` has no prompt (flags `-n -e -j -q`; no stdin read). It acts on `$GOBIN`, else `$GOPATH/bin` (from the env or `go env`: `~/go/bin` by default), as the user; with neither set it errors, it never falls back to a root path, and a `GOBIN=/usr/local/bin` can only be written if the user can. It runs `go install pkg@version`, which compiles downloaded module code but runs none of it at install time. Off by default, Risk medium, timeout 30 minutes bounded by the Step's `Timeout` (the process group is killed): right for a rebuild of every binary |
| 8 | README, e2e | The README rows match the entries; the custom example now uses `my-tool`. `run.sh` adds `gup` and `lensfun-update-data` to the shims, `SHIM_EXIT_lensfun_update_data=1` (exit 1 is a success) and checks `gup` never ran; `sudo` stays in `MUTATING`, the deny and the trap list are untouched (`updaters.Binaries()` now lists `gup`, `gh`, `lensfun-update-data`: `TestEveryUpdaterBinaryTrapped`) |

## Residuals (written down, not fixed)

1. **A skill is third-party instructions.** `gh skill update --all` pulls the new
   version of skills the user installed, from the same repository; the owner of
   that repository can change what an agent will do next time the user runs
   it. No code runs in the update itself, and none runs as root. `disabled`
   in `updaters.json` switches it off.
2. **Lensfun's download is unauthenticated HTTP.** A network attacker can
   replace the database (the data is XML read by lensfun) and, on Python
   before 3.14 (no `data` filter by default), write files as the user through
   tar path traversal. It cannot reach root: nothing here is root. On Arch's
   Python 3.14 the traversal is refused by the default filter (a failed row).
   archmaid does not patch the script; users on an older Python can switch the
   updater off.
3. **The cwd is only pinned for gh-skills.** `gup` (`go install pkg@version`
   ignores the cwd's `go.mod`, but `go env` reads `go.work` and `GOFLAGS` from
   it) and lensfun do not depend on it in a way that writes outside their
   targets.
4. **`gh` may be gh-skills-aware but old.** The Gate (`gh skill --help`) skips
   gh older than 2.90; nothing else is probed.

## VM checklist, for Dev 5

1. **gh-skills from a project.** Install gh >= 2.90, `gh auth login` is not needed
   for public repos. In a scratch git repo run `gh skill install <public
   repo> <skill> --scope project`, make the installed one outdated (edit
   `github-tree-sha` in its `SKILL.md`), start archmaid from that folder
   (shell and desktop launcher) and Update system: the project's skill is
   **not** touched; an outdated skill in `~/.claude/skills` is.
2. **lensfun.** Install `lensfun`, Update system: row "Lensfun lens database
   updated", `~/.local/share/lensfun/updates/version_*` written, nothing under
   `/var/lib/lensfun-updates`, no password dialog; offline, a failed row (exit 3).
