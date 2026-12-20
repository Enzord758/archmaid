package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/engine"
	"golang.org/x/sys/unix"
)

// openPty opens a pseudo-terminal pair (no privilege needed).
func openPty(t *testing.T) (master, slave *os.File) {
	t.Helper()
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no /dev/ptmx: %v", err)
	}
	// Non-blocking, so the File is pollable and Close ends a pending Read.
	if err := unix.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	m := os.NewFile(uintptr(fd), "ptmx")
	t.Cleanup(func() { m.Close() })
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Skipf("unlockpt: %v", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Skipf("ptsname: %v", err)
	}
	s, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("open slave: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return m, s
}

func TestRealTerminalEchoOffAndBack(t *testing.T) {
	_, slave := openPty(t)
	if !IsTerminal(slave) {
		t.Fatal("a pty slave is not a terminal")
	}
	tty := FileTTY(slave)
	if tty == nil {
		t.Fatal("no TTY for a pty")
	}
	before, err := tty.Get()
	if err != nil || before.Lflag&unix.ECHO == 0 {
		t.Fatalf("termios %+v, %v", before, err)
	}
	e := echo{tty: tty}
	if err := e.off(); err != nil {
		t.Fatal(err)
	}
	if cur, _ := tty.Get(); cur.Lflag&unix.ECHO != 0 || cur.Lflag&unix.ECHONL == 0 {
		t.Errorf("Lflag %#x after off", cur.Lflag)
	}
	e.restore()
	if cur, _ := tty.Get(); cur.Lflag != before.Lflag {
		t.Errorf("Lflag %#x after restore, was %#x", cur.Lflag, before.Lflag)
	}
	e.restore() // idempotent
}

func TestNotATerminal(t *testing.T) {
	if FileTTY(nil) != nil || IsTerminal(&buf{}) {
		t.Error("nil and a buffer are not terminals")
	}
	r, w, _ := os.Pipe()
	defer r.Close()
	defer w.Close()
	if FileTTY(r) != nil || IsTerminal(w) {
		t.Error("a pipe is not a terminal")
	}
	e := echo{} // no TTY: nothing to do
	if e.off() != nil {
		t.Error("off without a TTY")
	}
	e.restore()
}

type brokenTTY struct{ getErr, setErr error }

func (b brokenTTY) Get() (unix.Termios, error) { return unix.Termios{Lflag: unix.ECHO}, b.getErr }
func (b brokenTTY) Set(unix.Termios) error     { return b.setErr }
func (b brokenTTY) Flush() error               { return b.setErr }

func TestEchoErrorsAreReported(t *testing.T) {
	for _, b := range []brokenTTY{{getErr: errors.New("no get")}, {setErr: errors.New("no set")}} {
		e := echo{tty: b}
		if err := e.off(); err == nil {
			t.Errorf("%+v: no error", b)
		}
		e.restore()
	}
	f := newFake(func(c engine.Command) []engine.Event {
		if _, ok := c.(engine.Start); ok {
			return []engine.Event{engine.NeedsPassword{ID: 1, AttemptsLeft: 3}}
		}
		return []engine.Event{finished(engine.OutcomeCompleted, 0)}
	})
	s := start(t, f, "x", func(o *Options) { o.TTY = brokenTTY{setErr: errors.New("no set")} })
	s.waitFor("can't turn the echo off: no set")
	s.send("pw")
	s.wait()
}

// TestRunDefaults: the zero Options (real signals, the real colour and
// terminal checks, the input's own terminal) work on a pipe.
func TestRunDefaults(t *testing.T) {
	r, w, _ := os.Pipe()
	defer r.Close()
	defer w.Close()
	f := newFake(func(engine.Command) []engine.Event { return []engine.Event{finished(engine.OutcomeCompleted, 0)} })
	var out buf
	if code := Run(f, "x", r, &out, Options{StateDir: t.TempDir()}); code != ExitOK {
		t.Errorf("exit %d\n%s", code, out.String())
	}
	if strings.Contains(out.String(), "\x1b[") {
		t.Errorf("colour on a non-terminal:\n%q", out.String())
	}
}

func TestLastLine(t *testing.T) {
	if got := lastLine("one\ntwo \n"); got != "two" {
		t.Errorf("got %q", got)
	}
	if got := readCappedErr(t); got == nil {
		t.Error("a directory read")
	}
}

func readCappedErr(t *testing.T) error {
	_, err := readCapped(t.TempDir())
	return err
}

// TestRealTerminalFlushDropsTypeAhead: Flush (TCIFLUSH) on a real terminal
// discards lines typed and not read yet; what is typed after it is read.
func TestRealTerminalFlushDropsTypeAhead(t *testing.T) {
	master, slave := openPty(t)
	if _, err := master.Write([]byte("typed ahead\npartial")); err != nil {
		t.Fatal(err)
	}
	// The line discipline takes the bytes asynchronously.
	time.Sleep(100 * time.Millisecond)
	if err := FileTTY(slave).Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := master.Write([]byte("answer\n")); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 64)
	n, err := slave.Read(b)
	if err != nil || string(b[:n]) != "answer\n" {
		t.Errorf("read %q, %v; want only the line typed after the flush", b[:n], err)
	}
}
