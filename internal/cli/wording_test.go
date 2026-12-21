package cli

import (
	"strings"
	"testing"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/engine/stub"
	"github.com/Enzord758/archmaid/internal/steps"
)

// #353: with no cached sudo ticket the gate arrives inside NeedsPassword,
// and the plan comes first all the same.
func TestUncachedGateListsThePlanFirst(t *testing.T) {
	s := start(t, stubDriver(t, stub.CatalogUncached(t0)), actions.IDFullCleanup, nil)
	s.waitFor("Proceed with full cleanup? [y/N]")
	out := s.out.String()
	for _, want := range []string{"Plan\n", " 1. Auditing AUR packages", "[root]", "(y = Proceed)", " 8. Checking package integrity"} {
		if !strings.Contains(out, want) {
			t.Errorf("the gate shows no %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "Plan\n") > strings.Index(out, "Proceed with full cleanup?") {
		t.Errorf("the plan comes after the question:\n%s", out)
	}
	s.send("y")
	s.waitFor("Password for sudo")
	s.send("hunter2")
	s.waitFor("Remove 2 orphaned package(s)")
	s.send("n")
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d:\n%s", code, s.out.String())
	}
	if n := strings.Count(s.out.String(), "Plan\n"); n != 1 {
		t.Errorf("the plan is printed %d times:\n%s", n, s.out.String())
	}
}

func TestUncachedGateNoStillShowsThePlan(t *testing.T) {
	s := start(t, stubDriver(t, stub.CatalogUncached(t0)), actions.IDFullCleanup, nil)
	s.waitFor("(y = Proceed)")
	s.send("n")
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if out := s.out.String(); !strings.Contains(out, "Nothing was run.") || !strings.Contains(out, " 1. Auditing AUR packages") {
		t.Errorf("a declined uncached gate:\n%s", out)
	}
}

// A lockout notice says nothing of the attempts left: the CLI does, once,
// in the singular for one.
func TestAttemptsLeftAfterALockoutNotice(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event {
		if _, ok := c.(engine.Start); ok {
			return []engine.Event{engine.NeedsPassword{ID: 1, Kind: engine.PasswordUpFront, AttemptsLeft: 1, Error: "The account locks after one more failure"}}
		}
		return []engine.Event{finished(engine.OutcomeCancelled, 0)}
	})
	s := start(t, f, "x", nil)
	s.waitFor("Password for sudo")
	out := s.out.String()
	if strings.Count(out, "left") != 1 || !strings.Contains(out, "1 attempt left.") {
		t.Errorf("attempts:\n%s", out)
	}
	s.send("")
	s.wait()
}

// -dd: the list is shown once, and the question is on a line of its own.
func TestDownloadsListOnceThenTheQuestion(t *testing.T) {
	msg := "Delete 3 item(s) older than 30 days in ~/dltest?\n\n  a.iso\n  b.iso\n  c.iso"
	f := newFake(func(c engine.Command) []engine.Event {
		if _, ok := c.(engine.Start); ok {
			return []engine.Event{engine.NeedsConfirm{ID: 1, Kind: engine.ConfirmDownloads, Title: "Delete 3 item(s) older than 30 days in ~/dltest?",
				Body: "  a.iso\n  b.iso\n  c.iso", Msg: msg, Items: []string{"a.iso", "b.iso", "c.iso"}, Destructive: true, YesLabel: "Delete"}}
		}
		return []engine.Event{finished(engine.OutcomeCompleted, 0)}
	})
	s := start(t, f, "x", nil)
	s.waitFor("(y = Delete)")
	out := s.out.String()
	if n := strings.Count(out, "a.iso"); n != 1 {
		t.Errorf("a.iso is shown %d times:\n%s", n, out)
	}
	if !strings.Contains(out, "  c.iso\nDelete 3 item(s) older than 30 days in ~/dltest? [y/N] (y = Delete)") {
		t.Errorf("the question is not on its own line after the list:\n%s", out)
	}
	s.send("n")
	s.wait()
}

// The orphan list is shown once, in the question; the probe's own preview
// of it is gone, and the plan line names the step.
func TestOrphansShownOnce(t *testing.T) {
	s := start(t, stubDriver(t, catalog()), actions.IDFullCleanup, nil)
	s.waitFor("[y/N]")
	s.send("y")
	s.waitFor("(y = Remove)")
	out := s.out.String()
	for _, name := range []string{"libfoo", "libbar", "libbaz"} {
		if n := strings.Count(out, name); n != 1 {
			t.Errorf("%s is shown %d times:\n%s", name, n, out)
		}
	}
	for _, want := range []string{"Added to the plan: Removing orphaned packages", "==> Finding orphaned packages"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "would remove") || strings.Contains(out, "Plan: added") {
		t.Errorf("the preview or the old wording is back:\n%s", out)
	}
	s.send("n")
	s.wait()
}

// Without orphans to remove the probe's output is shown, in its place.
func TestOrphanProbeOutputShownWhenNothingFollows(t *testing.T) {
	probe := engine.PlanStep{ID: steps.IDOrphansProbe, Title: "Finding orphaned packages…"}
	f := newFake(func(c engine.Command) []engine.Event {
		return []engine.Event{
			engine.QueueStarted{Steps: []engine.PlanStep{probe}},
			engine.StepStarted{ID: probe.ID, Index: 0},
			engine.OutputChunk{ID: probe.ID, Lines: []string{"No orphaned packages."}},
			engine.StepDone{ID: probe.ID, Index: 0, Status: steps.OK},
			engine.Finished{Outcome: engine.OutcomeCompleted},
		}
	})
	s := start(t, f, "x", nil)
	s.wait()
	out := s.out.String()
	i, j, k := strings.Index(out, "==> Finding orphaned packages"), strings.Index(out, "No orphaned packages."), strings.Index(out, "OK")
	if i < 0 || j < i || k < j {
		t.Errorf("the probe's output is lost or out of order:\n%s", out)
	}
}

// Ctrl+C at the gate, then y: stopped, nothing ran, and no word of a
// withdrawn question.
func TestStopAtTheGateSaysNothingWasRun(t *testing.T) {
	s := start(t, stubDriver(t, catalog()), actions.IDFullCleanup, nil)
	s.waitFor("Proceed with full cleanup? [y/N]")
	s.ctrlC()
	s.waitFor("Stop the run? [y/N]")
	s.send("y")
	if code := s.wait(); code != ExitAborted {
		t.Fatalf("exit %d:\n%s", code, s.out.String())
	}
	out := s.out.String()
	if !strings.Contains(out, "Stopped. Nothing was run.") || strings.Contains(out, "withdrawn") || strings.Contains(out, "Summary") {
		t.Errorf("the stop at the gate:\n%s", out)
	}
}

// Output that arrives while "Stop the run?" is open buries it: it is shown
// again, once, on a fresh line.
func TestStopQuestionShownAgainAfterOutput(t *testing.T) {
	f := runningRoot()
	s := start(t, f, actions.IDFullCleanup, nil)
	s.waitFor("working")
	s.ctrlC()
	s.waitFor("Stop the run? [y/N]")
	f.ev <- engine.OutputChunk{ID: rootStep.ID, Lines: []string{"downloading a"}}
	s.waitForN("Stop the run? [y/N]", 2)
	f.ev <- engine.OutputChunk{ID: rootStep.ID, Lines: []string{"downloading b"}}
	s.waitFor("downloading b")
	if n := strings.Count(s.out.String(), "Stop the run? [y/N]"); n != 2 {
		t.Errorf("the question is shown %d times, want 2:\n%s", n, s.out.String())
	}
	if !strings.Contains(s.out.String(), "downloading a\n\nStop the run? [y/N]") {
		t.Errorf("the question does not start a fresh line after the output:\n%s", s.out.String())
	}
	s.send("")
	f.ev <- engine.StepDone{ID: rootStep.ID, Index: 0, Status: steps.OK}
	f.ev <- finished(engine.OutcomeCompleted, 0)
	s.wait()
}

// The final tally names the step that failed.
func TestFailedStepNamedInTheTally(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event {
		return []engine.Event{
			engine.QueueStarted{Steps: []engine.PlanStep{userStep, rootStep}},
			engine.StepStarted{ID: rootStep.ID, Index: 1},
			engine.StepDone{ID: rootStep.ID, Index: 1, Status: steps.Failed, Err: "exit status 1"},
			engine.Finished{Outcome: engine.OutcomeCompleted, Errs: 1, Skipped: 1},
		}
	})
	s := start(t, f, "x", nil)
	s.wait()
	if out := s.out.String(); !strings.Contains(out, "Steps: 1 failed (Updating system), 1 skipped") {
		t.Errorf("tally:\n%s", out)
	}
}

func TestTitleOfFindsTheStepByIDOrFallsBack(t *testing.T) {
	r := &runner{plan: []engine.PlanStep{userStep, rootStep}}
	if got := r.titleOf(engine.StepDone{ID: rootStep.ID, Index: 0}); got != "Updating system" {
		t.Errorf("by ID: %q", got)
	}
	if got := r.titleOf(engine.StepDone{ID: "gone", Index: 9}); got != "gone" {
		t.Errorf("unknown: %q", got)
	}
}

func TestBodyWithoutItemsDropsCutNamesAndTheMoreLine(t *testing.T) {
	body := "Older.\n\n  averyl…\n  b.iso\n\n…and 4 more"
	if got := bodyWithoutItems(body, []string{"averylongname.iso", "b.iso"}); got != "Older." {
		t.Errorf("got %q", got)
	}
	if shortened("zzz…", []string{"averylongname.iso"}) {
		t.Error("a cut that is no item's start counted")
	}
}

// #361: a discovery that ends the action says its summary once; the Notice
// that repeats it (-dd with nothing old said "Checked N items in …" twice)
// is not printed again, while a Notice with other text still is.
func TestNoticeRepeatingTheDiscoverySummaryIsPrintedOnce(t *testing.T) {
	const sum = "Checked 3 items in ~/Downloads: none older than 30 days (newest 3 h, oldest 3 h)."
	f := newFake(func(engine.Command) []engine.Event {
		return []engine.Event{
			engine.DiscoveryResult{Outcome: engine.DiscoveryNothing, Summary: sum},
			engine.Notice{Text: sum},
			engine.Finished{Outcome: engine.OutcomeNotice},
		}
	})
	s := start(t, f, "x", nil)
	s.wait()
	if n := strings.Count(s.out.String(), "Checked 3 items"); n != 1 {
		t.Errorf("the summary was printed %d times:\n%s", n, s.out.String())
	}
}

// #361: a step skipped before it started has no "==> title" line above its
// skip line, so the line names the step; one that started keeps the
// indented line under its header.
func TestSkippedStepNamesItself(t *testing.T) {
	f := newFake(func(engine.Command) []engine.Event {
		return []engine.Event{
			engine.QueueStarted{Steps: []engine.PlanStep{rootStep, userStep}},
			engine.StepStarted{ID: rootStep.ID, Index: 0},
			engine.StepDone{ID: rootStep.ID, Index: 0, Status: steps.Failed, Err: "exit status 1"},
			engine.StepDone{ID: userStep.ID, Index: 1, Status: steps.Skipped, Err: "the update step did not finish OK"},
			engine.Finished{Outcome: engine.OutcomeCompleted, Errs: 1, Skipped: 1},
		}
	})
	s := start(t, f, "x", nil)
	s.wait()
	want := stepTitle(userStep) + ": skipped (the update step did not finish OK)"
	if !strings.Contains(s.out.String(), want) {
		t.Errorf("no %q:\n%s", want, s.out.String())
	}
}
