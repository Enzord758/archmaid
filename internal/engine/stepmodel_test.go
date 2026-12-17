package engine_test

import (
	"errors"
	"testing"

	. "github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/logstore"
	"github.com/Enzord758/archmaid/internal/steps"
)

// A step that ends with Result.Skip is Skipped at run time: StepDone carries
// the reason, the log gets a SKIP entry with it, the run goes on to the next
// step, and the run's tallies count a skip, not an error.
func TestSessionRunTimeSkipCarriesItsReason(t *testing.T) {
	h := newHarness(t, Options{}, queue("q", inproc("upd"), child("next", "echo")))
	h.start("q")
	o := h.result(steps.Result{Output: "flatpak is not installed", Skip: "flatpak\nnot installed"})
	if got := event[StepDone](t, o); got.ID != "upd" || got.Status != steps.Skipped || got.Err != "flatpak not installed" {
		t.Errorf("StepDone = %+v, want Skipped with the one-line reason", got)
	}
	wl := effect[WriteLog](t, o)
	if wl.Kind != "SKIP" || wl.Label != "upd done (flatpak not installed)" || wl.Category != logstore.Cleanup ||
		wl.Body != "flatpak is not installed\n" {
		t.Errorf("WriteLog = %+v", wl)
	}
	if got := event[StepStarted](t, o); got.ID != "next" {
		t.Errorf("the queue did not go on: %+v", got)
	}
	o = h.ok()
	fin := event[Finished](t, o)
	if fin.Errs != 0 || fin.Skipped != 1 || fin.Outcome != OutcomeCompleted {
		t.Errorf("Finished = %+v, want 1 skipped, no errors", fin)
	}
}

// An Err wins over Skip: a failed step is Failed, whatever it says about
// skipping.
func TestSessionSkipIgnoredWhenTheStepFailed(t *testing.T) {
	h := newHarness(t, Options{}, queue("q", inproc("upd")))
	h.start("q")
	o := h.result(steps.Result{Skip: "no", Err: errors.New("boom")})
	if got := event[StepDone](t, o); got.Status != steps.Failed || got.Err != "boom" {
		t.Errorf("StepDone = %+v", got)
	}
}

// A failed step does not stop a Full Cleanup-style queue: the next steps
// still run, and only a Packages or AUR queue (stopOnFail) halts.
func TestSessionFailedStepDoesNotStopTheQueue(t *testing.T) {
	h := newHarness(t, Options{}, queue("q", child("a", "x"), child("b", "y"), child("c", "z")))
	h.start("q")
	o := h.exit(errors.New("exit status 1"))
	if got := event[StepDone](t, o); got.ID != "a" || got.Status != steps.Failed {
		t.Fatalf("StepDone = %+v", got)
	}
	if got := event[StepStarted](t, o); got.ID != "b" {
		t.Fatalf("after a failed step the next one did not start: %#v", o.Events)
	}
	o = h.exit(errors.New("exit status 2"))
	if got := event[StepStarted](t, o); got.ID != "c" {
		t.Fatalf("second failure stopped the queue: %#v", o.Events)
	}
	o = h.ok()
	fin := event[Finished](t, o)
	if fin.Errs != 2 || fin.Skipped != 0 || fin.Outcome != OutcomeCompleted {
		t.Errorf("Finished = %+v, want 2 errors, completed", fin)
	}
}
