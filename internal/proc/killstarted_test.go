package proc

import (
	"errors"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// KillStarted SIGKILLs only the process that started at the given time:
// a wrong start time (a pid reused since) is refused and the process left
// alone, the right one dies of SIGKILL, and once it is reaped its pid
// names nothing KillStarted will signal (#355).
func TestKillStarted(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill() // a no-op once reaped
	})
	info, err := Read(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	for _, start := range []uint64{0, info.Start + 1} {
		if err := KillStarted(pid, start); !errors.Is(err, ErrNotThatProcess) {
			t.Fatalf("KillStarted(%d, %d) = %v, want ErrNotThatProcess", pid, start, err)
		}
	}
	select {
	case err := <-waited:
		t.Fatalf("the process died of a refused kill: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := KillStarted(pid, info.Start); err != nil {
		t.Fatalf("KillStarted with the right start time: %v", err)
	}
	var err2 error
	select {
	case err2 = <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("the process outlived its SIGKILL")
	}
	var exit *exec.ExitError
	if !errors.As(err2, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("Wait = %v, want death by SIGKILL", err2)
	}
	if err := KillStarted(pid, info.Start); !errors.Is(err, ErrNotThatProcess) {
		t.Fatalf("KillStarted after the reap = %v, want ErrNotThatProcess", err)
	}
	if err := KillStarted(-1, 1); !errors.Is(err, ErrNotThatProcess) {
		t.Fatalf("KillStarted(-1) = %v", err)
	}
}
