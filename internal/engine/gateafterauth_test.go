package engine_test

import (
	. "github.com/Enzord758/archmaid/internal/engine"
	"reflect"
	"testing"
)

// GateAfterAuth (#332, the TUI): a gated action asks its confirm after the
// up-front password too, so "Update the system?" is always answered before
// anything runs (the TUI's password popup cannot show the question).
func TestGateAfterAuthAsksTheGateAfterThePassword(t *testing.T) {
	h := newHarness(t, Options{GateAfterAuth: true}, sudoQueue())
	np := h.toPrompt("q")
	if np.Gate != "" {
		t.Errorf("the prompt stands in for the gate (%q) but the confirm follows", np.Gate)
	}
	o := h.password("hunter2")
	effect[Authenticate](t, o)
	o = h.handle(AuthDone{OK: true})
	if _, ok := find[QueueStarted](o.Events); ok {
		t.Fatal("the queue started on the password alone, before the gate")
	}
	nc := event[NeedsConfirm](t, o)
	if nc.Kind != ConfirmGate || nc.Msg != "Proceed?" {
		t.Errorf("NeedsConfirm = %+v", nc)
	}
	o = h.confirm(true)
	event[QueueStarted](t, o)
}

func TestGateAfterAuthNoCancelsTheRun(t *testing.T) {
	h := newHarness(t, Options{GateAfterAuth: true}, sudoQueue())
	h.toPrompt("q")
	h.password("pw")
	o := h.handle(AuthDone{OK: true})
	event[NeedsConfirm](t, o)
	o = h.confirm(false)
	if _, ok := find[QueueStarted](o.Events); ok {
		t.Fatal("declined gate started the queue")
	}
}

// Three wrong passwords refuse the root steps, but the user-level ones must
// not run without the confirm either.
func TestGateAfterAuthGivenUpStillAsksTheGate(t *testing.T) {
	h := newHarness(t, Options{GateAfterAuth: true}, sudoQueue())
	h.toPrompt("q")
	var o Output
	for i := 0; i < 3; i++ {
		h.password("bad")
		o = h.handle(AuthDone{OK: false})
		if i < 2 {
			event[NeedsPassword](t, o)
		}
	}
	if _, ok := find[QueueStarted](o.Events); ok {
		t.Fatal("queue started after the given-up password without the gate")
	}
	event[NeedsConfirm](t, o)
}

// The default keeps the frozen flow: the prompt is the gate.
func TestGateAfterAuthOffKeepsThePromptAsTheGate(t *testing.T) {
	h := newHarness(t, Options{}, sudoQueue())
	h.toPrompt("q")
	h.password("pw")
	o := h.handle(AuthDone{OK: true})
	event[QueueStarted](t, o)
}

// #353: with no cached ticket the gate arrives inside NeedsPassword, and
// carries the plan and the yes word the gate's NeedsConfirm carries.
func TestUpFrontPasswordCarriesTheGatesPlan(t *testing.T) {
	h := newHarness(t, Options{}, sudoQueue())
	np := h.toPrompt("q")

	c := newHarness(t, Options{}, sudoQueue())
	c.start("q")
	nc := event[NeedsConfirm](t, c.handle(ProbeDone{Cached: true}))
	if len(nc.Plan) == 0 {
		t.Fatal("the gate's NeedsConfirm has no plan")
	}
	if !reflect.DeepEqual(np.Plan, nc.Plan) || np.YesLabel != nc.YesLabel || np.YesLabel != "Proceed" {
		t.Errorf("NeedsPassword plan %+v / %q, want the gate's %+v / %q", np.Plan, np.YesLabel, nc.Plan, nc.YesLabel)
	}
	// A wrong password asks again with the same gate.
	h.password("bad")
	np2 := event[NeedsPassword](t, h.handle(AuthDone{OK: false}))
	if !reflect.DeepEqual(np2.Plan, nc.Plan) {
		t.Errorf("the re-ask's plan = %+v", np2.Plan)
	}
}

// No gate, no plan: the GateAfterAuth prompt (the GUI's, the TUI's) and an
// action without a gate carry none.
func TestUpFrontPasswordWithoutGateHasNoPlan(t *testing.T) {
	h := newHarness(t, Options{GateAfterAuth: true}, sudoQueue())
	if np := h.toPrompt("q"); np.Plan != nil || np.YesLabel != "" {
		t.Errorf("plan %+v / %q on a prompt that is not the gate", np.Plan, np.YesLabel)
	}
}
