# GUI Tour

A walk through the `archmaid-gui` window, page by page. The window has a sidebar on the left and five pages: **Overview**, **Packages**, **Run**, **Logs** and **Settings**. Nothing starts until you press something, and every run that changes the system goes through a confirmation sheet first.

The screenshots come from a demo build with a stub backend and made-up data: they show the layout, not a real machine. For what each action does, see [[Actions]]. For installing and starting the GUI, see [[Installation]] and [[Getting-Started]].

![The Overview: the Full Cleanup hero, the last run and the six action cells](images/overview.png)

## The sidebar

- **Overview, Packages, Run, Logs, Settings** switch the page. A badge on **Packages** counts the packages on the install or removal list. Which one is selected follows the page you are on.
- A badge on **Run** shows progress while something runs (`04/09`: step 4 of 9) and `done` once the run has finished.
- **System** holds three meters: *Disk free* (of the disk), *RAM available* (of the total) and *Package cache* (its size against the disk). In a window under about 480 px high the meters are hidden.
- At the bottom is the status line: what archmaid is doing (`Ready`, `Running`, `Waiting...`, `Finished: completed`) plus the free disk space.

## Overview

The Overview is where everything starts.

- **The hero** is *Full Cleanup (Recommended)*. Its kicker says how many steps the plan has and how many of them run as root in one authorisation. Below it is the plan as numbered steps, each tagged where it needs privilege or asks you something (see the tags below). **Run Full Cleanup** starts it. **Dry run first** runs the same plan once as a dry run: nothing on the system changes and no password is asked.
- **Last run** shows the last run that did something: its action, how long ago it ended and an outcome tag (`OK`, `FAILED`, `ABORTED` ...), with any issues under it, the log files that run wrote, and **Open in Logs**. It reads `last-run.json` and never changes it. See [[Configuration-and-State]].
- **Updates**, beside Last run (under it in a window narrower than about 1264 px), shows how many updates are waiting, how many AUR updates are held back, and when the count was checked. When something is held, "**N held ›**" is an underlined link to the [held updates](#held-updates). It reads the same `updates-cache.json` as the timer and the [DMS widget](DMS-Widget). **Check for updates** runs the check now, as you and with no password. If the timer's own check is already running, it is restarted, so the count you get is always from after your click; the card says "Checking…" until that new count arrives, or "Check failed" with the reason. Last run's age and the "checked … ago" line move on by themselves while the window is open. **Update system** is always there: it is the Overview's way into a system update. Both buttons are off while a run goes.
- **The six cells** start one action each with a click. Each has a one-line description:

  | Cell | Tag | What it does |
  | --- | --- | --- |
  | Clear caches | root | Pick `~/.cache`, the package cache or both |
  | Repair broken packages | root | Reinstalls packages with missing files |
  | Delete old downloads | none | Files untouched for 30 days |
  | System health | none, or `look` | Failed services, restart, Arch news, disk (see [System health](#system-health)) |
  | Disable unused services | root | Enabled services that aren't running |
  | Audit AUR packages | none | Read-only check against the AUR |

  Details for each are on [[Actions]].

**Tags** tell you before the click whether a password may follow:

- `root`: archmaid runs the step as root through its polkit helper (see [[Security-Model]]).
- `sudo`: the step runs as you and gets root through its own `sudo` (the system update: the AUR helper's `sudo`, or `sudo pacman -Syu`).
- `asks`: the step has its own confirmation (for example the orphan list).
- No tag: it runs as you, with no elevation.

The hero, Last run, Updates and the cells share one grid, in the default and the glass look: their outer edges and the gaps between them line up, the text inside starts at the same inset, and the buttons of Last run and Updates sit on one row.

Picking a cell that needs a choice first, such as Clear caches, stays on the Overview while it measures and opens its pick over the page. The Run page only comes once there is a queue to run.

![Clear caches: the pick opens over the Overview](images/clear-caches-pick.png)

Both caches are measured first and the sizes are shown. The package-cache row warns that packages can't be reinstalled or downgraded without internet. If both caches are empty you get a "No cache to clear" notice instead.

## System health

![The System health sheet: the rows that need you first, then System, Packages and Hardware](images/health-sheet.png)

The **System health** cell on the Overview (since 0.6.1-beta) runs eleven read-only checks: nothing is changed, nothing runs as root and no password is asked. When everything is fine the cell looks like the other cells. When something needs you it turns amber, with a `look` tag and a line such as "3 things need your attention". Click it for the sheet. The TUI has the same checks ([System health (TUI)](Actions#system-health-tui)), and the [DMS Widget](DMS-Widget#the-health-row) shows their result in a Health row.

The sheet lists what needs your attention first, then the rest under **System**, **Packages** and **Hardware**:

| Check | Looks at | Needs you when |
| --- | --- | --- |
| Failed services | `systemctl --failed`, system and user | a unit has failed |
| Restart recommended | the running kernel against the installed one | the running kernel was replaced |
| Clock sync | `timedatectl` | automatic time sync is off, or not synced 10 minutes after boot |
| Crashes | `coredumpctl`, last 24 hours | a program crashed |
| Package lock | `/var/lib/pacman/db.lck` | the lock is left over and no package manager is running |
| Config files to merge | `.pacnew` and `.pacsave` files pacman reported | one still exists |
| AUR packages | your AUR packages against the AUR | one was in the AUR before and is gone from it. A package flagged out of date is only a note on the row (its maintainer has to act, not you); your own local builds and packages held on purpose never count |
| Arch news | the archlinux.org news feed | a news post came after your last full system update |
| Mirror | the `lastsync` of the mirror pacman uses first for `[core]` (as `pacman-conf` reports it, so a `Server =` line in `pacman.conf` counts before the mirrorlist) | it is more than 24 hours behind |
| Disk space | free space | under 10 GiB on `/`, or under 100 MiB on a separate `/boot` |
| Drive health | SMART through udisks2 | a drive reports a failure or bad sectors |

- A row may have a button. **Copy command** puts a command on the clipboard for you to paste in a terminal (hover the button to see it; the notice after the click repeats it) (for example `journalctl -b -u bluetooth.service`, `sudo pacdiff` or `sudo rm /var/lib/pacman/db.lck`); archmaid never runs it. **Read on archlinux.org** (or **Open**) opens the page in your browser.
- A check that can't run (no network, udisks2 not running) is shown as unknown with a `?` and doesn't count.
- **Ignore** (since 0.8.1-beta): a row that needs you has an **Ignore** button for something you have decided to live with, such as a service you don't use that keeps failing. You ignore the exact thing, not the whole check: that unit, that kernel version, that package. If a row names several things, a small list lets you ignore one or all. Ignored things stop counting and move to an **IGNORED** section at the bottom of the sheet, greyed, with **Undo**. Anything new in the same check (another unit failing, a newer kernel) still turns it amber. The list is kept in `~/.local/state/archmaid/health-ignore.json`; it is the only thing System health ever writes, and only when you press Ignore or Undo.
- The checks run when the window opens, every 30 minutes, when you come back to the Overview after 5 minutes, and after every run. **Check again** runs them now.

Three checks use the network, as you: the news feed (kept in `~/.cache/archmaid/arch-news.xml` and fetched at most every 3 hours), the AUR lookup and the mirror's `lastsync`. See [[Security-Model]].

**Arch news before you update.** When there is a news post since your last full update, the Update system and Full Cleanup confirms show it at the top ("Read before updating", the title and a link). It never blocks the run; read it, then decide.

![The Update system confirm with an Arch news post at the top](images/topgrade-news.png)

## Held updates

![The Held updates sheet: the cooldown rows with their age and when they are free, and an audit hold](images/gui-held-updates.png)

Some AUR updates are held back on purpose, so they are not counted as waiting:

- **Cooldown:** an AUR update younger than 72 hours (your AUR helper's cooldown; yay reports the age, paru doesn't, so with paru nothing is held).
- **The AUR audit:** a package with a high finding you haven't accepted yet, such as a new maintainer.

Click "**N held ›**" on the Updates card for the list. Each cooldown row shows the age, `old → new` and when it is free ("free in 20 h"). **Review and update** updates that one package now, through the same review as the [Packages](Packages) page: you read its PKGBUILD and tick the box before anything installs. Updating early skips the cooldown's safety window, which is why the review is not optional. The list refreshes after the run. An audit row has **Open audit**, which opens the audit report where you accept or keep the hold.

## Packages

The **Packages** page searches the repositories and the AUR, shows a package's details, and installs or removes packages through a confirm sheet. Search is on the left (the Installed view is the other tab; each tab keeps its own selection), details on the right; below 760 px it becomes a drill-in. A light **Install list** tray at the bottom gathers packages before **Review and install**.

![The Packages page: search results and details](images/packages-search.png)

Every install or removal asks for your password (a dry run asks none), an AUR package is built as you after you have read its PKGBUILD, and Install is blocked while updates are waiting. All of it is in [[Packages]].

## The confirmation sheet

Starting Full Cleanup (not a dry run) opens the gate: **Proceed with full cleanup?**

![The Full Cleanup confirmation sheet](images/full-cleanup-gate.png)

The left column lists the steps in order with the same tags as the Overview. The **Before you start** column on the right explains what will happen, for example how many steps run as root together, that orphans are shown for you to confirm, and that an AUR package that changed maintainer asks you first. Cancel ends the run before anything has run. Proceed starts it. Cancel is also what Escape and the window's close button answer.

In a window under about 640 px wide the notes stack under the steps.

## The Run page

The Run page opens when a queue starts and shows the whole run.

![A Full Cleanup running: step 2 is open and its output is coloured](images/run-live.png)

- **Header:** the run's state (`Running · step 2 of 9`), when it started, an elapsed timer, counters (done, failed, skipped) and a segment bar with one segment per step.
- **Timeline:** one row per step with a state marker, number, title, tag and state line (`Running`, `Done · 1.2 s`, `Failed`, `Skipped`, `Not authorised`). The running step, any failed step and the last step that ran are open and show their output; finished steps fold to a one-line summary once the next step starts. Click a step's title row to open or fold it by hand; that choice then sticks for the run.
- **Live output** is the step's terminal output with colour kept: yay, paru and pacman colours show as the tool drew them. The view follows the newest line. Scroll up (wheel, scrollbar or arrow keys) to stop following; reaching the bottom again resumes.
- **Stop** appears in the header bar only while a run is going. It stops the running step; what it already changed stays changed.

### When the run is finished

A real run that ends with a report replaces the live view with a summary (the "variant C" layout). See [[Run-Summary]] for what each part means.

![A finished Full Cleanup with its summary](images/run-summary.png)

- **Needs your attention** at the top: a headline plus the items that need you, such as *Restart recommended* or *1 new .pacnew*. A `.pacnew` row has a button that copies `sudo pacdiff` to the clipboard; archmaid does not run it.
- **Packages:** how many were upgraded (and how many were AUR), what was installed and what was removed.
- **Space freed:** a bar per cleaned area and the total, with a note when the package cache still holds a lot.
- **Audit:** the AUR audit's findings, if there were any.
- **Steps and output**, folded at the bottom: one click brings back the full timeline above.

A dry run, and an action that is not a queue of steps, have no summary and show the timeline alone.

## Dialogs

Decisions come up as dialogs over the window, one at a time. Escape or the close button answers the safe choice (No, Cancel, Skip).

- **Confirmations:** the gate above; the orphan list (the orphans, and what is removed along with them, in red); the Downloads list; and the AUR audit gate ("... changed maintainer since the last audit. Update anyway?"). The destructive ones default to No. A dry run shows a banner at the top.
- **Pick lists:** Clear caches and Disable unused services show tick boxes with a note per row; nothing runs for an unticked row.
- **Audit report:** the findings with their flags, and an Accept button when you may go on.
- **Password dialogs** (there are three, and the dialog says which):
  - up front, when the run needs `sudo` before it starts;
  - mid-run, when yay or paru asks for `sudo`; the dialog names who asked;
  - polkit, titled *Authorise archmaid's Root Steps*, when the root helper needs your authorisation.

  ![archmaid's own polkit password dialog](images/password-dialog.png)

  The dialog shows the action's own message, for example "Authentication is required to install packages built from the AUR. They are not signed, and their install scripts run as root", followed by the polkit action id. That holds for the older actions (Repair and so on) too.

  With a kept password, the dialog says archmaid holds it in memory for this run only. See [[Security-Model]] for what is kept and where.
- **Quit question:** closing the window mid-run asks *Stop the run and quit?* (Keep Running or Stop and Quit).

## Logs

Every run keeps a folder of logs; Logs lets you read them without leaving the app.

![The Logs page](images/logs.png)

- **Runs** (left): one row per run folder, newest first, with the categories it holds. The newest runs are kept (see the Log folder card in Settings).
- **Log** (right): pick a category with the toggles at the top (Update, Orphan removal, AUR audit, Cleanup ...; runs from before 1.1.0 are under "Topgrade (old runs)"). Entries show their outcome and time; the update's output is split into collapsible sections.
- The search button filters the open log. The folder button opens the run's folder in your file manager.
- **Open in Logs** on the Overview jumps to the last run.

Logs only reads; it never changes or deletes anything.

## Settings

![The Settings page](images/settings.png)

Four cards, two to a line (one under about 720 px), and the Updaters card across the full width under them. The page opens at the top each time you come to it.

- **Dry run:** a switch that makes every action a dry run. Dry runs log under `dryrun/` and ask for no authorisation.
- **Downloads folder:** the folder *Delete old downloads* cleans. Leave it empty to find it automatically. Your home folder, or a folder above it, is refused.

- **Log folder:** where the runs are kept; **Open folder**.
- **Appearance:** the **Glass look** switch and the **Blur behind window** row (see [Glass look](#glass-look) below).
- **Updaters:** the tools Update system also updates, after the system packages (see [Updaters](Updaters)). Each found tool is a row with a switch that saves at once (`~/.config/archmaid/updaters.json`), a risk tag and, for Flatpak (system), "asks polkit"; tools that aren't installed sit in a collapsed "Not installed" group with the reason. Under Git repositories you add and remove the repositories to pull. Your own `custom` entries are listed and cannot be edited here. **Rescan** looks again and re-reads the file; if the file is malformed a banner shows the error and nothing is written over it.

A setting applies to the next run (Appearance applies at once). Under the cards, the page says where the settings file is saved and ends with the **About** line, which gives the build's version (for example `About: archmaid 1.0.0`). Quote that line when you report a bug. More on files and folders: [[Configuration-and-State]].

## The narrow layout

Under about 760 px wide the sidebar collapses. A button at the top left of the header (the sidebar icon) opens it as an overlay; picking a page or pressing Escape closes it. The status line moves to a bar under the content.

![The Overview in a 600 px wide window](images/overview-narrow.png)

- The hero's plan becomes one column with each tag under its step, and Run and Dry run first stack at the full width.
- Cells are one or two to a line, depending on the width.
- The finished summary becomes one column.
- Logs shows one pane at a time: the run list first, then the log with a back button.
- Dialogs shrink to fit, and their notes stack.

![The finished summary in the narrow layout](images/run-summary-narrow.png)

The window can go down to 300 by 340 px. When it is short, the system meters in the sidebar hide and the sidebar scrolls.

## Glass look

Settings > Appearance has a **Glass look** switch (since 0.4.0-beta). Off, the default, is the normal look. On gives a translucent window with rounder corners, light edges and a faint sheen, and no corner marks. Dialogs, the Run output, the logs and the PKGBUILD text stay nearly opaque, so they always read well. It applies at once, with no restart, in the light and the dark theme, and the page keeps the same layout and alignment as the default look.

![The Overview with the glass look in the dark theme, over a colourful window that Hyprland blurs](images/glass-overview-dark.png)

![The glass look in the light theme](images/glass-overview-light.png)

![Settings > Appearance: Glass look and Blur behind window](images/glass-settings.png)

The blur behind the window comes from your compositor (on Hyprland, `decoration:blur`), not from archmaid. **Blur behind window** decides whether archmaid counts on it:

- **Auto** (default): translucent when the compositor offers blur (it advertises the `ext-background-effect` protocol, as Hyprland does) or when archmaid runs under Hyprland. Anywhere else the same look is nearly opaque.
- **On**: always translucent. Pick it if your compositor blurs but Auto doesn't see it.
- **Off**: nearly opaque, for a compositor without blur or with blur switched off.

If you see sharp text from other windows through archmaid, your compositor isn't blurring: set **Off**, or turn the compositor's blur on.

The [DMS widget](DMS-Widget) has no switch of its own: when DMS blurs its layers, the widget's top box gets a thin edge and a faint sheen in DMS's primary colour.

## On GNOME

![The Overview on GNOME](images/gnome-overview.png)

The GUI is a plain GTK4/libadwaita application, so it also works on GNOME and KDE Plasma, not only under Hyprland. Where the compositor does not blur what is behind the window, the [glass look](#glass-look) is just translucent, and its sheets stay fully opaque so their text stays readable.

## Dark theme

The GUI follows the desktop's light or dark preference. In the light theme the tags and state text use darker colours so they read at a contrast of at least 4.5:1; the dark theme is unchanged. It follows a switch while the window is open, too, tags included (since v2.5.0).

![The Overview in the dark theme](images/overview-dark.png)

## Keyboard

Everything works without a mouse.

| Where | Keys |
| --- | --- |
| Anywhere | `Tab` and `Shift+Tab` move between controls; `Enter` or `Space` presses the focused one |
| Sidebar | `Up`/`Down` move, `Enter` opens the page |
| Narrow sidebar overlay | `Escape` closes it |
| Dialog | `Enter` presses the default button, `Escape` answers the safe choice |
| Password dialog | type the password, `Enter` authenticates (the button stays off until something is typed) |
| Run timeline | `Tab` enters the step list; `Up`/`Down` move between step rows; `Home`/`End` go to the first and last step; `Enter` or `Space` opens or folds the step |
| Run output | `Home` jumps to the top; `Up` and `Page Up` stop the follow |

## See also

- [[Getting-Started]] for a first run
- [[Actions]] for what each cell does
- [[Packages]] for searching, installing and removing packages
- [[Run-Summary]] for the finished summary
- [[Security-Model]] for the polkit helper and the password handling
- [[Troubleshooting]] when something looks wrong
