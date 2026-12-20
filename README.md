# archmaid

Housekeeping for Arch Linux. It cleans package caches, removes orphans,
vacuums logs, updates the system with your AUR helper (paru or yay) or
pacman and then your other updaters (Flatpak, Oh My Zsh and more), audits
your AUR packages and more, all from one menu. Every destructive step asks first, and
`--dryrun` (or the GUI's Dry run setting) shows what would run without
running it.

It comes in three parts that share one engine:

- **`archmaid`**: a [Bubble Tea](https://github.com/charmbracelet/bubbletea)
  TUI in Tokyo Night colours ([`cmd/archmaid/`](cmd/archmaid/README.md)). It
  gets root through `sudo` and asks for your password inside the TUI, never
  on the raw terminal.
- **`archmaid-gui`**: a GTK4/libadwaita window (`gui/`) with Overview, Run,
  Logs and Settings pages. Root steps go through **polkit** to a small root
  helper, `/usr/lib/archmaid/archmaid-helper`, which is never setuid
  ([`cmd/archmaid-helper/`](cmd/archmaid-helper/README.md)). One password
  prompt covers the run: its polkit request and the AUR helper's `sudo`. Its
  **Packages** page searches the repositories and the AUR and installs or
  removes packages from a confirm sheet (an AUR package is built as you, after
  you have read its PKGBUILD); every run asks for your password.
- **A DankMaterialShell bar widget** (`packaging/dms/`) showing the pending
  update count, the last run's outcome and unacknowledged AUR findings. It
  only reads archmaid's state files, and it opens the GUI (or the TUI in a
  terminal).

## Install

Build both packages from the PKGBUILD and install them in one transaction.
`archmaid-gui-git` requires the exact `archmaid-git` of the same build. You
run the last step yourself, because it needs root:

```sh
git clone https://github.com/Enzord758/archmaid.git ~/archmaid   # or: git -C ~/archmaid pull --ff-only
P=$(mktemp -d) && cp ~/archmaid/packaging/arch/PKGBUILD ~/archmaid/packaging/arch/archmaid.install "$P"/ && cd "$P" && makepkg -s
sudo pacman -U "$P"/archmaid-git-r*.pkg.tar.zst "$P"/archmaid-gui-git-r*.pkg.tar.zst
```

`makepkg` clones `main` from GitHub. A cold build of the GUI takes several
minutes (gotk4's cgo). The two packages:

- **`archmaid-git`**: the TUI, the root helper, the polkit policy, the
  widget and the updates timer. It is a complete install on its own, with
  no GTK.
- **`archmaid-gui-git`**: the GUI.

What the packages install, how to build a local checkout instead, and why
there are two: [`packaging/arch/README.md`](packaging/arch/README.md).

`install.sh` still builds the TUI alone into `~/.local/bin`, with no helper,
no GUI and no widget ([`INSTALL.md`](INSTALL.md)). Don't use it next to the
packages: `~/.local/bin` usually comes before `/usr/bin` on `PATH`, so its
binary would shadow the package's.

## First run

1. **Remove an old `install.sh` build**, if you have one:

   ```sh
   ~/archmaid/install.sh --uninstall && hash -r
   command -v archmaid    # must print /usr/bin/archmaid
   ```

   It removes `~/.local/bin/archmaid` and any stale icon or `.desktop` entry of an older install.sh.
   This matters because a pre-refactor build is harmful, not just stale:

   - It deletes old run folders at every start, `--help` included.
   - It reads the new AUR snapshot (`aur-maintainers.json`) as "no
     baseline" and rewrites it in the old format. That drops the
     co-maintainer records, so a takeover would pass without a warning.
   - It writes none of the state files the widget reads.

2. **Try a dry run**: `archmaid --dryrun` opens the TUI in dry-run mode, and
   `archmaid -fc --dryrun` (or any other action flag, see `archmaid --help`)
   runs that action in the terminal, no TUI, without changing anything; it asks
   before anything runs. `-fc` is one token, not `-f -c`. Or in the GUI: Settings → Dry
   run. A dry run changes nothing except the `dryrun/` log folder. It still
   asks the AUR (one request) and runs the read-only orphan query.
3. **For the GUI, polkit's `pkttyagent`** (part of the `polkit` package)
   lets the GUI ask for the root steps in its own dialog. Without it, the
   GUI falls back to your desktop's polkit agent (for example polkit-gnome)
   and says so in its status line; with neither, the root steps can't ask
   and end as "Not authorised".
4. **Optional: the bar widget.** Run
   `systemctl --user enable --now archmaid-updates-check.timer`, then turn
   on "archmaid" under DMS Settings → Plugins and add it to the bar
   ([`docs/dms-widget.md`](docs/dms-widget.md)).

## Menu options

| Option | What it does |
| --- | --- |
| **Full Cleanup** (recommended) | Runs every step in sequence. It audits your AUR packages first: if one changed maintainer or gained a co-maintainer since the last audit, it names it and asks before updating (declining skips just the update). Then it updates the system (`yay -Syu` or `paru -Syu`, or `sudo pacman -Syu` with no AUR helper) and trims the package cache to 3 versions. It looks for orphaned packages *after* the update, so it also catches the ones the update left behind. When there are any, it asks before removing them, and the confirm gives both the orphan count and the total `pacman -Rns` would remove with their now-unneeded dependencies. Then it cleans the AUR cache, ages out temp files with `systemd-tmpfiles --clean` (by the system's tmpfiles.d rules: on Arch, 10 days in `/tmp` and 30 days in `/var/tmp`), vacuums logs older than 2 weeks and checks package integrity. Then it updates Hyprland plugins via hyprpm, if installed. hyprpm is the last step that needs root, on purpose: it drops the sudo session on exit. Last, it drops root access (`sudo -k`) and runs your [updaters](#updaters) as you. In the GUI, the root steps come after the orphan confirm and run as one polkit call |
| Clear caches | Measures `~/.cache` (a bounded walk) and the package cache (a read-only dry run, `paccache -dk0`, as you), then shows a pick of two rows, nothing ticked: "~/.cache — 2.3 GiB" and "Entire package cache — 7.3 GiB (1398 files)", the latter with the warning that you can't reinstall or downgrade those packages without internet. The pick is the confirm: only what you tick runs, `~/.cache` as you and the package cache as root (`paccache -rk0`). The `~/.cache` row says "Hidden files are kept" (the step is `rm -rf ~/.cache/*`, which leaves dot entries alone, and the size doesn't count them). The password is asked only after the pick, and only if the package cache is ticked; with both ticked, `~/.cache` is cleared first and the password is asked right before the package cache, so a cancelled prompt leaves `~/.cache` cleared and says the run was aborted. An empty pick, or cancel, runs nothing. Not part of Full Cleanup, which keeps 3 versions of each package. TUI and GUI, not the bar widget |
| Repair broken packages | Finds packages with missing files (`pacman -Qkq`, as you), rechecks them as root and reinstalls the confirmed ones |
| Delete old downloads | Deletes files and folders not changed in 30 days from your downloads folder, listing them first. Age is by ctime, so a back-dated download isn't mistaken for an old one, and a folder goes only if nothing inside it is new. The folder is `--downloads <dir>` (or the GUI's setting), `$ARCHMAID_DOWNLOADS`, your XDG download dir, `~/Downloads` or `~/Download`, whichever comes first, and never `$HOME` itself (see [`cmd/archmaid/README.md`](cmd/archmaid/README.md#downloads-folder)) |
| Update system | Asks first ("Update the system (repo and AUR packages)?"; in the TUI the password prompt stands in for it when sudo needs one), then audits your AUR packages, exactly as Full Cleanup does, and runs the system update: `yay -Syu --noconfirm …` or `paru -Syu --noconfirm …` (which update the repositories and the AUR together; the menus that would ask a question are switched off), or `sudo pacman -Syu --noconfirm` when no AUR helper is installed. The output streams live. Then it drops root access and runs your [updaters](#updaters). A declined audit confirm or a failed update skips the updaters |
| Disable unused services | Lists systemd services that are enabled but not currently running, and lets you multi-select which to disable |
| System health (TUI) | The eleven read-only checks of the GUI's Overview (failed services, a stale kernel, clock sync, crashes, a pacman lock, `.pacnew` files, AUR status, Arch news, the mirror, disk space, drive health), with a spinner while they run. On a row that needs attention: `c` copies its command (OSC 52) and prints it, `o` prints its link, `i` ignores it, `u` undoes that, `r` re-runs |
| Held updates (TUI) | The AUR updates held back for the 72 h cooldown and the packages an AUR audit holds, as the GUI's Updates card lists them. For each held update it prints the command to run yourself after reading its PKGBUILD (the GUI's Packages page does the review and the update; the TUI never installs AUR packages) |
| Updaters (TUI) | Switches the updaters on and off, lists the git repositories to pull and rescans the machine; saves `~/.config/archmaid/updaters.json`. The GUI has the same list under Settings → Updaters. See [Updaters](#updaters) |

| Audit AUR packages | A read-only check of your foreign packages against the AUR. It flags adopted or maintainer-changed packages and added co-maintainers (compared with your previous audit), removed co-maintainers, orphaned or out-of-date packages, very recent pushes, and packages no longer on the AUR |
| View log | Pick a run and a category (update, orphans, cleanup, AUR audit; runs from before 1.1.0 list as "Topgrade (old runs)") and read its log. In the GUI, this is the Logs page |

## Updaters

topgrade is no longer used or needed (since 1.1.0). "Update system" and Full
Cleanup update the system with `yay -Syu`, `paru -Syu` or `sudo pacman -Syu`
(the AUR helper is the first of paru, yay that is installed, or the one
`aur_helper` names), and then run the **updaters**: the user-level tools that
have something to update. They run after the system update, as you:

| Updater | Runs | Needs |
| --- | --- | --- |
| `flatpak-user` | `flatpak update --user -y` | `flatpak`, an app or runtime installed for you |
| `flatpak-system` | `flatpak update --system -y` (flatpak asks polkit itself; in the TUI it runs only while archmaid holds the terminal, so a password prompt can never land on it) | `flatpak`, a system app or runtime |
| `oh-my-zsh` | `zsh ~/.oh-my-zsh/tools/upgrade.sh` (`$ZSH` if set) | `zsh` and Oh My Zsh's folder |
| `dms-plugins` | `dms plugins update <id>` once for each plugin in `~/.config/DankMaterialShell/plugins` that is a git checkout or has a `.meta` (a hand-made plugin is one skipped row, left alone: `--all` would stop at it) | `dms` with the per-plugin form, and at least one such plugin |
| `git-repos` | `git -C <repo> pull --ff-only --recurse-submodules` for each repository you list (never asks for credentials) | `git`, repositories in `git_repos` |
| `gh-extensions` | `gh extension upgrade --all` | `gh` and an extensions folder |
| `rustup` | `rustup update` (the toolchains under `~/.rustup`; a pacman-owned rustup is fine, it never touches `/usr`) | `rustup` on your `PATH` |
| `cargo-update` | `cargo install-update -a`. **Off by default**: it recompiles every installed crate that has a new version (up to an hour) and can break a tool. Switch it on in Settings or with `enabled` | `cargo` and `cargo-install-update` on your `PATH` |
| `pipx` | `pipx upgrade-all --include-injected` | `pipx` |
| `uv-tools` | `uv tool upgrade --all` (not `uv self update`: pacman owns uv) | `uv` and at least one tool in `$UV_TOOL_DIR` (`~/.local/share/uv/tools`) |
| `mise` | `mise upgrade --yes`. **Off by default, high risk**: it upgrades every tool in every config mise loads, within the version prefixes written there, and may compile. No self-update, no prune | `mise` |
| `npm-global` | `npm update --location=global`, only when the global npm directory (`npm root -g`) is yours and not under `/usr`; on Arch the default prefix is `/usr`, so it is **skipped with the reason** ("set a user prefix: `npm config set prefix ~/.local`"), never run with sudo | `npm` |
| `pnpm-global` | `pnpm update --global`, with the same rule for `pnpm root --global` | `pnpm` |
| `tmux-tpm` | `<tpm>/bin/update_plugins all` | `tmux` and tpm in `$TMUX_PLUGIN_MANAGER_PATH/tpm`, `~/.config/tmux/plugins/tpm` or `~/.tmux/plugins/tpm`, and a `~/.tmux.conf` or `tmux/tmux.conf` that mentions tpm |
| `vscode`, `vscode-insiders`, `vscodium`, `vscodium-insiders` | `code`, `code-insiders`, `codium` or `codium-insiders` `--update-extensions` (no window opens) | the editor, version 1.86 or newer |
| `gh-skills` | `gh skill update --all` (never asks; no installed skills is a clean exit) | `gh` with the `skill` command (gh 2.90 or newer) |
| `lensfun` | `lensfun-update-data`, as you: it stores the database in `~/.local/share/lensfun/updates`, not in `/var/lib`. "No newer database" (exit 1) counts as success | `lensfun-update-data` |
| `go-tools` | `gup update`. **Off by default**: it rebuilds every binary `go install` put in `$GOBIN` (up to 30 minutes). Switch it on in Settings or with `enabled` | `gup` on your `PATH` (`go` alone is not enough) |

Tools found only through a folder your shell adds to `PATH` (`~/.cargo/bin`,
`~/.local/bin`) are found when archmaid itself was started with that `PATH`;
if a launcher starts it with a shorter one, they show as "Not installed".

archmaid looks at the machine (it only checks that files exist; it starts
nothing) every time a run is built, so a tool you installed a minute ago is
found. Only the system update is root: before the first updater archmaid
drops root access (`sudo -k`), the updaters get no password prompt and no
`sudo`, `su`, `doas`, `pkexec` or `run0` (a refusing stand-in is first on
their `PATH`). A failed updater fails its own row only; the next one still
runs. If the system update fails, is declined or is skipped, no updater runs.

Which ones run is yours to choose: the TUI's Updaters screen and the GUI's
Settings → Updaters list what was found, each with a switch, a risk tag, and
a collapsed "Not installed" group. They save to
`~/.config/archmaid/updaters.json` (`$XDG_CONFIG_HOME` is honoured), which you
can also write by hand. All keys are optional:

```json
{
  "aur_helper": "paru",
  "disabled": ["dms-plugins"],
  "enabled": [],
  "git_repos": ["~/dotfiles", "/home/me/src/tools"],
  "custom": [
    {
      "id": "my-tool",
      "title": "My tool",
      "argv": ["my-tool", "update"],
      "timeout": "20m"
    },
    {
      "id": "tldr-pages",
      "title": "tldr pages",
      "argv": ["tldr", "--update"]
    }
  ]
}
```

- `aur_helper`: `"paru"` or `"yay"`; left out, archmaid picks the first one
  installed (paru first). It also picks the helper for the AUR cache step and
  the update check behind the widget.
- `disabled`: updater ids to switch off. `enabled`: ids to switch on for
  updaters that ship off (`cargo-update` and `mise` do).
- `git_repos`: absolute paths or paths starting with `~/`.
- `custom`: your own updaters. `id` is lower-case words joined by `-`, and
  may be a built-in's id, and then it replaces that built-in (it runs instead,
  once, in its place, shown as "custom · replaces built-in"); `argv` is the program and its arguments, never a
  shell string (`sh -c` is refused, and so are `sudo`, `su`, `pkexec`, `doas`
  and `run0`); `title` is what the run shows; `detect_bin` (a bare name) is
  what must be on `PATH` for it to show up, `argv[0]` by default; `timeout`
  is a duration such as `"5m"` (default 10 minutes, at most 24 hours). The
  TUI and GUI show custom entries but don't edit them.
- A file that can't be read, has an unknown key or an invalid value is never
  trimmed or guessed at: the update still runs, the updaters are skipped with
  a row that says why, and the Settings list shows the error.

### Coming from topgrade

archmaid no longer reads or writes `~/.config/topgrade.toml`, so you can
uninstall the `topgrade` package (and delete the file, if nothing else uses it).
What topgrade did for Arch is the system update (yay/paru/pacman, above) and,
of its other steps, the updaters above (rustup, cargo-update, pipx, uv and
mise included). Anything else you had it run (pip, npm, vim plugins, your
own commands) goes in `custom` if you still want
archmaid to run it. Your old runs stay in the Logs, under "Topgrade (old
runs)".

## Optional packages

archmaid needs only what `archmaid-git` depends on. These add features:
`paru` or `yay` (the AUR; without one, Update system runs `sudo pacman -Syu`),
`flatpak`, `github-cli` (`gh`), `git` (the git-repos updater and the GUI's AUR
installs), `zsh` (the Oh My Zsh updater), a DankMaterialShell (`dms`) for the
widget and the DMS plugin updater, and `archmaid-gui-git` for the GUI. The
PKGBUILD lists them as optional dependencies.

## Versions

archmaid 1.0.0 is the first stable release and follows semantic versioning (tags `vX.Y.Z`, a GitHub Release for each). What came before is alpha (untagged) and the eighteen betas `v0.1.0-beta` to `v0.8.1-beta`, which were tagged `v2.0.0` to `v2.8.0` until 2026-11-19; the old-to-new table is in [`CHANGELOG.md`](CHANGELOG.md#versions).

## Version

`archmaid --version` prints the build: `archmaid 1.0.0` on a release, `archmaid 1.0.0 + 3 commits (6ba8744)` past one, `0.8.1 beta` for the old betas, with ` · modified` added when the tree had changes (`archmaid rN.sha` when the build had no tag to describe from) and exits 0 without touching anything. The GUI shows the same in Settings, under "About". The package build and `install.sh` set it from `git describe --tags --dirty`; a plain `go build` falls back to the commit Go stamped into the binary.

## Passwords

- **TUI.** One password popup up front covers the run. If something needs
  to re-authenticate mid-run, the popup comes back and names the program
  that asked. Before anything reaches `sudo`, archmaid checks the password
  with `su`, so a typo costs no `pam_faillock` attempt. The password is
  never stored or logged. The TUI drops its sudo ticket on exit (`sudo -k`,
  however it ends): your next manual `sudo` in that terminal asks
  again.
- **GUI.** A run asks for your password once, in the GUI's own dialog,
  and keeps it in memory for that run only (an mlocked page, never written
  anywhere, wiped when the run ends however it ends, and after 60 minutes
  at most). It then answers the AUR helper's (paru or yay) `sudo` prompts and the
  one polkit request of Full Cleanup's root steps: archmaid registers
  polkit's own text agent (`pkttyagent`) for the GUI, so the desktop's
  polkit dialog doesn't appear for archmaid's own calls. Anything else that
  asks (a `sudo` from an AUR package's build, say) gets the dialog with its
  name, never the kept password. Every answer is checked with `su` first,
  so a wrong password costs no `pam_faillock` attempt. The GUI reads the
  faillock state first: on a locked account it doesn't ask, and when one
  more failure would lock the account it warns you. If the update's `PATH`
  has a `sudo`, `su`, `pkexec`, `doas`, `run0`, `please` or `sudo-rs`
  (or a relative entry) before `/usr/bin/sudo`, the GUI keeps nothing
  that run: every prompt asks you, and the run's output and update log
  name the file. The details and the trust model are in
  [`docs/HANDOVER.md`](docs/HANDOVER.md) ("The GUI keeps the run's
  password", "archmaid doesn't trust PATH for privilege").
- **Both.** archmaid itself runs `su`, `sudo`, `pkexec`, `pkttyagent` and
  the AUR helper (`paru` or `yay`) from `/usr/bin`, never from your `PATH`, so a program of that
  name earlier on `PATH` is never handed your password.

## Logs and state

Each run gets a directory, `~/.local/state/archmaid/<YYYYMMDD-HHMM>/`, with
one file per category (`update.log`, `orphans.log`, `cleanup.log`,
`packages.log`, `audit.log`; run folders from before 1.1.0 hold `topgrade.log`). Ordinary steps log only failures. The update and the updaters, the AUR audit and
the steps that remove or overwrite something log their outcome even on
success. A dry run logs to a reused `dryrun/` directory. The newest 5 runs
are kept. The oldest goes when a real run writes its first entry, never at
startup.

Next to the run directories are:

- `last-run.json`: how the last action ended, and, when the run changed
  something, a `summary` (packages upgraded, how many from the AUR, bytes
  freed, short attention items such as "Restart recommended");
- `aur-maintainers.json`: the AUR snapshot the audit compares against;
- `audit-state.json`: the high findings not yet accepted;
- `updates-cache.json`: the pending update count, written by the timer;
- `health.json`: the last System health result, for the widget's Health row
  (written by `archmaid --health-report`, the timer and the GUI);
- `health-ignore.json`: what you chose to ignore in System health;
- `aur-reviewed.json`: the AUR commit you last reviewed per package (the Packages page).

The GUI's settings are in `~/.config/archmaid/gui.json`, and the updaters'
in `~/.config/archmaid/updaters.json` (below). Everything is private
(0700/0600).

## Safety and trust

This project was written almost entirely by an AI agent (Claude Code). A
human directed the design, reviewed the behaviour and made every decision
that matters: what runs as root, what gets deleted, what ships.

- **Tests.** The suite runs under the race detector, with transcript and
  rendered-frame goldens, VHS end-to-end tapes and a headless GUI harness.
  None of it can reach a real `sudo`, `pacman` or your state folder
  ([`docs/TESTING.md`](docs/TESTING.md)).
- **Design.** The reasoning behind the risky parts, and the residual risks,
  is in [`docs/HANDOVER.md`](docs/HANDOVER.md) ("Decisions and landmines").
- **Security.** The current model (what runs as root, when you are asked,
  the kept password) is the wiki's Security-Model page. The merge-time
  review is kept as history, with a note on what has changed since:
  [`docs/security-review-merge.md`](docs/security-review-merge.md).

Read the code with the same skepticism you'd apply to any code, and run a
dry run first to see exactly what it would do to your system.

## CI

GitHub Actions is manual-only (`workflow_dispatch`). CI runs in the test VM:
`~/archmaid-vmtest/run.sh ci <sha>` (core, e2e, gui, bench on a clean Arch
install), after the local gate (`./scripts/check.sh`, `make e2e`). See
`docs/TESTING.md` -> CI.

## Licence

archmaid is free software under the GNU General Public License v3.0 or later; see [LICENSE](LICENSE).
