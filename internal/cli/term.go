package cli

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// TTY is the terminal's attributes, the seam the password prompt turns echo
// off through. Get returns a copy; Set applies one. Flush discards what was
// typed and not read yet (TCIFLUSH), so nothing typed before a question is
// shown can answer it.
type TTY interface {
	Get() (unix.Termios, error)
	Set(unix.Termios) error
	Flush() error
}

// fdTTY is a real terminal, by file descriptor.
type fdTTY struct{ fd int }

func (t fdTTY) Get() (unix.Termios, error) {
	tio, err := unix.IoctlGetTermios(t.fd, unix.TCGETS)
	if err != nil {
		return unix.Termios{}, err
	}
	return *tio, nil
}

func (t fdTTY) Set(tio unix.Termios) error {
	return unix.IoctlSetTermios(t.fd, unix.TCSETS, &tio)
}

func (t fdTTY) Flush() error {
	return unix.IoctlSetInt(t.fd, unix.TCFLSH, unix.TCIFLUSH)
}

// FileTTY is f's terminal, or nil when f is not a terminal.
func FileTTY(f *os.File) TTY {
	if f == nil {
		return nil
	}
	t := fdTTY{int(f.Fd())}
	if _, err := t.Get(); err != nil {
		return nil
	}
	return t
}

// IsTerminal reports whether w is a terminal (an *os.File that has termios).
func IsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && FileTTY(f) != nil
}

// echo is the terminal's state during a run: begin takes Ctrl+C away from
// the kernel's job control, off turns echo off for a password and restore
// turns it back on, end puts back the terminal as begin found it. The newline
// the user types stays echoed, so the next line starts clean. Every method
// is idempotent and does nothing without a TTY.
type echo struct {
	tty   TTY
	saved *unix.Termios // while echo is off: what restore puts back
	orig  *unix.Termios // after begin: what end puts back
}

// begin turns ISIG off for the run, so the terminal's interrupt character
// (Ctrl+C) is no longer a SIGINT the kernel sends to the whole foreground
// process group: archmaid's step children are in that group (they share its
// session and group, TestNoSetsid), so pacman, yay and sudo were interrupted
// at once, before "Stop the run?" was answered. The TUI has no such problem:
// its raw mode turns ISIG off too. VEOL is set to the interrupt character, so
// the canonical line discipline hands it to the reader at once, as a line
// end, without Enter (the quit and suspend characters are plain input while
// ISIG is off, as in the TUI). It returns the interrupt character, 0 when
// there is none (no TTY, or VINTR disabled: the terminal is left alone).
func (e *echo) begin() (intr byte, err error) {
	if e.tty == nil || e.orig != nil {
		return 0, nil
	}
	cur, err := e.tty.Get()
	if err != nil {
		return 0, err
	}
	intr = cur.Cc[unix.VINTR]
	if intr == 0 { // _POSIX_VDISABLE
		return 0, nil
	}
	orig := cur
	cur.Lflag &^= unix.ISIG
	cur.Cc[unix.VEOL] = intr
	if err := e.tty.Set(cur); err != nil {
		return 0, err
	}
	e.orig = &orig
	return intr, nil
}

// end turns echo back on and undoes begin.
func (e *echo) end() {
	e.restore()
	if e.tty == nil || e.orig == nil {
		return
	}
	orig := *e.orig
	e.orig = nil
	e.tty.Set(orig)
}

// off clears ECHO, keeping the attributes to restore. An error leaves echo
// as it was; the prompt still works (the user sees the typing), and the
// caller says so.
func (e *echo) off() error {
	if e.tty == nil || e.saved != nil {
		return nil
	}
	cur, err := e.tty.Get()
	if err != nil {
		return err
	}
	orig := cur
	cur.Lflag &^= unix.ECHO
	cur.Lflag |= unix.ECHONL
	if err := e.tty.Set(cur); err != nil {
		return err
	}
	e.saved = &orig
	return nil
}

// restore puts back what off changed.
func (e *echo) restore() {
	if e.tty == nil || e.saved == nil {
		return
	}
	saved := *e.saved
	e.saved = nil
	e.tty.Set(saved)
}
