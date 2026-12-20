#!/usr/bin/env bash
# End-to-end checks: drive the real binary through VHS under --dryrun, one tape
# at a time, and assert on the dry-run log, the tape's text output and the shim
# log. Optional args name the tapes to run (default: all).
#
# Safety: every run gets a throwaway HOME (and XDG_STATE_HOME) and a shim directory FIRST on PATH in
# which every external command archmaid can run (sudo, pacman, systemctl, ...)
# is a symlink to shim.sh, which only logs its argv and prints canned output.
# --dryrun stubs every mutating step on top of that. Before each tape we check
# the shims really shadow the real binaries, and afterwards that no mutating
# shim was invoked. The real state dir is snapshotted first and must be
# unchanged at the end (scripts/state-guard.sh).
set -euo pipefail

cd "$(dirname "$0")/.."   # cmd/archmaid: the tapes run from here (they use ./archmaid, e2e/...)
E2E="$PWD/e2e"

# Build with the real HOME so the Go build cache is reused.
#
# E2E_COVER_DIR=DIR (make e2e-cover): build the binary with coverage instead
# (as scripts/cover-build.sh does) and collect every run's covdata into DIR.
# Each run writes its counters to a GOCOVERDIR inside its own scratch dir,
# copied to DIR afterwards; merge DIR with scripts/cover-merge.sh. The tapes
# and their assertions are the same either way.
#
# The product runs su, sudo, pkexec, pkttyagent, paru and yay by absolute
# path (internal/sysbin), which the shim dir on PATH can't shadow. This
# build sets each back to its bare name, so the tapes' sudo probe and
# Repair's root recheck reach the shims and never the real /usr/bin/sudo.
# Only this test build does: scripts/check.sh fails a PKGBUILD or cover
# build that names internal/sysbin, and testenv's TestE2EBuildsBareSysbin
# keeps this list complete.
SYSBIN=github.com/Enzord758/archmaid/internal/sysbin
SYSBIN_LDFLAGS="-X $SYSBIN.Su=su -X $SYSBIN.Sudo=sudo -X $SYSBIN.Pkexec=pkexec -X $SYSBIN.Pkttyagent=pkttyagent -X $SYSBIN.Paru=paru -X $SYSBIN.Yay=yay"
COVER_DIR="${E2E_COVER_DIR:-}"
if [[ -n "$COVER_DIR" ]]; then
	mkdir -p "$COVER_DIR"
	COVER_DIR="$(realpath "$COVER_DIR")"
	go build -trimpath -cover -covermode=atomic -ldflags "$SYSBIN_LDFLAGS" \
		-coverpkg=github.com/Enzord758/archmaid/cmd/...,github.com/Enzord758/archmaid/internal/... \
		-o archmaid .
else
	go build -trimpath -ldflags "$SYSBIN_LDFLAGS" -o archmaid .
fi
# Refuse to drive a binary whose sysbin paths aren't the bare names: read
# what it links (scripts/sysbinvals reads the ELF file, it never runs it;
# -trimpath keeps -ldflags out of `go version -m`). The TUI links Su, Sudo,
# Pkexec, Paru and Yay (Pkttyagent is the GUI's).
SYSBIN_VALS="$(go run ../../scripts/sysbinvals archmaid)" ||
	{ echo "FAIL: can't read ./archmaid's sysbin paths"; exit 1; }
grep -qx 'Sudo=sudo' <<<"$SYSBIN_VALS" ||
	{ echo "FAIL: ./archmaid has no bare sysbin.Sudo; it would run the real /usr/bin/sudo"; exit 1; }
if grep -v -E '^([A-Za-z]+)=[a-z]+$' <<<"$SYSBIN_VALS"; then
	echo "FAIL: ./archmaid links an absolute sysbin path (above); it would run the real program, not the shim"
	exit 1
fi

# The privileged binaries match internal/testenv's traps (su, sudo, pkexec,
# runuser, faillock): none may run for real, and calling any is a failure.
SHIMMED=(sudo pacman systemctl yay paru paccache journalctl hyprpm systemd-tmpfiles su pkexec runuser faillock timedatectl busctl coredumpctl pacman-conf)
MUTATING=(sudo yay paru paccache journalctl hyprpm systemd-tmpfiles su pkexec runuser faillock)
# Every program the updater registry runs or looks for (internal/updaters,
# updaters.Binaries): a tape's run must never reach the machine's own, so each
# is shimmed too (generic updater branch of shim.sh). cmd/archmaid's
# TestE2EUpdaterShimsMatchRegistry keeps this list in step with the registry.
UPDATER_SHIMS=(dms flatpak gh git zsh)
UPDATER_SHIMS+=(code code-insiders codium codium-insiders npm pnpm tmux)  # #336
UPDATER_SHIMS+=(cargo cargo-install-update mise pipx rustup uv)  # #335
UPDATER_SHIMS+=(gup lensfun-update-data)  # #341

fail() { echo "FAIL: $*"; exit 1; }

# The owner's real state dir must come out of the run unchanged (read-only
# snapshot of names + sizes + mtimes; see scripts/state-guard.sh). Taken
# before any HOME is swapped, compared on every exit.
GUARD="$E2E/../../../scripts/state-guard.sh"
SCRATCH_ROOT="$(mktemp -d)"
"$GUARD" snapshot >"$SCRATCH_ROOT/state.before"
finish() {
	local rc=$?
	"$GUARD" compare "$SCRATCH_ROOT/state.before" || rc=1
	rm -rf "$SCRATCH_ROOT"
	exit "$rc"
}
trap finish EXIT

# The browser retry must retry VHS's browser failure once and nothing else:
# prove it on a stub vhs first (well under a second).
"$E2E/browser-retry-selftest.sh"
# The same for the shim's update branches (yay/paru -Syu menus, SHIM_UPDATERS,
# SHIM_ASKS): well under a second, no archmaid involved.
"$E2E/shim-selftest.sh"

# cover_env DIR prints the GOCOVERDIR=DIR assignment for one run of the
# binary (nothing without E2E_COVER_DIR); cover_collect DIR copies what that
# run wrote into E2E_COVER_DIR. A run killed before it exits (SIGKILL, a tape
# that never quits) writes no counters: every tape ends with q.
cover_env() {
	[[ -n "$COVER_DIR" ]] || return 0
	mkdir -p "$1"
	echo "GOCOVERDIR=$1"
}
cover_collect() {
	[[ -n "$COVER_DIR" ]] || return 0
	compgen -G "$1/covcounters.*" >/dev/null || fail "coverage: no counters in $1 (did the binary exit normally?)"
	cp "$1"/cov* "$COVER_DIR"/
}

# run_tape NAME [VAR=VALUE...]: runs e2e/NAME.tape with a fresh HOME + shim dir,
# leaving HOME_DIR, SHIM_LOG, TXT and CLEANUP_LOG for the caller's assertions.
#
# The updaters (internal/updaters) are off by default (ARCHMAID_UPDATERS=none:
# no PATH to find them on, so the tapes are the same on every machine). A tape
# about them passes ARCHMAID_UPDATERS=on, SHIM_UPDATERS=name,name (the shims
# its updaters.json's customs run) and sets, as variables of the calling shell:
#   UPDATERS_JSON  the content of ~/.config/archmaid/updaters.json
#   REAL_RUN=1     the tape runs archmaid WITHOUT --dryrun: only for the
#                  system-update shims (yay/paru -Syu, sudo -n -v, sudo -k, the
#                  widget refresh) and the updaters' own shims, all of which
#                  only log; every other mutating command still fails the tape.
# The tape types the scratch XDG_CONFIG_HOME and XDG_RUNTIME_DIR itself
# ($HOME/.config, $HOME/run): VHS's browser fails with them set.
run_tape() {
	local name="$1"; shift
	local dir="$SCRATCH_ROOT/$name"
	local shims="$dir/shims"
	HOME_DIR="$dir/home"; SHIM_LOG="$dir/shim.log"; TXT="$E2E/$name.txt"
	mkdir -p "$HOME_DIR" "$shims"; : >"$SHIM_LOG"
	# SEED_USER_CACHE=1: a ~/.cache with something in it (a row to tick).
	mkdir -p "$HOME_DIR/run"; chmod 700 "$HOME_DIR/run"
	# SEED_FLATPAK_USER=1: a user Flatpak installation, so flatpak-user is found.
	[[ -z "${SEED_FLATPAK_USER:-}" ]] || mkdir -p "$HOME_DIR/.local/share/flatpak/app"
	# SEED_DMS_PLUGINS=1: the DMS plugins folder with a git plugin (cavaVisualizer)
	# and a hand-made one (wallPicker): dms-plugins is found, with one local row.
	if [[ -n "${SEED_DMS_PLUGINS:-}" ]]; then
		mkdir -p "$HOME_DIR/.config/DankMaterialShell/plugins/cavaVisualizer/.git" "$HOME_DIR/.config/DankMaterialShell/plugins/wallPicker"
	fi
	# SEED_TPM=1: tmux plugin manager's script in ~/.tmux/plugins/tpm, which
	# only logs its argv to the shim log (the real one would run git), and a
	# ~/.tmux.conf that loads it (without one, tmux-tpm is not detected).
	if [[ -n "${SEED_TPM:-}" ]]; then
		mkdir -p "$HOME_DIR/.tmux/plugins/tpm/bin"
		printf "set -g @plugin 'tmux-plugins/tpm'\nrun '~/.tmux/plugins/tpm/tpm'\n" >"$HOME_DIR/.tmux.conf"
		printf '#!/bin/sh\necho "TPM_RAN $*" >>"$SHIM_LOG"\n' >"$HOME_DIR/.tmux/plugins/tpm/bin/update_plugins"
		chmod +x "$HOME_DIR/.tmux/plugins/tpm/bin/update_plugins"
	fi
	if [[ -n "${UPDATERS_JSON:-}" ]]; then
		mkdir -p "$HOME_DIR/.config/archmaid"
		printf '%s\n' "$UPDATERS_JSON" >"$HOME_DIR/.config/archmaid/updaters.json"
	fi
	if [[ -n "${SEED_USER_CACHE:-}" ]]; then
		mkdir -p "$HOME_DIR/.cache/app"
		head -c 1048576 /dev/urandom >"$HOME_DIR/.cache/app/blob"
	fi
	for c in "${SHIMMED[@]}" "${UPDATER_SHIMS[@]}"; do ln -s "$E2E/shim.sh" "$shims/$c"; done
	# SHIM_UPDATERS=name,name (a VAR=VALUE the tape passes): one more shim
	# link per updater, so the shim's generic updater branch answers it
	# (shim.sh). Names are checked: they become file names in the shim dir.
	local kv u
	for kv in "$@"; do
		[[ "$kv" == SHIM_UPDATERS=* ]] || continue
		for u in $(tr ',' ' ' <<<"${kv#SHIM_UPDATERS=}"); do
			[[ "$u" =~ ^[A-Za-z0-9][A-Za-z0-9._+-]*$ ]] || fail "$name: bad SHIM_UPDATERS name '$u'"
			[[ -e "$shims/$u" ]] || ln -s "$E2E/shim.sh" "$shims/$u"
		done
	done
	for c in "${SHIMMED[@]}" "${UPDATER_SHIMS[@]}"; do
		[[ "$(PATH="$shims:$PATH" command -v "$c")" == "$shims/$c" ]] ||
			fail "shim for $c does not shadow the real binary"
	done
	# The audit is the only step that could reach the network under --dryrun
	# (and only if `pacman -Qqm` listed packages, which the shim never does);
	# a dead proxy makes a stray lookup fail rather than succeed.
	# Only HOME and XDG_STATE_HOME are swapped: VHS's headless browser runs
	# under this env too and fails to start with a scratch XDG_CONFIG_HOME or
	# XDG_CACHE_HOME.
	# browser-retry.sh runs it once more only if VHS's headless browser
	# never started (a runner flake, before the tape typed anything).
	"$E2E/browser-retry.sh" env HOME="$HOME_DIR" XDG_STATE_HOME="$HOME_DIR/.local/state" \
		PATH="$shims:$PATH" SHIM_LOG="$SHIM_LOG" ARCHMAID_AUR_HELPER=yay ARCHMAID_UPDATERS=none ZSH= \
		HTTPS_PROXY=http://127.0.0.1:9 https_proxy=http://127.0.0.1:9 \
		ALL_PROXY=http://127.0.0.1:9 $(cover_env "$dir/cover") "$@" \
		vhs "e2e/$name.tape"
	cover_collect "$dir/cover"
	# The TUI runs System health's checks when it starts (the menu line): their
	# read-only questions are split off into HEALTH_LOG, so every tape's
	# assertions about the shim log are about its own action.
	HEALTH_LOG="$dir/shim.health"
	grep -E '^(timedatectl|busctl|coredumpctl|pacman-conf) |^systemctl (--user )?--failed ' "$SHIM_LOG" >"$HEALTH_LOG" || true
	grep -vE '^(timedatectl|busctl|coredumpctl|pacman-conf) |^systemctl (--user )?--failed ' "$SHIM_LOG" >"$SHIM_LOG.rest" || true
	mv "$SHIM_LOG.rest" "$SHIM_LOG"
	for c in "${MUTATING[@]}"; do
		# sudo is allowed only in its two read-only forms: the ticket probe and
		# Repair's root recheck (the shim only logs them and prints canned output).
		if [[ $c == sudo ]]; then
			# A real run (REAL_RUN) also drops its ticket at exit: sudo -k.
			if grep '^sudo ' "$SHIM_LOG" | grep -qvE "^sudo -n (-v|pacman -Qkq --color never -- )${REAL_RUN:+|^sudo -k\$}"; then
				echo "--- shim log ---"; cat "$SHIM_LOG"
				fail "$name: sudo was invoked for more than the ticket probe and the Qkq recheck"
			fi
			continue
		fi
		# paccache is allowed only as Clear caches' read-only dry run.
		if [[ $c == paccache ]]; then
			if grep '^paccache ' "$SHIM_LOG" | grep -qvE '^paccache --nocolor -dk0$'; then
				echo "--- shim log ---"; cat "$SHIM_LOG"
				fail "$name: paccache was invoked for more than the dry run"
			fi
			continue
		fi
		# A real run (REAL_RUN) starts the system update, the one yay or paru
		# call there is: -Syu (the shim checks its menu flags).
		if [[ -n "${REAL_RUN:-}" && ( $c == yay || $c == paru ) ]]; then
			if grep "^$c " "$SHIM_LOG" | grep -qv "^$c -Syu "; then
				echo "--- shim log ---"; cat "$SHIM_LOG"
				fail "$name: $c was invoked for more than the system update"
			fi
			continue
		fi
		if grep -q "^$c " "$SHIM_LOG"; then
			echo "--- shim log ---"; cat "$SHIM_LOG"
			fail "$name: mutating command $c was invoked"
		fi
	done
	# Every tape is a dry run, which never refreshes the widget's update
	# count. The real refresh starts the user unit and, if that fails, runs
	# the installed check by absolute path, which no shim here can catch.
	# (A real run does refresh it, through the shim: the one systemctl call.)
	if [[ -n "${REAL_RUN:-}" ]]; then
		if grep '^systemctl --user ' "$SHIM_LOG" | grep -qv '^systemctl --user restart --no-block archmaid-updates-check.service$'; then
			cat "$SHIM_LOG"; fail "$name: systemctl --user was used for more than the widget refresh"
		fi
	else
		refuse "$SHIM_LOG" '^systemctl --user ' "$name: the widget's update check was started"
	fi
	# A shim that caught the run asking or answerable (shim.sh's SHIM_FAIL:
	# a system update without --noconfirm or a menu-closing flag, a SHIM_ASKS
	# step that read stdin or /dev/tty) fails the tape, whatever the tape saw.
	refuse "$SHIM_LOG" '^SHIM_FAIL ' "$name: a shim caught the run asking or answerable (above)"
	CLEANUP_LOG="$HOME_DIR/.local/state/archmaid/dryrun/cleanup.log"
	STATE_DIR="$HOME_DIR/.local/state/archmaid"
}

need() { # need FILE PATTERN WHAT
	grep -Eq -- "$2" "$1" || { echo "--- $1 ---"; cat "$1" 2>/dev/null; fail "$3"; }
}
refuse() { # refuse FILE PATTERN WHAT
	if grep -Eq -- "$2" "$1" 2>/dev/null; then echo "--- $1 ---"; cat "$1"; fail "$3"; fi
}

only=("$@")
want() { [[ ${#only[@]} -eq 0 ]] || [[ " ${only[*]} " == *" $1 "* ]]; }

if want clearcaches-user; then
	SEED_USER_CACHE=1 run_tape clearcaches-user
	[[ -f "$CLEANUP_LOG" ]] || fail "clearcaches-user: no dry-run log at $CLEANUP_LOG"
	# The pick shows both rows, with the package cache's warning, before anything ran.
	need "$TXT" "Clear caches" "clearcaches-user: the pick was not shown"
	need "$TXT" "~/.cache — 1 MiB" "clearcaches-user: the pick did not show ~/.cache's size"
	need "$TXT" "412 MiB \\(2 files\\)" "clearcaches-user: the pick did not show the package cache's size and count"
	need "$TXT" "without internet" "clearcaches-user: the pick lacks the package cache's warning"
	need "$CLEANUP_LOG" "DRYRUN: User cache cleared" "clearcaches-user: DRYRUN entry missing"
	refuse "$CLEANUP_LOG" "Entire package cache" "clearcaches-user: the package cache step ran although it was not ticked"
	# ~/.cache alone needs no root: no sudo at all, not even the ticket probe.
	refuse "$SHIM_LOG" "^sudo " "clearcaches-user: sudo was called for ~/.cache alone"
	need "$SHIM_LOG" "^paccache --nocolor -dk0$" "clearcaches-user: the dry run never ran"
	echo "PASS: Clear caches with ~/.cache ticked logged the DRYRUN entry and asked for no root"
	echo "--- $CLEANUP_LOG ---"; cat "$CLEANUP_LOG"
fi

if want services; then
	run_tape services
	[[ -f "$CLEANUP_LOG" ]] || fail "services: no dry-run log at $CLEANUP_LOG"
	need "$CLEANUP_LOG" "DRYRUN: Services disabled" "services: DRYRUN entry missing"
	need "$CLEANUP_LOG" "would run: sudo systemctl disable --now -- fake-beta.service$" \
		"services: the log must name exactly the toggled unit"
	refuse "$CLEANUP_LOG" "would run: .*fake-alpha" "services: the untoggled unit was disabled"
	# What the discovery found heads the run's log (both units, with their state).
	need "$CLEANUP_LOG" "CHECK: Checked 2 stopped services: 2 are enabled" "services: the discovery record is missing"
	need "$CLEANUP_LOG" "^fake-alpha.service: enabled$" "services: the record lacks a unit's state"
	if grep '^systemctl ' "$SHIM_LOG" | grep -qvE '^systemctl (list-|is-enabled )'; then
		cat "$SHIM_LOG"; fail "services: systemctl was used for more than listing and is-enabled"
	fi
	grep -q '^systemctl list-' "$SHIM_LOG" || fail "services: the shim was never asked to list"
	echo "PASS: services disabled exactly the toggled unit, dry-run only"
fi

if want services-none; then
	run_tape services-none SHIM_UNIT_STATE=disabled
	need "$TXT" "Checked 2 stopped services: none are enabled" "services-none: the notice did not say what was checked"
	need "$TXT" "Details: View log → Services check" "services-none: the notice did not say where the record is"
	SVC_LOG="$STATE_DIR/dryrun/services.log"
	[[ -f "$SVC_LOG" ]] || fail "services-none: no record at $SVC_LOG"
	need "$SVC_LOG" "CHECK: Checked 2 stopped services: none are enabled" "services-none: the record's entry is missing"
	need "$SVC_LOG" "^fake-beta.service: disabled$" "services-none: the record lacks a unit's state"
	need "$SVC_LOG" '^\$ systemctl list-units --type=service' "services-none: the record lacks the command"
	need "$SVC_LOG" "Fake Alpha" "services-none: the record lacks the raw listing"
	LR="$STATE_DIR/dryrun/last-run.json"
	[[ -f "$LR" ]] || fail "services-none: no last-run record in the dry-run slot"
	need "$LR" '"outcome": *"nothing-found"' "services-none: the last-run record is not 'nothing-found'"
	need "$LR" '"action": *"services"' "services-none: the last-run record names another action"
	[[ ! -e "$STATE_DIR/last-run.json" ]] || fail "services-none: a dry run wrote the real last-run slot"
	refuse "$CLEANUP_LOG" "." "services-none: nothing found, yet the cleanup log was written"
	if ls "$STATE_DIR" | grep -qE '^[0-9]{8}-[0-9]{4}$'; then
		ls -la "$STATE_DIR"; fail "services-none: a dry run made a real run directory"
	fi
	if grep '^systemctl ' "$SHIM_LOG" | grep -qvE '^systemctl (list-units|is-enabled) '; then
		cat "$SHIM_LOG"; fail "services-none: systemctl was used for more than listing and is-enabled"
	fi
	echo "PASS: services found nothing, said what it checked, and recorded it in the dry-run slot"
	echo "--- $SVC_LOG ---"; cat "$SVC_LOG"
fi

if want orphans; then
	run_tape orphans
	need "$TXT" "Remove 2 orphaned package\(s\) .* 3 total" "orphans: confirm did not show '2 ... 3 total'"
	ORPH="$HOME_DIR/.local/state/archmaid/dryrun/orphans.log"
	[[ -f "$ORPH" ]] || fail "orphans: no dry-run orphans.log"
	need "$ORPH" "DRYRUN: Orphaned packages removed" "orphans: DRYRUN entry missing"
	need "$ORPH" "pacman -Rns --noconfirm -- orphan-one orphan-two$" "orphans: wrong package list in the log"
	need "$SHIM_LOG" "^pacman -Rs --print --color never -- orphan-one orphan-two$" "orphans: cascade probe not run"
	refuse "$SHIM_LOG" "^pacman -Rns" "orphans: pacman removal actually ran"
	echo "PASS: orphan confirm showed 2/3 total and logged the dry-run removal"
fi

if want clearcaches-none; then
	SEED_USER_CACHE=1 run_tape clearcaches-none
	need "$TXT" "without internet" "clearcaches-none: the pick lacks the warning"
	need "$TXT" "\\[ \\] ~/.cache" "clearcaches-none: ~/.cache is not shown unticked"
	need "$SHIM_LOG" "^paccache --nocolor -dk0$" "clearcaches-none: the dry run never ran"
	refuse "$SHIM_LOG" "-rk0" "clearcaches-none: the wipe ran with nothing ticked"
	refuse "$SHIM_LOG" "^sudo " "clearcaches-none: sudo was called with nothing ticked"
	refuse "$CLEANUP_LOG" "." "clearcaches-none: an empty pick wrote to the cleanup log"
	echo "PASS: an empty pick ran nothing and asked for no password"
fi

if want clearcaches-pkg; then
	SEED_USER_CACHE=1 run_tape clearcaches-pkg
	need "$TXT" "412 MiB \\(2 files\\)" "clearcaches-pkg: the pick did not show what it frees"
	need "$TXT" "without internet" "clearcaches-pkg: the pick lacks the warning"
	need "$SHIM_LOG" "^paccache --nocolor -dk0$" "clearcaches-pkg: the dry run never ran"
	refuse "$SHIM_LOG" "-rk0" "clearcaches-pkg: a dry run executed the wipe"
	need "$CLEANUP_LOG" "DRYRUN: Entire package cache removed" "clearcaches-pkg: the DRYRUN entry is missing"
	need "$CLEANUP_LOG" "would run: sudo paccache -rk0$" "clearcaches-pkg: the log does not name the wipe command"
	refuse "$CLEANUP_LOG" "User cache cleared" "clearcaches-pkg: ~/.cache was cleared although it was not ticked"
	echo "PASS: the package cache alone, under --dryrun, logged what it would run and ran nothing"
fi

if want clearcaches-empty; then
	run_tape clearcaches-empty SHIM_CACHE_EMPTY=1
	need "$TXT" "No cache to clear" "clearcaches-empty: the notice was not shown"
	need "$STATE_DIR/dryrun/pkgcache.log" "CHECK: No cache to clear" "clearcaches-empty: no discovery record"
	refuse "$CLEANUP_LOG" "." "clearcaches-empty: a notice-only run wrote to the cleanup log"
	echo "PASS: two empty caches are a notice, nothing asked, nothing run"
fi

if want abort; then
	run_tape abort SHIM_BLOCK_QQM=6
	need "$SHIM_LOG" "^pacman -Qqm --color never$" "abort: the blocking step never started"
	need "$TXT" "Abort" "abort: the abort confirm was never shown"
	# After the abort the app is back on the menu and still responding.
	[[ "$(awk '/Abort/{a=NR} /Full Cleanup/{m=NR} END{print (m>a)}' "$TXT")" == 1 ]] ||
		fail "abort: the menu did not reappear after the abort"
	# An aborted run records nothing: no summary, no log entries for it.
	refuse "$TXT" "Summary|DRYRUN" "abort: an aborted run produced a summary or log entry"
	refuse "$CLEANUP_LOG" "." "abort: an aborted run wrote to the cleanup log"
	echo "PASS: abort returned to the menu and recorded nothing"
fi

if want repair-none; then
	run_tape repair-none
	need "$TXT" "No broken packages: checked 2 installed packages" "repair-none: the notice was not shown"
	need "$SHIM_LOG" "^pacman -Qkq --color never -- " "repair-none: the user scan never ran"
	refuse "$SHIM_LOG" "^sudo " "repair-none: nothing flagged, yet sudo was used"
	refuse "$CLEANUP_LOG" "." "repair-none: a notice-only run wrote to the cleanup log"
	need "$STATE_DIR/dryrun/repair.log" "CHECK: No broken packages" "repair-none: no discovery record"
	need "$STATE_DIR/dryrun/last-run.json" '"outcome": *"nothing-found"' "repair-none: last-run is not 'nothing-found'"
	echo "PASS: repair found nothing, showed the notice and never touched sudo"
fi

if want repair-found; then
	run_tape repair-found SHIM_BROKEN=broken-pkg
	need "$SHIM_LOG" "^pacman -Qkq --color never -- .*broken-pkg" "repair-found: the user scan never ran"
	need "$SHIM_LOG" "^sudo -n pacman -Qkq --color never -- .*broken-pkg$" "repair-found: the root recheck did not go through sudo"
	need "$TXT" "Reinstall 1 broken package" "repair-found: the reinstall confirm was not shown"
	refuse "$SHIM_LOG" "pacman -S" "repair-found: a reinstall ran although it was declined"
	# The step is Optional + AlwaysLog: a declined confirm is on record, and no
	# reinstall is.
	need "$CLEANUP_LOG" "[Dd]eclined|[Ss]kipped" "repair-found: the declined reinstall was not logged"
	refuse "$CLEANUP_LOG" "DRYRUN: Package repair completed" "repair-found: a declined reinstall was logged as done"
	echo "PASS: repair confirmed the broken package as root, declined, reinstalled nothing"
	echo "--- $CLEANUP_LOG ---"; cat "$CLEANUP_LOG"
fi

if want downloads; then
	# Age is ctime, which touch -d cannot set: files with a year-old mtime must
	# NOT count as old. Listing old files in the plan would need a clock seam.
	DL_DIR="$SCRATCH_ROOT/downloads-dir"
	mkdir -p "$DL_DIR"
	for f in old-mtime-a.iso old-mtime-b.zip; do
		: >"$DL_DIR/$f"; touch -d '400 days ago' "$DL_DIR/$f"
	done
	: >"$DL_DIR/new.txt"
	run_tape downloads DL_DIR="$DL_DIR"
	need "$TXT" "Checked 3 items in" "downloads: the nothing-old notice was not shown"
	need "$STATE_DIR/dryrun/downloads.log" "CHECK: Checked 3 items in .*: none older than 30 days" "downloads: no discovery record"
	need "$STATE_DIR/dryrun/downloads.log" "^new.txt: " "downloads: the record does not list the folder's items"
	for f in old-mtime-a.iso old-mtime-b.zip new.txt; do
		[[ -e "$DL_DIR/$f" ]] || fail "downloads: $f was deleted"
	done
	refuse "$TXT" "old-mtime|new.txt|Delete [0-9]+" "downloads: a plan was shown for files that are not old"
	refuse "$CLEANUP_LOG" "." "downloads: a notice-only run wrote to the cleanup log"
	echo "PASS: --downloads honoured; old mtime is not old (ctime), nothing deleted"
fi

if want health; then
	run_tape health SHIM_FAILED=fake-beta.service
	need "$TXT" "System health +[0-9]+ things? needs? attention" "health: the summary line was not shown"
	need "$TXT" "System health · [0-9]+ things? needs? attention" "health: the menu line was not shown"
	need "$TXT" "Needs your attention" "health: the look section was not shown"
	need "$TXT" "Failed services" "health: the failed-services row was not shown"
	need "$TXT" "1 failed: fake-beta.service" "health: the row lacks its detail"
	need "$TXT" "journalctl -b -u fake-beta.service" "health: c did not print the command"
	need "$HEALTH_LOG" "^systemctl --failed " "health: the system manager was never asked"
	need "$HEALTH_LOG" "^systemctl --user --failed " "health: the user manager was never asked"
	refuse "$SHIM_LOG" "^journalctl " "health: the command was run, not just printed"
	# Read only: the screen writes nothing of its own (the ignore list).
	[[ ! -e "$STATE_DIR/health-ignore.json" ]] || fail "health: an ignore list appeared without ignoring"
	echo "PASS: System health ran its checks off shims, listed the failed unit and printed (never ran) its command"
fi

# order FILE PATTERN...: the patterns each match a line of FILE, in this order.
in_order() { # in_order FILE WHAT PATTERN...
	local f="$1" what="$2" last=0 p n; shift 2
	for p in "$@"; do
		n="$(grep -nE -- "$p" "$f" | head -1 | cut -d: -f1 || true)"
		if [[ -z "$n" || "$n" -le "$last" ]]; then
			echo "--- $f ---"; cat "$f"; fail "$what: '$p' is missing or out of order (line ${n:-none}, after line $last)"
		fi
		last="$n"
	done
}
# The newest real run's update log (the run directory is stamped by the minute).
update_log() { ls -d "$STATE_DIR"/[0-9]*/update.log 2>/dev/null | tail -1; }

if want update-updaters; then
	# A real Update system run (no --dryrun; everything it can start is a shim):
	# the system update with its menu flags and the helper's pins, the ticket
	# dropped, then the user's updaters as the user, one after another.
	UPDATERS_JSON='{"disabled":["dms-plugins"],"custom":[
		{"id":"alpha","title":"Alpha tool","argv":["alpha-up","one"]},
		{"id":"beta","title":"Beta tool","argv":["beta-up","two"]}]}' \
	SEED_FLATPAK_USER=1 REAL_RUN=1 run_tape update-updaters ARCHMAID_UPDATERS=on SHIM_UPDATERS=alpha-up,beta-up \
		SHIM_TTY_PROBE=flatpak SHIM_SUDO_BY_NAME=beta-up SHIM_ASKS=alpha-up \
		SHIM_EXIT_lensfun_update_data=1
	# yay's -Syu checked its menu flags and pins (the shim fails the tape
	# otherwise); each updater's argv is exact; the order is the point.
	need "$SHIM_LOG" "^yay -Syu --noconfirm --cleanmenu=false --diffmenu=false --editmenu=false --sudo /.*/sudo --sudoflags -A --pacman /usr/bin/pacman " "update-updaters: the system update's argv"
	in_order "$SHIM_LOG" update-updaters "^sudo -n -v" "^yay -Syu " "^sudo -k$" "^flatpak update --user -y$" "^gh skill update --all$" "^rustup update$" "^pipx upgrade-all --include-injected$" "^lensfun-update-data$" "^alpha-up one$" "^beta-up two$"
	# Every updater ran after the ticket was dropped; none needed root: no sudo
	# beyond the probe and the drops.
	need "$SHIM_LOG" "^SUDO_BY_NAME beta-up 126$" "update-updaters: sudo by name in an updater did not exit 126"
	# flatpak opened /dev/tty: the TUI holds it, so EBUSY.
	need "$SHIM_LOG" "^TTY_PROBE flatpak EBUSY$" "update-updaters: a step could open the TUI's terminal"
	UL="$(update_log)"; [[ -n "$UL" ]] || fail "update-updaters: no update.log"
	need "$UL" "Alpha tool updated" "update-updaters: Alpha is not in the log"
	# #335: the language updaters are on PATH as shims (UPDATER_SHIMS): rustup
	# and pipx are on by default and ran; cargo-update and mise ship off and
	# uv-tools has no tools folder, so none of them ran.
	need "$UL" "Rust toolchains \\(rustup\\) updated" "update-updaters: rustup is not in the log"
	need "$UL" "pipx apps updated" "update-updaters: pipx is not in the log"
	refuse "$SHIM_LOG" "^(cargo|mise|uv) " "update-updaters: an opt-in or tool-less language updater ran"
	# #341: lensfun-update-data exits 1 ("no newer database", SHIM_EXIT_...=1):
	# a success, not a failed row. gup is on PATH as a shim but ships off, so
	# it never ran (go-tools).
	need "$SHIM_LOG" "^gh skill --help$" "update-updaters: the gh skills Gate did not probe gh"
	need "$UL" "Lensfun lens database updated" "update-updaters: lensfun is not in the log"
	refuse "$SHIM_LOG" "^gup " "update-updaters: the opt-in Go tools updater ran"
	need "$UL" "Beta tool updated" "update-updaters: Beta is not in the log"
	refuse "$UL" "FAIL" "update-updaters: a step failed"
	need "$STATE_DIR/last-run.json" '"outcome": *"ok"' "update-updaters: the run is not ok"
	echo "PASS: Update system ran yay -Syu with menu flags and pins, dropped the ticket, then flatpak, alpha and beta as the user (sudo by name: 126, /dev/tty: EBUSY)"
fi

if want update-updaters-dms; then
	# dms-plugins (#334): the DMS plugins folder has a git plugin and a hand-made
	# one. dms was asked for the git one only (`plugins update cavaVisualizer`),
	# never with --all (the shim fails the tape on it) and never for wallPicker
	# (the shim would fail it like the real dms: "repository does not exist"). The
	# local plugin is one skipped row with its reason, and the run is not failed.
	SEED_DMS_PLUGINS=1 REAL_RUN=1 run_tape update-updaters-dms ARCHMAID_UPDATERS=on SHIM_DMS_LOCAL=wallPicker
	need "$SHIM_LOG" "^dms plugins update --help$" "update-updaters-dms: the Gate did not probe dms"
	in_order "$SHIM_LOG" update-updaters-dms "^yay -Syu " "^sudo -k$" "^dms plugins update --help$" "^dms plugins update cavaVisualizer$"
	refuse "$SHIM_LOG" "^dms plugins update (--all|-a|wallPicker)" "update-updaters-dms: dms was asked for --all or for the local plugin"
	UL="$(update_log)"; [[ -n "$UL" ]] || fail "update-updaters-dms: no update.log"
	need "$UL" "OK: DMS plugins \\(cavaVisualizer\\) updated" "update-updaters-dms: the git plugin is not in the log"
	need "$UL" "SKIP: DMS plugins \\(wallPicker\\) updated.*a local plugin \\(not a git checkout\\), left alone" "update-updaters-dms: the local plugin's skipped row is not in the log"
	refuse "$UL" "FAIL" "update-updaters-dms: a step failed"
	need "$STATE_DIR/last-run.json" '"outcome": *"ok"' "update-updaters-dms: the run is not ok"
	echo "PASS: dms was asked for the git plugin only; the hand-made one was one skipped row and no failure"
fi

if want update-updaters-fail; then
	# A failing updater (alpha exits 3) is one failed row; beta still runs, and
	# a step that waits for an answer (SHIM_ASKS) is not answerable.
	UPDATERS_JSON='{"custom":[
		{"id":"alpha","title":"Alpha tool","argv":["alpha-up","one"]},
		{"id":"beta","title":"Beta tool","argv":["beta-up","two"]}]}' \
	REAL_RUN=1 run_tape update-updaters-fail ARCHMAID_UPDATERS=on SHIM_UPDATERS=alpha-up,beta-up \
		SHIM_EXIT_alpha_up=3 SHIM_OUT_alpha_up=alpha-broke SHIM_ASKS=beta-up
	in_order "$SHIM_LOG" update-updaters-fail "^yay -Syu " "^alpha-up one$" "^beta-up two$"
	UL="$(update_log)"; [[ -n "$UL" ]] || fail "update-updaters-fail: no update.log"
	need "$UL" "FAIL: Alpha tool update failed" "update-updaters-fail: Alpha's failure is not recorded"
	need "$UL" "OK: Beta tool updated" "update-updaters-fail: Beta did not run after Alpha failed"
	need "$STATE_DIR/last-run.json" '"outcome": *"(failed|partial)"' "update-updaters-fail: the run is not marked as failed"
	echo "PASS: a failing updater failed alone; the next one ran, and the asking one got no answer"
fi

if want update-updaters-timeout; then
	# Alpha hangs past its 2 s Timeout (the shim is a sleep: the SIGINT ends it);
	# it fails, and beta runs.
	UPDATERS_JSON='{"custom":[
		{"id":"alpha","title":"Alpha tool","argv":["alpha-up","one"],"timeout":"2s"},
		{"id":"beta","title":"Beta tool","argv":["beta-up","two"]}]}' \
	REAL_RUN=1 run_tape update-updaters-timeout ARCHMAID_UPDATERS=on SHIM_UPDATERS=alpha-up,beta-up SHIM_SLEEP_alpha_up=30
	in_order "$SHIM_LOG" update-updaters-timeout "^yay -Syu " "^alpha-up one$" "^beta-up two$"
	UL="$(update_log)"; [[ -n "$UL" ]] || fail "update-updaters-timeout: no update.log"
	need "$UL" "FAIL: Alpha tool update failed" "update-updaters-timeout: the hung updater is not a failure"
	# The shim sleeps 30 s: only the Timeout (2 s) ends the step within the run's
	# few seconds (the run took under 10 s, and one step failed).
	need "$TXT" "Summary +· +took [0-9] s +· .* 1 failed" "update-updaters-timeout: the run did not end within seconds with one failed step"
	need "$UL" "OK: Beta tool updated" "update-updaters-timeout: Beta did not run after Alpha timed out"
	echo "PASS: an updater past its Timeout failed and the next one ran"
fi

if want update-updaters-dryrun; then
	# --dryrun lists each updater with its argv and starts none of them (and no
	# system update: run.sh refuses any yay/paru/sudo beyond the probe here).
	UPDATERS_JSON='{"disabled":["dms-plugins"],"custom":[
		{"id":"alpha","title":"Alpha tool","argv":["alpha-up","one"]},
		{"id":"beta","title":"Beta tool","argv":["beta-up","two","--flag"]}]}' \
	SEED_FLATPAK_USER=1 run_tape update-updaters-dryrun ARCHMAID_UPDATERS=on SHIM_UPDATERS=alpha-up,beta-up
	DL="$STATE_DIR/dryrun/update.log"; [[ -f "$DL" ]] || fail "update-updaters-dryrun: no dry-run update.log"
	need "$DL" "would run: flatpak update --user -y$" "update-updaters-dryrun: flatpak's argv is not listed"
	need "$DL" "would run: alpha-up one$" "update-updaters-dryrun: alpha's argv is not listed"
	need "$DL" "would run: rustup update$" "update-updaters-dryrun: rustup's argv is not listed"
	need "$DL" "would run: pipx upgrade-all --include-injected$" "update-updaters-dryrun: pipx's argv is not listed"
	need "$DL" "would run: beta-up two --flag$" "update-updaters-dryrun: beta's argv is not listed"
	refuse "$SHIM_LOG" "^(alpha-up|beta-up|flatpak update|rustup|pipx|yay -Syu)" "update-updaters-dryrun: a dry run started an updater or the update"
	echo "PASS: the dry run listed every updater's argv and started none"
fi

if want update-editors-npm-root; then
	# npm's global root is /usr/lib/node_modules (root-owned, the Arch default):
	# the Gate asks `npm root -g` and SKIPS with the reason; `npm update` is
	# never started, and nothing asks for sudo.
	UPDATERS_JSON='{"disabled":["dms-plugins"]}' REAL_RUN=1 run_tape update-editors-npm-root ARCHMAID_UPDATERS=on \
		SHIM_UPDATERS=npm SHIM_OUT_npm=/usr/lib/node_modules
	in_order "$SHIM_LOG" update-editors-npm-root "^yay -Syu " "^sudo -k$" "^npm root -g$"
	refuse "$SHIM_LOG" "^npm update" "update-editors-npm-root: npm update ran in a root-owned global directory"
	need "$TXT" "npm global packages" "update-editors-npm-root: npm is not in the run"
	need "$TXT" "skipped: global npm dir /usr/lib/node_modules is under /usr" "update-editors-npm-root: the skip has no reason"
	need "$STATE_DIR/last-run.json" '"outcome": *"ok"' "update-editors-npm-root: a skipped updater made the run fail"
	echo "PASS: npm in a root-owned prefix is skipped with its reason, npm update never ran"
fi

if want update-editors-npm-user; then
	# The same run with a prefix in the user's own home: the Gate passes and
	# `npm update --location=global` runs, after the ticket was dropped.
	root="$SCRATCH_ROOT/update-editors-npm-user/home/.local/lib/node_modules"
	UPDATERS_JSON='{"disabled":["dms-plugins"]}' REAL_RUN=1 run_tape update-editors-npm-user ARCHMAID_UPDATERS=on \
		SHIM_UPDATERS=npm SHIM_OUT_npm="$root" SHIM_SUDO_BY_NAME=npm
	in_order "$SHIM_LOG" update-editors-npm-user "^yay -Syu " "^sudo -k$" "^npm root -g$" "^npm update --location=global$"
	need "$SHIM_LOG" "^SUDO_BY_NAME npm 126$" "update-editors-npm-user: sudo by name in npm's run did not exit 126"
	UL="$(update_log)"; [[ -n "$UL" ]] || fail "update-editors-npm-user: no update.log"
	need "$UL" "npm global packages updated" "update-editors-npm-user: npm is not in the log"
	refuse "$UL" "FAIL" "update-editors-npm-user: a step failed"
	echo "PASS: npm with a user-owned prefix ran npm update --location=global as the user (sudo by name: 126)"
fi

if want update-editors-code; then
	# code reports 1.90.1: the version Gate passes and `code --update-extensions`
	# runs. codium is on PATH too (a shim) but prints no version: skipped.
	UPDATERS_JSON='{"disabled":["dms-plugins"]}' REAL_RUN=1 run_tape update-editors-code ARCHMAID_UPDATERS=on \
		SHIM_UPDATERS=code SHIM_OUT_code=1.90.1 SHIM_ASKS=code
	in_order "$SHIM_LOG" update-editors-code "^yay -Syu " "^sudo -k$" "^code --version$" "^code --update-extensions$"
	refuse "$SHIM_LOG" "^codium --update-extensions" "update-editors-code: codium ran without a version"
	UL="$(update_log)"; [[ -n "$UL" ]] || fail "update-editors-code: no update.log"
	need "$UL" "Visual Studio Code extensions updated" "update-editors-code: code is not in the log"
	refuse "$UL" "FAIL" "update-editors-code: a step failed"
	echo "PASS: code --update-extensions ran after its version Gate; an editor with no version was skipped"
fi

if want update-editors-tpm; then
	# tpm's script (seeded under ~/.tmux/plugins/tpm) runs with its absolute
	# path and "all"; tmux itself is only detected.
	UPDATERS_JSON='{"disabled":["dms-plugins"]}' SEED_TPM=1 REAL_RUN=1 run_tape update-editors-tpm ARCHMAID_UPDATERS=on
	in_order "$SHIM_LOG" update-editors-tpm "^yay -Syu " "^sudo -k$" "^TPM_RAN all$"
	UL="$(update_log)"; [[ -n "$UL" ]] || fail "update-editors-tpm: no update.log"
	need "$UL" "tmux plugins \\(tpm\\) updated" "update-editors-tpm: tpm is not in the log"
	need "$UL" "\\$ $HOME_DIR/.tmux/plugins/tpm/bin/update_plugins all" "update-editors-tpm: the log lacks the script's argv"
	echo "PASS: tpm's update_plugins all ran by its absolute path"
fi

if want update-yay-menu-check; then
	# The shim's menu check must really fail a tape: ask it for a flag archmaid
	# does not give. The inner run_tape has to fail, on the shim's own report.
	set +e
	chk="$( ( UPDATERS_JSON='{}' REAL_RUN=1 run_tape update-updaters ARCHMAID_UPDATERS=on SHIM_SYSUPGRADE_REQUIRE=--no-such-flag ) 2>&1 )"
	rc=$?
	set -e
	[[ $rc -ne 0 ]] || fail "update-yay-menu-check: a missing flag did not fail the tape"
	grep -q "SHIM_FAIL yay: .*missing: --no-such-flag" <<<"$chk" ||
		{ echo "$chk"; fail "update-yay-menu-check: the tape failed, but not on the shim's report"; }
	echo "PASS: a flag the update lacks fails the tape (the menu check bites)"
fi

if want help-and-bad-flag; then
	# No VHS: the binary runs under a scratch HOME like everywhere else here.
	h="$SCRATCH_ROOT/help-home"; mkdir -p "$h"
	hc="$SCRATCH_ROOT/help-cover" # outside $h: the check below wants $h empty
	rc=0; out="$(env HOME="$h" XDG_STATE_HOME="$h/.local/state" $(cover_env "$hc") ./archmaid --help 2>&1)" || rc=$?
	[[ $rc -eq 0 ]] || fail "help: --help exited $rc"
	[[ "$out" == *"Usage: archmaid"* && "$out" == *"--dryrun"* && "$out" == *"--downloads"* && "$out" == *"-fc, --full-cleanup"* ]] ||
		fail "help: usage text incomplete: $out"
	rc=0; out="$(env HOME="$h" XDG_STATE_HOME="$h/.local/state" $(cover_env "$hc") ./archmaid --bogus 2>&1)" || rc=$?
	[[ $rc -eq 2 ]] || fail "help: --bogus exited $rc, want 2"
	[[ "$out" == *"unknown option"* && "$out" == *"--help"* ]] || fail "help: bad-flag message wrong: $out"
	[[ -z "$(ls -A "$h")" ]] || fail "help: --help/--bogus wrote under HOME: $(ls -A "$h")"
	cover_collect "$hc"
	echo "PASS: --help prints usage and exits 0, --bogus exits 2, neither writes anything"
fi

if want fullcleanup-gate-declined; then
	run_tape fullcleanup-gate-declined
	need "$TXT" "Proceed with full cleanup" "gate: the gate was never shown"
	[[ "$(awk '/Proceed with full cleanup/{a=NR} /Full Cleanup/{m=NR} END{print (m>a)}' "$TXT")" == 1 ]] ||
		fail "gate: the menu did not reappear after declining"
	# Only the audit prefetch (pacman -Qqm, read-only) starts at the gate.
	if grep -qvE "^pacman -Qqm --color never$" "$SHIM_LOG"; then cat "$SHIM_LOG"; fail "gate: a declined gate ran commands"; fi
	refuse "$TXT" "Summary|DRYRUN" "gate: a declined gate produced a summary"
	# A declined gate is a run in which nothing ran (logstore.OutcomeCancelled):
	# since #276 it leaves no last-run record in either slot, so the previous
	# real run stays the Overview's and the widget's Last run.
	[[ ! -e "$STATE_DIR/dryrun/last-run.json" ]] || fail "gate: a declined gate wrote a dry-run last-run record"
	[[ ! -e "$STATE_DIR/last-run.json" ]] || fail "gate: a dry run wrote the real last-run slot"
	refuse "$CLEANUP_LOG" "." "gate: a declined gate wrote to the cleanup log"
	echo "PASS: declined gate returned to the menu; nothing ran and no last-run record was written"
fi

if want fullcleanup-flag-declined; then
	# --dryrun --full-cleanup: the tape sends no key before the gate shows, so
	# the gate was opened by the flag alone. Declined, as the menu's pick is.
	run_tape fullcleanup-flag-declined
	need "$TXT" "Proceed with full cleanup\? \[y/N\]" "flag: --full-cleanup did not ask the gate as a line"
	need "$TXT" "Nothing was run" "flag: a declined gate did not say nothing was run"
	refuse "$TXT" "Full Cleanup \(Recommended\)" "flag: --full-cleanup opened the TUI menu"
	if grep -qvE "^pacman -Qqm --color never$" "$SHIM_LOG"; then cat "$SHIM_LOG"; fail "flag: a declined gate ran commands"; fi
	refuse "$TXT" "Summary|DRYRUN" "flag: a declined gate produced a summary"
	[[ ! -e "$STATE_DIR/dryrun/last-run.json" ]] || fail "flag: a declined gate wrote a dry-run last-run record"
	[[ ! -e "$STATE_DIR/last-run.json" ]] || fail "flag: a dry run wrote the real last-run slot"
	refuse "$CLEANUP_LOG" "." "flag: a declined gate wrote to the cleanup log"
	echo "PASS: --full-cleanup (CLI, no TUI) asked the gate; declined: nothing ran, no last-run record"
fi

if want health-report; then
	# archmaid --health-report (#296): no TUI, no tty (stdin is /dev/null), under
	# a scratch HOME. It runs the read-only health checks, which ask systemctl,
	# timedatectl, coredumpctl, busctl and pacman-conf: all in SHIMMED (the
	# shims print nothing), the network checks go to a dead proxy, pacman.log
	# and the modules dir to files that don't exist. It must write health.json
	# in the state dir (0600) and nothing else, and run no mutating command.
	hdir="$SCRATCH_ROOT/health-report"
	hshims="$hdir/shims"; HOME_DIR="$hdir/home"; SHIM_LOG="$hdir/shim.log"
	mkdir -p "$HOME_DIR" "$hshims"; : >"$SHIM_LOG"
	for c in "${SHIMMED[@]}"; do
		ln -s "$E2E/shim.sh" "$hshims/$c"
		[[ "$(PATH="$hshims:$PATH" command -v "$c")" == "$hshims/$c" ]] ||
			fail "health-report: shim for $c does not shadow the real binary"
	done
	hrc=0
	env HOME="$HOME_DIR" XDG_STATE_HOME="$HOME_DIR/.local/state" XDG_CONFIG_HOME="$HOME_DIR/.config" \
		XDG_CACHE_HOME="$HOME_DIR/.cache" PATH="$hshims:$PATH" SHIM_LOG="$SHIM_LOG" \
		ARCHMAID_PACMAN_LOG="$hdir/no-pacman.log" ARCHMAID_MODULES_DIR="$hdir/no-modules" \
		HTTPS_PROXY=http://127.0.0.1:9 https_proxy=http://127.0.0.1:9 ALL_PROXY=http://127.0.0.1:9 \
		$(cover_env "$hdir/cover") ./archmaid --health-report </dev/null >"$hdir/out" 2>&1 || hrc=$?
	cover_collect "$hdir/cover"
	[[ $hrc -eq 0 ]] || { cat "$hdir/out"; fail "health-report: exit $hrc, want 0"; }
	[[ ! -s "$hdir/out" ]] || { cat "$hdir/out"; fail "health-report: printed something, want silence"; }
	HSTATE="$HOME_DIR/.local/state/archmaid"
	[[ -f "$HSTATE/health.json" ]] || fail "health-report: no health.json in the state dir"
	[[ "$(stat -c %a "$HSTATE/health.json")" == 600 ]] || fail "health-report: health.json is not 0600"
	[[ "$(find "$HOME_DIR" -mindepth 1 -type f | wc -l)" -eq 1 ]] ||
		{ find "$HOME_DIR"; fail "health-report: wrote more than health.json under HOME"; }
	need "$HSTATE/health.json" '^\{"v":1,"at":"[0-9TZ:-]+","attention":[0-9]+,"checks":\[\{"id":"failed-units"' "health-report: unexpected health.json"
	[[ "$(grep -o '"state":' "$HSTATE/health.json" | wc -l)" -eq 11 ]] || fail "health-report: want 11 checks"
	for c in "${MUTATING[@]}"; do
		refuse "$SHIM_LOG" "^$c " "health-report: mutating command $c was invoked"
	done
	if grep -qvE '^(systemctl|timedatectl|coredumpctl|busctl|pacman-conf) ' "$SHIM_LOG"; then
		cat "$SHIM_LOG"; fail "health-report: a command other than the read-only queries ran"
	fi
	echo "PASS: --health-report wrote health.json (0600) and nothing else, no TUI, no mutating command"
fi
