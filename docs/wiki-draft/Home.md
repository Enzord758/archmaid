# archmaid

archmaid is housekeeping for **Arch Linux and CachyOS**. From one menu it updates the system (`yay`, `paru` or `pacman`) and then your [updaters](Updaters) (Flatpak, Oh My Zsh and more), cleans the package and AUR caches, removes orphaned packages, ages out temp files, vacuums the journal, checks package integrity and audits your AUR packages for maintainer takeovers. Every destructive step asks first, and a **dry run** shows what would happen without doing it.

![The Overview page of the GUI](images/overview.png)

**Versions.** 1.0.0 is the first stable release; from it on archmaid follows semantic versioning. Everything before was beta (0.1.0-beta to 0.8.1-beta, once tagged v2.0.0 to v2.8.0) or alpha. The old-to-new table is in the [Changelog](https://github.com/Enzord758/archmaid/blob/main/CHANGELOG.md#versions).

## The parts

| Part | What it is |
| --- | --- |
| **`archmaid`** | A terminal UI (Bubble Tea, Tokyo Night colours). Root comes from `sudo`; the password is typed into the TUI, never on the raw terminal. |
| **`archmaid-gui`** | A GTK4/libadwaita window with Overview, Packages, Run, Logs and Settings pages. Root steps go through **polkit** to a small root helper. |
| **`archmaid-helper`** | The root helper at `/usr/lib/archmaid/archmaid-helper`. It is never setuid; polkit (`pkexec`) is the only way to root. See [Security Model](Security-Model). |
| **DMS widget** | A [DankMaterialShell](https://github.com/duxlabs-dev/dux-shell) bar widget: pending updates (with an unfoldable list), the last run, AUR findings. It only reads state files. See [DMS Widget](DMS-Widget). |

## Who it is for

Arch and CachyOS users who want routine maintenance (update, trim caches, remove orphans, check the system) in one place, who like to see each step before it runs, and who use either a desktop with polkit (GUI) or just a terminal (TUI). archmaid is built for a single-user desktop machine, not as a fleet tool.

## Main features

- **Full Cleanup**: AUR audit, system update, package cache trim, orphan removal, AUR cache, temp files, journal and an integrity check, in a fixed order.
- **Clear caches**: measure `~/.cache` and the package cache, then tick what to clear.
- **Packages** (GUI): search the repositories and the AUR, install and remove from a confirm sheet; an AUR package is built as you after you have read its PKGBUILD. See [Packages](Packages).
- **System health**: eleven read-only checks, from failed services and a needed restart to Arch news since your last update and drive health, in the GUI ([GUI Tour](GUI-Tour#system-health)), in the TUI ([Actions](Actions#system-health-tui)) and as a Health row in the [DMS Widget](DMS-Widget#the-health-row).
- **Held updates**: the AUR updates held back by the cooldown or the AUR audit, in the GUI and the TUI ([Actions](Actions#held-updates-tui)).
- **Repair broken packages**, **Delete old downloads**, **Disable unused services**, **Audit AUR packages**, **Update system**, and the [Updaters](Updaters) that run after the update.
- An **end-of-run summary**: packages changed, space freed per area, what needs your attention (a restart, new `.pacnew` files, an AUR warning). See [Run Summary](Run-Summary).
- **Logs** of the last five runs, and a state file the widget reads.
- An opt-in **glass look** for the GUI, blurred by your compositor (Hyprland), set in Settings > Appearance. See [GUI Tour](GUI-Tour#glass-look).
- Careful passwords: checked with `su` first so a typo costs no `pam_faillock` attempt, never stored or logged.

All actions are described in [Actions](Actions).

## Quick start

```sh
git clone https://github.com/Enzord758/archmaid.git ~/archmaid
P=$(mktemp -d) && cp ~/archmaid/packaging/arch/PKGBUILD ~/archmaid/packaging/arch/archmaid.install "$P"/ && cd "$P" && makepkg -s
sudo pacman -U "$P"/archmaid-git-r*.pkg.tar.zst "$P"/archmaid-gui-git-r*.pkg.tar.zst
archmaid --dryrun
```

Then try the same in the GUI: Settings, Dry run. Details in [Installation](Installation) and [Getting Started](Getting-Started).

## Pages

**Using archmaid**

- [Installation](Installation): packages, dependencies, the updates timer, upgrading, uninstalling.
- [Getting Started](Getting-Started): first run in the TUI and the GUI, dry run, passwords.
- [Actions](Actions): every action, what needs root, what it asks first.
- [Run Summary](Run-Summary): reading the end-of-run summary.
- [GUI Tour](GUI-Tour): the GUI page by page.
- [Packages](Packages): search, install and remove packages, the AUR review.
- [DMS Widget](DMS-Widget): the bar widget.
- [Configuration and State](Configuration-and-State): settings, logs, state files, flags.
- [Troubleshooting](Troubleshooting): common questions.

**Under the hood**

- [Security Model](Security-Model): what runs as root and why.
- [Development](Development): building, testing, the code map.

The release history is the [Changelog](https://github.com/Enzord758/archmaid/blob/main/CHANGELOG.md).

## A note on how it was made

This project was written almost entirely by an AI agent (Claude Code), directed and reviewed by a human who made every decision about what runs as root, what gets deleted and what ships. The tests cannot reach a real `sudo`, `pacman` or your state folder. Read the code with the skepticism you would give any code, and do a dry run first.
