# Arch packages (archmaid-git, archmaid-gui-git)

`PKGBUILD` is a split package built from one checkout, with `-buildmode=pie
-trimpath -mod=readonly -modcacherw` and makepkg's CGO flags for every binary:

- **`archmaid-git`**: the TUI (`cmd/archmaid/`), the root helper
  (`cmd/archmaid-helper/`), the polkit policy, the DMS widget and the
  updates timer. No GUI toolkit in its `depends`.
- **`archmaid-gui-git`**: `archmaid-gui`, built from the `gui/` module
  (gotk4, cgo), with its `.desktop` entry, icon and AppStream metainfo.
  It depends on `gtk4`, `libadwaita`, `libgirepository` (gotk4 links
  `libgirepository-1.0` directly) and on the exact `archmaid-git` of the
  same build, because it runs the same root helper through `pkexec`.

Building needs `gtk4`, `libadwaita`, `libgirepository` (it owns
`gobject-introspection-1.0.pc` and `girepository.h` on Arch; the
`gobject-introspection` package, with g-ir-scanner and python, isn't needed)
and `pkgconf` as makedepends, whichever package you install. A cold build
of `archmaid-gui` takes several minutes (gotk4's cgo).

`check()` runs the helper's and the DMS widget's tests and the GUI's plain-Go
view-model tests (`gui/internal/runview`). The GUI's display tests need a
private headless display, so they stay out of `check()`; run `make gui-test`
from a checkout.

### Why two packages

The DMS widget opens `archmaid-gui` when it is on PATH and falls back to the
TUI in a terminal, so `archmaid-git` alone is a complete install and the GUI
is a choice:

- **For the split:** a terminal-only or minimal machine doesn't pull in the
  GTK4/libadwaita stack (and its GStreamer, Vulkan and X11 libraries); you
  pick the front end the widget opens by installing `archmaid-gui-git` or
  not; and the GUI can be held back without holding back the TUI and
  helper.
- **Against:** one more package name, and building either still needs the
  GUI's makedepends (makepkg runs one `build()` for both).

**Install the two packages together, from the same build.** The GUI runs on
the real engine and Driver (root steps through polkit, the update's sudo
through its password dialog) and has been run live, on the owner's desktop
and in the test VM. The DMS widget opens it when it is installed. On a
machine where you want the TUI only, install `archmaid-git` alone.

### Requirements and optional packages

`archmaid-git` depends on `glibc`, `pacman`, `pacman-contrib`, `fakeroot`,
`polkit` and `systemd`. archmaid also runs `sudo` for the system update and
the TUI's root steps (it asks for your password in its own window, never on
the terminal). topgrade is **not** needed any more (since 1.1.0): Update
system runs `yay -Syu` or `paru -Syu`, or `sudo pacman -Syu` with neither.
Optional dependencies, which the PKGBUILD lists:

| Package | What it adds |
|---|---|
| `paru` or `yay` | the AUR: updates, the AUR cache step, the Packages page's builds (without one, Update system runs `sudo pacman -Syu`) |
| `flatpak` | the Flatpak user and system updaters |
| `github-cli` | the `gh extension upgrade --all` updater |
| `git` | the git-repos updater (the GUI also installs AUR packages with it) |
| `zsh` | the Oh My Zsh updater (Oh My Zsh itself is yours, in `~/.oh-my-zsh` or `$ZSH`) |
| `dux-shell` / DankMaterialShell | the bar widget, and the DMS plugin updater (`dms plugins update --all`) |
| `archmaid-gui-git` | the GTK4 window |

### Configuration

The updaters (what runs after the system update) are chosen in the TUI's
Updaters screen or the GUI's Settings → Updaters, and saved to
`~/.config/archmaid/updaters.json` (`$XDG_CONFIG_HOME` is honoured). The file
is optional and plain JSON; every key is optional:

```json
{
  "aur_helper": "paru",
  "disabled": ["dms-plugins"],
  "enabled": [],
  "git_repos": ["~/dotfiles"],
  "custom": [
    {"id": "my-tool", "title": "My tool", "argv": ["my-tool", "update"], "timeout": "20m"}
  ]
}
```

`aur_helper` is `"paru"` or `"yay"` (left out: the first installed, paru
first); the update-check timer reads it too. `disabled` and `enabled` list
updater ids (`flatpak-user`, `flatpak-system`, `oh-my-zsh`, `dms-plugins`,
`git-repos`, `gh-extensions`, `rustup`, `cargo-update`, `pipx`, `uv-tools`, `mise`,
or a custom id); `git_repos` are absolute paths
or start with `~/`; a `custom` entry is an `id` (lower-case words joined by
`-`), an `argv` list (never a shell string, never `sudo`, `su`, `pkexec`,
`doas` or `run0`; an `id` equal to a built-in's replaces that built-in) and optionally `title`, `detect_bin` and a `timeout` such as
`"5m"`. A file with an unknown key or a bad value is refused as a whole: the
update still runs, the updaters are skipped with a visible row. The full
description is in the project README, "Updaters".

## Build locally (no install)

Only committed state is built, so commit first. Build in a scratch copy:
makepkg writes `pkgver()`'s result back into the PKGBUILD it builds from
(`pkgver=r0.0000000` becomes `r969.6ab11c4`), so a build in this directory
leaves the tracked `PKGBUILD` changed. `./build.sh [makepkg options]` does
the copy: it puts `PKGBUILD` and `archmaid.install` into a new `mktemp -d`
folder, runs makepkg there with your options and environment, and prints
the folder (`ARCHMAID_PKGBUILD_DIR` names one instead). By hand, copy
`archmaid.install` along with `PKGBUILD` (`install=` names it, and makepkg
refuses to build without it).

Set `W` to the checkout whose commit you want to build, and check that it is
the branch you mean. It must contain `packaging/arch/`; an old checkout on
`main` from before the refactor doesn't, and its HEAD would build the old
code. Normally that is `~/archmaid` itself, on `main` brought up to date
first (`git -C ~/archmaid pull --ff-only`). To build another branch or
commit, make a separate worktree of it and use that as `W`:

```sh
W=~/archmaid && git -C "$W" log -1 --format='%h %s' && \
P=$(mktemp -d) && cp "$W"/packaging/arch/PKGBUILD "$W"/packaging/arch/archmaid.install "$P"/ && cd "$P" && \
ARCHMAID_REPO="file://$HOME/archmaid" ARCHMAID_FRAGMENT="commit=$(git -C "$W" rev-parse HEAD)" makepkg -s
```

`ARCHMAID_REPO` is the repository makepkg clones: `~/archmaid` holds every
branch, including the one `$W` checks out, so the commit is found there. The
paths are given explicitly because the scratch directory isn't a git
checkout. It leaves `archmaid-git-r<N>.<hash>-1-x86_64.pkg.tar.zst` and
`archmaid-gui-git-…` in `$P`, where `<hash>` is the first 7 characters of
the commit.

`ARCHMAID_REPO` / `ARCHMAID_FRAGMENT` override the `source` URL and ref. By
default the PKGBUILD clones the upstream GitHub repo at `branch=main`. For a
release, pin `_fragment` to `tag=vX.Y.Z` or `commit=<sha>`.

If you build in this directory instead, `pkg/`, `src/`, `*.pkg.tar.*` and
makepkg's `archmaid/` clone are gitignored here, but `PKGBUILD` comes out
with makepkg's `pkgver`: `git checkout packaging/arch/PKGBUILD` undoes it.

## Install

You run this yourself (it needs root). From `$P`, after the build above:

```sh
sudo pacman -U "$P"/archmaid-git-r*.pkg.tar.zst       # the TUI, the helper and the policy
sudo pacman -U "$P"/archmaid-gui-git-r*.pkg.tar.zst   # the GUI; install both together, from the same build
```

(`makepkg -si` with the same environment, or `./build.sh -si`, builds and
installs both at once.)

## What it installs

`archmaid-git`:

| Path | Mode | Notes |
|---|---|---|
| `/usr/bin/archmaid` | 0755 | the TUI |
| `/usr/lib/archmaid/archmaid-helper` | 0755 root:root | **not setuid**; run via `pkexec` |
| `/usr/share/polkit-1/actions/org.archmaid.helper.policy` | 0644 | one action per helper verb |
| `/usr/share/doc/archmaid/helper.md` | 0644 | helper docs |
| `/etc/xdg/quickshell/dms-plugins/archmaid/{plugin.json,ArchmaidWidget.qml,state.js}` | 0644 | DMS widget plugin (system plugin dir); enable it in DMS |
| `/usr/lib/archmaid/archmaid-updates-check` | 0755 | runs `checkupdates` and `paru -Qua` or `yay -Qua` (the AUR helper archmaid works with), writes the pending counts |
| `/usr/lib/systemd/user/archmaid-updates-check.{service,timer}` | 0644 | user timer, every 30 min; `systemctl --user enable --now archmaid-updates-check.timer` |

`archmaid-gui-git`:

| Path | Mode | Notes |
|---|---|---|
| `/usr/bin/archmaid-gui` | 0755 | the GTK4/libadwaita front end |
| `/usr/share/applications/io.github.enzord758.archmaid.desktop` | 0644 | `Exec=archmaid-gui`, `Terminal=false`; named after the application id so the window's `app_id` matches it |
| `/usr/share/icons/hicolor/scalable/apps/io.github.enzord758.archmaid.svg` | 0644 | the project icon (`packaging/archmaid.svg`) under the application id |
| `/usr/share/metainfo/io.github.enzord758.archmaid.metainfo.xml` | 0644 | AppStream; `project_license` is `GPL-3.0-or-later` |

License: `GPL-3.0-or-later`. It is one of Arch's common licences, so the packages do not install a copy; `LICENSE` in the repo is the full text.
