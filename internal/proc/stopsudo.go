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
// SIGINT, sent after, has no sudo left to kill.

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
// reached, to wait on (awaitExit closes them). It signals through a pidfd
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
// most grace, or until cut is closed (nil never is). It closes the fds.
func awaitExit(fds []int, grace time.Duration, cut <-chan struct{}) {
	defer func() {
		for _, fd := range fds {
			unix.Close(fd)
		}
	}()
	t := time.NewTimer(grace)
	defer t.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if allExited(fds) {
			return
		}
		select {
		case <-t.C:
			return
		case <-cut:
			return
		case <-tick.C:
		}
	}
}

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
