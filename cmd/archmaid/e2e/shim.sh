#!/usr/bin/env bash
# Stand-in for every external command archmaid can run. run.sh symlinks each
# command name (sudo, pacman, systemctl, ...) to this one script and puts that
# directory first on PATH. It never executes anything real: it appends its argv
# to $SHIM_LOG and prints canned output. Behaviour is chosen by the invoked
# name ($0) and, where a tape needs it, by SHIM_* variables run.sh exports.
set -u
name="$(basename "$0")"
# One write per line: archmaid runs several shims at once (the async Driver),
# and under O_APPEND a single short write is atomic, while three separate
# appends interleave ("pacmanpacman -Qkq ...") and break the log assertions.
line="$name"
for a in "$@"; do line+=" $a"; done
printf '%s\n' "$line" >>"${SHIM_LOG:?SHIM_LOG unset}"

# --- The update shims (#325): archmaid's own system update and its updaters ---
#
# key is the name as an environment-variable suffix (a name like cargo-update
# has no valid variable name): non-alphanumerics become _.
key="${name//[^A-Za-z0-9]/_}"

# shim_fail CODE MESSAGE: a tape-visible failure. The line goes to the shim log
# too, where run.sh's run_tape refuses any "SHIM_FAIL" line, so the tape fails
# even if archmaid swallowed the step's output. Codes: 97 = the run would open
# a menu or ask (missing --noconfirm / menu-disabling flag), 98 = SHIM_ASKS
# found a way to answer the step (it read data from stdin or /dev/tty).
shim_fail() {
	printf 'SHIM_FAIL %s: %s\n' "$name" "$2" >>"$SHIM_LOG"
	echo "SHIM_FAIL $name: $2"
	exit "$1"
}

# canned: print SHIM_OUT_<key> and exit SHIM_EXIT_<key> (default 0): what an
# updater run does in a tape. SHIM_SLEEP_<key>=SECONDS makes it hang that long
# first (a step's Timeout tape): the process IS the sleep, so the SIGINT that
# stops a timed-out step ends it at once and nothing is left behind.
canned() {
	local o="SHIM_OUT_$key" e="SHIM_EXIT_$key" z="SHIM_SLEEP_$key"
	[[ -n "${!o:-}" ]] && printf '%s\n' "${!o}"
	[[ -n "${!z:-}" ]] && exec sleep "${!z}"
	exit "${!e:-0}"
}

# SHIM_ASKS=<name>: this shim is a step that waits for an answer. It tries to
# read stdin and /dev/tty (0.5 s each: a pending line is read at once, nothing
# pending times out). Data from either is a failure: the step could be
# answered, so archmaid left it a way to ask. EOF, a timeout and "no such
# device" are what a step that cannot be answered sees.
if [[ "${SHIM_ASKS:-}" == "$name" ]]; then
	got=""
	IFS= read -r -t 0.5 got || true
	[[ -z "$got" ]] || shim_fail 98 "read ${#got} byte(s) from stdin: the step can be answered"
	{ IFS= read -r -t 0.5 got </dev/tty; } 2>/dev/null || true
	[[ -z "$got" ]] || shim_fail 98 "read ${#got} byte(s) from /dev/tty: the step can be answered"
fi

# SHIM_TTY_PROBE=<name>: this shim opens /dev/tty, and the log gets one line,
# "TTY_PROBE <name> <result>": EBUSY (the terminal is held exclusive by the
# TUI: ttyguard), ENXIO (no controlling terminal: the GUI's children) or
# OPENED (the step could read the terminal: a tape fails on it).
if [[ "${SHIM_TTY_PROBE:-}" == "$name" ]]; then
	err="$({ exec 3</dev/tty; } 2>&1)" && result=OPENED || {
		case "$err" in
		*"busy"*) result=EBUSY ;;
		*"No such device"*) result=ENXIO ;;
		*) result="OTHER($err)" ;;
		esac
	}
	printf 'TTY_PROBE %s %s\n' "$name" "$result" >>"$SHIM_LOG"
	exec 3<&- 2>/dev/null || true
fi

# SHIM_SUDO_BY_NAME=<name>: this shim runs `sudo -n true` by name, as an
# updater's tool could, and logs "SUDO_BY_NAME <name> <exit status>". Behind
# archmaid's deny dir (first on the step's PATH) the status is 126 and the
# shim dir's sudo is never reached; any other status, or a sudo line in the
# log, fails the tape (run.sh).
if [[ "${SHIM_SUDO_BY_NAME:-}" == "$name" ]]; then
	sudo -n true >/dev/null 2>&1 && rc=0 || rc=$?
	printf 'SUDO_BY_NAME %s %s\n' "$name" "$rc" >>"$SHIM_LOG"
fi

# SHIM_UPDATERS="name name ...": run.sh links the shim under each name, and a
# run of one logs its argv, prints SHIM_OUT_<name> and exits SHIM_EXIT_<name>
# (a user-level updater: no argument is checked). Names may be separated by
# spaces or commas.
updaters="${SHIM_UPDATERS:-}"
case " ${updaters//,/ } " in
*" $name "*) canned ;;
esac

# has_arg WORD: WORD is one of the arguments.
has_arg() { local a; for a in "${@:2}"; do [[ "$a" == "$1" ]] && return 0; done; return 1; }
# answers_none OPT ARGS...: "OPT None" or "OPT=None" (case-insensitive).
answers_none() {
	local opt="$1" a prev=""; shift
	for a in "$@"; do
		if [[ "${a,,}" == "${opt,,}=none" || ( "$prev" == "$opt" && "${a,,}" == none ) ]]; then return 0; fi
		prev="$a"
	done
	return 1
}

# pins_check HELPER ARGS...: the arguments carry privilege.HelperPins(HELPER, S)
# for an absolute S ending in /sudo, as one run, in order. Sets PINS_WHY.
PINS_WHY=""
pins_check() {
	local helper="$1" i=-1 n a want j
	shift
	local args=("$@")
	for n in "${!args[@]}"; do [[ "${args[n]}" == --sudo ]] && { i=$n; break; }; done
	if ((i < 0)); then PINS_WHY="no --sudo"; return 1; fi
	want=(--sudoflags -A --pacman /usr/bin/pacman --config /etc/pacman.conf --makepkg /usr/bin/makepkg --git /usr/bin/git --gpg /usr/bin/gpg)
	[[ "$helper" == paru ]] && want+=(--pacman-conf /usr/bin/pacman-conf)
	a="${args[i+1]:-}"
	if [[ "$a" != /*/sudo ]]; then PINS_WHY="--sudo '$a' is not an absolute path ending in /sudo"; return 1; fi
	# The TUI's pin is the sudo wrapper's own path: an absolute real sudo would
	# skip the wrapper and ask on the terminal (update-privilege.md, Q3). The
	# e2e binary links a bare sysbin.Sudo, which has no wrapper to pin (the
	# server writes none), so a tape cannot ask for this; SHIM_PINS_WRAPPER=1
	# is for a run that has one (the unit tests cover the path: tui's
	# TestHelperSudo..., actions' TestUpdateArgvPerHelper).
	if [[ -n "${SHIM_PINS_WRAPPER:-}" && ( "$a" == /usr/bin/sudo || "$a" == /bin/sudo || "$a" == /usr/sbin/sudo ) ]]; then
		PINS_WHY="--sudo '$a' is the real sudo, not the TUI's wrapper"
		return 1
	fi
	for j in "${!want[@]}"; do
		if [[ "${args[i+2+j]:-}" != "${want[j]}" ]]; then
			PINS_WHY="argument $((i+2+j)) is '${args[i+2+j]:-}', want '${want[j]}'"
			return 1
		fi
	done
	# Each pin once: a later --sudo (or any other pin flag) would be the one the
	# helper uses, since the last of a flag wins.
	for a in --sudo "${want[@]}"; do
		[[ "$a" == -* ]] || continue
		[[ "$a" == -A ]] && continue
		n=0
		for j in "${args[@]}"; do [[ "$j" == "$a" ]] && n=$((n+1)); done
		if ((n != 1)); then PINS_WHY="$a is given $n times, want once"; return 1; fi
	done
	return 0
}

# sysupgrade_check: the system update must not be able to ask. Without
# --noconfirm pacman, yay and paru stop at "Proceed with installation?"; both
# helpers also have menus that --noconfirm alone leaves to configuration. The
# flags that close them, from the helpers' own source:
#
#  yay v13.1.0 (Jguer/yay, pkg/menus/menu.go, pkg/text/input.go): every menu
#  reads its answer with Logger.GetInput(defaultValue, noConfirm), which
#  reads stdin unless a predetermined answer is set or --noconfirm is on; a
#  configured answer_diff/answerclean/answeredit (config.json, init.lua) wins
#  over the empty one --noconfirm gives, and "All" opens the pager. A run
#  therefore turns the three menus off: --cleanmenu=false --diffmenu=false
#  --editmenu=false (doc/yay.8, "--cleanmenu=false"; the CLI wins over
#  init.lua, doc/lua.md). The shim is strict on exactly these (lead decision
#  #325): the --answer* forms are not accepted.
#
#  paru v2.2.1 (Morganamilo/paru, src/install.rs review(), src/upgrade.rs,
#  man/paru.8): --noconfirm skips "Accept changes?" only in file-manager
#  review mode; otherwise review() still pipes the PKGBUILD diffs through a
#  pager, so --skipreview is needed, and the upgrade menu (UpgradeMenu in
#  paru.conf) reads stdin unless --noupgrademenu is given.
#
# pacman itself (sudo pacman -Syu, no AUR helper) only needs --noconfirm.
sysupgrade_check() { # helper ARGS...
	local helper="$1" miss=() m; shift
	has_arg --noconfirm "$@" || miss+=(--noconfirm)
	has_arg --confirm "$@" && miss+=("(--confirm must not be given)")
	# SHIM_SYSUPGRADE_REQUIRE=FLAG: one more flag the update must carry. A tape
	# sets one archmaid does not give, to prove a missing flag fails the tape.
	[[ -z "${SHIM_SYSUPGRADE_REQUIRE:-}" ]] || has_arg "$SHIM_SYSUPGRADE_REQUIRE" "$@" || miss+=("$SHIM_SYSUPGRADE_REQUIRE")
	case "$helper" in
	yay)
		for m in clean diff edit; do
			has_arg "--${m}menu=false" "$@" || miss+=("--${m}menu=false")
		done ;;
	paru)
		has_arg --skipreview "$@" || miss+=(--skipreview)
		has_arg --noupgrademenu "$@" || miss+=(--noupgrademenu) ;;
	esac
	# The helper's programs are pinned (privilege.HelperPins): after the menu
	# flags, exactly --sudo <abs>/sudo --sudoflags -A --pacman ... --gpg ...
	# (paru: --pacman-conf too), nothing else in between. Anything missing or
	# different fails the tape (97): a pin dropped lets the helper's own PATH
	# decide which sudo or pacman it runs.
	case "$helper" in
	yay | paru) pins_check "$helper" "$@" || miss+=("the pins: $PINS_WHY") ;;
	pacman) has_arg --sudo "$@" && miss+=("(no pins belong on sudo pacman -Syu)") ;;
	esac
	((${#miss[@]} == 0)) || shim_fail 97 "$helper's system update would open a menu or ask; missing: ${miss[*]}"
}
# is_sysupgrade ARGS...: -Su, -Syu, -Syyu, -Sua ... (a short cluster of S and u).
is_sysupgrade() {
	local a
	for a in "$@"; do [[ "$a" == -S*u* && "$a" != --* ]] && return 0; done
	return 1
}

case "$name" in
# dms (#334): only the plugin updater's three calls are known, and the old one
# fails the tape. `plugins update --help` has the per-plugin usage line;
# `plugins update <id>` updates one plugin (SHIM_DMS_LOCAL=a,b: those are
# hand-made plugins, and the real dms fails them with "repository does not
# exist"); `plugins update --all` (or -a) is what stopped at the first local
# plugin in v1.1.0, so it fails the tape (97), as does anything else.
dms)
	if [[ "$*" == "plugins update --help" ]]; then
		printf 'Update an installed DMS plugin using its ID.\n\nUsage:\n  dms plugins update [plugin-id] [flags]\n\nFlags:\n  -a, --all     Update all plugins\n'
	elif [[ "${1:-}" == plugins && "${2:-}" == update && $# == 3 && "$3" =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]]; then
		id="$3"
		case ",${SHIM_DMS_LOCAL:-}," in
		*",$id,"*)
			echo "failed to update $id: failed to update plugin: repository does not exist"
			exit 1 ;;
		esac
		printf 'Updating plugin: %s\nPlugin updated successfully: %s\n' "$id" "$id"
	else
		shim_fail 97 "dms $*: not a call the updater may make (the per-plugin 'plugins update <id>' only; --all stops at a local plugin)"
	fi
	;;
timedatectl) printf 'NTP=yes\nNTPSynchronized=yes\n' ;;
# System health's read-only questions: nothing to report. (pacman-conf gives
# no mirror, busctl no drives, coredumpctl no crashes.)
busctl | coredumpctl | pacman-conf) ;;
systemctl)
	case "$1" in
	# SHIM_FAILED=unit.service: the system manager has one failed unit
	# (System health's `systemctl --failed`; the user manager has none).
	--failed) [[ -n "${SHIM_FAILED:-}" ]] && printf '%s loaded failed failed Fake\n' "$SHIM_FAILED" ;;
	list-unit-files) printf 'fake-alpha.service enabled disabled\nfake-beta.service  enabled disabled\n' ;;
	list-units) printf 'fake-alpha.service loaded inactive dead Fake Alpha\nfake-beta.service  loaded inactive dead Fake Beta\n' ;;
	is-enabled) shift; [[ "${1:-}" == -- ]] && shift; for _ in "$@"; do echo "${SHIM_UNIT_STATE:-enabled}"; done ;;
	esac
	;;
yay | paru)
	# Only the system update is checked and canned (a tape's other yay or paru
	# calls, e.g. the AUR cache, keep exiting 0 with no output).
	if is_sysupgrade "$@"; then
		sysupgrade_check "$name" "$@"
		canned
	fi
	;;
sudo)
	# `sudo [-A|-n] pacman -Syu ...`, the system update without an AUR helper:
	# --noconfirm or it fails the tape (the rest is canned below).
	if [[ " $* " == *" pacman "* ]] && is_sysupgrade "${@:2}"; then sysupgrade_check pacman "$@"; fi
	# Only the root recheck of Repair's candidates is canned (run.sh allows
	# exactly `sudo -n -v` and `sudo -n pacman -Qkq`; any other sudo fails the tape).
	case "$*" in
	"-n pacman -Qkq --color never -- "*) [[ -n "${SHIM_BROKEN:-}" ]] && printf '%s /usr/share/fake/missing-file\n' "$SHIM_BROKEN" ;;
	esac
	;;
paccache)
	# Only the wipe's read-only dry run is canned (run.sh allows exactly
	# `paccache --nocolor -dk0`; any other paccache fails the tape).
	if [[ "$*" == "--nocolor -dk0" ]]; then
		if [[ -n "${SHIM_CACHE_EMPTY:-}" ]]; then
			echo "==> no candidate packages found for pruning"
		else
			printf '%s\n' "/var/cache/pacman/pkg/fake-1.0-1-x86_64.pkg.tar.zst" "/var/cache/pacman/pkg/fake-0.9-1-x86_64.pkg.tar.zst" \
				"==> finished dry run: 2 candidates (disk space saved: 412.50 MiB)"
		fi
	fi
	;;
pacman)
	case "$*" in
	"-Qq --color never") printf 'fine-pkg\n%s\n' "${SHIM_BROKEN:-other-pkg}" ;;
	"-Qkq --color never -- "*) [[ -n "${SHIM_BROKEN:-}" ]] && printf '%s /usr/share/fake/missing-file\n' "$SHIM_BROKEN" ;;
	"-Qdtq --color never") printf 'orphan-one\norphan-two\n' ;;
	"-Rs --print --color never -- "*) printf 'orphan-one-1.0\norphan-two-1.0\norphan-dep-1.0\n' ;;
	"-Qqm --color never")
		# The audit step is the one in-process step that really touches a
		# command under --dryrun; SHIM_BLOCK_QQM holds it open for the abort tape.
		[[ -n "${SHIM_BLOCK_QQM:-}" ]] && exec sleep "$SHIM_BLOCK_QQM"
		;; # empty: no foreign packages, so the audit never reaches the network
	esac
	;;
esac
exit 0
