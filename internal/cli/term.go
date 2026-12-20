package cli

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// TTY is the terminal's attributes, the seam the password prompt turns echo
// off through. Get returns a copy; Set applies one.
type TTY interface {
	Get() (unix.Termios, error)
	Set(unix.Termios) error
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

// echo turns the terminal's echo off (noEcho) or restores the attributes it
// had before the first noEcho. The newline the user types stays echoed, so
// the next line starts clean. It is idempotent and does nothing without a
// TTY.
type echo struct {
	tty   TTY
	saved *unix.Termios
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
