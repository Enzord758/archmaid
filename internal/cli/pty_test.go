package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/engine"
	"golang.org/x/sys/unix"
)

// The CLI in a real terminal: this test binary again, as the session leader
// of a pty (test code only; product code never sets Setsid), running Run on
// a fake Driver whose "step" is a real child process in the CLI's process
// group, as every step child is (TestNoSetsid).

const envPtyChild = "ARCHMAID_CLI_PTY_CHILD" // the folder for the probe's files

// stepProbe is the running step: it records a SIGINT it gets, and says when
// its trap is set.
const stepProbe = `trap 'echo INT >>"$1/int"' INT
: >"$1/ready"
while :; do sleep 0.05; done`

// TestCLIPtyChild is the CLI the pty tests run; on its own it does nothing.
func TestCLIPtyChild(t *testing.T) {
	dir := os.Getenv(envPtyChild)
	if dir == "" {
		t.Skip("run by the pty tests")
	}
	var step *exec.Cmd
	f := newFake(func(c engine.Command) []engine.Event {
		switch c.(type) {
		case engine.Start:
			step = exec.Command("sh", "-c", stepProbe, "sh", dir)
			if err := step.Start(); err != nil {
				t.Error(err)
				return []engine.Event{finished(engine.OutcomeCompleted, 1)}
			}
			for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
					break
				}
			}
			return []engine.Event{
				engine.QueueStarted{Action: "fullcleanup", Steps: []engine.PlanStep{rootStep, userStep}},
				engine.StepStarted{ID: rootStep.ID, Index: 0},
				engine.OutputChunk{ID: rootStep.ID, Lines: []string{"step is working"}},
			}
		case engine.Abort:
			_ = step.Process.Kill()
			_ = step.Wait()
			return []engine.Event{
				engine.Aborted{ID: rootStep.ID, Index: 0},
				engine.Finished{Action: "fullcleanup", Outcome: engine.OutcomeAborted, NotRun: 1},
			}
		}
		return nil
	})
	code := Run(f, "fullcleanup", os.Stdin, os.Stdout, Options{StateDir: t.TempDir()})
	if step != nil && step.ProcessState == nil {
		_ = step.Process.Kill()
		_ = step.Wait()
	}
	fmt.Printf("\nEXIT %d\n", code)
}

// ptyCLI is TestCLIPtyChild running as the session leader of a pty.
type ptyCLI struct {
	t                *testing.T
	master, follower *os.File
	dir              string
	scr              *buf
	exited           chan struct{}
}

func startPtyCLI(t *testing.T) *ptyCLI {
	t.Helper()
	c := &ptyCLI{t: t, dir: t.TempDir(), scr: &buf{}, exited: make(chan struct{})}
	c.master, c.follower = openPty(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestCLIPtyChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), envPtyChild+"="+c.dir, "TERM=xterm")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.follower, c.follower, c.follower
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = cmd.Wait(); close(c.exited) }()
	t.Cleanup(func() {
		// Nothing of the child's session outlives the test.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		select {
		case <-c.exited:
		case <-time.After(5 * time.Second):
		}
	})
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := c.master.Read(b)
			c.scr.Write(b[:n])
			if err != nil {
				return
			}
		}
	}()
	return c
}

func (c *ptyCLI) waitFor(sub string) {
	c.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if strings.Contains(c.scr.String(), sub) {
			return
		}
	}
	c.t.Fatalf("the terminal never showed %q:\n%q", sub, c.scr.String())
}

func (c *ptyCLI) typeIn(s string) {
	c.t.Helper()
	if _, err := c.master.Write([]byte(s)); err != nil {
		c.t.Fatal(err)
	}
}

func (c *ptyCLI) waitExit() {
	c.t.Helper()
	select {
	case <-c.exited:
	case <-time.After(20 * time.Second):
		c.t.Fatalf("the CLI never exited:\n%q", c.scr.String())
	}
}

// TestCtrlCOnTheTerminalReachesNoStep: Ctrl+C typed while a step runs asks
// "Stop the run?" and nothing else; the step's processes, which share the
// CLI's process group, get no SIGINT from the terminal. With ISIG on (the
// terminal as the shell left it) the kernel sent SIGINT to the whole
// foreground group, so pacman, yay or sudo were interrupted before the user
// had answered, whatever the answer. The terminal is as it was afterwards.
func TestCtrlCOnTheTerminalReachesNoStep(t *testing.T) {
	c := startPtyCLI(t)
	before, err := unix.IoctlGetTermios(int(c.follower.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	c.waitFor("step is working")
	c.typeIn("\x03") // Ctrl+C
	c.waitFor("Stop the run? [y/N]")
	// Give a SIGINT time to reach the probe's trap.
	time.Sleep(300 * time.Millisecond)
	if b, err := os.ReadFile(filepath.Join(c.dir, "int")); err == nil {
		t.Errorf("the running step got SIGINT from the terminal (%q) before the question was answered", b)
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	c.typeIn("y\n")
	c.waitFor("EXIT 130")
	c.waitExit()
	after, err := unix.IoctlGetTermios(int(c.follower.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	if after.Lflag != before.Lflag || after.Cc != before.Cc {
		t.Errorf("the terminal was left changed: Lflag %#x (was %#x), Cc %v (was %v)", after.Lflag, before.Lflag, after.Cc, before.Cc)
	}
}
