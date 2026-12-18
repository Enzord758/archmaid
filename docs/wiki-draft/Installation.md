# Installation

archmaid ships as an Arch package build (`PKGBUILD`) in [`packaging/arch`](https://github.com/Enzord758/archmaid/tree/main/packaging/arch). It makes two packages from one checkout:

| Package | Contents |
| --- | --- |
| **`archmaid-git`** | The TUI, the root helper, the polkit policy, the DMS widget and the updates timer. A complete install on its own; no GTK. |
| **`archmaid-gui-git`** | The GTK4/libadwaita GUI with its launcher entry and icon. Requires the exact `archmaid-git` of the same build. |

**Install the two together, from the same build.** The GUI runs the same root helper, whose verbs must match. On a terminal-only machine, install `archmaid-git` alone.

## Build and install

```sh
git clone https://github.com/Enzord758/archmaid.git ~/archmaid   # or: git -C ~/archmaid pull --ff-only
P=$(mktemp -d) && cp ~/archmaid/packaging/arch/PKGBUILD ~/archmaid/packaging/arch/archmaid.install "$P"/ && cd "$P" && makepkg -s
sudo pacman -U "$P"/archmaid-git-r*.pkg.tar.zst "$P"/archmaid-gui-git-r*.pkg.tar.zst
```

`makepkg` clones `main` from GitHub. A cold build of the GUI takes several minutes (gotk4's cgo). To build a local checkout or pin a tag or commit, see [`packaging/arch/README.md`](https://github.com/Enzord758/archmaid/blob/main/packaging/arch/README.md).

## Dependencies

- **Build** (`makedepends`): `git`, `go`, `gtk4`, `libadwaita`, `libgirepository`, `pkgconf`. The GUI's are needed even if you install only `archmaid-git`, because one `build()` makes both.
- **`archmaid-git`**: `glibc`, `pacman`, `pacman-contrib` (`checkupdates`, `paccache`), `fakeroot`, `polkit`, `systemd`.
- **`archmaid-gui-git`**: `gtk4`, `libadwaita`, `libgirepository`, `glib2`, `glibc` and the matching `archmaid-git`.
- **Optional**: an AUR helper, `paru` or `yay` (the update itself, AUR updates and the AUR cache; with neither, Update system runs `sudo pacman -Syu`), `flatpak`, `github-cli` and `git` (their [updaters](Updaters)), `zsh` (the Oh My Zsh updater), `dux-shell` (the bar widget; it replaces `dms-shell`), `udisks2` (drive health in System health).

For the GUI, polkit's text agent `pkttyagent` (part of `polkit`) lets it ask for the password in its own dialog. Without it the GUI falls back to your desktop's polkit agent (for example polkit-gnome) and says so in its status line; with neither, root steps end as "Not authorised".

## What gets installed

- `/usr/bin/archmaid`, `/usr/bin/archmaid-gui`
- `/usr/lib/archmaid/archmaid-helper` (root-owned, 0755, **not setuid**) and `/usr/share/polkit-1/actions/org.archmaid.helper.policy`
- `/etc/xdg/quickshell/dms-plugins/archmaid/`: the DMS widget
- `/usr/lib/archmaid/archmaid-updates-check` and the user units `archmaid-updates-check.service` and `.timer`
- the GUI's `.desktop` entry, icon and AppStream metainfo

The TUI has no launcher entry; start it from a terminal with `archmaid`.

## Enable the updates timer

The widget's pending-update count comes from a **systemd user timer**: no root, read-only. It runs `checkupdates` (and `paru -Qua` or `yay -Qua`, for the AUR helper archmaid picks) 3 minutes after login and then every 30 minutes.

```sh
systemctl --user enable --now archmaid-updates-check.timer
```

Turn it off with `systemctl --user disable --now archmaid-updates-check.timer`. The package never enables it for you.

## Add the DMS widget

1. Install `dms-shell` if you don't have DankMaterialShell.
2. **Restart DMS once** (log out and in, or restart its service). DMS does not rescan plugins while it runs, so a widget installed while DMS was running isn't listed until then. Later widget updates are picked up with `dms ipc call plugins reload archmaid`.
3. DMS Settings, **Plugins**: enable "archmaid".
4. DMS Settings, **Dank Bar**: add the "archmaid" widget to a bar section.

More in [DMS Widget](DMS-Widget).

## TUI only, without a package: `install.sh`

```sh
git clone https://github.com/Enzord758/archmaid.git ~/archmaid && cd ~/archmaid && ./install.sh
```

This builds the TUI with Go into `~/.local/bin/archmaid` (set `PREFIX` for another prefix; add `~/.local/bin` to your `PATH` if it isn't there). There is **no helper, no GUI and no widget**. Don't use it next to the packages: `~/.local/bin` usually comes before `/usr/bin` on `PATH`, so its binary would shadow the package's. Remove it with `./install.sh --uninstall`.

## Upgrading

Pull, rebuild and install both packages again with the commands under "Build and install". Nothing needs migrating; the [Changelog](https://github.com/Enzord758/archmaid/blob/main/CHANGELOG.md) has release notes. After a widget update, restart DMS or reload the plugin (above), and run `systemctl --user start archmaid-updates-check.service` to get the new update list at once (see [DMS Widget](DMS-Widget#the-update-list)).

If you ever used `install.sh`, remove that build first (`~/archmaid/install.sh --uninstall && hash -r`, then `command -v archmaid` must print `/usr/bin/archmaid`). A build from before the 0.1.0-beta refactor deletes old run folders at every start (even for `--help`) and rewrites the AUR snapshot in the old format, which drops the co-maintainer records.

## Uninstalling

```sh
systemctl --user disable --now archmaid-updates-check.timer
sudo pacman -R archmaid-gui-git archmaid-git
```

Remove the widget from the bar first if you like. Your data stays until you delete it: `~/.local/state/archmaid/` (logs and state) and `~/.config/archmaid/gui.json` (GUI settings). See [Configuration and State](Configuration-and-State).

**Since 1.1.0 archmaid does not use topgrade.** If you had installed it for archmaid you can remove it (and `~/.config/topgrade.toml`, if nothing else uses it): see [Updaters](Updaters#moving-from-topgrade).
