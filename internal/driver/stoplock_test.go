package driver

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/steps"
)

// The update's process chain as a stop meets it (#352): yay runs sudo,
// sudo runs pacman, pacman holds the database lock. Each shim does what
// the real program does with the signals a stop sends (read from their
// sources, never run):
//
//   - yay 13 starts sudo with exec.CommandContext on a context SIGINT
//     cancels (signal.NotifyContext): a SIGINT to yay SIGKILLs sudo at
//     once. When sudo fails, yay fails.
//   - sudo relays a SIGINT or SIGHUP another process sends it to the
//     command. With a terminal (pty mode: the TUI's and the CLI's) its
//     root monitor process runs the command and relays to the command's
//     whole process group (killpg, exec_monitor.c deliver_signal); when
//     sudo itself dies, the monitor sends the command SIGHUP and SIGTERM
//     at once and SIGKILL 2 s later (terminate_command). Without one
//     (nopty: the GUI's detached children) sudo relays to the command's
//     pid alone (kill, exec_nopty.c), and when sudo dies the command is
//     just orphaned. The command runs as root,
//     out of reach of a signal to archmaid's or the step's process group:
//     the shim's pacman is in a session of its own (setsid) for that.
//   - pacman 7 traps SIGINT and SIGHUP (one handler): during a download
//     it unlocks the database and exits. SIGTERM it does not trap: it
//     dies with the lock left behind, as it does with SIGKILL. With
//     PACMAN_SANDBOX=1 it downloads as pacman 7.1 does with a DownloadUser
//     (libalpm dload.c): in a forked child, while pacman itself ignores
//     SIGINT and SIGQUIT (VM r356: SigIgn ...1006); a child killed by a
//     signal has pacman re-raise it to itself. The shim's child ends when
//     pacman is gone (the real one only once the file it is on is done:
//     its next callback write gets SIGPIPE).
//
// RELAY_DELAY makes the shim's sudo slow to relay, so yay's SIGKILL wins
// the race when both get the SIGINT at once (the GUI's group SIGINT
// before the fix), which the real pair may or may not do.
const stopChainYay = `#!/bin/bash
dir=$(dirname "$0")
echo $$ >>"$dir/pids"
# A background job ignores SIGINT unless its default is restored; the
# real yay's sudo doesn't ignore it.
env --default-signal=INT "$dir/sudo" "$dir/pacman" &
s=$!
trap 'kill -KILL $s 2>/dev/null' INT
while :; do
	wait $s
	rc=$?
	kill -0 $s 2>/dev/null || break
done
if [ $rc -ne 0 ]; then
	echo "error: sudo pacman exited $rc"
	exit 1
fi
`

const stopChainSudo = `#!/bin/bash
dir=$(dirname "$0")
echo $$ >>"$dir/pids"
env --default-signal=INT setsid "$@" &
cmd=$!
relay() {
	sleep ${RELAY_DELAY:-0}
	if [ "$SUDO_MODE" = pty ]; then
		kill -$1 -- -$cmd 2>/dev/null # the monitor's killpg
	else
		kill -$1 $cmd 2>/dev/null
	fi
}
trap 'relay INT' INT
trap 'relay HUP' HUP
if [ "$SUDO_MODE" = pty ]; then
	sudo=$$
	(
		echo $BASHPID >>"$dir/pids"
		while kill -0 $sudo 2>/dev/null && kill -0 $cmd 2>/dev/null; do sleep 0.02; done
		kill -0 $cmd 2>/dev/null || exit 0
		kill -HUP $cmd 2>/dev/null
		kill -TERM $cmd 2>/dev/null
		sleep 2
		kill -KILL $cmd 2>/dev/null
	) &
fi
while :; do
	wait $cmd
	rc=$?
	kill -0 $cmd 2>/dev/null || break
done
wait # the monitor, as sudo waits for it
exit $rc
`

const stopChainPacman = `#!/bin/bash
dir=$(dirname "$0")
echo $$ >>"$dir/pids"
set -o noclobber
if ! : >"$dir/db.lck"; then
	echo "error: unable to lock database"
	exit 1
fi
trap 'echo "Interrupt signal received"; rm -f "$dir/db.lck"; exit 130' INT
trap 'echo "Hangup signal received"; rm -f "$dir/db.lck"; exit 129' HUP
echo "pacman locked"
if [ "$PACMAN_SANDBOX" = 1 ]; then
	trap '' INT QUIT
	env --default-signal=INT bash -c 'echo $$ >>"$1/pids"; while kill -0 $PPID 2>/dev/null; do sleep 0.02; done' _ "$dir" &
	dl=$!
	wait $dl
	rc=$?
	trap 'echo "Interrupt signal received"; rm -f "$dir/db.lck"; exit 130' INT
	if [ $rc -gt 128 ]; then
		kill -$((rc - 128)) $$
	fi
fi
while :; do sleep 0.02; done
`

// stopChain writes the three shims into a fresh dir and returns it.
func stopChain(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{"yay": stopChainYay, "sudo": stopChainSudo, "pacman": stopChainPacman} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Whatever happens, nothing of the chain outlives the test: what is
	// still there a while after it is SIGKILLed, and the test fails.
	t.Cleanup(func() {
		b, _ := os.ReadFile(filepath.Join(dir, "pids"))
		for _, f := range strings.Fields(string(b)) {
			pid, err := strconv.Atoi(f)
			if err != nil {
				continue
			}
			if !gone(pid, 3*time.Second) && !zombie(pid) {
				t.Errorf("pid %d of the shim chain outlived the stop; killing it", pid)
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return dir
}

// TestStopDuringDownloadUnlocksPacman: Abort, then Close, while the
// update's pacman holds the database lock (a download: pacman exits on
// SIGINT) leaves no lock behind, in the TUI's and CLI's mode (sudo on a
// pty of its own) and in the GUI's (Detach: sudo without one). Before
// #352 the Driver's SIGINT went to yay, whose SIGKILL to sudo had the
// monitor SIGTERM pacman (pty) or left it running unsignalled (nopty):
// the lock stayed either way. With the download in pacman 7.1's sandbox
// child (pacman ignores SIGINT meanwhile) the GUI's sudo, which relays to
// pacman's pid alone, must also get SIGHUP (#358): before that, its SIGINT
// did nothing, and SudoGrace later yay's SIGKILL orphaned pacman with the
// lock held (VM r356; the case fails on 2d33fb4).
func TestStopDuringDownloadUnlocksPacman(t *testing.T) {
	for _, tc := range []struct {
		name   string
		detach bool
		mode   string
		delay  string
		box    string
	}{
		{"tui and cli: sudo on a pty", false, "pty", "0", "0"},
		{"gui: detached, sudo without a pty", true, "nopty", "0.3", "0"},
		{"tui and cli: sandboxed download", false, "pty", "0", "1"},
		{"gui: sandboxed download, pacman ignores SIGINT", true, "nopty", "0", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SUDO_MODE", tc.mode)
			t.Setenv("RELAY_DELAY", tc.delay)
			t.Setenv("PACMAN_SANDBOX", tc.box)
			dir := stopChain(t)
			update := steps.Step{ID: "update", Title: "Updating system", LogLabel: "Update",
				Argv: []string{filepath.Join(dir, "yay")}, NeedsPriv: true, AlwaysLog: true}
			r := newRig(t, engine.Options{}, Deps{Detach: tc.detach}, action("u", update))
			r.d.Send(engine.Start{Action: "u"})
			for locked := false; !locked; {
				ev, ok := r.next()
				if !ok {
					t.Fatal("Events closed before pacman took the lock")
				}
				if c, ok := ev.(engine.OutputChunk); ok {
					for _, l := range c.Lines {
						locked = locked || l == "pacman locked"
					}
				}
				if _, ok := ev.(engine.Finished); ok {
					t.Fatal("the run finished before pacman took the lock")
				}
			}
			r.d.Send(engine.Abort{})
			for {
				ev, ok := r.next()
				if !ok {
					t.Fatal("Events closed before Finished")
				}
				if fin, ok := ev.(engine.Finished); ok {
					if fin.Outcome != engine.OutcomeAborted {
						t.Fatalf("Finished = %+v, want aborted", fin)
					}
					break
				}
			}
			r.d.Close()
			lock := filepath.Join(dir, "db.lck")
			deadline := time.Now().Add(time.Second)
			for {
				_, err := os.Stat(lock)
				if os.IsNotExist(err) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s is still there after Abort and Close: pacman never got the interrupt that unlocks it", lock)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}
