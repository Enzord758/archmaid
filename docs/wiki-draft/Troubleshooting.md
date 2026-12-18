# Troubleshooting

## Why was my password asked twice?

- **TUI.** One popup up front covers the run. It comes back mid-run only when something needs to re-authenticate (your sudo ticket lapsed during a long update, or `timestamp_timeout=0` is set), and the popup **names the program that asked**. With Clear caches, if you tick both rows, `~/.cache` is cleared first and the password is asked right before the package cache.
- **GUI.** One prompt per run, kept in memory for that run only. An AUR install with missing repo dependencies has two root steps, but the second is answered with the kept password, so you are asked once (the sheet says "once" or "up to twice", and a dry run asks nothing). A second prompt means something *other than archmaid's own steps* asked, and it appears in the desktop dialog with its own name (a `sudo` inside an AUR package's build, for example). The GUI keeps nothing for a run if `PATH` has a `sudo`, `su`, `pkexec`, `doas`, `run0`, `please` or `sudo-rs` (or a relative entry) before `/usr/bin/sudo`: then every prompt asks you, and the run's output and the update log name the file.

## A `sudo` prompt showed up in my terminal

In the TUI nothing should ever prompt on the raw terminal; sudo asks through archmaid's popup. If you see a bare prompt, you are probably running an old `install.sh` build or a step outside archmaid. Check that `command -v archmaid` prints `/usr/bin/archmaid` and see [Installation](Installation#upgrading).

## "Not authorised" or no password dialog in the GUI

The GUI needs a polkit agent to ask for root. It registers polkit's own text agent, `pkttyagent` (in the `polkit` package). If that is missing it falls back to your desktop's agent (for example polkit-gnome) and says so in the status line. With neither, root steps end as "Not authorised". Install `polkit` (a dependency of `archmaid-git`) and make sure your desktop runs a polkit agent.

## "Account locked" or a faillock warning

archmaid checks every password with `su` first, so a typo costs no `pam_faillock` attempt. The GUI also reads the faillock state: on a locked account it doesn't ask, and when one more failure would lock the account it warns you first. After three wrong passwords in the TUI, the steps that need root are skipped and the run ends as *incomplete*.

## "No cache to clear"

[Clear caches](Actions#clear-caches) measured both `~/.cache` and the package cache and found both empty, so there is nothing to pick. If a cache couldn't be measured, the message says why (for example `paccache` missing: install `pacman-contrib`). `~/.cache` ignores hidden entries, so a folder holding only dot entries counts as empty.

## The AUR audit flags a maintainer change

The audit compares every AUR package's current maintainer and co-maintainers with your previous audit. A high finding ("changed maintainer", "adopted by ...", "co-maintainer ... added") means someone else can now push to that package, which is exactly how an adopt-then-push takeover works.

1. Open the package's AUR page and its recent commits. Check who the new maintainer is and what the latest push changed.
2. If it is legitimate, accept it: answer **yes** at the update gate, or press `a` on the audit report in the TUI. The snapshot is then updated and the package is not flagged again.
3. If you are unsure, say no. Declining skips only the update; the rest of Full Cleanup still runs.

A finding stays flagged on every audit until accepted. The first audit only records the baseline. An unreadable snapshot is also flagged high; don't just delete it (see [Configuration and State](Configuration-and-State#the-aur-snapshot)).

## The widget doesn't update

- The pill shows nothing at 0 or unknown. Check that the timer is on: `systemctl --user status archmaid-updates-check.timer`, and enable it with `systemctl --user enable --now archmaid-updates-check.timer`.
- The count needs `checkupdates` (`pacman-contrib`, `fakeroot`). When you are offline the old file stays; a count older than 3 days shows as unknown.
- The widget isn't listed in DMS Settings: DMS doesn't rescan plugins while it runs. Restart DMS once, then enable it under Plugins and add it to the bar.
- After an archmaid update the popout lacks a new line: restart DMS or run `dms ipc call plugins reload archmaid`.
- No chevron and no list under Updates after updating archmaid: the file is still the old one. Press **Check for updates** on the GUI's Overview, or run `systemctl --user restart archmaid-updates-check.service`. If the Updates row shows nothing at all, reload the widget too, because an older widget can't read the v3 file. The list also needs a count under 3 days old.
- The widget reads `~/.local/state/archmaid/`; a dry run never changes it.
- "Run Full Cleanup" does nothing: if `archmaid-gui` isn't on `PATH` it needs `$TERMINAL` in DMS's session environment. See [DMS Widget](DMS-Widget).

## There are no colours (or too many)

The tools archmaid runs write into a pipe, so it asks yay or paru (and the pacman they run) for colour itself. `NO_COLOR` (set and not empty) turns that off. The [updaters](Updaters) get no colour switch: a tool that writes into a pipe usually turns its own off. Logs are always plain text.

## Where are the logs?

`~/.local/state/archmaid/<YYYYMMDD-HHMM>/`, one file per category, and the newest 5 runs are kept. Dry runs log to `~/.local/state/archmaid/dryrun/`. In the TUI use View log (or `l` on the summary screen); in the GUI use the Logs page; the widget's **Log folder** button opens the folder. See [Configuration and State](Configuration-and-State#the-state-folder-localstatearchmaid).

## Full Cleanup didn't remove the package cache

By design: it trims to the 3 newest versions of each package. To empty it, use [Clear caches](Actions#clear-caches) and tick "Entire package cache".

## I can read other windows through the glass look

The glass look leaves the blur to your compositor. If text from the windows behind archmaid shows through sharp, the compositor isn't blurring: on Hyprland, check that `decoration:blur:enabled` is on; elsewhere set Settings > Appearance > **Blur behind window** to **Off**, which keeps the same look nearly opaque. archmaid asks for the blur through the `ext-background-effect` protocol (GTK only sends the request with archmaid's glass rule; see the [GUI Tour](GUI-Tour#glass-look)).

## System health says something needs my attention

Open the sheet from the Overview's System health cell: the rows at the top say what and why, and most have a **Copy command** button with the command to look closer or fix it (hover it to see the command). A few notes:

- **Clock sync**: turn on automatic time (`timedatectl set-ntp true`).
- **Package lock**: only remove the lock when no pacman, yay or paru is running; archmaid checks that before it says so.
- **AUR packages**: "gone" only names packages the AUR audit has seen in the AUR before. Your own local builds are counted as local builds, never as a problem, and a package flagged out of date is a note, not a problem.
- **Something you can't or won't fix keeps the cell amber**: press **Ignore** on that row. New problems in the same check still show.
- **Drive health** shows `?` when udisks2 isn't running; archmaid doesn't start it.
- **In the TUI**, open System health from the menu (the menu line says how many things need attention): `c` copies a row's command, `o` prints its link, `i` ignores and `u` undoes, `r` re-runs ([Actions](Actions#system-health-tui)).
- **The widget's Health row says "Not checked yet"**: there is no `health.json`, or it is older than 3 days. Enable the [timer](Installation#enable-the-updates-timer), or run `archmaid --health-report` once.

## Still stuck?

Run a [dry run](Getting-Started#1-try-a-dry-run-first) to see what a step would do, read the run's log, and open an issue at <https://github.com/Enzord758/archmaid/issues> with the log text (look through it for anything private first).

## An updater didn't run

Open the run's Update log (Logs page, or View log in the TUI): every updater is a row with its reason.

- **Not in the list at all:** the tool isn't installed, or the thing it updates isn't (`flatpak` with no app or runtime installed, `oh-my-zsh` with no `~/.oh-my-zsh`, `git-repos` with no repository in `git_repos`). The Settings → Updaters list has a collapsed "Not installed" group that says why.
- **"updaters.json is invalid: …":** the file has an unknown key or a bad value, so no updater ran and nothing was guessed. Fix the line the message names (or delete the file); the Settings list shows the same error and won't write over the file. See [Updaters](Updaters#updatersjson).
- **Skipped, nothing else:** the system update failed, was declined (the AUR warning) or was skipped, and the updaters wait for it.
- **Flatpak (system) skipped in the TUI:** "the terminal is not held, Flatpak system apps could ask for a password on it". archmaid runs it only while it holds the terminal; an archmaid started in an unusual way (its input redirected from another terminal) doesn't. The GUI has no such limit.
- **"archmaid: sudo is refused for user-level updaters; they run without root." in an updater's output:** the tool started `sudo` (or `su`, `doas`, `pkexec`, `run0`) by name. Updaters run without root, after archmaid dropped it. A custom entry whose `argv` is one of those programs is refused earlier, as an invalid `updaters.json`.
