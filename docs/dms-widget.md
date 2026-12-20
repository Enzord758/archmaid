# DMS widget plugin (P7): design

Status: **implemented (P7)** as described in "Implementation as built" below; the
rest of this file is the original design, kept for the data contract (section 3).
Where they differ, the "as built" section wins. Nothing here changes the TUI or helper.

## Implementation as built

The widget **reads the state files directly**; there is no `archmaid status`
subcommand (sections 2 and 3 describe that older design). It reads, never writes,
`~/.local/state/archmaid/` (a fixed path, like archmaid's and the GUI's; `XDG_STATE_HOME` is not honoured):

| File | Writer | Fields the widget uses |
|---|---|---|
| `last-run.json` | `internal/logstore` | `v`, `action`, `finished`, `outcome` (`ok failed aborted cancelled incomplete`), `steps_failed`, `steps_refused`, `dry_run`, and, when the run had something to report (added within v1, absent in older files), `summary{upgraded, aur, freed_bytes, attention[]}` (read by `state.js` as `summary`, null when absent; the popout shows it under LAST RUN, see below) |
| `audit-state.json` | `internal/audit` | `v`, `checked`, `packages`, `high[{pkg,reason}]` |
| `health.json` | `archmaid --health-report`, `archmaid-updates-check`, the GUI | `v` (1), `at` (RFC 3339 UTC), `attention` (checks in state look), `checks` (at most 16: `id`, `title`, `state` ok, look, unknown or ignored, `detail`); the Health row. Older than 2 h shows its age, older than 3 days, missing or damaged is "Not checked yet" (docs/design/health.md) |
| `updates-cache.json` | `archmaid-updates-check` | `v` (1, 2 or 3), `count` (repo + AUR past the cooldown), `repo`, `aur` (null = unknown), `aur_held` (AUR updates younger than 72 h), `checked`, and from v3 `packages` (the pending updates, at most 200: `name`, `from`, `to`, `src` repo or aur, AUR also `held` and, when readable, `age`; absent = no list) |

Files: `packaging/dms/archmaid/` (`plugin.json`, `ArchmaidWidget.qml`,
`state.js` = all parsing and decisions, no I/O), `packaging/systemd/archmaid-updates-check`
(script) and `packaging/systemd/user/archmaid-updates-check.{service,timer}`.

**Pill**: icon `cleaning_services` plus the pending count (hidden at 0 or unknown).
Tint: error colour (red) for an unacknowledged high AUR finding or `outcome: failed`;
warning (orange) for `incomplete` (root steps refused), `aborted`, `cancelled`, or a last
run older than 14 days; dimmed when no file is readable. **Popout** (draft A "Headline", owner-approved;
DMS's chrome, DMS's palette for everything but the state):

- **Hero**, the only box with corner marks: the kicker "LAST RUN · 2 H AGO", the headline in the
  state colour, a sub line, and up to 3 attention lines. `state.js hero()` decides: the headline is
  the worst issue (a failed run before AUR warnings: "Last run failed", "2 AUR warnings", "No
  cleanup for 16 days"), else the run's first `summary.attention` item ("Restart recommended"),
  else "N updates waiting", else "Everything is up to date"; "No data yet" with no file at all.
  The sub line carries what the headline does not ("1 step failed · 2 AUR warnings",
  "10 updates waiting · 2 held", "Update check is 5 days old", "Cleaned 2 h ago, nothing
  pending"); the attention lines are the run's other attention items plus the first high AUR
  finding, and never repeat the headline.
- **State colours** are fixed Tokyo Night constants, ok `#9ece6a`, warn `#e0af68`, danger
  `#f7768e`, and a darker set on a light theme (`#3d6114`, `#75510c`, `#a91d36`, the GUI's light tokens, each at least 4.5:1; `statecolours_test.go` reads both files), chosen by
  `Theme.isLightMode` (DMS's own flag, checked in DMS's `Common/Theme.qml`). Everything else
  (text, surfaces, primary, the buttons) is the DMS palette.
- Under the hero the run's numbers in mono ("47 upgraded · 3.1 GiB freed"), then three compact
  rows, each a label, a value that **elides** (text never wraps mid-phrase) and an outlined mono
  end tag: **Last run** (the action's name; `OK`, `FAILED`, `INCOMPLETE`, `ABORTED`,
  `CANCELLED`, `NOT AUTHORISED`), **Updates** ("9 repo · 1 AUR · 2 held", tag "10 NEW": the
  count excludes the held updates, as the script's `count`; `UP TO DATE`; `STALE` and "Unknown"
  past 3 days) and **AUR** ("29 audited · 8 h ago", tag `NO HIGH`, or the first finding and
  "2 HIGH"). Then two buttons: Run Full Cleanup (primary), Log folder.
- **The update list** (inline expand): the Updates row is a button only when a list exists
  (updates-cache `v:3` with a non-empty `packages`, inside the 3-day window; a v1/v2 file, a v3
  file without `packages` or a stale one has no chevron and does not react). Click, or
  Enter/Space when the popout has keyboard focus, unfolds a `ListView` under it: a "checked 17
  min ago" header, sticky section headers **Repo**, **AUR**, **Held · cooldown 72 h**, rows
  (name elided, `from → to` in mono, an outlined tag), at most 8 rows tall and then it scrolls,
  and a footer "and N more not shown" when the file listed fewer than it counted (`more` =
  repo + aur + aur_held minus listed; the writer caps the list at 200). Repo puts the
  restart-worthy packages first (tag `restart`), then by name; AUR held ones carry `held 1d9h`.
  The restart rule is `state.js isRestartPkg`, a mirror of `internal/report.IsRestartPkg` (the
  systemd, mesa and nvidia family minus nvidia-settings/-prime; a kernel is not in it, so the list also tags `linux` and `linux-<flavour>` by name via `isKernelPkg`, not headers, docs, firmware or tools);
  `packaging/dms` runs a table of names through both and fails on a difference. Rows are
  read-only and open nothing. The open state resets whenever the popout closes. Every
  delegate is `Text.PlainText`, and `state.js` validates each package entry again (name,
  versions, `src`, `held`, `age`), because the file is user-writable. The popout is
  content-sized, so it grows by up to about 270 px while the list is open.
Bar only: no control-center tile.

**Robustness**: a missing, empty, torn, wrong-`v` or wrongly typed file parses to "no
data", never an error; unknown fields and unknown outcomes are ignored (`unknown`); a
dry-run record is ignored. `last-run.json` is one record overwritten per run, so the
14-day rule measures the age of the last run of any kind; after a failed or incomplete
run the outcome warning stands in for "last successful cleanup" (not recoverable from
one record). A pending count older than 3 days is shown as unknown. Files are re-read
every 60 s for the pill (the writers replace files by rename) and on every popout open,
so the popout always shows the files as they are.

**Run Full Cleanup** starts `archmaid-gui --confirm fullcleanup` (the GUI opens on Full Cleanup's confirm dialog, nothing runs before Proceed) if it is on PATH; otherwise `$TERMINAL -e
archmaid` (`$TERMINAL` may carry arguments, split on spaces, never a shell); if
`$TERMINAL` is empty, `xdg-terminal-exec archmaid`; if that is missing too, the popout
says "Set $TERMINAL ..." and nothing starts. Note that DMS only sees `$TERMINAL` if it is
in the session environment (for example `~/.config/environment.d/` or the compositor's
env), not only in a shell rc. Authentication happens in the app, never in the widget.

**Refresh after a run**: when a real run whose update step started ends (Full
Cleanup or Update system, TUI or GUI; completed, failed or aborted; not a dry run, a
declined gate or an abort before the update), archmaid runs `systemctl --user restart
--no-block archmaid-updates-check.service` once (fallback: the script itself, detached and
niced), so UPDATES shows the new count within seconds instead of up to 30 min. The widget
needs nothing for it: it already re-reads `updates-cache.json` when the file is replaced.

**Pending updates**: `archmaid-updates-check.timer` (systemd USER timer, no root, no
sudo) runs `archmaid-updates-check` 3 min after the session starts and then every 30 min
(+ up to 5 min random delay, Nice 19, idle IO). The timer is monotonic, so `Persistent=`
does not apply (it needs `OnCalendar=`); a missed run just happens at the next start-up
or interval. The script runs `checkupdates`
(pacman-contrib; own temporary db, needs `fakeroot` but no root) for the repos and, when
yay is installed, `yay -Qua </dev/null` (a query as the user, no sudo, 120 s timeout) for
the AUR, and writes `updates-cache.json` (0600, atomic) **in the archmaid state dir**:

```json
{"v":3,"count":10,"repo":9,"aur":1,"aur_held":2,"checked":"2026-10-11T17:55:00+02:00",
 "packages":[{"name":"linux","from":"7.3.1-1","to":"7.3.2-1","src":"repo"},
             {"name":"zen-browser-bin","from":"1.17.2-1","to":"1.17.3-1","src":"aur","held":false,"age":"3d4h"},
             {"name":"spotify","from":"1.2.74-1","to":"1.2.76-1","src":"aur","held":true,"age":"2d4h"}]}
```

`packages` (schema v3) lists the repo lines first (checkupdates order), then the AUR
lines (the AUR helper's order), at most 200 in all, cut from the end; there is no `truncated` field,
the widget works "N more not shown" out from the counts. AUR entries always have `held`
(the same test as the counts: no readable age tag = held); `age` is there only when the
tag is readable. Only allow-listed text is ever printed: `name` `^[A-Za-z0-9@._+-]{1,64}$`,
`from`/`to` `^[A-Za-z0-9._+:~-]{1,48}$`, `age` `^[0-9]+[dhms]([0-9]+[dhms])*$`. A line
that fails that, or is not exactly `name old -> new`, is left out of `packages` but still
counted, so a hostile package name can neither break the JSON nor reach the widget. If
the list cannot be built the counts are written without `packages`: the widget shows no
list. The file is far below 1 MiB.

`count` (and the bar pill) = `repo` + `aur`. yay's cooldown hook holds back AUR
upgrades pushed less than 72 h ago during `yay -Syu`, but `yay -Qua` does not apply it,
so the script does: each listed update ends in an age tag (`[1d9h]`, `[3d]`, `[6h54m]`;
yay's `FormatAgeTag`, the time since the AUR package's LastModified, truncated to
minutes and two units, so never more than the real age). Age >= 72 h counts in `aur`,
younger ones in `aur_held`, and a line without a tag counts as held. The 72 h is
`COOLDOWN_HOURS` in the script, kept equal to `audit.Cooldown` by a test. `aur` and
`aur_held` are `null` when yay is missing or its check failed (exit 1 with a message on
stderr, any other status, timeout); the repo count is still written. `yay -Qua` exits 1
with nothing on stderr when there are no updates. When `checkupdates` fails (offline) the
old file stays. The popout reads "9 repo · 3 AUR (2 held, <72h) · checked 5 min ago"
(the held part only when there are some, "AUR unknown" when `aur` is null). The widget
still reads `v:1` files (count only).

**Install** (package): the widget goes to `/etc/xdg/quickshell/dms-plugins/archmaid/`,
the system plugin directory DMS 1.6.2 reads (`PluginService.systemPluginDirectory`,
found in the dms binary's embedded QML; a same-id plugin in
`~/.config/DankMaterialShell/plugins/` shadows it, which is how to develop a change).
Units go to `/usr/lib/systemd/user/`, the script to `/usr/lib/archmaid/`.

**Enable (owner)**, after installing the package:

1. `systemctl --user enable --now archmaid-updates-check.timer` (for the counts: repo and AUR, every 30 min).
2. Restart DMS once (log out and in, or restart the DMS service), then DMS Settings, Plugins:
   enable "archmaid". DMS does not find a plugin installed while it runs: it watches
   `/etc/xdg/quickshell/dms-plugins` only if that directory existed when DMS started, which on
   a machine that never had a system plugin it did not (seen in the test VM: after the first
   install the plugin was not listed, and `dms ipc call plugins reload archmaid` and
   `plugins enable archmaid` both answered PLUGIN_NOT_FOUND until DMS was restarted). After
   that first restart, later updates of the widget are picked up with
   `dms ipc call plugins reload archmaid`.
3. DMS Settings, Dank Bar: add the "archmaid" widget to a bar section.

Disable: remove the widget from the bar and `systemctl --user disable --now
archmaid-updates-check.timer`. Without a package, for a trial: copy `packaging/dms/archmaid/`
to `~/.config/DankMaterialShell/plugins/archmaid/`.

**Checked**: the load test runs the real QML in a scratch quickshell (`qs -p`, own
config dir, stub `qs.*` modules, no window; see docs/TESTING.md); `packaging/dms`
`TestWidgetRenders` also renders the real `ArchmaidWidget.qml` offscreen under `qmltestrunner`
against small stand-ins for the DMS modules (`packaging/dms/tests/stubs`), and checks that the
list is absent for a v2 file and unfolds for a v3 one (click, Space/Enter, the 8-row cap, the
footer, the reset). `state.js` has no `.pragma library` line, so it is plain JavaScript that
GitHub's CodeQL can parse (`TestStateJSIsPlainJS`). The DMS-internal APIs
(`PluginComponent`, `PopoutComponent`, `Proc`, `DankButton`) are matched against the DMS
1.6.2 source embedded in `/usr/bin/dms`, but the widget was **not** shown in the live
bar, so look at it once after enabling. Still unproven outside the VM: whether the popout
takes keyboard focus, how DMS anchors the popout when it grows (top and bottom bar), and the
light theme.

## Decisions (owner, 2026-10-04)

These settle the open questions below and override any alternative the rest of
this document still mentions.

1. **State files: yes.** archmaid writes `last-run.json` and `audit-state.json`
   under `~/.local/state/archmaid/`, so the widget can show the last run's
   outcome and unacknowledged high AUR findings. Writers land with the
   engine/logstore work, ahead of the widget, so the data exists when it ships.
2. **Pending updates come from a systemd user timer** that runs `checkupdates`
   read-only and writes `updates-cache.json` (a later, "could" item). Not from a
   cache the TUI/GUI write as a side effect.
3. **"Run Full Cleanup" opens the GTK app when installed, otherwise the TUI in
   `$TERMINAL`** (not a hard-coded kitty).
4. **Staleness warning after 14 days** without a cleanup.
5. **The package installs the widget** so the user only enables it in DMS. **Bar
   only** — no control-center tile.

> **Sections 1 to 5 below are the original design, superseded.** They describe
> an `archmaid status --json` command and a "Refresh" button that were never
> built. The current behaviour is "Implementation as built" above; section 3's
> data contract survives only as the state files' field list.

## 1. How DMS plugins work on this machine

Found: dms-shell 1.6.2-1, quickshell 0.3.1-1.1. Installed plugins in
`~/.config/DankMaterialShell/plugins/`: `hueManager` (user's own),
`dankKDEConnect`, `dankLauncherKeys`. Docs: <https://danklinux.com/docs/dankmaterialshell/plugin-development>.

- **Manifest** `plugin.json`: `id`, `name`, `description`, `version`, `author`,
  `type: "widget"`, `component` (QML entry), optional `settings` (QML),
  `icon` (Material symbol name), `requires_dms` (e.g. `">=1.4.2"`), `permissions`
  (`settings_read`, `settings_write`, and per the docs `process`, `network`).
  hueManager only declares the two settings permissions and still runs processes,
  so `process` is not enforced in 1.6.2; declare what we use anyway.
- **Entry**: a `PluginComponent` (`import qs.Modules.Plugins`) with
  `horizontalBarPill` / `verticalBarPill` Components, `popoutContent` Component,
  `popoutWidth/Height`, and injected `pluginData` (persisted settings),
  `pluginId`, `iconSize`, `barThickness`, `closePopout()`.
- **Settings**: a `PluginSettings { pluginId: ... }` root with `StringSetting`,
  `ToggleSetting`, `SelectionSetting` etc., auto-persisted to `plugin_settings.json`.
- **Processes**: `Proc.runCommand(id, argvArray, (stdout, exitCode) => ..., debounceMs, timeoutMs, owner)`
  for one-shots (hueManager uses it for `which`, `openhue get`); `Process` + `SplitParser`
  for long-lived streams. Polling is a plain `Timer` in the plugin.
- **Theming**: `Theme` singleton (`Theme.surfaceText`, `Theme.spacingXS`,
  `Theme.fontSizeSmall`, ...), widgets from `qs.Widgets` (`DankIcon`, `StyledText`,
  `StyledRect`). Never hardcode colours; matugen drives them.

## 2. Widget design

**Pill** (icon + one number; icon tint carries state):
- icon `cleaning_services`; text = pending updates count (hidden when 0 or unknown).
- tint: normal (`surfaceText`), warning if last run > 14 days ago (configurable)
  or the last run was `incomplete`, error colour if unacknowledged high AUR
  findings > 0 or last run failed.
- **`incomplete` never clears the staleness warning.** It means steps were
  refused privilege (wrong passwords, a refused helper), so the cleanup did not
  happen. `last-run.json` only holds the latest run, so the widget cannot tell
  how long ago the last complete cleanup was. It therefore shows the warning
  tint as soon as it reads an `incomplete` record, however recent
  `finished` is, and keeps it until a later run ends `ok`. The popout says
  "Last run incomplete: N steps not run (authentication refused)", with N taken
  from `steps_refused`.
- vertical bar: icon only plus a small badge.

**Popout** (340 x ~320):
- Last run: relative time, outcome, log dir (button "Open log folder" = `xdg-open`).
- Pending updates: repo count and AUR count (held-back AUR updates shown apart, not counted).
- AUR audit: snapshot present/age, N unacknowledged high findings (names, max 5).
- Helper: installed or not (hint text only).
- Button **Run Full Cleanup**: launches `archmaid-gui --confirm fullcleanup` (the
  GTK app opened on Full Cleanup's confirm) if `archmaid-gui` is on PATH, else
  `$TERMINAL -e archmaid --full-cleanup --pause` (setting: command override;
  the line-based CLI asks the same gate as a `[y/N]` line, and `--pause`
  keeps the terminal open until Enter so the summary or an error stays on screen;
  with `xdg-terminal-exec` instead of `$TERMINAL`: `xdg-terminal-exec archmaid
  --full-cleanup --pause`). It only *starts a UI*;
  all authentication happens there.
- Button Refresh.

**Refresh**: on bar load, then every 10 min (setting, min 60 s), plus on popout open
if data is older than 60 s. One in-flight call at a time; a 3 s timeout; on any
failure show "unknown" state, never stale numbers as fresh.

**Never**: no sudo, pkexec, polkit, askpass; no writes to archmaid state or logs;
no network of its own; no shell strings (argv arrays only); no `pacman -Sy`;
never parse logs itself (the CLI is the only contract). Acknowledging findings and
running anything privileged happens in the TUI/GUI.

Skeleton (lints clean with `qmllint`; `qs.*` imports are only resolvable inside DMS,
so lint verifies syntax, not API):

```qml
PluginComponent {
    id: root
    property var status: null
    property int refreshSec: Number(pluginData.refreshSec || 600)
    function refresh() {
        Proc.runCommand("archmaid.status", ["archmaid", "status", "--json"], (out, code) => {
            if (code !== 0) { root.status = null; return; }
            try { const s = JSON.parse(out); root.status = (s.v === 1) ? s : null; }
            catch (e) { root.status = null; }
        }, 0, 3000, root);
    }
    Timer { interval: root.refreshSec * 1000; running: true; repeat: true
            triggeredOnStart: true; onTriggered: root.refresh() }
    // horizontalBarPill / verticalBarPill / popoutContent as above
}
```

An unknown `v` is treated as "archmaid too new/old", shown as a dimmed pill, not an error.

## 3. Data contract: `archmaid status --json`

Read-only, no auth, no TUI start, exit 0 even if data is missing (fields null);
exit 2 only on bad flags. Budget < 50 ms: reads a few small files, no forks except
optional `checkupdates` (see below), no network.

```json
{
  "v": 1,
  "generated": "2026-10-04T18:02:11+02:00",
  "last_run": {
    "time": "2026-10-04T17:48:40+02:00",
    "outcome": "ok",            // ok | failed | incomplete | aborted | dryrun | unknown
    "steps_failed": 0,
    "steps_refused": 0,
    "dry_run": false
  },
  "log_dir": "~/.local/state/archmaid",
  "aur": {
    "snapshot": { "present": true, "readable": true, "packages": 27, "age_days": 3 },
    "high_unacked": 0,
    "high": []                  // up to 10: {"pkg":"foo","reason":"maintainer changed"}
  },
  "updates": {
    "count": 12,                // null when unknown
    "source": "cache",          // cache | checkupdates | none
    "checked": "2026-10-04T17:55:00+02:00"
  },
  "helper": { "installed": true, "path": "/usr/lib/archmaid/archmaid-helper" }
}
```

Rules: `null` means unknown, never 0. Unknown fields must be ignored by clients; adding
fields keeps `v:1`, removing/renaming bumps `v`. Flags: `--json` (default off prints
a human one-liner), `--refresh-updates` (runs `checkupdates`, which uses its own temp
db and needs no root; ~1-3 s, so the widget never passes it; the TUI/GUI or a future
user timer does and writes the cache).

**Where the data comes from (gaps in today's code):**
- last run: newest run dir `YYYYMMDD-HHMM` (or `YYYYMMDD-HHMM-NN`, a later run of the same minute) under the log dir (name pattern
  `runDirPattern`), `dryrun` separate. The outcome comes from `last-run.json`
  (written by `logstore.WriteLastRun` at the end of every queue: temp + fsync + rename,
  0600, state dir 0700), one record, overwritten by each run that did something:
  `{"v":1,"action":"fullcleanup","started":"<RFC3339>","finished":"<RFC3339>",
  "outcome":"ok|failed|incomplete|aborted|cancelled","steps_failed":0,"steps_skipped":0,
  "steps_refused":0,"dry_run":false}`.
  `action` is the menu id (`fullcleanup`, `clearcaches`, `repair`, `downloads`,
  `update` (`topgrade` in records from before 1.1.0: the widget reads both), `services`, `auraudit`). `cancelled` = nothing ran (declined gate or
  password prompt, sudo gave up with every step skipped); the engine still asks for it,
  but the store does not keep it (#276): a run in which nothing ran leaves the previous
  record as it was, so a file saying `cancelled` only comes from an older version; `aborted` = stopped part-way
  (ctrl+c, or a declined required step); `incomplete` = nothing failed, but some steps
  never ran because privilege was refused (sudo gave up after three wrong passwords
  part-way, a refused helper). `steps_skipped` counts every step that didn't run;
  `steps_refused` is the part of it refused privilege (an additive v1 field: a record
  written before it existed reads as 0, and such a record never says `incomplete`).
  Precedence when several apply: `cancelled` (nothing ran), then `aborted`, `failed`,
  `incomplete`, `ok`. A dry run never touches this file: it writes
  `dryrun/last-run.json` instead (`dry_run:true`), so the widget reads the top-level file
  only. `status --json` maps `last_run.time` = `finished`, `steps_failed`,
  `steps_refused`, `dry_run`, and `outcome` straight through (`unknown` when the file is absent; `dryrun` is never
  reported from the real file). Absent file = "no record yet", not an error.
- AUR: `audit-state.json` (state-dir root, **implemented**) is the source for
  `aur.high*` and the snapshot flags; the snapshot's age comes from the mtime of
  `aur-maintainers.json`. Real fields (`internal/audit.State`, 0600, atomic):

  ```json
  {
    "v": 1,
    "checked": "2026-10-04T17:48:40+02:00",   // last COMPLETED audit
    "packages": 27,                            // foreign packages checked
    "high": [ {"pkg": "foo", "reason": "maintainer alice → mallory"} ],
    "snapshot_present": true,
    "snapshot_readable": true
  }
  ```

  `high` is every unacknowledged high finding (count it for "N AUR warnings");
  reasons are sanitized and short ("maintainer a → b", "adopted by x",
  "co-maintainer bob added", "snapshot unreadable" for a corrupt snapshot).
  Written when an audit completes, rewritten empty once the findings are
  accepted (gate "yes" or `a`); a declined gate leaves them. A failed audit
  (AUR unreachable) leaves the file untouched, and a dry run never touches it.
  A missing file means unknown, not zero.
- updates: `updates-cache.json` (count + time), written by the TUI/GUI after its
  status refresh; the CLI only reads it.
- helper: `os.Stat` of the fixed helper path.

**Mapping to the engine**: the engine's `StatusUpdated` event (one Driver ticker) carries
the live equivalents (pending updates, helper presence, last-run info). Both consumers
share one `sysstat`/`status` package that builds a `Status` struct; `status --json` is
its JSON encoding with `v:1`, so the GUI and widget cannot drift. The JSON-lines
protocol of the helper is separate and unrelated.

## 4. Implementation plan

| Commit | Content | Tests | Size |
|---|---|---|---|
| P7a | `archmaid status [--json]` in cmd/archmaid; status struct; `last-run.json`, `audit-state.json`, `updates-cache.json` writers/readers (atomic, 0600, size-capped reads) | Go table tests with temp log dirs: empty, corrupt, partial, old/new; golden for the JSON; timing test < 50 ms; test that no exec/network happens without `--refresh-updates` | M |
| P7b | `packaging/dms/` plugin: `plugin.json`, `ArchmaidWidget.qml` (pill, Timer, Proc call, version check), `qmldir`, settings (refresh interval, thresholds, launcher command) | `qmllint` on all QML in `scripts/check.sh` (skipped if missing); Go test that feeds the example JSON to a tiny jq/QML-free schema check; manual: copy to a scratch DMS config dir | M |
| P7c | popout: last run, audit list, updates, buttons, vertical pill, error/unknown states | qmllint; manual checklist (states: no data, v:2, CLI missing, timeout) | M |
| P7d | install path + docs: PKGBUILD installs to `/usr/share/archmaid/dms/` plus `archmaid dms-install` (or documented `cp -r` to `~/.config/DankMaterialShell/plugins/archmaid`), uninstall note | install.sh dry test in tmp HOME | S |

`quickshell --check` is not a verified option on 0.3.1; use `qmllint` (installed at
`/usr/bin/qmllint`) and a manual load in a scratch profile.

## 5. Risks

- **Plugin API churn**: `qs.*` module paths, `Proc.runCommand` signature and
  `PluginComponent` properties have changed between DMS releases. Mitigate: set
  `requires_dms`, keep QML thin (all logic in the CLI), isolate DMS calls in one file,
  re-test on each DMS bump.
- **Polling cost**: 10-minute interval, one process, <50 ms, `checkupdates` never from
  the widget. Multiple bars/monitors instantiate the pill several times; hold the
  data in a shared singleton (`qmldir` singleton) so it is one call, not N.
- **Theming**: use only `Theme.*` and `qs.Widgets` components; no custom colours;
  verify light/dark and vertical bars.
- **Stale-data trust**: showing "0 high findings" when the state file is missing would
  be a false all-clear; hence null = unknown and an explicit "unknown" pill state.
- **Security**: the widget runs with user rights and spawns only `archmaid status` and
  a user-configured launcher; the launcher setting is an argv, never a shell string.
