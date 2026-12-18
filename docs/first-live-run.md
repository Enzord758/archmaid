# Live run of archmaid 1.1.0

Rewritten 2026-12-18 (#331) from the live run of release candidate `28fc0ad`
in the test VM. Every step below was done in that run; each says what it
showed. It replaces the 1.0.0 checklist (the Full Cleanup and helper/polkit
parts of that one are unchanged in 1.1.0 and were not re-run: see "Not in
this guide").

What 1.1.0 changes, and so what this guide checks:

- **Update system** replaces Run topgrade: `yay -Syu`, `paru -Syu` or
  `sudo pacman -Syu`, with pinned programs (`--sudo`, `--pacman`, ...).
- **One root drop**: every root step goes first, then archmaid ends its sudo
  ticket (`sudo -k`), and only then do the **updaters** run (Flatpak, Oh My
  Zsh, DMS plugins, git repositories, gh extensions, your own), as you, with a
  refusing `sudo` first on their PATH.
- **`~/.config/archmaid/updaters.json`** and the Updaters list (TUI menu,
  GUI Settings).

## Where this runs

The VM (`~/archmaid-vmtest`, see its README), through `vm.sh`. Only the VM
tester and the lead drive it (CLAUDE.md, "The test VM"). On the owner's own
machine none of the privileged parts may be run by an agent: the owner can
repeat the steps there by hand, but the VM is the place for the deliberate
failures (a cancelled password, a Stop mid-update, a broken `updaters.json`).

Times from the run: host build of the two packages 8 min; the first Update
system on a base machine that was months behind (721 packages) 12 min 43 s;
every later Update system 5 to 35 s.

## Setup

All of it on the host unless it says "in the VM". Host temp files go in one
`mktemp -d`.

1. **Reset and boot.**

   ```sh
   ~/archmaid-vmtest/run.sh --reset
   ~/archmaid-vmtest/run.sh --boot
   ~/archmaid-vmtest/vm.sh login
   ~/archmaid-vmtest/live.sh mark
   ```

   Expect `greeter-ready`, then `logged in` and `session`. (`live.sh idle-off`
   printed "Target not found" because the VM has no DMS shell running, see
   "Surprises"; nothing locks the screen.)

2. **Build and install the commit** (the host builds, the VM only runs
   `pacman -U`):

   ```sh
   T=$(mktemp -d)
   git -C <worktree> bundle create "$T/am.bundle" -1 HEAD
   ~/archmaid-vmtest/live.sh deploy "$T/am.bundle" <worktree>/packaging/arch
   ```

   Expect `archmaid-git r871.28fc0ad-1` and `archmaid-gui-git r871.28fc0ad-1`
   at the end, about 8 minutes.

3. **What the base machine has.** In the VM `yay`, `flatpak`, `gh`, `zsh`,
   `git`, `dms`, `tmux` and `~/.oh-my-zsh` are already there; `paru` is not,
   and there is no Flatpak remote. Add what an item needs, in the VM:

   - paru (the base has no AUR helper but yay): `yay -S --noconfirm paru-bin`
     (through `vm.sh tty LOG '...'`, which answers the sudo password), or
     without a helper: `git clone https://aur.archlinux.org/paru-bin.git && cd
     paru-bin && makepkg -si`.
   - Flatpak, system and user: `sudo flatpak remote-add --system
     --if-not-exists flathub https://dl.flathub.org/repo/flathub.flatpakrepo`,
     the same with `flatpak remote-add --user`, then `flatpak install
     --system -y flathub org.freedesktop.Platform.GL.default//24.08` and the
     same with `--user` (a 24.08 runtime is small enough, and prints the
     end-of-life notice that shows up in the update log).
   - a git repository to pull: `git init --bare ~/repos/origin.git`, clone it
     to `~/repos/work`, push a commit, clone it to `~/repos/other`, push a
     second commit from there (so `work` is one behind).

4. **Driving the TUI.** The TUI needs a real terminal; the run used tmux in
   the VM so that keys can be sent and the screen read back, over ssh:

   ```sh
   vm.sh ssh 'tmux new-session -d -s t -x 130 -y 40 && tmux send-keys -t t archmaid Enter'
   vm.sh ssh 'tmux send-keys -t t Down Down Down Down Enter'   # Update system
   vm.sh ssh 'tmux send-keys -t t -l vmtest-pw; tmux send-keys -t t Enter'
   vm.sh ssh 'tmux capture-pane -t t -p'
   ```

   `vmtest-pw` is the VM's one password. Menu rows: Update system is the
   fifth (Down 4), Updaters the tenth (Down 9). With no sudo ticket the
   password prompt comes first and the update starts at once (no "Update the
   system?" confirm); with a usable ticket (`sudo -v` typed in that terminal
   first) the confirm comes and `y` starts it.

5. **Driving the GUI.** `live.sh kitty-gui NAME` starts `archmaid-gui` in a
   kitty that Hyprland launched. The window is 1425x898, the VM screen
   1280x800, so move it before clicking:

   ```sh
   live.sh hypr dispatch "'hl.dsp.window.move({ x = -145, y = 0, window = \"class:io.github.enzord758.archmaid\" })'"
   ```

   With x = -145 the header's Stop and close buttons are on screen (Stop at
   about 1199,22, close at 1257,22) and the sidebar is off screen; x = 0
   shows the sidebar and cuts the right edge. `vm.sh shot FILE.png` takes the
   screenshot, `vm.sh click X Y` clicks, `vm.sh typepw` types the password
   into the focused dialog, `vm.sh scroll down N` scrolls at the pointer
   (`vm.sh move X Y` first). A launcher start (no terminal) is `live.sh hypr
   dispatch "'hl.dsp.exec_cmd(\"gtk-launch io.github.enzord758.archmaid\")'"`.

6. **A user script as an updater.** `~/bin/mytool` (executable):

   ```sh
   #!/bin/sh
   echo "mytool: by name:"; sudo -n true; echo "rc-by-name=$?"
   echo "mytool: absolute:"; /usr/bin/sudo -n true; echo "rc-absolute=$?"
   ```

   and `~/.config/archmaid/updaters.json` (mode 0600):

   ```json
   {"custom": [
     {"id": "mytool", "title": "My tool", "argv": ["/home/enzord/bin/mytool"]},
     {"id": "failer", "title": "Failing updater", "argv": ["false"]},
     {"id": "after", "title": "After the failure", "argv": ["echo", "the next updater ran"]}
   ]}
   ```

## The 13 items of the update-privilege checklist

`docs/design/update-privilege.md`, "VM checklist". Results of the run:

### 1. The update with its pins, yay then paru, TUI and GUI

TUI, yay (base state, a real full upgrade): Update system, password. While it
runs, `vm.sh ssh 'ps -eo pid,args | grep "[y]ay -Syu"'` shows

```
/usr/bin/yay -Syu --noconfirm --cleanmenu=false --diffmenu=false --editmenu=false --sudo /run/user/1000/archmaid-askpass-<n>/bin/sudo --sudoflags -A --pacman /usr/bin/pacman --config /etc/pacman.conf --makepkg /usr/bin/makepkg --git /usr/bin/git --gpg /usr/bin/gpg --color always
```

It ends `6 steps: 6 done, 0 skipped, 0 failed`, exit 0, and `sudo -n true`
afterwards says "a password is required". GUI, yay (`updaters.json` with
`{"aur_helper":"yay"}` while paru is installed too): one password dialog, the
argv has `--sudo /usr/bin/sudo --sudoflags -A`, the run ends "Everything is
up to date". TUI, paru (`pacman -R yay`, `aur_helper` unset): the argv is
`/usr/bin/paru -Syu --noconfirm --skipreview --noupgrademenu --sudo
/run/user/1000/archmaid-askpass-<n>/bin/sudo --sudoflags -A --pacman
/usr/bin/pacman --config /etc/pacman.conf --makepkg /usr/bin/makepkg --git
/usr/bin/git --gpg /usr/bin/gpg --pacman-conf /usr/bin/pacman-conf --color
always`; no hang, no menu, 20 s, exit 0, it also upgraded one AUR package.
paru in the GUI: the same with `--sudo /usr/bin/sudo`, one dialog.

**The argv is not in `update.log`.** The checklist says to read it there;
it is not (the log has the helper's output only). Read it with `ps` while the
step runs, or from the process list of a terminal run of the same helper.

### 2. No askpass (`XDG_RUNTIME_DIR` unset)

In the tmux terminal: `sudo -v` (password), then `env -u XDG_RUNTIME_DIR
archmaid`, Update system, `y`. The argv has `--sudo /usr/bin/sudo --sudoflags
-n` and the update works. Then `live.sh sudo-nocache` (timestamp_timeout=0)
and the same: archmaid asks its own password, then refuses before the run:
"sudo didn't keep your password for this terminal (sudo's ticket isn't
reusable here, e.g. timestamp_timeout=0) ... Run this from archmaid-gui, or
allow sudo to keep the ticket." No prompt on the terminal. Remove the drop-in
afterwards (`vm.sh sudo 'rm /etc/sudoers.d/90-amvm-nocache'`).

### 3. Ticket drop, TUI

With `mytool` from step 6 of the setup: in the terminal `sudo -v`, then
`archmaid`, Update system (password typed again by the prompt). In
`update.log`:

```
mytool: by name:
archmaid: sudo is refused for user-level updaters; they run without root.
rc-by-name=126
mytool: absolute:
sudo: a password is required
rc-absolute=1
```

and the row's PATH starts with `/run/user/1000/archmaid-deny-<n>/deny`. After
quitting, `sudo -n true` in the same terminal: "a password is required",
exit 1. (Before quitting cannot be asked from the same terminal: the TUI has
it.) The `false` updater fails its own row ("Failing updater"), the next one
("After the failure") ran: the summary says `9 steps: 8 done, 0 skipped, 1
failed`.

### 4. Ticket drop, GUI, no AUR helper

`pacman -R paru-bin` (no yay, no paru). `~/bin/execsudo`:
`#!/bin/sh` and `exec /usr/bin/sudo -n true`, as a custom updater. To have
something to update: `sudo pacman -U /var/cache/pacman/pkg/which-2.25-1-x86_64.pkg.tar.zst`
(an older `which`). Update system in the GUI, from the kitty and again from
the launcher: the step is `sudo -A pacman -Syu --noconfirm --color always`,
one password dialog, then "Exec sudo" fails with "sudo: a password is
required", no dialog, and the run reports 2 failed (that one and the `false`
updater), `which` upgraded. From the launcher the processes have TTY `?`.
Not done: the contrast run with the drop disabled (needs a local build).

### 5. Early end

TUI: the AUR audit finishes in under a second, so slow it down: in the VM
`echo '10.255.255.1 aur.archlinux.org' | sudo tee -a /etc/hosts`, delete
`~/.local/state/archmaid/audit-state.json` and `aur-maintainers.json`, start
Update system, type the password, wait 3 s ("Auditing AUR packages..." spins
for 20 s), press ctrl+c, `y` at "Abort the running step?". Back at the menu;
quit; `sudo -n true` fails. GUI: the same with the hosts line, and click Stop
(top right) at 3 s: "Finished: aborted", 7 skipped, no sudo process. In the
GUI there is no password yet during the audit (the dialog comes at the
update step), so "give the password, then abort" is the TUI's case only.
Restore `/etc/hosts` afterwards.

### 6. Close mid-run (GUI)

Make the update long: install the old `which` as in item 4 and add a
pre-transaction hook, `/etc/pacman.d/hooks/zz-slow.hook` with `Trigger`
Operation=Upgrade, Type=Package, Target=which and `Action` When=PreTransaction,
`Exec = /usr/bin/sleep 120`. Update system, type the password, wait until the
log shows "amvm slow hook", click the window's close button, "Stop and Quit".
Result: `paru`, `pacman`, `sudo` and `archmaid-gui` are gone within 4 s and
`last-run.json` says `aborted`, 7 skipped. **But `sleep 120`, the hook's
process, is still running** (root's, parent 1, same process group as paru):
the group's signal cannot reach a root process, and `sudo` only passes it on
to pacman. Remove the hook and `vm.sh sudo 'kill <pid>'` afterwards.

### 7. Refusal after the drop

Not a VM item (`TestRootStepAfterTheDropIsRefused`).

### 8. flatpak-system, TUI

With the Flatpak setup: Update system. The log has "Flatpak user apps
updated" and "Flatpak system apps updated" ("Nothing to update", exit 0, no
prompt). Then, in a second tmux window run `tty > /tmp/pts2.txt; sleep 600`,
read the pts, and in the first window `archmaid < /dev/pts/1` (the second
window's), and drive it with `tmux send-keys -t t:1`: the step is skipped:
"Checking Flatpak system apps... (skipped: the terminal is not held, Flatpak
system apps could ask for a password on it)", the summary "Completed - 1
step(s) skipped". A system update that actually needs polkit was not
exercised (nothing was out of date).

### 9. flatpak-system, GUI

Update system in the GUI: "Flatpak system apps updated", exit 0, no
`pkttyagent` or `flatpak` agent process afterwards.

### 10. The pinned sudo is the wrapper

From `ps` (item 1): the TUI's `--sudo` is
`/run/user/1000/archmaid-askpass-<n>/bin/sudo`, the GUI's `/usr/bin/sudo`.

### 11. e2e shim sanity

Not in the VM run: it is the `e2e` and `gui` jobs of `run.sh ci 28fc0ad`
(PASS).

### 12. Config guard

`~/.config/paru/paru.conf` with `[bin]` and `Sudo = /bin/true` (a `Sudo`
under `[options]` makes paru print `unknown option 'Sudo'`: the guard fires
on it as well). TUI: the argv still has `--sudo
/run/user/1000/archmaid-askpass-<n>/bin/sudo`, the update works. GUI: the
step shows "archmaid: the kept password is off for this run, so every
password prompt asks you (this step's PATH or sudo config has something that
could stand in for sudo: /home/enzord/.config/paru/paru.conf sets Sudo)" and
the dialog says "archmaid is not keeping your password for this run (your
paru config (~/.config/paru/paru.conf) sets Sudo), so every password prompt
asks you." The update works.

### 13. A build that runs sudo

No real AUR package does that, so fake one, in the VM: a PKGBUILD
`python-hyprland-state` 0.4.9 (the AUR's version) whose `build()` runs
`sudo -A true` and `sudo -n true`, in a bare repo `~/fakeaur/python-hyprland-state.git`;
`git config --global url./home/enzord/fakeaur/.insteadOf https://aur.archlinux.org/`
sends paru's clone there; install a 0.0.1 build of the same name so paru wants
to upgrade it. GUI, Update system: after the password for paru's own sudo, a
second dialog: "Asked by /usr/bin/bash (pid ...)" (makepkg), the text "Any
other program that asks shows this dialog with its name", not answered by the
kept password. Cancel: the step fails, the later steps are skipped. TUI, the
same package: the build's `sudo -A true` and `sudo -n true` both succeeded
(the TUI's ticket is still up during the update; the drop comes after).

## Settings and the Updaters list

GUI, Settings, scrolled to "Updaters" (`vm.sh scroll down 25` with the pointer
over the page).

- **(a) The list.** With the Flatpak setup, Oh My Zsh and DMS: Flatpak user,
  Flatpak system ("asks polkit"), Oh My Zsh, DMS plugins, each with a switch
  and a risk tag; "Not installed (2)" holds Git repositories ("no repositories
  configured") and GitHub CLI extensions ("`~/.local/share/gh/extensions`
  does not exist", although `gh` is installed). Matches the machine.
- **(b) A switch.** Oh My Zsh off: `updaters.json` is
  `{"disabled":["oh-my-zsh"]}`, mode 600. On again: `{}`.
- **(c) A repository.** Add repository..., the GTK folder chooser (double-click
  `repos`, click `work`, Select): `{"git_repos":["/home/enzord/repos/work"]}`
  at once; Rescan: "Git repositories" appears with its switch on and the
  "Not installed" count drops to 1. An Update system pulled it
  (`Fast-forward`, `git log` shows the second commit). The trash button
  removes it; the file goes back to `{}`; the "Git repositories" switch stays
  until Rescan.
- **(d) A broken file.** `printf '{"bogus": 1}\n' > ~/.config/archmaid/updaters.json`,
  Rescan: a red banner "updaters.json can't be used, so nothing here changes
  it: ...: json: unknown field "bogus"", every switch and "Add repository..."
  greyed; a click on a switch leaves the file's sha256 unchanged.
- **(e) Update system.** The confirm lists the updaters ("Updating Flatpak
  user apps...", "Updating Git repositories (/home/enzord/repos/work)...");
  the password dialog says "sudo Asks for Your Password", "Asked by
  /usr/bin/archmaid-gui", "archmaid keeps this password in memory for this run
  only. It answers the system update's and the AUR helper's (paru or yay) sudo
  and archmaid's own polkit prompts." No "topgrade" anywhere.
- **(f) Logs.** New runs are "Update · AUR audit".
- **TUI.** Menu, Updaters: with the broken file "updaters.json is invalid:
  ... unknown field "bogus"" and "r reload"; after removing it, `r`: the list;
  space on Flatpak user apps ("(unsaved)"), `a` then `~/repos/work` Enter (the
  "Git repositories" row appears after `r`), `s` ("Saved."): the file is
  `{"disabled":["flatpak-user"],"git_repos":["~/repos/work"]}`, mode 600. Down
  to "Repositories to pull" and once more to the repository, `x`: the
  repository and its row go, `s` saves it.

## Old records

Before starting archmaid, in the VM state dir: a folder
`20261217-0900/topgrade.log` and `last-run.json` with `"action":"topgrade"`
(the file in this run: `{"v":1,"action":"topgrade","started":...,"outcome":"ok",
"steps_failed":0,"dry_run":false,"summary":{"upgraded":3,...}}`; mode 600).
GUI Logs: "Thu 17 Dec 2026, 09:00 · Topgrade (old runs)" opens the old text;
the GUI Overview's Last run: "Update system · 22 h ago OK". The DMS widget's
"Update system (topgrade)" is not shown by the GUI and the VM has no DMS
shell to show it (`tst_state.qml` checks it).

## A failing updater

In "3" above: `{"id":"failer","argv":["false"]}` fails only its row (the log
`FAIL: Failing updater updated`), and "After the failure" ran. In the GUI the
same file ended "2 failed" with the other updaters green.

## The screenshot

`docs/wiki-draft/images/update-news.png`: the GUI's Update system confirm with
the Arch news post at the top ("NEWS Read before updating", "Delays in
onboarding", "archlinux.org - posted 9 d ago - after your last update", "Open
on archlinux.org"), above "6 steps, in this order" and the Cancel and Proceed
buttons. To get it in a VM that was just upgraded, give it an old last full
upgrade: `vm.sh sudo 'cp -a /var/log/pacman.log /root/pacman.log.orig'`, then
write a `pacman.log` of four lines (`Running 'pacman -Syu'`, `starting full
system upgrade`, `transaction started`, `transaction completed`, all dated
2026-11-20), start the GUI and click Update system (the feed is the real
one, cached in `~/.cache/archmaid/arch-news.xml`). Restore the log after.

## Not in this guide

- Full Cleanup, Clear caches, the polkit dialogs of `archmaid-helper`, the
  DMS widget, the Packages page: unchanged by 1.1.0, not re-run in this
  round; the 1.0.0 checklist (`git show v1.0.0:docs/first-live-run.md`) covers
  them.
- The drop with the contrast build (item 4), a Flatpak system update that
  needs polkit (item 8), the DMS widget label.

## Surprises, kept here because they passed

- A full upgrade of the VM's base replaces `dms-shell` with `dux-shell`
  (`:: Replace dms-shell with cachyos-extra-znver4/dux-shell? [Y/n]`, answered
  by `--noconfirm`); after the reboot the VM's desktop is empty (no bar, no
  DMS), the GUI and polkit-gnome work. Also `tmux` is downgraded by the
  CachyOS repos.
- The TUI starts the update with no "Update the system?" confirm after the
  password prompt (the prompt is the consent); with a ticket it asks.
- With the AUR unreachable the audit ends "Couldn't reach the AUR: no answer
  within 20s" (red row) and the update still goes on.
- The Overview's plan list (Full Cleanup card) is stale after a Rescan in
  Settings until the GUI is restarted; the confirm is right.
- After "Cancel" at the Update system confirm the Run page is left blank.
- The Update summary ends "Cleanup completed successfully" for an update.
- A failed updater is logged "FAIL: <title> updated".

## Rollback

`run.sh --reset` rolls the VM back to `base`; `run.sh --stop` shuts it down.
Nothing from the run is on the host except the screenshots in
`~/games/archmaid-vmtest/live` and the evidence folders.
