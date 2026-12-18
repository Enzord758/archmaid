package engine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	. "github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/engine/enginetest"

	"github.com/Enzord758/archmaid/internal/steps"
)

// Results that change the plan (E2): a step inserted behind its prober, a
// gate put on the next step, and the refusals that fail closed.

func removal(items ...string) *steps.Step {
	s := sudo(child(steps.IDOrphansRemove, append([]string{"sudo", "pacman", "-Rns", "--"}, items...)...))
	s.Confirm, s.Optional, s.AlwaysLog = "Remove them?", true, true
	s.Items, s.Cascade = items, append(slices.Clone(items), "dep")
	return &s
}

func TestSessionResultInsertsAStep(t *testing.T) {
	h := newHarness(t, Options{Auth: AuthPolkit}, queue("q", inproc("probe"), child("b", "true")))
	h.start("q")
	o := h.result(steps.Result{Output: "2 orphans", InsertNext: removal("liba", "evil\x1b]0;x\a")})
	var kinds []string
	for _, ev := range o.Events {
		kinds = append(kinds, reflectName(ev))
	}
	if want := []string{"OutputChunk", "StepDone", "StepInserted", "NeedsConfirm"}; !slices.Equal(kinds, want) {
		t.Fatalf("events %v, want %v", kinds, want)
	}
	ins := event[StepInserted](t, o)
	if ins.Index != 1 || ins.Step.ID != steps.IDOrphansRemove || !ins.Step.NeedsPriv || !ins.Step.Confirm {
		t.Errorf("StepInserted = %+v", ins)
	}
	nc := event[NeedsConfirm](t, o)
	if nc.Kind != ConfirmOrphans || nc.Step != steps.IDOrphansRemove || !nc.Destructive || nc.Default ||
		!slices.Equal(nc.Direct, []string{"liba", `"evil\x1b]0;x\a"`}) || len(nc.Cascade) != 3 || nc.Items != nil {
		t.Errorf("orphan confirm = %+v", nc)
	}
	o = h.confirm(true)
	if got := event[StepStarted](t, o); got.ID != steps.IDOrphansRemove || got.Index != 1 {
		t.Errorf("StepStarted = %+v", got)
	}
	o = h.ok()
	if got := event[StepStarted](t, o); got.ID != "b" || got.Index != 2 {
		t.Errorf("the step behind the insertion = %+v", got)
	}
	h.ok()
	enginetest.CheckContract(t, h.evs)
}

func TestSessionFailedResultInsertsNothing(t *testing.T) {
	h := newHarness(t, Options{}, queue("q", inproc("probe"), child("b", "true")))
	h.start("q")
	o := h.result(steps.Result{Err: errors.New("pacman failed"), InsertNext: removal("x")})
	if _, ok := find[StepInserted](o.Events); ok {
		t.Error("a failed result inserted its step")
	}
	if got := event[StepStarted](t, o); got.ID != "b" {
		t.Errorf("next = %+v", got)
	}
}

func TestSessionConfirmNextGatesTheNextStep(t *testing.T) {
	top := child("update", "update", "-y")
	top.AlwaysLog = true
	for _, yes := range []bool{true, false} {
		committed := false
		commit := func() error { committed = true; return nil }
		h := newHarness(t, Options{}, queue("q", inproc("audit"), top, child("c", "true")))
		h.start("q")
		o := h.result(steps.Result{Output: "report", ConfirmNext: "foo changed maintainer. Update anyway?", Commit: commit})
		if _, ok := find[RunHook](o.Effects); ok {
			t.Fatal("the commit ran before the gate was answered")
		}
		pc := event[PlanChanged](t, o)
		if pc.Index != 1 || pc.Step.ID != "update" || !pc.Step.Confirm || !pc.Step.Optional {
			t.Errorf("PlanChanged = %+v", pc)
		}
		nc := event[NeedsConfirm](t, o)
		if nc.Kind != ConfirmAuditGate || nc.Step != "update" || nc.Msg != "foo changed maintainer. Update anyway?" || nc.Destructive || !nc.Commits {
			t.Errorf("gate = %+v", nc)
		}
		o = h.confirm(yes)
		hooks := all[RunHook](o.Effects)
		if yes {
			if len(hooks) != 1 || hooks[0].Step != "update" {
				t.Fatalf("yes: hooks %+v, want the commit as update's OnAccept", hooks)
			}
			hooks[0].Fn()
			if !committed {
				t.Error("the OnAccept isn't the result's Commit")
			}
			event[StepStarted](t, o)
			continue
		}
		if len(hooks) != 0 {
			t.Errorf("no: the commit ran")
		}
		if got := event[StepDone](t, o); got.ID != "update" || got.Status != steps.Skipped {
			t.Errorf("no: %+v, want update skipped (optional now)", got)
		}
		if got := event[LogWritten](t, o); got.Header != "SKIP: update done (declined)" {
			t.Errorf("no: log %+v", got)
		}
		if got := event[StepStarted](t, o); got.ID != "c" {
			t.Errorf("no: the queue didn't go on: %+v", got)
		}
	}
}

func TestSessionConfirmNextOnTheLastStepIsDropped(t *testing.T) {
	h := newHarness(t, Options{}, queue("q", inproc("audit")))
	h.start("q")
	o := h.result(steps.Result{ConfirmNext: "Update anyway?", Commit: func() error { return nil }})
	if _, ok := find[RunHook](o.Effects); ok {
		t.Error("a gate with nothing to gate ran its commit")
	}
	if _, ok := find[PlanChanged](o.Events); ok {
		t.Error("PlanChanged with no next step")
	}
	event[Finished](t, o)
}

// As in the TUI, a taken result's Commit runs even when the step failed:
// the downloads delete's says the result was taken.
func TestSessionFailedResultStillCommits(t *testing.T) {
	h := newHarness(t, Options{}, queue("q", inproc("dl")))
	h.start("q")
	effect[RunHook](t, h.result(steps.Result{Err: errors.New("partly"), Commit: func() error { return nil }}))
}

// A result that sets both ConfirmNext and InsertNext is refused, failing
// closed: the step fails, nothing is inserted, Commit never runs, and the
// gate still lands on the step it was meant for.
func TestSessionRefusedResultKeepsTheGate(t *testing.T) {
	for _, yes := range []bool{true, false} {
		h := newHarness(t, Options{}, queue("q", inproc("audit"), child("update", "update"), child("c", "true")))
		h.start("q")
		o := h.result(steps.Result{Output: "report", ConfirmNext: "Update anyway?",
			Commit: func() error { t.Error("a refused result's commit ran"); return nil }, InsertNext: removal("x")})
		if got := event[OutputChunk](t, o); !slices.Equal(got.Lines, []string{"report", "archmaid: " + steps.ErrConfirmAndInsert.Error()}) {
			t.Errorf("output = %q", got.Lines)
		}
		if got := event[StepDone](t, o); got.Status != steps.Failed || got.Err != steps.ErrConfirmAndInsert.Error() {
			t.Errorf("StepDone = %+v", got)
		}
		if _, ok := find[StepInserted](o.Events); ok {
			t.Error("a refused result inserted its step")
		}
		if got := event[LogWritten](t, o); got.Header != "FAIL: audit done" {
			t.Errorf("log = %+v", got)
		}
		if got := event[NeedsConfirm](t, o); got.Kind != ConfirmAuditGate || got.Step != "update" || got.Commits {
			t.Errorf("the gate didn't stand: %+v", got)
		}
		o = h.confirm(yes)
		if hooks := all[RunHook](o.Effects); len(hooks) != 0 {
			for _, hk := range hooks {
				hk.Fn()
			}
			t.Errorf("hooks after a refused result")
		}
		if yes {
			if got := event[StepStarted](t, o); got.ID != "update" {
				t.Errorf("yes: %+v", got)
			}
		} else if got := event[StepDone](t, o); got.ID != "update" || got.Status != steps.Skipped {
			t.Errorf("no: %+v", got)
		}
	}
}

// Nothing needing root may follow hyprpm, which drops the sudo ticket: a
// result inserting such a step once hyprpm has run is refused.
func TestSessionNoRootInsertedAfterHyprpm(t *testing.T) {
	hy := inproc(steps.IDHyprpm) // contrived: the only way to reach past hyprpm
	h := newHarness(t, Options{}, queue("q", hy))
	h.start("q")
	o := h.result(steps.Result{InsertNext: removal("x")})
	if _, ok := find[StepInserted](o.Events); ok {
		t.Fatal("a root step was inserted after hyprpm")
	}
	if got := event[StepDone](t, o); got.Status != steps.Failed || !strings.Contains(got.Err, "after hyprpm") {
		t.Errorf("StepDone = %+v", got)
	}
	event[Finished](t, o)

	// A step that needs no root may still follow.
	h = newHarness(t, Options{}, queue("q", hy))
	h.start("q")
	plain := child("note", "true")
	if got := event[StepInserted](t, h.result(steps.Result{InsertNext: &plain})); got.Index != 1 {
		t.Errorf("StepInserted = %+v", got)
	}
}

// An inserted step may not be hyprpm (it would no longer run last, ahead of
// root steps), nor take an ID already in the plan (IDs key a front end's
// rows): such a result is refused like a malformed one.
func TestSessionRefusesBadInserts(t *testing.T) {
	hy := child(steps.IDHyprpm, "hyprpm", "update")
	dup := child("b", "true")
	for _, c := range []struct {
		name string
		ins  steps.Step
		err  string
	}{{"hyprpm", hy, "hyprpm"}, {"duplicate ID", dup, `"b"`}} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, Options{DryRun: true}, queue("q", inproc("a"), child("b", "true"), sudo(child("p", "sudo", "x"))))
			h.start("q")
			ins := c.ins
			o := h.result(steps.Result{InsertNext: &ins})
			if _, ok := find[StepInserted](o.Events); ok {
				t.Fatal("inserted")
			}
			if got := event[StepDone](t, o); got.Status != steps.Failed || !strings.Contains(got.Err, c.err) {
				t.Errorf("StepDone = %+v", got)
			}
			h.ok()
			h.ok()
			enginetest.CheckContract(t, h.evs)
		})
	}
}

// A plan's Argv carries package names read from pacman: each argument is
// one plain line, quoted when it holds escapes, C1 controls, bidi overrides
// or NUL, in QueueStarted and StepInserted alike.
func TestSessionPlanArgvIsSanitized(t *testing.T) {
	evil := []string{"lib\x1b]52;c;cHdu\x07foo", "a\u009bb", "x\u202Eexe.txt", "nul\x00l", "plain"}
	argv := append([]string{"sudo", "pacman", "-Rns", "--"}, evil...)
	want := []string{"sudo", "pacman", "-Rns", "--",
		`"lib\x1b]52;c;cHdu\afoo"`, `"a\u009bb"`, "\"x\\u202eexe.txt\"", `"nul\x00l"`, "plain"}
	ins := steps.Step{ID: "ins", Argv: argv}
	h := newHarness(t, Options{DryRun: true}, queue("q", inproc("a"), steps.Step{ID: "c", Argv: argv}))
	qs := event[QueueStarted](t, h.start("q"))
	if got := qs.Steps[1].Argv; !slices.Equal(got, want) {
		t.Errorf("QueueStarted argv = %q,\nwant %q", got, want)
	}
	si := event[StepInserted](t, h.result(steps.Result{InsertNext: &ins}))
	if got := si.Step.Argv; !slices.Equal(got, want) {
		t.Errorf("StepInserted argv = %q,\nwant %q", got, want)
	}
	if st := effect[StartStep](t, h.out); st.Step.Argv[4] != evil[0] {
		t.Error("the step itself must run with its real arguments")
	}
}

func TestSessionDownloadsConfirmListsItems(t *testing.T) {
	dl := inproc(steps.IDDownloads)
	dl.Confirm, dl.Optional, dl.Items = "Delete 2 item(s)?\n\n  a\n  b", true, []string{"a", "b\nforged"}
	h := newHarness(t, Options{}, queue("q", dl))
	nc := event[NeedsConfirm](t, h.start("q"))
	if nc.Kind != ConfirmDownloads || !nc.Destructive || !slices.Equal(nc.Items, []string{"a", `"b\nforged"`}) ||
		nc.Title != "Delete 2 item(s)?" || nc.Body != "  a\n  b" {
		t.Errorf("downloads confirm = %+v", nc)
	}
}

// InsertThen puts more steps behind InsertNext, in order, one StepInserted
// each (an updater with one step per item, behind its one gate); a duplicate
// ID among them, or InsertThen without InsertNext, is refused and inserts
// nothing.
func TestSessionInsertThen(t *testing.T) {
	h := newHarness(t, Options{DryRun: true}, queue("q", inproc("a"), child("z", "true")))
	h.start("q")
	one, two, three := child("n1", "true"), child("n2", "true"), child("n3", "true")
	o := h.result(steps.Result{InsertNext: &one, InsertThen: []steps.Step{two, three}})
	var got []StepInserted
	for _, ev := range o.Events {
		if si, ok := ev.(StepInserted); ok {
			got = append(got, si)
		}
	}
	if len(got) != 3 || got[0].Index != 1 || got[0].Step.ID != "n1" || got[1].Index != 2 || got[1].Step.ID != "n2" || got[2].Index != 3 || got[2].Step.ID != "n3" {
		t.Fatalf("StepInserted = %+v", got)
	}
	for range 4 {
		h.ok()
	}
	enginetest.CheckContract(t, h.evs)

	for name, res := range map[string]steps.Result{
		"duplicate": {InsertNext: &one, InsertThen: []steps.Step{two, two}},
		"no next":   {InsertThen: []steps.Step{two}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, Options{DryRun: true}, queue("q", inproc("a"), child("z", "true")))
			h.start("q")
			o := h.result(res)
			if _, ok := find[StepInserted](o.Events); ok {
				t.Fatal("inserted")
			}
			if st := event[StepDone](t, o); st.Status != steps.Failed {
				t.Errorf("StepDone = %+v", st)
			}
		})
	}
}
