package termhost

import (
	"context"
	"fmt"
	"io"
	"syscall"
	"time"

	"github.com/Enzord758/archmaid/internal/privilege"
)

// DropSudoTicket runs `sudo -k` once the front end is done, however it ended
// (q, a signal, an error), so the ticket it primed and kept alive doesn't
// outlive it: the next sudo in that terminal asks again (the owner's decision
// M1). It never prompts and never holds the exit up (see privilege.DropTicket);
// a failure is only reported on w. A dry run primed no ticket and runs no
// sudo, so it leaves the ticket alone.
func (h *Host) DropSudoTicket(w io.Writer) {
	if h.DryRun() {
		return
	}
	if err := privilege.DropTicket(context.Background()); err != nil {
		fmt.Fprintln(w, "archmaid: couldn't drop the sudo ticket (sudo -k):", err)
	}
}

// DisableCoreDumps marks the process non-dumpable (PR_SET_DUMPABLE 0): the
// password typed into the front end lives in Go strings until the GC reuses
// their memory (docs/HANDOVER.md), and a crash would otherwise write it to a
// core file the user can read back (systemd-coredump, coredumpctl). Being
// non-dumpable also makes the process's /proc entries root's, so other
// processes of the user can't ptrace it or read its memory.
//
// main calls it once it knows it runs the front end, never in the --askpass
// relay: the askpass Server reads its client's /proc/<pid>/exe to verify it,
// which only works while the client stays dumpable. Nothing reads the front
// end's own /proc from another unprivileged process (the Server reads its
// clients', sudo's and the step's; children are dumpable again after exec),
// and the process can still read its own /proc/self.
func DisableCoreDumps() error {
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); errno != 0 {
		return errno
	}
	return nil
}

// Finish runs once the front end has ended and the Driver is closed: it
// writes what the Driver reported to w (a full-screen front end owned the
// terminal until now), then waits for an aborted downloads deletion to finish
// its current entry and log what it deleted.
func (h *Host) Finish(w io.Writer) {
	h.reports.Flush(w)
	h.WaitDownloads(w)
}

// WaitDownloads blocks until no deletion is in flight, saying why on w if
// that takes a moment. After an abort a run stops at the end of the entry it
// is deleting, so this is short.
func (h *Host) WaitDownloads(w io.Writer) {
	done := make(chan struct{})
	go func() { h.dels.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		fmt.Fprintln(w, "archmaid: waiting for the downloads deletion to stop…")
		<-done
	}
}
