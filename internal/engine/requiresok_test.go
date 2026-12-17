package engine_test

import (
	"errors"
	. "github.com/Enzord758/archmaid/internal/engine"
	"slices"
	"strings"
	"testing"

	"github.com/Enzord758/archmaid/internal/steps"
)

// TestRequiresOKSkipsWhenTheStepDidNotFinishOK: a step that requires the
// update ends Skipped, with a reason and a SKIP log entry, when the update
// failed; the step behind it (the ticket drop, which requires nothing) still
// runs. With the update OK it runs.
func TestRequiresOKSkipsWhenTheStepDidNotFinishOK(t *testing.T) {
	build := func() []steps.Step {
		upd := child(steps.IDUpdate, "yay", "-Syu")
		drop := inproc(steps.IDDropTicket)
		up := child("updater-x", "x")
		up.RequiresOK = steps.IDUpdate
		return []steps.Step{upd, drop, up}
	}
	// failed update
	h := newHarness(t, Options{}, queue("q", build()...))
	h.start("q")
	o := h.exit(errors.New("exit 1"))
	if got := event[StepStarted](t, o); got.ID != steps.IDDropTicket {
		t.Fatalf("after the failed update: %+v", got)
	}
	o = h.result(steps.Result{})
	var skipped StepDone
	for _, d := range all[StepDone](o.Events) {
		if d.ID == "updater-x" {
			skipped = d
		}
	}
	if skipped.Status != steps.Skipped || !strings.Contains(skipped.Err, "update") {
		t.Errorf("updater: %+v, want Skipped naming the update", skipped)
	}
	if !slices.ContainsFunc(all[LogWritten](o.Events), func(l LogWritten) bool { return strings.HasPrefix(l.Header, "SKIP: ") }) {
		t.Errorf("no SKIP log entry: %+v", o.Events)
	}
	event[Finished](t, o)

	// update OK: the updater starts
	h = newHarness(t, Options{}, queue("q", build()...))
	h.start("q")
	h.ok()
	o = h.result(steps.Result{})
	if got := event[StepStarted](t, o); got.ID != "updater-x" {
		t.Errorf("after an OK update: %+v", got)
	}

	// a RequiresOK naming a step that is not in the plan never runs
	st := child("lonely", "x")
	st.RequiresOK = "nope"
	h = newHarness(t, Options{}, queue("q", st))
	o = h.start("q")
	if d := event[StepDone](t, o); d.Status != steps.Skipped {
		t.Errorf("unknown dependency: %+v", d)
	}
}

// TestHyprpmStaysBeforeTheDrop: the drop of the sudo ticket and the user-level
// steps behind it come after hyprpm, wherever the queue listed it.
func TestHyprpmStaysBeforeTheDrop(t *testing.T) {
	a, hy, d, u := child("a", "a"), child(steps.IDHyprpm, "hyprpm"), inproc(steps.IDDropTicket), child("u", "u")
	ids := func(q []steps.Step) []string {
		var out []string
		for _, s := range q {
			out = append(out, s.ID)
		}
		return out
	}
	for name, c := range map[string]struct{ in, want []steps.Step }{
		"already in place":           {[]steps.Step{a, hy, d, u}, []steps.Step{a, hy, d, u}},
		"before the root part's end": {[]steps.Step{hy, a, d, u}, []steps.Step{a, hy, d, u}},
		"behind the drop":            {[]steps.Step{a, d, hy, u}, []steps.Step{a, hy, d, u}},
		"at the very end":            {[]steps.Step{a, d, u, hy}, []steps.Step{a, hy, d, u}},
		"no drop: last":              {[]steps.Step{hy, a, u}, []steps.Step{a, u, hy}},
		"no hyprpm":                  {[]steps.Step{a, d, u}, []steps.Step{a, d, u}},
	} {
		if got := HyprpmLast(c.in); !slices.Equal(ids(got), ids(c.want)) {
			t.Errorf("%s: %v, want %v", name, ids(got), ids(c.want))
		}
	}
}
