# archmaid (TUI)

The archmaid app: a [Bubble Tea](https://github.com/charmbracelet/bubbletea) TUI
for Arch maintenance — `btop`/`wiremix`-style, an event loop that redraws as
state changes, rather than a scripted sequence of prompts.

All twelve menu entries are implemented (the nine actions, Exit included, and
the TUI's own System health, Held updates and Updaters), with a `--dryrun` mode to exercise it
safely end to end. It grew out of a gum bash script (now retired); the sections
below explain the design that replaced it.

## Why a TUI (not a gum script)

`gum` is built for scripted flows: ask, run, print, repeat. A real TUI needs an
event loop that redraws panels as state changes — live command output, a status
header that updates on its own, keyboard navigation between views. That's an
architectural difference bash/gum can't cross, so it moves to Go + Bubble Tea
(the same toolkit `gum` itself is built on, so the Tokyo Night styling carries
straight over via `lipgloss`).

## What it does

- **The Elm-style model/update/view loop**, split across `model.go` (state),
  `update.go` (`Update`/`handleKey`), and `view.go` (`View` + renderers) —
  twelve screens: menu, password, confirm, running, summary, log-category
  picker, log pager, notice, discovery spinner, services multi-select,
  abort-confirm, and the AUR-audit report. The summary screen shows the
  run report (`summary.go`, from `internal/report`): packages upgraded,
  installed and removed, the space each cleaning step freed, what the package
  cache still holds, and what needs the user (a restart, new `.pacnew` files,
  a high AUR finding).
- **Live streaming command output** (`tasks.go`) — the whole point. A command's
  combined stdout/stderr streams into a scrollable viewport line by line while a
  spinner runs, instead of gum swallowing it and dumping a pager afterward. One
  ordered channel (line messages, then a single done message) keeps output and
  exit status race-free; `waitForStream` pumps it through `Update`.
- **A live checklist** of steps with per-step status (pending/running/ok/failed/
  skipped), mirroring `start_msg`/`end_msg`/`fail_msg`.
- **A cascade-aware orphan-removal confirm** — `pacman -Rns` recursively drops
  a removed package's own now-unneeded dependencies (`-s`), so the real removal
  count can run well past the direct orphan list. Full Cleanup looks for
  orphans in a read-only in-process step after the update (`findOrphans` in
  `internal/actions`: `pacman -Qdtq`, then a `pacman -Rs --print` preview), which
  inserts the removal step right behind itself only when it finds any; the
  confirm shows both counts when they differ, instead of only the direct
  count.
- **In-TUI sudo authentication** — a masked (`•`) `textinput` collects the
  password inside the alt-screen and pipes it to `sudo -S -v`, which caches the
  credential so the queue's later `sudo` calls run without prompting (a 60s
  keep-alive maintains it during long runs). It probes `sudo -n -v` first and
  skips the prompt when credentials are already cached. Wrong passwords are
  reported inline with a remaining-attempts count; after three failures it gives
  up, skips the sudo-requiring steps, and logs each as `SKIP: …`. If anything
  needs to re-authenticate mid-run, `SUDO_ASKPASS` routes the prompt back into
  the TUI as a popup (`internal/privilege`) — nothing can ever prompt on the raw
  terminal. The password is passed straight through, never stored or logged.
  The TUI drops its sudo ticket on exit (`sudo -k`, after q, a signal or
  an error; not in a dry run, which primes none): your next manual `sudo` in
  that terminal asks again.
- **A self-updating status header** via `tea.Tick` (disk/RAM/cache), the thing
  gum couldn't do without redrawing everything by hand.
- **Dynamic actions** with an async, read-only discovery pass on a spinner
  screen: repair broken packages (`pacman -Qkq`), delete old downloads
  (entries whose ctime is 30+ days old, named in the confirm, re-checked and
  removed in-process through an `os.Root`), and a **multi-select**
  (`screenServices`) of enabled-but-inactive services to disable: `systemctl list-units --all --state=inactive` plus one batched `is-enabled` (no `list-unit-files`, which costs ~430 ms; templates, instances and `●` not-found rows are dropped). "Nothing to do" routes to a notice.
- **AUR audit** (`internal/audit`, glue in `audit.go`) — a read-only check of the foreign packages
  (`pacman -Qqm`) against the AUR RPC, aimed at the adopt-an-orphan-then-push
  takeover pattern. Flags: **adopted / maintainer changed / co-maintainer
  added** since the last audit (high severity — a co-maintainer can push to the
  package just like its maintainer; the RPC only exposes the *current*
  maintainer and co-maintainers, so this diffs against a snapshot the previous
  audit saved to `~/.local/state/archmaid/aur-maintainers.json`; the first
  audit just records the baseline, and so does the first audit after upgrading
  from a version that didn't record co-maintainers, for those), a removed
  co-maintainer, orphaned, pushed to within 72h, flagged out of date, 0 votes,
  and not on the AUR at all (locally built `-debug` companions are ignored). It
  makes archmaid's only network call, never changes the system, and results
  also land in the `AUR audit` log category. A dry run reads the snapshot but
  doesn't advance it. **Full Cleanup and Update system run it as their first
  step**, directly in front of the update: a high-severity finding puts a
  confirm naming the package(s) in front of the update (defaults to No;
  declining skips only the update, and in Full Cleanup the rest of the
  cleanup runs). A maintainer change or added co-maintainer is only
  recorded once accepted (that confirm, or `a` on the audit report), so until
  then it's flagged on every audit; an unreadable snapshot is flagged high
  too, never treated as a first audit. An unreachable AUR fails that step
  but doesn't gate anything. The 72h window matches the yay cooldown hook in
  `~/.config/yay/init.lua` (holds back AUR upgrades pushed to in the last 72h,
  logged to `~/.local/state/yay/cooldown.log`; `YAY_NO_COOLDOWN=1` bypasses it).
  That hook lives in the dotfiles, not in this repo — archmaid's Full Cleanup
  runs the AUR helper unattended (`yay -Syu --noconfirm`), so the hold has to be helper-side
  (that hook is yay's; paru has none, and its AUR updates all count as eligible).
- **System health** (`health.go`) lists `internal/health`'s eleven checks (look rows first, then System, Packages, Hardware; `?` for unknown, greyed when ignored). They run in a command off the UI loop (`healthRun`, a seam) with a spinner; only the newest run's result is taken. `c` copies the row's command through OSC 52 and prints it, `o` prints the link (no browser is ever started), `i`/`u` ignore and undo through `health.IgnoreStore` (left alone under `--dryrun`), `r` re-runs.
- **Held updates** (`held.go`) shows `internal/held`: the cooldown-held AUR updates (only while `updates-cache.json` is under 24 h old) and the packages the AUR audit holds. It prints `<helper> -S <package>` for the user to run after reviewing the PKGBUILD, and never installs anything itself.
- **Updaters** (`updaters_screen.go`) lists the updaters that run after the system
  update (`internal/updaters`: Flatpak user and system, Oh My Zsh, DMS plugins, git
  repositories, GitHub CLI extensions, plus the custom entries of
  `~/.config/archmaid/updaters.json`): one row per detected updater by category with
  a switch (space), a risk tag and "asks polkit" where the tool asks polkit itself,
  a collapsed "Not installed" group with the reason, the git repositories (add by
  typed path, `x` removes), `r` to rescan and `s` to save. Custom entries are
  read only here. A config that can't be read is shown as the error it is and
  nothing is written over it.
- **Abortable steps** — ctrl+c while a step runs opens a confirmation; confirming
  sends the child SIGINT (sudo relays it to the real command) and returns to the
  menu, rather than quitting. A child that ignores SIGINT is force-killed
  (SIGKILL) after a grace period. Steps stay in the TUI's session (no
  `Setsid`): sudo tickets are keyed to the tty and session, so one primed
  ticket covers every step. The root helper (`cmd/archmaid-helper`) does the
  opposite on purpose (it is root through pkexec and runs no sudo); see
  [`HANDOVER.md`](../../docs/HANDOVER.md) → landmines before changing either.
- **Floating popups** — the prompts (password input, confirm/abort two-button
  dialogs, notices) render as bordered boxes composited over the current screen
  via an ANSI-aware overlay (`overlay.go`), not full-screen takeovers, so the
  running checklist stays visible behind an abort dialog.
- **Category-split, mostly-failures logging** (`log.go`): each run gets its own
  timestamped directory, `~/.local/state/archmaid/<YYYYMMDD-HHMM>/` (a
  user-writable dir — no root/system setup), holding one file per category —
  `update.log` (older runs: `topgrade.log`), `orphans.log`, `cleanup.log` (the default bucket for
  everything else). Ordinary steps only log on failure; the update, the AUR
  audit, and steps that remove or overwrite something (orphan removal,
  cache/temp/log wipes, service disabling, downloads/repair cleanup) log their
  outcome even on success, and a `SKIP` entry when declined, so
  what a destructive step actually did stays auditable without digging through
  `pacman`'s own log. Only the newest 5 run directories are kept — the oldest
  goes when a real run writes its first entry, never at startup. "View log" picks a category before opening the pager.
  Dry runs log everything to a single reused `~/.local/state/archmaid/dryrun/`
  slot instead.

## Dry run

`go run ./cmd/archmaid --dryrun` (or `./archmaid --dryrun`; it goes with every action flag too, e.g. `archmaid -fc --dryrun`) makes every mutating step *report what
it would do* instead of running it, logs **every** step (not just failures) to
`~/.local/state/archmaid/dryrun/<category>.log`, and skips sudo entirely. Read-only
discovery still runs, so the menus show real data. A `[dry-run]` tag appears in
the header. This is the safe way to exercise the whole UI.

## Command line

`archmaid` with no action flag opens the TUI. With an action flag (v1.4) it runs that menu action
straight in the terminal with no TUI, line by line (`internal/cli`): it prints the plan (root steps
marked), asks each question on one line (`[y/N]`, a numbered list for a pick, the password without
echo), streams the output and ends with a summary and the run's log folder. Only one action per
call. `archmaid --help` prints the same list.

| Flag | Action |
| --- | --- |
| `-fc`, `--full-cleanup` | Full Cleanup |
| `-u`, `--update` | look for updates and list them, like `apt update`; installs nothing (below) |
| `-ug`, `--upgrade` | install the updates: the "Update system" action, like `apt upgrade` |
| `-cc`, `--clear-caches` | Clear caches |
| `-rp`, `--repair` | Repair broken packages |
| `-dd`, `--delete-downloads` | Delete old downloads (`--downloads <dir>` goes with it) |
| `-ds`, `--disable-services` | Disable unused services |
| `-aa`, `--aur-audit` | Audit AUR packages |
| `-l`, `--log [<category>]` | print the newest run's logs, every category under a header, or only one |
| `-p`, `--pause` | after the action print "Press Enter to close" and wait |

Each short flag is one token (`-fc`, not `-f -c`). Two action flags in one call is an error (exit
2); the same one twice is harmless. `--dryrun` goes with every action (with `-l` it reads the
dry-run log); `--downloads <dir>` goes with `-dd` and the TUI; `--pause` needs an action.
`--health-report`, `-h/--help` and `--version` are unchanged.

- **Terminal.** Every action but `-u` and `-l` refuses to start unless stdin is a terminal
  (explains why, exit 2), because it asks questions and may need your password.
- **`-u` is read-only.** It runs the widget's update check (`packaging/systemd/archmaid-updates-check`:
  `checkupdates`, which syncs a temporary database of its own, and the AUR helper's `-Qua`),
  as you, waits up to 120 s, then prints the repo updates as `name from -> to`, the AUR updates (held
  ones marked with their age and "younger than yay's cooldown") and a count. It never runs `pacman -Sy`
  (a sync without an upgrade is Arch's partial-upgrade trap, and needs root). It refreshes the
  widget's count too. A cache from an earlier check is never shown as fresh (the `checked` time must be
  from this run). Flatpak, npm and the other updaters have no read-only check yet: `-u` covers
  repositories and AUR. If the script is missing, fails or times out, it says so and exits 1.
- **`-l` only reads** and may be piped. The category ids are `logstore`'s: `update`, `topgrade`,
  `orphans`, `cleanup`, `packages`, `audit`, `services`, `repair`, `downloads`, `auraudit`,
  `pkgcache`; an unknown one is an error that lists them.
- **Ctrl+C** asks "Stop the run?" (No is the default; while a root step runs it adds the pacman
  warning); a second Ctrl+C at the question stops the run.
- **Colour** only when stdout is a terminal and `NO_COLOR` is unset.
- **Exit codes:** 0 done, 1 a step failed (or `-u`'s check failed), 2 bad command line or no terminal,
  130 stopped by you.

The GUI's counterpart of `-fc` is `archmaid-gui --confirm fullcleanup`.

## Downloads folder

"Delete old downloads" cleans the first of these that is an existing folder:
`--downloads <dir>`, `$ARCHMAID_DOWNLOADS`, `XDG_DOWNLOAD_DIR` from
`$XDG_CONFIG_HOME/user-dirs.dirs`, `~/Downloads`, `~/Download`. Symlinks are
resolved first, and every candidate but the flag must lie strictly inside
`$HOME` — `$HOME` itself (e.g. `XDG_DOWNLOAD_DIR="$HOME/"`), `/` and anything
above `$HOME` are skipped. The flag may point outside `$HOME` but is still
refused for `$HOME`, `/` or an ancestor, and a bad flag is reported rather than
skipped. The confirm names the folder it picked.

## Design lineage (from the original gum script)

| the old gum script | here |
| --- | --- |
| `run_task` (gum spin + tempfile) | `runStep` + `waitForStream` streaming |
| `start_msg`/`end_msg`/`fail_msg` | `stepState` + `checklist()` |
| `sudo -v` priming | in-TUI masked prompt (`screenPassword`, `authSudo`) |
| `gum confirm` | `screenConfirm` |
| `gum choose` menu / service multi-select | `screenMenu` / `screenServices` |
| `view_log` + sed colouring | `screenLog` + `lipgloss` styles |
| `system_status` | `systemStatus` + `refreshStatus` tick |

## Status

The app is feature-complete. Open items and the decisions not to undo are in
[`HANDOVER.md`](../../docs/HANDOVER.md); test gaps are in [`TESTING.md`](../../docs/TESTING.md) →
Known gaps.

## Install

To install as a launchable app (binary + icon + `.desktop` for rofi), use the
repo-root installer — see [`../INSTALL.md`](../INSTALL.md):

```sh
cd ..            # repo root
./install.sh
```

## Build & test

Needs Go (`pacman -S go`).

```sh
cd ../..        # repo root: the Go module root
go mod tidy   # resolve the dependency graph + go.sum
go build -o archmaid ./cmd/archmaid
go test ./internal/tui ./cmd/archmaid  # unit tests: dry-run safety, sudo retries, screen routing
go run ./cmd/archmaid --dryrun
```

See [`docs/TESTING.md`](../../docs/TESTING.md) for the full test plan and how to drive the TUI headlessly.

## Logs

Logs live in `~/.local/state/archmaid/` — a user-writable dir, so there's no
install-time or root setup. One timestamped directory per run, holding
`update.log` (`topgrade.log` in runs from before 1.1.0) / `orphans.log` / `cleanup.log` (failures only, plus any
destructive step's outcome even on success) and `audit.log` (every AUR audit), and a single reused `dryrun/`
directory for `--dryrun` runs. Only the newest 5 run directories are kept
(the current one included); the oldest goes when a real run writes its first
entry, never at startup.
