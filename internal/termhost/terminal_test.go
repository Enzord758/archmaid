package termhost

import (
	"fmt"
	"os"
	"syscall"
	"testing"
	"unsafe"

	"github.com/Enzord758/archmaid/internal/ttyguard"
)

// testPTY opens a pty and returns its follower (closed with t).
func testPTY(t *testing.T) *os.File {
	t.Helper()
	leader, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	t.Cleanup(func() { leader.Close() })
	ioc := func(req uintptr, arg unsafe.Pointer) {
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, leader.Fd(), req, uintptr(arg)); e != 0 {
			t.Fatal(e)
		}
	}
	var unlock int32
	ioc(syscall.TIOCSPTLCK, unsafe.Pointer(&unlock))
	var n uint32
	ioc(syscall.TIOCGPTN, unsafe.Pointer(&n))
	f, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

// TestTerminalHeldIsAboutTheControllingTerminal: the gate flatpak-system
// stands behind is whether a child can open the controlling terminal, the one
// flatpak's text agent prompts on. stdin held and the controlling terminal
// another one (`archmaid < /dev/pts/5`) is NOT held.
func TestTerminalHeldIsAboutTheControllingTerminal(t *testing.T) {
	stdinTTY, controlling := testPTY(t), testPTY(t)
	h := New(Options{ControllingTTY: controlling.Name()})
	if h.TerminalHeld() {
		t.Error("held before anything was held")
	}
	release := h.HoldTerminal(stdinTTY)
	defer release()
	if h.TerminalHeld() {
		t.Error("held: stdin's terminal is held, but the controlling terminal is open to every child")
	}
	cg, err := ttyguard.Hold(controlling)
	if err != nil {
		t.Fatal(err)
	}
	defer cg.Release()
	if !h.TerminalHeld() {
		t.Error("not held, but the controlling terminal is exclusive")
	}
	release()
	if h.TerminalHeld() {
		t.Error("held after the release")
	}
	if got := h.Reports().Summary(); got != "no error was reported" {
		t.Errorf("hold and release reported %q", got)
	}
}

// TestEnvTerminalHeldReachesTheUpdaters: the answer is wired into the
// actions.Env: its UpdaterSource.TTYHeld is the Host's TerminalHeld, with no
// Bubble Tea in this package.
func TestEnvTerminalHeldReachesTheUpdaters(t *testing.T) {
	stdinTTY, controlling := testPTY(t), testPTY(t)
	h := New(Options{ControllingTTY: controlling.Name()})
	src := h.Env().Updaters
	if src.TTYHeld == nil || src.TTYHeld() {
		t.Fatal("TTYHeld must be wired and false before a hold")
	}
	defer h.HoldTerminal(stdinTTY)()
	cg, err := ttyguard.Hold(controlling)
	if err != nil {
		t.Fatal(err)
	}
	defer cg.Release()
	if !src.TTYHeld() {
		t.Error("TTYHeld is false with the controlling terminal held")
	}
	if src.UserEnv == nil {
		t.Error("UserEnv is not wired")
	}
}
