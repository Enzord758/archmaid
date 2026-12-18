#!/usr/bin/env bash
# Self-test of shim.sh's update branches (#325), run by run.sh before the
# tapes: the shim is linked under the names a tape uses (yay, paru, sudo, and
# updaters) in a scratch dir and called directly, so no archmaid and nothing
# real runs. Each case checks the exit status and, where it matters, the
# output and the shim log. Exit 0 if every case is right, 1 with the case
# names otherwise.
set -euo pipefail

shim="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/shim.sh"
scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT
failed=()
mkdir -p "$scratch/bin"
for n in yay paru sudo rustup cargo-update flatpak dms; do ln -s "$shim" "$scratch/bin/$n"; done
# Nothing of an outer tape's SHIM_* may leak in.
while IFS= read -r v; do unset "$v"; done < <(compgen -v SHIM_ || true)

# run NAME [VAR=VALUE...] -- CMD ARGS...: runs the shim command with a fresh
# log and stdin from /dev/null; leaves RC, OUT and LOG for the case's checks.
run() {
	local name="$1"; shift
	local vars=()
	while [[ $1 != -- ]]; do vars+=("$1"); shift; done
	shift
	LOG="$scratch/$name.log"; : >"$LOG"
	RC=0
	OUT="$(env SHIM_LOG="$LOG" "${vars[@]}" "$scratch/bin/$1" "${@:2}" </dev/null 2>&1)" || RC=$?
}
# expect NAME WANT_RC [WANT_OUT_REGEX]: the run's exit status and output.
expect() {
	local name="$1" want_rc="$2" want_out="${3:-}"
	if [[ $RC != "$want_rc" ]] || { [[ -n $want_out ]] && ! grep -Eq -- "$want_out" <<<"$OUT"; }; then
		echo "shim self-test: $name: exit $RC (want $want_rc), output: $OUT (want /$want_out/)"
		failed+=("$name")
	fi
}

# The helpers' pins (privilege.HelperPins): after the menu flags, the sudo
# being the wrapper's path in the TUI.
YP=(--sudo /run/user/1/archmaid-askpass-x/bin/sudo --sudoflags -A --pacman /usr/bin/pacman --config /etc/pacman.conf --makepkg /usr/bin/makepkg --git /usr/bin/git --gpg /usr/bin/gpg)
PP=("${YP[@]}" --pacman-conf /usr/bin/pacman-conf)
YAY=(--noconfirm --cleanmenu=false --diffmenu=false --editmenu=false "${YP[@]}")
PARU=(--noconfirm --skipreview --noupgrademenu "${PP[@]}")

# The pins: exactly these, in order, after the sudo (an absolute .../sudo).
run pins-missing -- yay -Syu --noconfirm --cleanmenu=false --diffmenu=false --editmenu=false
expect pins-missing 97 'missing: the pins: no --sudo'
run pins-relative-sudo -- yay -Syu --noconfirm --cleanmenu=false --diffmenu=false --editmenu=false --sudo sudo "${YP[@]:2}"
expect pins-relative-sudo 97 'is not an absolute path ending in /sudo'
run pins-usr-bin-sudo -- yay -Syu --noconfirm --cleanmenu=false --diffmenu=false --editmenu=false --sudo /usr/bin/doas "${YP[@]:2}"
expect pins-usr-bin-sudo 97 'ending in /sudo'
run pins-other-pacman -- yay -Syu --noconfirm --cleanmenu=false --diffmenu=false --editmenu=false "${YP[@]/\/usr\/bin\/pacman/pacman}"
expect pins-other-pacman 97 "want '/usr/bin/pacman'"
run pins-short -- yay -Syu --noconfirm --cleanmenu=false --diffmenu=false --editmenu=false "${YP[@]:0:8}"
expect pins-short 97 'want'
run pins-paru-conf -- paru -Syu --noconfirm --skipreview --noupgrademenu "${YP[@]}"
expect pins-paru-conf 97 "want '--pacman-conf'"
run pins-real-sudo SHIM_PINS_WRAPPER=1 -- yay -Syu --noconfirm --cleanmenu=false --diffmenu=false --editmenu=false --sudo /usr/bin/sudo "${YP[@]:2}"
expect pins-real-sudo 97 'is the real sudo, not the TUI.s wrapper'
run pins-real-sudo-ok-by-default -- yay -Syu --noconfirm --cleanmenu=false --diffmenu=false --editmenu=false --sudo /usr/bin/sudo "${YP[@]:2}"
expect pins-real-sudo-ok-by-default 0
run pins-duplicate-sudo -- yay -Syu "${YAY[@]}" --sudo /usr/bin/sudo
expect pins-duplicate-sudo 97 '--sudo is given 2 times'
run pins-duplicate-makepkg -- yay -Syu "${YAY[@]}" --makepkg /tmp/evil
expect pins-duplicate-makepkg 97 '--makepkg is given 2 times'
run pins-on-pacman -- sudo -A pacman -Syu --noconfirm --sudo /x/sudo
expect pins-on-pacman 97 'no pins belong'

# yay -Syu: --noconfirm and each of its three menus closed.
run yay-ok -- yay -Syu "${YAY[@]}";                                    expect yay-ok 0
run yay-noconfirm -- yay -Syu --cleanmenu=false --diffmenu=false --editmenu=false "${YP[@]}"
expect yay-noconfirm 97 'missing: --noconfirm'
run yay-menus -- yay -Syu --noconfirm "${YP[@]}"
expect yay-menus 97 'missing: --cleanmenu=false --diffmenu=false --editmenu=false'
run yay-one-menu -- yay -Syu --noconfirm --cleanmenu=false --diffmenu=false "${YP[@]}"
expect yay-one-menu 97 'missing: --editmenu=false$'
run yay-answer-forms -- yay -Syu --noconfirm --answerclean None --answerdiff None --answeredit None "${YP[@]}"
expect yay-answer-forms 97 'missing: --cleanmenu=false'
run yay-menu-true -- yay -Syu --noconfirm --cleanmenu=false --diffmenu=true --editmenu=false "${YP[@]}"
expect yay-menu-true 97 'missing: --diffmenu=false$'
run yay-confirm -- yay -Syu "${YAY[@]}" --confirm
expect yay-confirm 97 'must not be given'
run yay-syyu -- yay -Syyu --noconfirm;                                 expect yay-syyu 97
grep -q '^SHIM_FAIL yay: ' "$LOG" || failed+=(fail-line-in-log)
grep -q '^yay -Syyu --noconfirm$' "$LOG" || failed+=(argv-logged)
# SHIM_SYSUPGRADE_REQUIRE: a flag archmaid does not give must fail the run.
run yay-require SHIM_SYSUPGRADE_REQUIRE=--extra-flag -- yay -Syu "${YAY[@]}"
expect yay-require 97 'missing: --extra-flag'
run yay-require-met SHIM_SYSUPGRADE_REQUIRE=--extra-flag -- yay -Syu "${YAY[@]}" --extra-flag
expect yay-require-met 0
# Other yay and paru calls are not the system update: unchecked, exit 0.
run yay-cache -- yay -Sc --aur;                                         expect yay-cache 0
run paru-query -- paru -Qua;                                            expect paru-query 0

# paru -Syu: --noconfirm, --skipreview and --noupgrademenu.
run paru-ok -- paru -Syu "${PARU[@]}";                                  expect paru-ok 0
run paru-review -- paru -Syu --noconfirm --noupgrademenu "${PP[@]}"
expect paru-review 97 'missing: --skipreview$'
run paru-menu -- paru -Syu --noconfirm --skipreview "${PP[@]}"
expect paru-menu 97 'missing: --noupgrademenu$'
run paru-bare -- paru -Syu
expect paru-bare 97 'missing: --noconfirm --skipreview --noupgrademenu'

# The canned run: SHIM_OUT_<name>, SHIM_EXIT_<name> (default 0).
run canned-yay SHIM_OUT_yay=upgraded SHIM_EXIT_yay=3 -- yay -Syu "${YAY[@]}"
expect canned-yay 3 '^upgraded$'
run canned-paru SHIM_OUT_paru=ok -- paru -Syu "${PARU[@]}"
expect canned-paru 0 '^ok$'
run canned-not-on-failure SHIM_OUT_yay=upgraded -- yay -Syu --noconfirm
expect canned-not-on-failure 97 'missing'
if grep -q '^upgraded$' <<<"$OUT"; then failed+=(canned-after-failure); fi

# SHIM_TTY_PROBE=<name>: the step opens /dev/tty and the shim logs how it went
# (a tape asserts: a held terminal is EBUSY). Without a controlling terminal
# (here: setsid) it is ENXIO.
setsid -w env SHIM_LOG="$scratch/tty.log" SHIM_UPDATERS=rustup SHIM_TTY_PROBE=rustup "$scratch/bin/rustup" update </dev/null >/dev/null 2>&1 || true
grep -q '^TTY_PROBE rustup ENXIO$' "$scratch/tty.log" || { echo "shim self-test: tty-probe: $(cat "$scratch/tty.log" 2>&1)"; failed+=(tty-probe); }

# SHIM_SUDO_BY_NAME: the shim runs sudo by name and logs the status.
run sudo-by-name PATH="$scratch/bin:$PATH" SHIM_UPDATERS=rustup SHIM_SUDO_BY_NAME=rustup -- rustup update
grep -q '^SUDO_BY_NAME rustup 0$' "$LOG" || { echo "shim self-test: sudo-by-name: $(cat "$LOG")"; failed+=(sudo-by-name); }

# No AUR helper: sudo [-A|-n] pacman -Syu needs --noconfirm.
run sudo-pacman -- sudo -A pacman -Syu;                                 expect sudo-pacman 97 'missing: --noconfirm'
run sudo-pacman-ok -- sudo -A pacman -Syu --noconfirm;                  expect sudo-pacman-ok 0
run sudo-other -- sudo -n pacman -Qkq --color never -- pkg;             expect sudo-other 0

# SHIM_UPDATERS: any listed name is an updater (space or comma separated).
run upd-default SHIM_UPDATERS="rustup cargo-update" -- rustup update;   expect upd-default 0
grep -q '^rustup update$' "$LOG" || failed+=(upd-argv-logged)
run upd-out SHIM_UPDATERS=rustup,cargo-update SHIM_OUT_rustup=hello SHIM_EXIT_rustup=5 -- rustup update
expect upd-out 5 '^hello$'
run upd-dash SHIM_UPDATERS=rustup,cargo-update SHIM_OUT_cargo_update=dash SHIM_EXIT_cargo_update=7 -- cargo-update install-update -a
expect upd-dash 7 '^dash$'
run upd-unlisted SHIM_UPDATERS=rustup SHIM_OUT_flatpak=never SHIM_EXIT_flatpak=9 -- flatpak update -y
expect upd-unlisted 0 '^$'
# An updater's argv is not checked for menus.
run upd-no-menu-check SHIM_UPDATERS=yay -- yay -Syu;                    expect upd-no-menu-check 0

# SHIM_SLEEP_<name>: the updater hangs that long (the process is the sleep).
run upd-sleep SHIM_UPDATERS=rustup SHIM_SLEEP_rustup=0.2 SHIM_EXIT_rustup=4 -- rustup update
expect upd-sleep 0 '^$'
run upd-nosleep SHIM_UPDATERS=rustup SHIM_EXIT_rustup=4 -- rustup update
expect upd-nosleep 4 '^$'

# SHIM_ASKS=<name>: data on stdin (or the controlling terminal) fails the run.
run asks-eof SHIM_UPDATERS=rustup SHIM_ASKS=rustup -- rustup update;    expect asks-eof 0
out="$(echo yes | env SHIM_LOG="$scratch/asks.log" SHIM_UPDATERS=rustup SHIM_ASKS=rustup "$scratch/bin/rustup" update 2>&1)" && rc=0 || rc=$?
[[ $rc == 98 && $out == *'from stdin'* ]] || { echo "shim self-test: asks-stdin: exit $rc: $out"; failed+=(asks-stdin); }
grep -q '^SHIM_FAIL rustup: ' "$scratch/asks.log" || failed+=(asks-log-line)
# Only the named step is asked about: another updater with data on stdin is fine.
out="$(echo yes | env SHIM_LOG="$scratch/asks2.log" SHIM_UPDATERS=rustup,cargo-update SHIM_ASKS=rustup "$scratch/bin/cargo-update" 2>&1)" && rc=0 || rc=$?
[[ $rc == 0 ]] || { echo "shim self-test: asks-other-name: exit $rc: $out"; failed+=(asks-other-name); }
# /dev/tty: a pty is its controlling terminal, with a line waiting on it.
if command -v python3 >/dev/null; then
	rc=0
	out="$(python3 -I - "$scratch/bin/rustup" "$scratch/tty.log" <<'PY' 2>&1
import os, pty, sys
shim, log = sys.argv[1:3]
pid, fd = pty.fork()
if pid == 0:
    os.dup2(os.open(os.devnull, os.O_RDONLY), 0)
    os.environ.update(SHIM_LOG=log, SHIM_UPDATERS="rustup", SHIM_ASKS="rustup")
    os.execv(shim, [shim, "update"])
os.write(fd, b"yes\n")
out = b""
try:
    while True:
        chunk = os.read(fd, 4096)
        if not chunk:
            break
        out += chunk
except OSError:
    pass  # EIO: the child closed its end
_, status = os.waitpid(pid, 0)
sys.stdout.write(out.decode(errors="replace"))
sys.exit(os.waitstatus_to_exitcode(status))
PY
	)" || rc=$?
	[[ $rc == 98 && $out == *'/dev/tty'* ]] || { echo "shim self-test: asks-tty: exit $rc: $out"; failed+=(asks-tty); }
fi

# dms (#334): the per-plugin form works, a hand-made plugin fails like the real
# dms, and --all, -a, an option as an id and any other call fail the tape (97).
run dms-help -- dms plugins update --help
expect dms-help 0 'dms plugins update \[plugin-id\]'
run dms-one -- dms plugins update cavaVisualizer
expect dms-one 0 'Plugin updated successfully: cavaVisualizer'
run dms-local SHIM_DMS_LOCAL=wallPicker,x -- dms plugins update wallPicker
expect dms-local 1 'repository does not exist'
run dms-local-other SHIM_DMS_LOCAL=wallPicker -- dms plugins update cava
expect dms-local-other 0 'updated successfully: cava'
for bad in "plugins update --all" "plugins update -a" "plugins update -x" "plugins update" "plugins update a b" "plugins update a/b" "plugins list"; do
	# shellcheck disable=SC2086
	n="dms-bad-${bad//[^a-z]/_}"; run "$n" -- dms $bad
	expect "$n" 97 'SHIM_FAIL dms'
done

if ((${#failed[@]})); then
	echo "FAIL: shim self-test: ${failed[*]}"
	exit 1
fi
echo "ok: shim self-test (yay/paru/pacman -Syu menus, SHIM_UPDATERS, SHIM_OUT/EXIT, SHIM_ASKS, dms)"
