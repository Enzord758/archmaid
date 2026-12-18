package engine_test

import (
	. "github.com/Enzord758/archmaid/internal/engine"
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
