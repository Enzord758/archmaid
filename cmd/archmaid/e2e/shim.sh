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

case "$name" in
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
sudo)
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
topgrade)
	# Behaves as the topgrade version in SHIM_TOPGRADE_VERSION (default 18.0.0,
	# what the owner has) and, like its clap parser, refuses a flag that version
	# lacks: --no-retry from 18 on, --no-ask-retry before 17. archmaid asks
	# `--version` once when it builds a queue; run.sh allows that and nothing else.
	v="${SHIM_TOPGRADE_VERSION:-18.0.0}"
	major="${v%%.*}"
	# SHIM_TOPGRADE_NOTICE=1: the first run after a major upgrade (#317). Like
	# topgrade 17.1+, it shows its breaking changes and asks on the terminal,
	# which a run without one answers with os error 6, unless
	# TOPGRADE_SKIP_BRKC_NOTIFY=true. (--version never gets that far.)
	if [[ -n "${SHIM_TOPGRADE_NOTICE:-}" && "${TOPGRADE_SKIP_BRKC_NOTIFY:-}" != true && " $* " != *" --version "* ]]; then
		echo "Topgrade v$major Breaking Changes"
		echo "Continue? (Y)es/(N)oError:"
		echo "   0: No such device or address (os error 6)"
		exit 1
	fi
	for a in "$@"; do
		case "$a" in
		--version) echo "topgrade $v"; exit 0 ;;
		--no-retry)
			if ((major >= 18)); then echo "error: unexpected argument '--no-retry' found" >&2; exit 2; fi ;;
		--no-ask-retry)
			if ((major < 17)); then echo "error: unexpected argument '--no-ask-retry' found" >&2; exit 2; fi ;;
		esac
	done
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
