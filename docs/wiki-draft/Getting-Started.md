# Getting Started

## 1. Try a dry run first

A dry run makes every changing step **report what it would do** instead of doing it. It needs no password, logs every step to `~/.local/state/archmaid/dryrun/`, and changes nothing else. It still asks the AUR (one request) and runs the read-only orphan query, so the menus show real data.

- **TUI**: `archmaid --dryrun`. A `[dry-run]` tag shows in the header.
- **GUI**: Settings, **Dry run** switch (saved for the next start).

## 2. First run in the TUI

```sh
archmaid
```

The menu lists the actions ([Actions](Actions)). Move with the arrow keys or `j`/`k`, press Enter to start one, `q` to quit. Full Cleanup is first and recommended.

1. Pick an action. Full Cleanup and Update system first show a confirm; the rest look at your system first (a read-only discovery) and show what they found.
2. If a step needs root, a **password popup** appears inside the TUI. See "Passwords" below.
3. The run page shows a live checklist and the output of the current step. `ctrl+c` while a step runs asks whether to abort it.
4. At the end the summary screen shows what changed ([Run Summary](Run-Summary)). Enter or Esc returns to the menu, `l` opens the logs, `q` quits.

The menu also has **System health** and **Held updates**, two read-only screens ([Actions](Actions#system-health-tui)); when something needs attention the menu line says so.

Options: `--dryrun`, `--downloads <folder>` (the folder "Delete old downloads" cleans), `--health-report`, `--version`, `--help`. See [Configuration and State](Configuration-and-State).

## 3. First run in the GUI

Start **archmaid** from your launcher, or run `archmaid-gui`. For a tour of the pages see [GUI Tour](GUI-Tour).

1. The **Overview** shows one cell per action. Full Cleanup is the large one at the top. Each cell carries a tag for what may follow: **root** (a polkit password), **sudo** (the update asks for root through the AUR helper's own `sudo`) or none.
2. Click a cell. Full Cleanup opens a confirm listing its steps:

   ![Full Cleanup's confirm](images/full-cleanup-gate.png)

3. Proceed. The window switches to the **Run** page, which shows the steps and their output.
4. When the run ends, the Run page opens with the run report ([Run Summary](Run-Summary)). The **Logs** page keeps the last runs.

## What Full Cleanup does

In this order. A step that finds nothing to do says so and moves on.

1. **Audits your AUR packages** (read-only, one network request). If a package changed maintainer or gained a co-maintainer since your last audit, archmaid names it and asks before updating. The answer defaults to No; declining skips only the update, and the rest of the cleanup still runs.
2. **Updates the system** (`yay -Syu` or `paru -Syu`, or `sudo pacman -Syu` with no AUR helper; the helper's menus are switched off so nothing waits for an answer), streaming its output.
3. **Trims the package cache** to the 3 newest versions of each package (`paccache -r`).
4. **Looks for orphaned packages** (after the update, so it catches the ones the update left behind). If there are any, it **asks before removing them**: the confirm gives the number of orphans and the total `pacman -Rns` would remove with their now-unneeded dependencies.
5. **Cleans the AUR cache** (`paru -Sc` or `yay -Sc`, whichever AUR helper you use; see [Actions](Actions#aur-helper-paru-or-yay)).
6. **Ages out temp files** with `systemd-tmpfiles --clean`, by your system's `tmpfiles.d` rules (on Arch: 10 days in `/tmp`, 30 days in `/var/tmp`).
7. **Vacuums the journal**: logs older than 2 weeks.
8. **Checks package integrity** (`pacman -Qkq`, a read-only check for missing files).
9. **Updates Hyprland plugins** with `hyprpm update`, only if hyprpm is installed. It is the last step that needs root, on purpose: hyprpm drops the sudo session when it exits.
10. **Drops root access and runs your [updaters](Updaters)** (Flatpak, Oh My Zsh and the rest, as you, after `sudo -k`), if you have any that are installed and switched on.

That is 8 steps in the TUI, 9 with hyprpm, and then your updaters. It does not wipe the package cache; for that use [Clear caches](Actions#clear-caches).

## Passwords

- **TUI.** One password popup up front covers the run. If something needs to re-authenticate mid-run, the popup comes back and names the program that asked. Before anything reaches `sudo`, archmaid checks the password with `su`, so a typo costs no `pam_faillock` attempt. The password is never stored or logged. The TUI drops its sudo ticket on exit, so your next manual `sudo` in that terminal asks again. Where the password popup is shown first, it stands in for the confirm.
- **GUI.** A run asks for your password **once**, in the GUI's own dialog (polkit's `pkttyagent`), and keeps it in memory for that run only: never written anywhere, wiped when the run ends however it ends, and after 60 minutes at most. It answers the AUR helper's (paru or yay) `sudo` prompts and the polkit request for the root steps, so there is one prompt per run. Full Cleanup's root steps run as **one** call to the root helper. Anything else that asks (a `sudo` inside an AUR package's build, say) gets the dialog with its own name, never the kept password. The GUI reads the faillock state first: on a locked account it doesn't ask, and when one more failure would lock it, it warns you.
- **Both.** archmaid runs `su`, `sudo`, `pkexec`, `pkttyagent` and the AUR helper (`paru` or `yay`) from `/usr/bin`, never from your `PATH`, so a program of that name earlier on `PATH` is never handed your password.

## What next

- [Actions](Actions): what every action does and asks.
- [Troubleshooting](Troubleshooting): a password asked twice, no polkit agent and other questions.
