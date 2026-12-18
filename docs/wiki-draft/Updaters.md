# Updaters

Since 1.1.0 archmaid no longer uses topgrade. **Update system** (and Full Cleanup) updates the system itself, and then runs your **updaters**: the user-level tools on your machine that have something to update. This page is what they are, how to choose which run, and the one file that holds the choice.

## What runs, in what order

1. **The system update** (as root, through `sudo`): `yay -Syu --noconfirm …` or `paru -Syu --noconfirm …`, which update the repositories and the AUR together, or `sudo pacman -Syu --noconfirm` when neither is installed. See [Actions](Actions#update-system).
2. In Full Cleanup, the rest of its root steps and hyprpm, as before.
3. **Root is dropped** (`sudo -k`; in the GUI the kept password is wiped too).
4. **Your updaters**, one after the other, as you, grouped by kind.

If the system update fails, is declined (the AUR warning) or is skipped, no updater runs. A failed or hung updater fails its own row and the next one still runs.

## The built-in updaters

| Updater | What it runs | Shown when |
| --- | --- | --- |
| `flatpak-user` | `flatpak update --user -y` | `flatpak` is installed and has an app or runtime for you |
| `flatpak-system` | `flatpak update --system -y` | `flatpak` is installed and has a system app or runtime. Flatpak asks polkit itself (an update in your own desktop session needs no password; installing a new runtime may show your desktop's dialog). In the TUI it runs only while archmaid holds the terminal, so a password prompt can never land on it |
| `oh-my-zsh` | `zsh ~/.oh-my-zsh/tools/upgrade.sh` (the folder in `$ZSH` if it is set) | `zsh` is installed and Oh My Zsh's folder exists |
| `dms-plugins` | `dms plugins update --all` | `dms` is installed and its version has `--all` (older ones are skipped with a reason) |
| `git-repos` | `git -C <repository> pull --ff-only --recurse-submodules`, once per repository you list; git never asks for credentials | `git` is installed and `git_repos` has at least one repository |
| `gh-extensions` | `gh extension upgrade --all` | `gh` (GitHub CLI) is installed, has an extensions folder and answers `gh extension list` |

archmaid looks for these by checking that files exist, which starts nothing and takes a few milliseconds. It looks again at every run and every time you open the list, so a tool you installed a minute ago is found. Each updater has a time limit (10 minutes unless a custom entry says more); one that hangs is stopped and shown as failed.

Each one has a risk tag in the list: the Flatpak and GitHub CLI ones are low; Oh My Zsh, DMS plugins and git repositories change code in your home folder and are medium.

## Choosing which run

- **TUI:** the **Updaters** menu entry. One row per found updater with a switch (space), its risk, "asks polkit" where it applies and "custom" for your own entries; the tools that aren't installed are in a collapsed "Not installed" group with the reason. Git repositories are added (`a`, then type the path) and removed (`x`) there. `r` rescans, `s` saves, `Esc` goes back.
- **GUI:** Settings → Updaters, the same list; a switch saves at once. A malformed file shows a banner with the error, and nothing is written over it.

Both save to `~/.config/archmaid/updaters.json`. You can also write it by hand.

## updaters.json

`~/.config/archmaid/updaters.json` (`$XDG_CONFIG_HOME/archmaid/updaters.json` if that is set; mode 0600). The file is optional and every key is optional:

```json
{
  "aur_helper": "paru",
  "disabled": ["dms-plugins"],
  "enabled": [],
  "git_repos": ["~/dotfiles", "/home/me/src/tools"],
  "custom": [
    {
      "id": "rustup",
      "title": "Rust toolchains",
      "argv": ["rustup", "update"],
      "timeout": "20m"
    },
    {
      "id": "npm-globals",
      "title": "npm global packages",
      "argv": ["npm", "update", "-g"],
      "detect_bin": "npm"
    }
  ]
}
```

| Key | Meaning |
| --- | --- |
| `aur_helper` | `"paru"` or `"yay"`. Left out, archmaid picks the first one installed (paru first). It also decides the helper for Full Cleanup's AUR cache step, the run report and the update check behind the [widget](DMS-Widget). |
| `disabled` | Updater ids that never run (`flatpak-user`, `flatpak-system`, `oh-my-zsh`, `dms-plugins`, `git-repos`, `gh-extensions`, or a custom id). |
| `enabled` | Ids to switch on, for updaters that ship switched off. None does in 1.1.0, so it is empty today. |
| `git_repos` | The repositories `git-repos` pulls: absolute paths or paths that start with `~/`. |
| `custom` | Your own updaters (below). |

**Custom updaters.** Each entry has:

- `id`: lower-case words joined by `-` (`rustup`, `npm-globals`); not an id of a built-in updater, and not used twice;
- `argv`: the program and its arguments as a list, never one shell string. `sh -c "…"` is refused, and so are `sudo`, `su`, `pkexec`, `doas` and `run0` (an updater runs without root);
- `title` (optional): what the run shows; the id by default;
- `detect_bin` (optional): a program name, not a path, that must be on your `PATH` for the entry to show up; the first word of `argv` by default;
- `timeout` (optional): a duration such as `"90s"` or `"20m"`, at most 24 hours; 10 minutes by default.

The TUI and GUI list custom entries but don't edit them: change them in the file.

**A file that can't be used is never trimmed or guessed at.** An unknown key, a repository path that isn't absolute or `~/…`, an `aur_helper` other than paru or yay, a bad custom entry: the whole file is refused. The system update still runs; the updaters are replaced by one skipped row, "updaters.json is invalid: …", with the reason. Fix the file (or delete it) and the next run uses it.

## What an updater can and can't do

Updaters are code you chose to run as yourself, so they get no root at all: root access is dropped before the first one starts, they get no password prompt, and `sudo`, `su`, `doas`, `pkexec` and `run0` started by name inside them fail at once with a message. See [Security Model](Security-Model#the-updaters-never-get-root-since-110).

## Moving from topgrade

- archmaid ignores `~/.config/topgrade.toml`. It is not read, changed or removed. If nothing else uses topgrade, uninstall the package and delete the file.
- What topgrade did on Arch is now the system update plus the six updaters above. Anything else you had it run (cargo, pip, npm, vim plugins, your own commands) isn't run any more unless you add it as a `custom` entry.
- The settings of `topgrade.toml` have no effect any more. Your repositories go in `git_repos`, the AUR helper in `aur_helper`, anything you disabled in `disabled`.
- Your old runs are still in the Logs, under "Topgrade (old runs)". New runs are "Update".
- topgrade's Retry prompt and Breaking Changes notice are gone with it, and so is the "Edit topgrade config" entry (TUI menu and GUI Settings card).

See also [Troubleshooting](Troubleshooting#an-updater-didnt-run).
