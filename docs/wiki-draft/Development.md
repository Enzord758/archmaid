# Development

For anyone who wants to build, test or contribute to archmaid. For installing
and using it, start at [[Home]] and [[Installation]]; for what the privileged
parts do, see [[Security-Model]].

## Repo layout

| Path | What it is |
|---|---|
| `cmd/archmaid/` | The terminal UI (Bubble Tea). A thin `main`; the screens live in `internal/tui`. Holds the end-to-end tapes in `e2e/`. |
| `gui/` | The GTK4/libadwaita front end (`archmaid-gui`). **Its own Go module** (gotk4 needs cgo and GTK), so the root build and gate never touch it. |
| `cmd/archmaid-helper/` | The small root helper, run through `pkexec` under a polkit policy (`packaging/polkit/`). Never setuid. |
| `internal/engine/` | The run logic as a state machine with no IO and no screens: user input and world results go in, events and effects come out. Both front ends build on it. |
| `internal/driver/` | The real driver for the engine: carries out its effects (child processes, privilege, logs) and streams its events. The GUI talks to it; the TUI drives an engine session directly. |
| `internal/steps/`, `internal/actions/` | The menu as data. An action either expands into a queue of steps or first looks at the system and reports a typed discovery. UI-free. |
| `internal/*` (others) | `privilege`, `proc`, `helperclient`, `logstore`, `audit`, `report`, `downloads`, `testenv` and so on. |
| `packaging/dms/` | The DankMaterialShell widget (QML plus a small JS state reader) and its tests. |
| `packaging/arch/` | The `PKGBUILD` (split package) and its README. |
| `packaging/polkit/`, `packaging/systemd/` | The polkit policy and the updates-check timer and service. |
| `scripts/` | The gate (`check.sh`), coverage tools, the state guard. |
| `docs/` | Maintainer docs: handover, testing, design notes. |

Layering is enforced by the gate: only `internal/tui` may import charmbracelet,
and nothing under `internal/` may import gotk4.

## Building

You need Go (the module says 1.25) and, for the GUI, `gtk4`, `libadwaita`,
`libgirepository` and `pkgconf`.

```sh
make            # = make gate: the full local check, see below
./install.sh    # builds and installs the TUI only, under ~/.local (no root)
./install.sh --uninstall
```

`install.sh` installs just `~/.local/bin/archmaid`. For everything else (the
GUI, the root helper with its polkit policy, the DMS widget, the updates
timer) use the package:

```sh
cd packaging/arch
makepkg -si          # builds archmaid-git and archmaid-gui-git
```

`packaging/arch/PKGBUILD` is one split package built from one checkout.
Install the two packages together, from the same build: the GUI runs the same
root helper as the TUI. A cold build of the GUI takes several minutes (gotk4).
To build a local checkout instead of the remote, see the header of the
PKGBUILD and [packaging/arch/README.md](https://github.com/Enzord758/archmaid/blob/main/packaging/arch/README.md).

## Tests: the ground rules

archmaid runs privileged commands (`sudo`, `pkexec`, `pacman`,
`yay`, `systemctl`, `flatpak`) on its owner's own machine, so a test must never reach the
real ones. Every test package therefore runs under `internal/testenv`:

```go
func TestMain(m *testing.M) { os.Exit(testenv.Run(m)) }
```

`testenv.Run`:

- points `HOME` and the `XDG_*` directories at a fresh temp dir;
- puts **traps** first on `PATH` for the privileged and system-changing tools
  (`su`, `sudo`, `pkexec`, `runuser`, `faillock`, `pkttyagent`, `topgrade` (nothing runs it any more; the trap stays),
  `yay`, `paru`, `pacman`, `paccache`, `systemctl`, `journalctl`,
  `systemd-tmpfiles`, `hyprpm`, `flatpak`, `fwupdmgr`, and every program of the updaters registry, `dms` and `gh` too; `git` and `zsh` are allowed, their updater commands asserted and never run). A trap logs its call
  and the package fails. Even read-only calls are trapped: a test must not
  depend on the machine's packages or units. A test that needs one of these
  puts its own shim first on `PATH`;
- checks afterwards that the real state folder (`~/.local/state/archmaid`) was
  not touched, using a recursive snapshot;
- kills, and fails the package on, any process a test left running.

Why so strict: a wrong password through the real `su` costs a `pam_faillock`
failure, an unshimmed test once ran the real `topgrade`, and the app prunes old
run folders in the real state directory. Full details are in
[docs/TESTING.md](https://github.com/Enzord758/archmaid/blob/main/docs/TESTING.md).

### The checks

```sh
./scripts/check.sh   # the gate (make gate / make all)
make e2e             # end-to-end tapes
make gui-test        # the GUI module, incl. headless display tests
```

- **`./scripts/check.sh`** runs `go test -race -count=3` on the root module
  (TUI and helper), `go vet`, `gofmt`, the layering check and the coverage
  floors, and compares the real state folder before and after. Every commit
  should pass it.
- **`make e2e`** drives the real TUI binary in a pty with
  [VHS](https://github.com/charmbracelet/vhs) (needs `vhs`, `ttyd`, `ffmpeg`),
  under `--dryrun`, with every external command shimmed and `HOME` and the XDG
  directories in a scratch dir.
- **`make gui-test`** builds, vets and tests the `gui/` module, then runs the
  display tests on a private headless display: GTK's Broadway backend against
  `gui/scripts/nullbroadway`, a display server that shows nothing and listens on
  one Unix socket only. No window ever opens on a desktop and no compositor is
  needed. It needs `gtk4`, `libadwaita`, `gcc` and `dbus`.

Never run `archmaid`, `archmaid-gui` or `archmaid-helper` against your real
environment to "see what happens"; learn behaviour from tests, the e2e
harness, or by reading the code.

### The coverage floor

The gate fails if coverage of the core (`cmd/archmaid` plus `internal/...`,
without the test-only helper packages) drops below the floor set at the top of
`scripts/check.sh` (`MIN_TOTAL`, currently 96.6 %), or if
`internal/privilege/askpass.go`, which handles the sudo password, drops below
its own floor (`MIN_ASKPASS`, 93 %). When coverage rises, raise the floor in
the same commit; never lower one to make a change pass. Code that cannot be
reached by tests is listed with a reason in
[docs/coverage-exempt.md](https://github.com/Enzord758/archmaid/blob/main/docs/coverage-exempt.md).

## CI

The GitHub Actions workflows (`.github/workflows/`) are **manual-only**
(`workflow_dispatch`): nothing runs on push or pull request. After the local
gate, the maintainers run the full CI (core, e2e, GUI and benchmark jobs) in a
disposable Arch VM on a clean install, and that is the CI of record. A real
Full Cleanup, sudo/faillock behaviour and the polkit prompts are only ever
tried inside that VM. If your change needs a live check, describe the steps in
your pull request and a maintainer will run them.

## Safety rules for contributors (and agents)

The short version of [CLAUDE.md](https://github.com/Enzord758/archmaid/blob/main/CLAUDE.md),
which binds the AI agents that work on this repo too:

1. Don't start archmaid, archmaid-gui or archmaid-helper against your real
   environment (not even `--help`); inside tests, use the shims.
2. Don't run privileged or system-changing commands to "check" something.
3. Write only inside your checkout and temp dirs; leave `~/.local/state/archmaid`
   and your desktop session alone. Run GUI tests headless, through the make
   targets.
4. Bound any load generator with `timeout`, and make sure nothing you started
   is left running.
5. New tests follow the ground rules above and sit at the lowest layer that can
   prove the behaviour. A fix comes with a test that fails before it and passes
   after.

## Deeper docs

- [docs/HANDOVER.md](https://github.com/Enzord758/archmaid/blob/main/docs/HANDOVER.md):
  the code map, decisions not to undo, landmines (privilege, downloads, audit,
  the step queue) and open items. Read the landmines before touching those areas.
- [docs/TESTING.md](https://github.com/Enzord758/archmaid/blob/main/docs/TESTING.md):
  the test strategy, ground rules, recipes, the coverage map and the gate.
- [docs/dms-widget.md](https://github.com/Enzord758/archmaid/blob/main/docs/dms-widget.md):
  the DMS widget; see also [[DMS-Widget]].
- [CHANGELOG.md](https://github.com/Enzord758/archmaid/blob/main/CHANGELOG.md):
  what changed in each release.
