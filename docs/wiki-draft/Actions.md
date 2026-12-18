# Actions

The menu has these actions (the TUI lists them all; the GUI's Overview has a cell for each, and the logs have their own page). Every action works in a [dry run](Getting-Started#1-try-a-dry-run-first), which changes nothing.

"Root" below means a step that runs as root: through `sudo` in the TUI, through the polkit root helper in the GUI. For the GUI, the system update is tagged **sudo** because it asks for root through the AUR helper's own `sudo` calls (or `sudo pacman -Syu`).

| Action | Root? | Asks first? |
| --- | --- | --- |
| [Full Cleanup](#full-cleanup) | yes | the whole run; the orphan removal; an AUR warning |
| [Clear caches](#clear-caches) | only for the package cache | the pick is the confirm |
| [Repair broken packages](#repair-broken-packages) | yes | before reinstalling |
| [Delete old downloads](#delete-old-downloads) | no | lists the items first |
| [Update system](#update-system) | yes (the update's sudo) | the run; an AUR warning |
| [Disable unused services](#disable-unused-services) | yes | you pick the services |
| [Audit AUR packages](#audit-aur-packages) | no | nothing to confirm; read-only |
| [System health](#system-health-tui) (TUI) | no | nothing to confirm; read-only |
| [Held updates](#held-updates-tui) (TUI) | no | nothing to confirm; read-only |
| [Updaters](#updaters-tui) (TUI; the GUI's Settings) | no | no |

## Full Cleanup

**Recommended.** Runs the whole routine in order: AUR audit, system update, package cache trim (3 versions kept), orphan removal, AUR cache, temp files, journal vacuum (older than 2 weeks), integrity check, if installed `hyprpm update`, and last your [updaters](Updaters). The steps, one by one, are in [Getting Started](Getting-Started#what-full-cleanup-does).

- **Needs root:** the system update (through the AUR helper's own `sudo`, or `sudo pacman`), the cache trim, orphan removal, temp files, journal and integrity check. In the GUI all of them but the update run as **one** call to the root helper, so one password covers the run. The updaters at the end do not get root.
- **Asks first:** "Proceed with full cleanup?" before anything starts (in the TUI, when a password is needed, the password prompt is the gate). Then, if the audit finds a high-severity change in your AUR packages, a confirm naming them before the update (default No; declining skips only the update). And a confirm before the orphans go, with both counts.
- **Never:** wipes the whole package cache (it keeps 3 versions of each package; use Clear caches for that); removes anything you did not confirm; touches your downloads, `~/.cache` or services.

![Full Cleanup's confirm](images/full-cleanup-gate.png)

## Clear caches

Measures both caches first, as you and read-only (`~/.cache` with a bounded walk, the package cache with a `paccache -dk0` dry run), then shows a pick of two rows with **nothing ticked**:

- **`~/.cache`** with its size. Note: "Hidden files are kept" (the step is `rm -rf ~/.cache/*`, which leaves dot entries alone, and the size doesn't count them).
- **Entire package cache** with its size and file count, and the warning that you **can't reinstall or downgrade those packages without internet**.

![Clear caches pick](images/clear-caches-pick.png)

- **Needs root:** only the package cache (`paccache -rk0`). `~/.cache` runs as you.
- **Asks first:** the pick *is* the confirm: only what you tick runs. The password is asked after the pick, and only if the package cache is ticked. With both ticked, `~/.cache` is cleared first and the password is asked right before the package cache; a cancelled prompt leaves `~/.cache` cleared and says the run was aborted.
- **Never:** runs anything for an empty pick or a cancel. A row with nothing in it, or one that couldn't be measured, is disabled and says why. With both caches empty you get "No cache to clear" and nothing runs.
- Not part of Full Cleanup. TUI and GUI, not the bar widget.

## Repair broken packages

Finds installed packages with **missing files** (`pacman -Qkq` as you, scanned in parallel), rechecks the flagged ones as root, and **reinstalls the confirmed ones** (`pacman -S`).

- **Needs root:** the recheck and the reinstall.
- **Asks first:** "Reinstall N broken package(s)?" listing them. If nothing is flagged you get a notice that no package is broken, and no password is asked.
- **Never:** touches a package that the root recheck finds complete. In the GUI, the root helper takes at most 256 flagged names; with more, run Repair from the terminal.

## Delete old downloads

Deletes files and folders **not changed in 30 days** from your downloads folder, listing them first. Age is by *ctime*, so a back-dated download isn't mistaken for an old one, and a folder goes only if nothing inside it is new.

- **Which folder:** the first that exists of `--downloads <dir>` (or the GUI's Settings, Downloads folder), `$ARCHMAID_DOWNLOADS`, your XDG download dir, `~/Downloads`, `~/Download`. The confirm names the folder it picked.
- **Needs root:** no.
- **Asks first:** "Delete N item(s) older than 30 days in `<folder>`?" with the names.
- **Never:** deletes your home folder itself, `/` or anything above `$HOME` (every candidate but the flag must lie strictly inside `$HOME`, and even the flag is refused for `$HOME`, `/` or an ancestor); reaches outside the folder (entries are removed in-process, confined to it); deletes a folder with anything new in it.

## AUR helper: paru or yay

**AUR helper: paru or yay** (since 0.7.1-beta). archmaid picks it from `aur_helper` in [`updaters.json`](Updaters#updatersjson) if that is paru or yay and installed (before 1.1.0 it read topgrade's `arch_package_manager`), else the first installed of paru, yay. With neither installed, the AUR cache step is skipped with a note. AUR updates held by a cooldown (yay's age tags) are only known with yay; paru reports none as held.

## Update system

In the GUI it is the **Update system** button on the Overview's Updates card; in the TUI it is a menu item. (Before 1.1.0 it was "Run topgrade".)

Runs the AUR audit exactly as Full Cleanup does, then the system update, streaming its output live: `yay -Syu --noconfirm` or `paru -Syu --noconfirm` with the helper's menus switched off (`--cleanmenu=false --diffmenu=false --editmenu=false` for yay; `--skipreview --noupgrademenu` for paru) so nothing waits for an answer, and the helper's programs pinned to the system's (`--sudo`, `--pacman`, `--makepkg`, `--git`, `--gpg`); or `sudo pacman -Syu --noconfirm` when no AUR helper is installed. When it succeeds, archmaid drops root access and runs your [updaters](Updaters).

- **Needs root:** the AUR helper calls `sudo` itself (in the GUI this is answered with the run's one password); the updaters after it do not.
- **Asks first:** "Update the system (repo and AUR packages)?" (in the TUI the password prompt stands in for it when sudo needs one), and an AUR warning confirm if the audit flags a high-severity change.
- **Never:** cleans caches, removes orphans or touches anything else. A failed update ends the run with its error and the updaters don't run; it never waits on a question, because the commands that would ask one have their menus switched off.

## Disable unused services

Lists systemd services that are **enabled but not currently running** and lets you multi-select which to disable (`systemctl disable --now`).

- **Needs root:** yes, for the disabling.
- **Asks first:** you tick the services; nothing is preselected. If none qualify you get a notice saying what was checked.
- **Never:** offers services that are not loaded, templates or instances (`foo@.service`), or a built-in exclusion list (`systemd-*`, `getty@`, `emergency`, `rescue`, `initrd`, `plymouth`, `shadow`, `pkgstats`, `man-db`, `mkinitcpio`, `modprobe@`, `audit`, `dirmngr`, `gpg-agent`, `keyboxd`, `dm-event`, `lm_sensors`, `nmb`, `archlinux-keyring-wkd-sync`). The root helper also checks each unit before disabling it. It only disables; it never removes or masks a unit.

## Audit AUR packages

A **read-only check** of your foreign packages (`pacman -Qqm`) against the AUR, aimed at the adopt-an-orphan-then-push takeover pattern. It flags:

- **high severity**: a package that was adopted, changed maintainer or gained a co-maintainer since your previous audit; an unreadable snapshot;
- orphaned or out-of-date packages, a removed co-maintainer, a very recent push (within 72 h), packages with 0 votes, and packages no longer on the AUR.

It compares with a snapshot saved by your previous audit (`aur-maintainers.json`); the first audit only records the baseline. High findings stay flagged on every audit until you accept them (the `a` key on the report in the TUI, or the "yes" at the update gate).

- **Needs root:** no.
- **Asks first:** nothing; it changes nothing. (Full Cleanup and Update system run it first and gate the update on a high finding.)
- **Never:** changes your system. Its only network call is the AUR RPC (one request); a dry run reads the snapshot but doesn't advance it.

## System health (TUI)

![The TUI's System health screen: the rows that need attention first, then System, Packages and Hardware](images/tui-system-health.png)

The same eleven read-only checks as the GUI's [System health](GUI-Tour#system-health): nothing is changed, nothing runs as root and no password is asked. The screen lists "Needs your attention" first, then System, Packages and Hardware; a check that could not tell shows `?`, and an ignored one is greyed. Each row has its detail, wrapped to the terminal. The checks run in the background with a spinner, and the notice and the key help stay on screen at any terminal height.

When something needs you, the main menu says so: "System health · 2 things need attention" (and nothing when all is well). archmaid runs the checks once when it starts to know.

| Key | What it does |
| --- | --- |
| `↑`/`↓`, `j`/`k` | Move between the rows. |
| `c` | Copy the row's command to the terminal's clipboard (OSC 52, if your terminal allows it) and print it, so you can copy it by hand. archmaid never runs it. |
| `o` | Print the row's link (archmaid never starts a browser, so it works over SSH and as root). |
| `i` | Ignore the row's items, as **Ignore** does in the GUI. New problems in the same check still show. |
| `u` | Undo: stop ignoring what is ignored on the row. |
| `r` | Run the checks again. |
| `Esc`, `q` | Back to the menu. |

Ignoring uses the same list as the GUI (`health-ignore.json`, see [Configuration and State](Configuration-and-State#the-system-health-ignore-list)). In a `--dryrun` the list is left as it is.

- **Needs root:** no. **Asks first:** no.

## Held updates (TUI)

![The TUI's Held updates screen: the AUR updates in their cooldown and the audit's holds, with the command to run](images/tui-held-updates.png)

Some AUR updates are held back on purpose (see [Held updates](GUI-Tour#held-updates) in the GUI Tour): those younger than 72 hours, and packages the AUR audit holds. This screen lists them. A cooldown row shows the age, `old → new` and when it is free; an audit row says why it is held. The menu says "Held updates · 3 held" when there are any, and the cooldown rows only count while the update check ran in the last day.

For each held update the screen prints the command to run yourself, for example `paru -S spotify` (or `yay`), after you have read the package's PKGBUILD. **The TUI never installs AUR packages.** The GUI's [Packages](Packages) page does the review and the update for you.

- **Needs root:** no. **Asks first:** no; it only reads.

## Updaters (TUI)

In the TUI it is a menu item; in the GUI it is the Updaters card on the Settings page. It lists the [updaters](Updaters) that run after the system update, switches them on and off, lists the git repositories to pull and rescans the machine. **Space** toggles, **a** adds a git repository (type the path), **x** removes one, **r** rescans, **s** saves, **Esc** goes back. Saves to `~/.config/archmaid/updaters.json`.

- **Needs root:** no. **Asks first:** no. **Never:** runs an updater (Update system does), or writes over a file it can't read.

## View log

Pick a run and a category (update, orphans, cleanup, AUR audit; runs from before 1.1.0 are "Topgrade (old runs)") and read its log. In the GUI this is the Logs page. See [Configuration and State](Configuration-and-State).
