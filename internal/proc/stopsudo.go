package proc

// A stop reaches pacman through sudo, never through the AUR helper (#352).
//
// The update's child is yay (or paru), which runs `sudo pacman …`. yay 13
// builds that sudo with exec.CommandContext on a context that SIGINT
// cancels (signal.NotifyContext in its main), and a cancelled
// CommandContext SIGKILLs its command. So a SIGINT to yay SIGKILLs sudo at
// once, and sudo never gets to relay anything to pacman:
//
//   - With a terminal (the TUI and the line CLI) sudo runs pacman on a pty
//     of its own (use_pty, sudo's default) under a root monitor process.
//     The monitor sees its parent die and runs terminate_command:
//     SIGHUP and SIGTERM to pacman's process group at once, SIGKILL 2 s
//     later. pacman unlocks only in its SIGINT/SIGHUP handler; SIGTERM
//     has none, so it nearly always dies before the handler has run, and
//     /var/lib/pacman/db.lck stays behind (live test r351: 4 stops of 5).
//     In a transaction it is killed between two files of a package.
//   - Without one (the GUI's detached children) there is no monitor:
//     pacman is orphaned, gets no signal at all and runs on to its end.
//
// sudo relays a SIGINT that another process sends it (one not in the
// command's or sudo's own process group, which archmaid never is) to
// pacman, whose handler then unlocks and exits during the download, or
// finishes the package it is on and ends the transaction cleanly during
// the commit. So Stop first sends SIGINT to every sudo in the child's tree
// and leaves the child alone until those sudos are gone (or SudoGrace has
// passed): yay then sees its sudo fail and ends by itself, and its own
// SIGINT, sent after, has no sudo left to kill. In the GUI, where sudo
// relays to pacman's pid alone and pacman ignores SIGINT during its
// download, the sudo also gets SIGHUP a second later (awaitSudos, #358).

import (
	"errors"
	"os"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// sudoProc is one sudo sudosIn found: its pid and start time.
type sudoProc struct {
	pid   int
	start uint64
}

// sudosIn returns the topmost sudo processes of the process tree rooted at
// root, root included: every sudo or sudo-rs (by Comm) found by walking
// down from root that has no sudo above it below root. A sudo's own
// descendants (its pty monitor, the command) are not returned: they are
// root's, and sudo relays to them.
//
// rootStart is root's start time as its Child read it at Start: a root
// with another start time (or none known, 0) is not the child but a
// process that got its pid after the child was reaped, and its tree (a
// sudo the user runs in another terminal) is never searched.
func sudosIn(root int, rootStart uint64) []sudoProc {
	if rootStart == 0 {
		return nil
	}
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	infos := make(map[int]Info, len(ents))
	kids := make(map[int][]int, len(ents))
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		in, err := readStat("/proc/"+e.Name(), pid)
		if err != nil {
			continue // gone meanwhile
		}
		infos[pid] = in
		kids[in.PPid] = append(kids[in.PPid], pid)
	}
	if in, ok := infos[root]; !ok || in.Start != rootStart {
		return nil // root has been reaped (and its pid perhaps reused): nothing below it is ours to find
	}
	var found []sudoProc
	// Parent links form a tree, but a pid reused while /proc was read
	// could close a loop: the walk visits at most every process once.
	queue := []int{root}
	for n := 0; len(queue) > 0 && n < len(infos); n++ {
		pid := queue[0]
		queue = queue[1:]
		if in := infos[pid]; isSudo(in.Comm) {
			found = append(found, sudoProc{pid: pid, start: in.Start})
			continue
		}
		queue = append(queue, kids[pid]...)
	}
	return found
}

// interruptSudos sends SIGINT to the topmost sudos in root's tree (root
// started at rootStart, see sudosIn) and returns a pidfd for each one it
// reached, to wait on (awaitSudos closes them). It signals through a pidfd
// that it checked still names the process the scan saw (same start time),
// so a pid reused in between is never signalled. A sudo it may not signal
// (EPERM) is left out.
func interruptSudos(root int, rootStart uint64) []int {
	var fds []int
	for _, s := range sudosIn(root, rootStart) {
		pid := s.pid
		fd, err := unix.PidfdOpen(pid, 0)
		if err != nil {
			continue // gone, or no pidfds: no wait for it
		}
		now, err := readStat("/proc/"+strconv.Itoa(pid), pid)
		if err != nil || now.Start != s.start || !isSudo(now.Comm) {
			unix.Close(fd)
			continue
		}
		if err := unix.PidfdSendSignal(fd, unix.SIGINT, nil, 0); err != nil {
			unix.Close(fd)
			continue
		}
		fds = append(fds, fd)
	}
	return fds
}

// ErrNotThatProcess: the pid no longer names the process KillStarted was
// asked to kill (it has exited and its pid may be another process's).
var ErrNotThatProcess = errors.New("proc: the pid names another process now")

// KillStarted SIGKILLs pid through a pidfd, but only while pid is still
// the process that started at start (Info.Start): a pid reused since is
// never signalled. A zombie of that process takes the signal harmlessly.
// The kernel queues the SIGKILL before this returns, so from then on the
// process runs none of its own code again: whatever it was blocked in
// (sudo reading its askpass helper inside pam_authenticate) never
// returns to it. The askpass Request's StopSudo uses it (#355).
func KillStarted(pid int, start uint64) error {
	if pid <= 0 || start == 0 {
		return ErrNotThatProcess
	}
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		if errors.Is(err, unix.ESRCH) {
			return ErrNotThatProcess
		}
		return err
	}
	defer unix.Close(fd)
	now, err := readStat("/proc/"+strconv.Itoa(pid), pid)
	if err != nil || now.Start != start {
		return ErrNotThatProcess // the pidfd names whatever has the pid now
	}
	return unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0)
}

// awaitExit waits until every process behind fds (pidfds) has exited, at
// most grace, or until cut is closed (nil never is), and reports whether
// they all have. The caller closes the fds (closeFds).
func awaitExit(fds []int, grace time.Duration, cut <-chan struct{}) bool {
	t := time.NewTimer(grace)
	defer t.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if allExited(fds) {
			return true
		}
		select {
		case <-t.C:
			return false
		case <-cut:
			return false
		case <-tick.C:
		}
	}
}

// closeFds closes the pidfds interruptSudos returned.
func closeFds(fds []int) {
	for _, fd := range fds {
		unix.Close(fd)
	}
}

// hangUpSudos sends SIGHUP to the sudos behind fds that have not exited
// yet (a pidfd never names another process; one that has exited just
// returns ESRCH). See awaitSudos for why.
func hangUpSudos(fds []int) {
	for _, fd := range fds {
		_ = unix.PidfdSendSignal(fd, unix.SIGHUP, nil, 0)
	}
}

// awaitSudos waits for the sudos interruptSudos reached (fds) to end, at
// most grace, or until cut is closed, and closes the fds.
//
// A detached child's sudo (the GUI's; detached = true) also gets SIGHUP
// if it is still there hangUp after its SIGINT (#358). Without a terminal
// sudo runs its command without a pty and relays a signal with
// kill(cmnd_pid) to pacman's pid alone (sudo 1.9.17p2 exec_nopty.c
// signal_cb_nopty); with one, its monitor relays it with killpg to
// pacman's whole process group (exec_monitor.c deliver_signal). pacman
// 7.1 ignores SIGINT and SIGQUIT in its own process while its sandboxed
// download child runs (libalpm dload.c curl_download_internal_sandboxed),
// and relies on the child dying of the terminal's SIGINT and re-raises
// that signal to itself afterwards. So in the GUI the SIGINT never reached
// anything that acts on it during the download (VM r356: 2 stops of 2
// left the lock). pacman's SIGHUP handler is the SIGINT one
// (soft_interrupt_handler; sighandler.c installs it for both): outside a
// commit it unlocks and exits, in the commit it only marks the
// transaction interrupted, again on a second signal
// (alpm_trans_interrupt accepts STATE_INTERRUPTED), and pacman finishes
// the package it is on. sudo relays SIGHUP like SIGINT. The TUI's and
// CLI's sudos (on a pty) get SIGINT alone, as before.
func awaitSudos(fds []int, grace time.Duration, cut <-chan struct{}, detached bool) {
	defer closeFds(fds)
	if detached {
		first := min(hangUpAfter, grace/4)
		if awaitExit(fds, first, cut) {
			return
		}
		select {
		case <-cut:
			return
		default:
		}
		hangUpSudos(fds)
		grace -= first
	}
	awaitExit(fds, grace, cut)
}

// hangUpAfter is how long a detached child's sudos get to end on their
// SIGINT before they get SIGHUP (awaitSudos); at most a quarter of the
// SudoGrace. A pacman that exits on SIGINT does so in well under a second
// (VM r356: about 0.6 s on a pty).
const hangUpAfter = time.Second

// allExited reports whether every pidfd in fds is readable: its process
// has exited (a zombie counts).
func allExited(fds []int) bool {
	pfds := make([]unix.PollFd, len(fds))
	for i, fd := range fds {
		pfds[i] = unix.PollFd{Fd: int32(fd), Events: unix.POLLIN}
	}
	if _, err := unix.Poll(pfds, 0); err != nil {
		return false // EINTR and the like: ask again on the next tick
	}
	for _, p := range pfds {
		if p.Revents == 0 {
			return false
		}
	}
	return true
}
