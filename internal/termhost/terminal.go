package termhost

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/Enzord758/archmaid/internal/ttyguard"
)

// HoldTerminal holds f (the terminal the front end reads keys from, normally
// os.Stdin) exclusive (internal/ttyguard) until the returned release is
// called: a step's child that opens /dev/tty (git or ssh asking for
// credentials) is refused instead of reading the same keys as the front end.
// With an f that isn't a terminal nothing is held. While held,
// TerminalHeld says so (once the controlling terminal is checked as well).
//
// A failure to hold or to release is added to the Host's Reports, never
// returned: the run goes on without the guard. release is safe to call once,
// and always safe to defer.
func (h *Host) HoldTerminal(f *os.File) (release func()) {
	g, err := ttyguard.Hold(f)
	if err != nil {
		h.reports.Add(fmt.Errorf("terminal: can't keep step commands off the terminal: %w", err))
	}
	h.hold.Store(g)
	return func() {
		h.hold.Store(nil)
		if err := g.Release(); err != nil {
			h.reports.Add(fmt.Errorf("terminal: can't release the terminal: %w", err))
		}
	}
}

// TerminalHeld reports whether the front end holds its terminal exclusive, so
// that no step child can open /dev/tty: what an updater whose tool asks polkit
// on its own (flatpak's text agent) needs before it may run
// (actions.UpdaterSource.TTYHeld; Env wires it).
//
// It asks the question flatpak's agent asks the kernel, not the one about
// stdin: the agent opens the controlling terminal (ctermid, /dev/tty) and
// that is the terminal a prompt would appear on. stdin is the held one
// whenever archmaid was started normally, but `archmaid < /dev/pts/5` holds
// pts/5 and leaves the controlling terminal, the one the user is looking at,
// open to every child. So the open is tried here, as the child would: EBUSY
// is the hold (TIOCEXCL, ttyguard), ENXIO is no controlling terminal at all
// (nothing a child could prompt on); an open that works, or fails any other
// way, is not held.
func (h *Host) TerminalHeld() bool {
	if h.hold.Load() == nil {
		return false
	}
	f, err := os.OpenFile(h.opts.ControllingTTY, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err == nil {
		f.Close()
		return false
	}
	return errors.Is(err, syscall.EBUSY) || errors.Is(err, syscall.ENXIO)
}
