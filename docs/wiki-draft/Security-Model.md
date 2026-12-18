# Security model

This page is for anyone who wants to know what archmaid runs as root, when it asks for your password, and why that is reasonable. It describes the code as of 0.1.2-beta. The line-level notes are in the repo's [`docs/HANDOVER.md`](https://github.com/Enzord758/archmaid/blob/main/docs/HANDOVER.md) ("Decisions and landmines"). See also [[Home]].

**In short:** archmaid itself runs as you. Root is reached only through `sudo` (TUI) or through one small, fixed-purpose helper behind polkit (GUI). It asks only after you have confirmed what it is about to do, stores no secret, and keeps a password only in locked memory for the length of one GUI run.

## Two front ends, two ways to root

| | TUI (`archmaid`) | GUI (`archmaid-gui`) |
|---|---|---|
| Root via | `sudo` | `pkexec` + `archmaid-helper`, authorised by polkit |
| Prompt | archmaid's own password popup, checked before it reaches sudo | polkit's dialog (archmaid's own polkit text agent); the update's own sudo calls (yay's or paru's) go through an askpass dialog |
| Passwords per run | one | one (see [The kept password](#the-kept-password)) |

### GUI: polkit and the root helper

The helper, [`cmd/archmaid-helper`](https://github.com/Enzord758/archmaid/blob/main/cmd/archmaid-helper/README.md), is installed by the package at `/usr/lib/archmaid/archmaid-helper`, mode 0755 root, **never setuid**. It runs a fixed set of maintenance commands and nothing else. Each verb has its own polkit action in [`packaging/polkit/org.archmaid.helper.policy`](https://github.com/Enzord758/archmaid/blob/main/packaging/polkit/org.archmaid.helper.policy), matched on the exact helper path plus the verb.

| Verb | What it does as root | Input it accepts | polkit |
|---|---|---|---|
| `check-files` | `pacman -Qk` (read-only) | nothing, or 1-256 installed package names | `auth_admin_keep` |
| `paccache N` | `paccache -r -k N` | N from 1 to 9 | `auth_admin_keep` |
| `vacuum-journal` | `journalctl --vacuum-time` | `1week`, `2weeks` or `1month` | `auth_admin_keep` |
| `clean-tmp` | `systemd-tmpfiles --clean` | nothing | `auth_admin_keep` |
| `paccache-wipe` | empties the package cache | nothing | `auth_admin` |
| `remove-orphans` | `pacman -Rns` of the orphan plan | only the plan's hash; the plan is recomputed as root | `auth_admin` |
| `repair` | reinstall packages with missing files | validated names, at the installed version only, whole transaction re-checked | `auth_admin` |
| `disable-unit` | `systemctl disable --now` | `*.service` names, with a denylist | `auth_admin` |
| `full-cleanup` | the fixed Full Cleanup sequence | strict flags only | `auth_admin` |
| `plan-install`, `plan-remove`, `plan-protected` | read-only plans for the Packages page (`pacman -Si`, `-Qu`, `-Sp`, `-Rs --print`; `plan-protected` lists the protected package names so the page can grey them); **no root, no polkit** | 1-32 package names, `--asdeps` or `-n` | none |
| `pkg-install` | `pacman -S --needed` of a repository plan | the plan's hash plus the names; the plan is recomputed as root | `auth_admin` |
| `pkg-remove` | `pacman -Rs` (`-Rns` with `-n`), never `-Rc` or `-Rdd` | the plan's hash plus the names; recomputed as root | `auth_admin` |
| `pkg-install-local` | `pacman -U` of built AUR packages, from a root-only staging copy | the hash of the built files plus 1-64 paths of the form `<base>/out/<name>.pkg.tar.zst` under your `~/.cache/archmaid/aur` | `auth_admin` |

How it is kept small:

- **Strict arguments.** Every argument is checked against a fixed pattern or a short list before anything runs. Anything else exits with an error and runs nothing. Children are started by absolute path, never through a shell.
- **Hardened start.** As root it refuses to run unless it sits at the install path in root-owned directories nobody else can write to. It clears its environment, sets umask 022 and `cwd /`, and closes inherited file descriptors.
- **`auth_admin` vs `auth_admin_keep`.** Verbs that change something wider, or run a package transaction, use `auth_admin` and ask every time. A few read-only or tightly bounded verbs use `auth_admin_keep`: polkit then remembers the authorisation for about five minutes, for the scope of the agent that asked (in a graphical session, the login session), and other processes there can re-run *that same verb* without a prompt. The keep verbs are the ones where that is harmless: no free-form input and a bounded effect (the newest cached package version always stays, the last week of the journal is never removed). The policy file explains the reasoning per action.
- **The package verbs ask every time.** `pkg-install`, `pkg-install-local` and `pkg-remove` are `auth_admin`, never kept: each run is one authorisation (polkit never remembers it), and the AUR's message says the packages are unsigned and their install scripts run as root. In the GUI, an AUR install with missing repo dependencies has two root steps; when the GUI keeps the password for the run (see [The kept password](#the-kept-password)), it answers the second step's polkit prompt, so you type it once, and the sheet says so. The three read-only plan verbs run as you and need no authorisation. A root verb recomputes its plan under the helper lock, compares it with the hash you confirmed, and runs nothing (exit 3, "stale") if it differs. They refuse while `pacman -Qu` has updates, a package that replaces or conflicts with an installed one, and, for removal, the protected list (the base system, `systemd`, `pacman`, `sudo`, `polkit`, the kernels and bootloaders, anything named `archmaid*`, and what `base` depends on), also through the cascade. The targets are checked against the protected list before pacman is asked about the cascade, and `plan-protected` is how the GUI greys the same names, so the page and the removal use one list.
- **A failed step stops a Packages or AUR run.** The engine skips every later step and never starts it, so a failed fetch or pin can't be followed by a build, nor a failed build by an install. The step that records the commit you reviewed ("Recording what you reviewed") also refuses unless every earlier step succeeded, so the record is written only after a successful install.
- **AUR installs: root reads your files once.** `pkg-install-local` takes the home of the user that asked from `/etc/passwd` (never an environment variable), walks the path to each file with `openat(O_NOFOLLOW|O_DIRECTORY)`, and checks every folder and the file on the descriptor it opened: yours, not group- or other-writable, a regular file of at most 2 GiB. The bytes are copied once into a root-only (0700) folder under `/var/cache/archmaid/staging` while being hashed, and the hash must equal the one the GUI computed after the build, or nothing runs. Only then is anything parsed, by pacman itself (`-Qip`, `-Qlp`, logged), and `pacman -U` is given the staged copies only: swapping the file afterwards changes nothing. The staging folder is removed on every exit. No `--overwrite`, `-dd` or `--noscriptlet`. What this cannot do is tell a good package from a malicious one; the PKGBUILD review and your consent before the build are that protection.
- **No inactive or remote sessions.** `allow_any` and `allow_inactive` are `no` everywhere.
- **One dialog per Full Cleanup.** Full Cleanup's root steps (orphans, cache, `pacman -Sc`, tmpfiles, journal, file check) run as one helper call under one `full-cleanup` action, so you get one dialog, not one per step. The orphan list you confirmed is bound by its hash, and the helper recomputes it as root before removing anything. Trade-off: once the dialog is granted, Abort cannot stop the parts still to come.
- **archmaid's own polkit agent.** The GUI registers its own agent for the duration of a helper call. It answers only prompts for `org.archmaid.helper.*` actions, for your own user, and only while a helper step runs. Its terminal is made exclusive, and nothing is written to it if another process still holds it.

### TUI: sudo, and a wrapper so nothing prompts on the terminal

The TUI primes `sudo` once and keeps the ticket alive during the run.

- archmaid's own sudo steps run `sudo -A` with a private askpass, so a password prompt always goes through archmaid's popup. For the steps that need root (the update, which runs yay or paru and through them makepkg, and hyprpm) the TUI also puts a private `sudo` wrapper first on their `PATH`. It calls the real sudo by absolute path with `-A`. Without it, those tools would prompt on the raw terminal underneath the full-screen UI. archmaid's process layer refuses to start a sudo that could prompt on the terminal.
- When the TUI quits (q, Ctrl-C, SIGTERM, SIGHUP) it runs `sudo -k`, so your next `sudo` in that terminal asks again.

The askpass socket and the wrapper live in a private 0700 directory under `XDG_RUNTIME_DIR`; without that variable askpass stays off (no `/tmp` fallback). `SUDO_ASKPASS` is given only to the steps that use sudo and stripped from everything else. A mid-run askpass request is answered only if it comes from the running sudo step: your uid, the same process (start time), archmaid's own binary, a sudo parent, inside the step's process tree.

### Absolute paths and the PATH guard

`su`, `sudo`, `pkexec`, `pkttyagent`, and the AUR helper (`paru` or `yay`) are started by absolute `/usr/bin` path ([`internal/sysbin`](https://github.com/Enzord758/archmaid/blob/main/internal/sysbin/sysbin.go)), whatever your `PATH` is. A `sudo` in `~/.local/bin` is never handed your password, and a test keeps bare names out of every privileged exec call.

What paru, yay and makepkg start by name is out of archmaid's hands. For the GUI's kept password there is therefore a **PATH guard**: before a step that may use the askpass starts, archmaid scans the `PATH` the step will get for anything that could stand in for `sudo`, `su`, `pkexec`, `doas`, `run0`, `please` or `sudo-rs` ahead of the system's own file (a relative or empty `PATH` entry counts too). If it finds one, the kept password is switched off for the run and every prompt is a normal dialog. The scan is conservative, and the Proceed sheet says beforehand when the password will not be kept.

**Helper configs** (since 0.7.1-beta, widened in 1.1.0): the same guard reads paru's `paru.conf` (`Sudo`, `SudoFlags`, `Pacman`, `PacmanConf`, `Include`, `Makepkg`, `Git`, `Gpg`, `SudoLoop = args`, `PreBuildCommand` and a few more) and yay's config (`sudobin`, `sudoflags`, `pacmanbin`, `pacmanconf`, `makepkgbin`, `gitbin`, `gpgbin` in `config.json`, the same names in `init.lua`, and any `os.execute` or `io.popen` in it). archmaid also pins those programs on the update's command line (`--sudo`, `--pacman`, `--makepkg`, `--git`, `--gpg`), so a config file can't swap them. If one of the keys names something other than the system's own, the kept password is off for that run and every prompt asks you; the run log names the file. A package's build script could otherwise plant such a setting.

## The kept password

In the GUI, the first password you give during a run (at the update's askpass dialog or at polkit's) is kept, so the rest of that run does not ask again.

- **Where:** one anonymous memory page outside the Go heap, locked with `mlock` so it is never swapped, and excluded from core dumps. It is never written to disk and never logged. If the page cannot be locked, nothing is kept and the run asks as usual.
- **How long:** until the run ends in any way (finished, stopped, quit, killed), and at most 60 minutes. Every run starts with nothing, and the page is zeroed before it is released.
- **Checked before use:** every answer, typed or kept, is first verified with `su` (which does not count against the faillock tally), so a wrong password is not sent on to sudo or polkit. A password that su refuses, a sudo that asks a second time, or a polkit failure drops it for the rest of the run, and you are asked instead.
- **Answers without a dialog:**
  - sudo requests that come from **paru or yay** only (`/usr/bin/…`, nowhere else), with nothing else between them and the step (the whole chain is checked), from the running step's own process tree;
  - polkit prompts for archmaid's own helper actions, as described above.
- **Never answers:** anything run under makepkg or an AUR package's build script, or any other caller. Those get the normal dialog, which names the program asking. Read that line: a request that does not come from paru or yay is not archmaid's own.
- **Turned off when:** the PATH guard finds a possible stand-in for sudo; su rejects it; a sudo process asks a second time; polkit refuses it; or the run ends. The TUI does not keep a password at all: it uses the sudo ticket described above.

The front ends also switch off core dumps (the TUI is made non-dumpable, the GUI limits core files to one byte), and the askpass relay hands over the password only after the verifier has acknowledged it.

## Confirm first, password second

- **You confirm before you are asked.** A confirm or pick comes before any password. A single confirmed root step asks its confirm first, so "no" costs no password. A pick that starts with steps needing no root (Clear caches with both caches ticked clears `~/.cache` first) asks for the password only when the first root step is next. Clearing the user cache never needs root.
- **Faillock.** On Arch, sudo and polkit run `pam_faillock` (by default three wrong passwords lock the account for ten minutes). archmaid reads your own faillock tally (read-only, no root) before it shows a password or polkit prompt. It warns when the next wrong password or a cancelled polkit dialog would lock you. If the account is already locked, it says so, with the time it unlocks, instead of prompting. Typed passwords are checked with `su` first, because a wrong `sudo -S` would otherwise burn two attempts.
- **Three wrong passwords** end the attempt; the run continues without the root steps and is recorded as incomplete.
- **Sudo ticket.** The TUI drops its sudo ticket on exit, as above.

## What archmaid never does

- **Store secrets.** No password, key or token on disk. Logs and state are in 0700/0600 directories and files and hold nothing secret; text from commands and from the AUR is sanitised before display.
- **Use the network on its own as root.** archmaid's own code talks to `aur.archlinux.org` only as you: the AUR audit, the Packages page's AUR search and info (a term of at least 2 characters, after a pause) and, for an AUR install, a `git clone` or fetch of the package you chose; `makepkg` then downloads the sources the PKGBUILD names, after you confirmed. The root helper makes no network call of its own. Whatever the package managers it starts (pacman, yay or paru) and the updaters (Flatpak, git, gh, dms, your own commands) do is theirs. The optional updates-check timer for the desktop widget runs `checkupdates` and `yay -Qua` as your user. The GUI's System health checks fetch, as you, the Arch news feed from `archlinux.org` (at most every 3 hours, cached), the AUR info of your installed AUR packages and your first Arch mirror's `lastsync` file. Each has a short timeout and a size cap, follows no redirect off its host, and is shown as plain text; a news link opens only if it is an `https://archlinux.org/` page.
- **Delete recklessly in Downloads.** The folder is resolved, never assumed (`/`, your home and its ancestors are refused). Age is judged by ctime in Go, not by `find`. Nothing is followed (a symlink is removed as the link, not its target), the cleaner never crosses a mount point, and each entry is re-checked right before it is removed.
- **Use root for user data.** `~/.cache` and the downloads folder are handled as your user.
- **Ship anything setuid.** The DMS widget only reads archmaid's state files.

## The AUR audit

Before the update in Full Cleanup and Update system, archmaid looks up your installed AUR packages through the AUR RPC (20 second deadline in total) and compares them with a snapshot from the last accepted audit. The RPC exposes only the current maintainer, so the first audit just records a baseline.

- **High findings** gate the update: a maintainer change, an orphaned package adopted by someone, an added co-maintainer. You get a named confirm in front of the update; "no" skips only the update and the cleanup carries on.
- **Glances** are shown but do not gate: orphaned, co-maintainer removed, flagged out of date, 0 votes, and **modified in the last 72 hours**.
- **The 72 h rule is a flag, not a hold.** archmaid only reports recent pushes. Holding back a risky AUR upgrade is yay's job: archmaid runs yay or paru unattended and never sees a PKGBUILD. The 72 h constant mirrors a cooldown hook in the developer's own yay configuration, which is **not** shipped with archmaid. If you want a cooling-off period, configure it in yay yourself.
- **Fails closed.** The snapshot is saved only when you accept (or nothing is high); a "no" or an abort keeps the alarm for next time. A corrupt snapshot gates the update instead of silently re-baselining. An unreachable AUR fails the audit step but never blocks the run.

## Known residual risks

Each is accepted and recorded in HANDOVER.

- archmaid trusts paru and yay as you configured them (the config guard and the argv pins narrow that, but a hostile `init.lua` is code and the scan for it is a heuristic).
- The TUI's sudo ticket is shared with everything in that terminal session during the run.
- The typed password passes through ordinary process memory before it is wiped; a same-user process allowed to read your process memory could read it (`kernel.yama.ptrace_scope` decides that).
- A file planted on `PATH` after the guard's scan, mid-run, is not caught.
- `auth_admin_keep` verbs can be re-run by other processes in your session for about five minutes (bounded verbs only).
- Orphan removal has a millisecond window that needs a concurrent root pacman.

## The updaters never get root (since 1.1.0)

The [updaters](Updaters) (Flatpak, Oh My Zsh, git repositories, your own commands) run as you, after the system update, and must not be able to reuse the root that the update just had. So:

- every step that needs root runs first (the update, the cleanup steps, hyprpm); then archmaid drops root access: it stops the keep-alive, wipes the kept password (GUI) and runs `sudo -k`. Only then does the first updater start;
- an updater gets no `SUDO_ASKPASS` and no sudo wrapper, and the first directory on its `PATH` holds `sudo`, `sudoedit`, `doas`, `pkexec`, `su` and `run0` stand-ins that print why and exit 126, so a tool that starts one by name fails instead of prompting;
- a custom updater whose command is one of those programs (also behind `env`, `nice`, `timeout` or `sh -c`) is refused before it starts, and `updaters.json` itself refuses them;
- a run that ends early (an abort, a refused password) drops root too.

What this does not stop: a program that runs `/usr/bin/sudo` by absolute path after the drop finds no ticket, so it asks for a password nobody answers; in the TUI, sudo (setuid) can still open the terminal under the full-screen UI and draw a prompt, which a hostile updater could dress up. An updater is code you chose to run as yourself; the drop makes sure it isn't code that runs as root without asking.

## Reporting a security issue

Please do not open a public issue. Open a private security advisory on GitHub: on the repository's **Security** tab choose **Report a vulnerability**. Include the version, what you saw and, if you can, how to reproduce it.
