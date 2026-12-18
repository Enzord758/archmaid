# DMS Widget

archmaid ships a bar widget for [DankMaterialShell](https://github.com/duxlabs-dev/dux-shell) (DMS, a Quickshell desktop shell). It shows the pending update count and the state of the last run at a glance, and starts archmaid for you. The widget is **read-only**: it never runs `sudo`, `pkexec` or polkit, never writes archmaid's state, has no network access of its own, and starts programs from argument lists, never shell strings. All authentication happens in archmaid itself.

Install and enable it under [Installation](Installation#add-the-dms-widget); the updates count also needs the [timer](Installation#enable-the-updates-timer).

## The pill

An icon (`cleaning_services`) plus the number of pending updates (repo plus AUR, past the AUR cooldown). The number is hidden at 0 or when unknown. The icon's tint says how things stand:

| Tint | When |
| --- | --- |
| red | an unacknowledged **high AUR finding**, or the last run **failed** |
| orange | the last run was **incomplete** (root steps refused), **aborted** or **cancelled**, or the last run is **older than 14 days** |
| dimmed | no state file is readable |

The pill re-reads the state files every 60 seconds. It is bar-only (no control-center tile).

## The popout

Click the pill. The popout says the state in words first, then gives the numbers.

![The widget popout under the bar pill, a demo with made-up data: the hero "Restart recommended", the run's numbers, and the Last run, Updates and AUR rows](images/widget-popout.png)

*A demo from a test machine, with made-up data.*

- **The hero** is the box with corner marks at the top. A small line says "LAST RUN · 17 H AGO". Below it, in a state colour, is the one thing that matters most: "Last run failed", "2 AUR warnings", "No cleanup for 16 days", "Restart recommended", "10 updates waiting" or "Everything is up to date". "No data yet" means no state file is readable. A line under it adds what the headline leaves out ("1 step failed · 2 AUR warnings", "10 updates waiting · 2 held"), and up to three attention lines follow ("⚠ 1 new .pacnew"). A headline is never repeated in a line below it.
- **The run's numbers** come from the [run summary](Run-Summary): "47 upgraded · 3.1 GiB freed". An older record without a summary shows no such line.
- **Four rows**, each with a label, a value and an outlined tag at the end. Text that is too long is cut short with "…", never wrapped.
  - **Last run**: the action's name, and a tag: `OK`, `FAILED`, `INCOMPLETE` or `ABORTED`. A run in which nothing ran (a declined confirm, a cancelled password) doesn't replace the last run, so it never shows here; `CANCELLED` and `NOT AUTHORISED` only appear for a record written by archmaid before 0.7.0-beta.
  - **Updates**: "9 repo · 1 AUR · 2 held", and a tag: `10 NEW` or `UP TO DATE`. AUR updates younger than 72 hours are *held* and not counted (they match a yay cooldown hook, if you use one; archmaid only counts them). `STALE` or "Unknown" means the count is older than 3 days.
  - **AUR**: "29 audited · 8 h ago" with the tag `NO HIGH`, or the first unacknowledged high finding with a tag such as `1 HIGH`. The finding's reason is on its own muted line under the row.
  - **Health**: see [The Health row](#the-health-row).
- Two buttons: **Run Full Cleanup** and **Log folder**.

The state colours (green, amber, red) are fixed, with a darker set on a light DMS theme. Everything else follows your DMS colours.

With DMS's blur on (its layers are blurred), the hero drops its corner marks and gets rounder corners, a thin edge and a faint sheen in DMS's primary colour, to match the GUI's [glass look](GUI-Tour#glass-look). The widget has no switch of its own. With DMS's blur off but its popups translucent, the unfolded update list gets an opaque backing so the desktop doesn't show through the rows.

![The popout after a failed run: a red headline, and the AUR row names one package with its reason on its own line](images/widget-problem.png)

*The same demo after a failed run: the headline turns red, and the AUR row names the package and shows why.*

**Run Full Cleanup** opens `archmaid-gui --confirm fullcleanup` if it is on `PATH` (the GUI opens on Full Cleanup's confirm; nothing runs before you proceed). Otherwise it runs `$TERMINAL -e archmaid`; with `$TERMINAL` empty, `xdg-terminal-exec archmaid`; if that is missing too, the popout says to set `$TERMINAL` and nothing starts. DMS only sees `$TERMINAL` if it is in the session environment (for example `~/.config/environment.d/`), not only in a shell rc.

## The Health row

![The popout's Health row: "2 things need attention" with a LOOK tag and the titles of the checks to look at](images/widget-health.png)

The fourth row shows the result of [System health](GUI-Tour#system-health), read from `health.json`:

| Row says | Tag | Meaning |
| --- | --- | --- |
| **All good** | `OK` | No check says "look". |
| **N things need attention** | `LOOK` (amber) | N checks say "look"; the titles of three of them are on a muted line under the row, then "+N". |
| **Not checked yet** | none (muted) | There is no result, or it is older than 3 days, or the file is damaged. Never an error. |

A result older than 2 hours shows its age on that line ("checked 5 h ago"). Only checks in state "look" count: unknown and ignored ones never do, so what you ignored in the GUI or the TUI is ignored here. The hero says "N things need attention" only when the run and the audit have nothing to say, and health never turns the bar pill amber. **Click the row to open archmaid-gui** on its Overview, when it is installed.

The result is written by `archmaid --health-report`, which the [timer](#the-timer) runs after every updates check, and by the GUI after each of its own health runs. The widget itself runs nothing. See [Configuration and State](Configuration-and-State#health-json).

## The update list

When the widget has the list of pending packages, the Updates row ends in a chevron. Click the row, or press Enter or Space when the popout has keyboard focus, to unfold the list under it. Close the popout and it folds again.

![The Updates row unfolded: a "checked 17 min ago" line, then the Repo group with old and new versions, and a restart tag on the kernel, mesa and systemd](images/widget-update-list.png)

*A demo with made-up packages.*

- It starts with "checked 17 min ago", then groups: **Repo**, **AUR** and **Held · cooldown 72 h**.
- Each row shows the name and "old → new". A repo package that is worth a restart is tagged `restart` (the kernel, systemd, mesa and the nvidia family) and listed first. A held AUR update shows how long it has been out, for example `held 1d9h`.

![The same list scrolled to the end: the AUR group, then "Held · cooldown 72 h" with held 2d4h and held 1d9h tags; a long epoch version shows only its new version](images/widget-update-list-held.png)

*Scrolled to the end: a long version such as go's `2:1.26.2-1` keeps only the new one.*

- The list is at most 8 rows high and then scrolls. If the file listed fewer packages than it counted, the foot says "and N more not shown".
- It is read-only: nothing in it opens or runs anything.
- It shows only while the count is fresh (under 3 days). With an older file, or one that has no list, the row has no chevron and does nothing.

**After you update archmaid:** the list comes from the new `updates-cache.json` format (v3, see [Configuration and State](Configuration-and-State#updates-cachejson)). Until the [timer](#the-timer) runs again (up to 30 minutes), or an Update system run ends, the file is still the old one and the row has no chevron. To get the list at once, run `systemctl --user start archmaid-updates-check.service`. Reload the widget too (see [Updating or trying a change](#updating-or-trying-a-change)), because an older widget can't read the v3 file.

## The timer

`archmaid-updates-check.timer` is a systemd **user** timer (no root, no sudo). It starts 3 minutes after your session and then runs every 30 minutes (with up to 5 minutes' random delay, low CPU and I/O priority). Each run executes `checkupdates` (pacman-contrib, with its own temporary database) and, when yay is installed, `yay -Qua` (a query as you, 120 s timeout), and writes `updates-cache.json` in the state folder, with the counts and the packages found. If `checkupdates` fails (you are offline), the old file stays. After each check, also when it failed, the script runs `archmaid --health-report` to refresh `health.json` for the Health row (a failure there never fails the check).

After a real Full Cleanup or Update system whose update step started, archmaid starts the check once more, so the count updates within seconds instead of up to 30 minutes.

Enable: `systemctl --user enable --now archmaid-updates-check.timer`. Disable: `systemctl --user disable --now archmaid-updates-check.timer`.

## What the widget reads

Only files in `~/.local/state/archmaid/`: `last-run.json`, `audit-state.json`, `updates-cache.json` and `health.json` ([Configuration and State](Configuration-and-State)). A missing, empty, torn or wrongly typed file means "no data", never an error; unknown fields are ignored. A dry run never changes what it shows. It does not parse logs.

## Updating or trying a change

After the first DMS restart, a new widget version is picked up with `dms ipc call plugins reload archmaid`. A plugin with the same id in `~/.config/DankMaterialShell/plugins/` shadows the packaged one in `/etc/xdg/quickshell/dms-plugins/`.

More detail, including the data contract: [`docs/dms-widget.md`](https://github.com/Enzord758/archmaid/blob/main/docs/dms-widget.md). Problems: [Troubleshooting](Troubleshooting#the-widget-doesnt-update).
