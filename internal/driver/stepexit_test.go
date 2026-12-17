package driver

import (
	"context"
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/logstore"
	"github.com/Enzord758/archmaid/internal/steps"
)

func stepDones(evs []engine.Event) map[string]engine.StepDone {
	out := map[string]engine.StepDone{}
	for _, ev := range evs {
		if d, ok := ev.(engine.StepDone); ok {
			out[d.ID] = d
		}
	}
	return out
}

// Step.OKExit: a child that exits with one of the listed codes is OK (and
// logged OK); an unlisted code, and 0 plus a signal, are not affected.
func TestOKExitCodes(t *testing.T) {
	accepted := shStep("accepted", "echo nothing to do; exit 2")
	accepted.OKExit = []int{2, 5}
	other := shStep("other", "exit 3")
	other.OKExit = []int{2, 5}
	plain := shStep("plain", "exit 2") // no OKExit: still a failure
	r := newRig(t, engine.Options{}, Deps{}, action("q", accepted, other, plain))
	evs := r.run("q", yes)
	dones := stepDones(evs)
	if got := dones["accepted"]; got.Status != steps.OK || got.Err != "" {
		t.Errorf("exit 2 with OKExit [2 5]: %+v, want OK", got)
	}
	if got := dones["other"]; got.Status != steps.Failed {
		t.Errorf("exit 3 with OKExit [2 5]: %+v, want Failed", got)
	}
	if got := dones["plain"]; got.Status != steps.Failed {
		t.Errorf("exit 2 without OKExit: %+v, want Failed", got)
	}
	fin := find[engine.Finished](t, evs)
	if fin.Errs != 2 {
		t.Errorf("Finished = %+v, want 2 errors", fin)
	}
	log, err := r.log.Read(logstore.Cleanup)
	if err != nil || !strings.Contains(log, "OK: accepted") || !strings.Contains(log, "FAIL: other") {
		t.Errorf("log = %q (%v)", log, err)
	}
}

// Step.Timeout: a hung child that ignores SIGINT is stopped the way an abort
// stops it (SIGKILL after the grace), reaped, and its step fails with a
// timeout; a step that finishes inside its Timeout is not touched, and the
// queue goes on after the timed-out one.
func TestStepTimeoutStopsAHungChild(t *testing.T) {
	hung := shStep("hung", "trap '' INT; echo $$; exec sleep 30")
	hung.Timeout = 300 * time.Millisecond
	fast := shStep("fast", "echo quick")
	fast.Timeout = 10 * time.Second
	r := newRig(t, engine.Options{}, Deps{KillGrace: 200 * time.Millisecond}, action("q", hung, fast))
	at := time.Now()
	evs := r.run("q", yes)
	took := time.Since(at)
	if took > 5*time.Second {
		t.Fatalf("the run took %v: the hung child was not stopped", took)
	}
	dones := stepDones(evs)
	got := dones["hung"]
	if got.Status != steps.Failed || !strings.Contains(got.Err, "timed out after 300ms") {
		t.Errorf("hung step: %+v, want Failed, timed out after 300ms", got)
	}
	if dones["fast"].Status != steps.OK {
		t.Errorf("the step after the timed-out one: %+v, want OK", dones["fast"])
	}
	pid := 0
	for _, ev := range evs {
		if c, ok := ev.(engine.OutputChunk); ok && c.ID == "hung" && len(c.Lines) > 0 {
			pid = pidOf(t, ev)
			break
		}
	}
	if pid == 0 || !gone(pid, 5*time.Second) {
		t.Errorf("the hung child (pid %d) is still there", pid)
	}
	log, err := r.log.Read(logstore.Cleanup)
	if err != nil || !strings.Contains(log, "FAIL: hung") {
		t.Errorf("log = %q (%v)", log, err)
	}
}

// Step.Timeout also bounds an in-process step: its ctx expires, and the
// error it fails with is reported as a timeout.
func TestStepTimeoutInProcess(t *testing.T) {
	slow := steps.Step{ID: "slow", Title: "slow…", LogLabel: "slow", Timeout: 100 * time.Millisecond,
		Run: func(ctx context.Context, _ steps.Env) steps.Result {
			<-ctx.Done()
			return steps.Result{Err: ctx.Err()}
		}}
	r := newRig(t, engine.Options{}, Deps{}, action("q", slow))
	evs := r.run("q", yes)
	got := stepDones(evs)["slow"]
	if got.Status != steps.Failed || !strings.Contains(got.Err, "timed out after 100ms") {
		t.Errorf("in-process step: %+v, want Failed, timed out", got)
	}
	var te *TimeoutError
	if !errors.As(&TimeoutError{After: time.Second}, &te) || te.Error() != "timed out after 1s" {
		t.Errorf("TimeoutError text = %q", te)
	}
}

// A run-time skip (Result.Skip) through the real Driver: Skipped with the
// reason, a SKIP entry in the log, last-run records it as skipped.
func TestRunTimeSkipThroughTheDriver(t *testing.T) {
	skip := steps.Step{ID: "upd", Title: "upd…", LogLabel: "Updated upd",
		Run: func(context.Context, steps.Env) steps.Result {
			return steps.Result{Output: "upd is not installed", Skip: "not installed"}
		}}
	r := newRig(t, engine.Options{}, Deps{}, action("q", skip, shStep("after", "echo hi")))
	evs := r.run("q", yes)
	dones := stepDones(evs)
	if got := dones["upd"]; got.Status != steps.Skipped || got.Err != "not installed" {
		t.Errorf("StepDone = %+v", got)
	}
	if dones["after"].Status != steps.OK {
		t.Errorf("the step after: %+v", dones["after"])
	}
	log, err := r.log.Read(logstore.Cleanup)
	if err != nil || !strings.Contains(log, "SKIP: Updated upd (not installed)") || !strings.Contains(log, "upd is not installed") {
		t.Errorf("log = %q (%v)", log, err)
	}
	rec, err := r.log.ReadLastRun()
	if err != nil || rec.StepsSkipped != 1 || rec.StepsFailed != 0 || rec.Outcome != logstore.OutcomeOK {
		t.Errorf("last run = %+v (%v)", rec, err)
	}
}

// The GUI's children lead a process group of their own (Deps.Detach): a
// timeout stops the whole group, a grandchild included, and teardown waits
// for it.
func TestStepTimeoutStopsTheWholeGroup(t *testing.T) {
	hung := shStep("hung", "trap '' INT; sleep 30 & echo $!; wait")
	hung.Timeout = 300 * time.Millisecond
	r := newRig(t, engine.Options{}, Deps{Detach: true, KillGrace: 200 * time.Millisecond}, action("q", hung))
	evs := r.run("q", yes)
	if got := stepDones(evs)["hung"]; got.Status != steps.Failed || !strings.Contains(got.Err, "timed out") {
		t.Fatalf("StepDone = %+v", got)
	}
	pid := 0
	for _, ev := range evs {
		if c, ok := ev.(engine.OutputChunk); ok && len(c.Lines) > 0 {
			pid = pidOf(t, ev)
			break
		}
	}
	// The run's Finished came after the child was reaped; the SIGKILL to the
	// rest of its group (the grandchild) may still be in delivery.
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	deadline := time.Now().Add(2 * time.Second)
	for pid != 0 && !gone(pid, 0) && !zombie(pid) && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if pid == 0 || (!gone(pid, 0) && !zombie(pid)) {
		t.Errorf("the grandchild (pid %d) is still there", pid)
	}
}
