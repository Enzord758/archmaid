package ui

// Stop and Stop and Quit while a root step runs (#342): a question first,
// "Keep running" by default; no question for an updater step. Every step
// waits for the state it needs (a dialog up or gone), never for a time.

import (
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/steps"
)

func init() { covScenarios["cov-root-stop"] = covRootStop }

func TestGUICovRootStop(t *testing.T) {
	rep := covChild(t, "cov-root-stop")
	if rep != nil && rep.Aborts != 2 {
		t.Errorf("the Driver got %d Aborts, want 2 (Stop anyway, the Stop during the updater)", rep.Aborts)
	}
}

func covRootStop(c *covEnv) {
	w := c.w
	c.quiet()
	plan := []engine.PlanStep{
		{ID: "root", Title: "System update", NeedsPriv: true},
		{ID: "upd", Title: "An updater"},
	}
	now := time.Now()
	queue := func() {
		c.feed(engine.QueueStarted{Action: actions.IDFullCleanup, Started: now, Steps: plan},
			engine.StepStarted{ID: "root", Index: 0, At: now})
	}
	toUpdater := func() {
		c.feed(engine.StepDone{ID: "root", Index: 0, Status: steps.OK},
			engine.StepStarted{ID: "upd", Index: 1, At: now})
	}
	aborts := func() int { return c.rep.Aborts }
	noDialog := func() bool { return w.win.VisibleDialog() == nil && w.rootDialog == nil && w.quitDialog == nil }
	rootUp := func(quit bool) func() bool {
		return func() bool { return w.rootDialog != nil && w.rootQuits == quit && w.win.VisibleDialog() != nil }
	}
	step := func(ready func() bool, run func()) when { return when{ready: ready, run: run} }
	w.busy = true
	queue()
	c.ok(w.rootRunning(), "a running NeedsPriv step isn't a root step")
	c.seqWhen(60,
		// Closing the window during a root step: the root question, not
		// the plain one; Keep running leaves everything as it was.
		step(nil, func() { w.win.Close() }),
		step(rootUp(true), func() {
			d := w.rootDialog
			c.ok(w.quitDialog == nil, "the plain quit question opened too")
			c.ok(d.DefaultResponse() == "keep", "default response %q, want keep", d.DefaultResponse())
			c.ok(d.ResponseLabel("keep") == "Keep running" && d.ResponseLabel("stop") == "Stop anyway", "buttons %q / %q", d.ResponseLabel("keep"), d.ResponseLabel("stop"))
			c.press(d, "keep")
		}),
		step(noDialog, func() {
			c.ok(!w.closed && !w.quitting && aborts() == 0, "Keep running: closed %v quitting %v aborts %d", w.closed, w.quitting, aborts())
			w.stopBtn.Emit("clicked") // Stop: the same question
		}),
		step(rootUp(false), func() { c.press(w.rootDialog, "keep") }),
		step(noDialog, func() {
			c.ok(aborts() == 0, "Keep running on Stop sent %d Aborts", aborts())
			w.stopBtn.Emit("clicked")
		}),
		// Stop anyway: the Abort goes, as Stop does today; the window stays.
		step(rootUp(false), func() { c.press(w.rootDialog, "stop") }),
		step(noDialog, func() {
			c.ok(aborts() == 1 && !w.closed, "Stop anyway: aborts %d closed %v, want 1 and open", aborts(), w.closed)
			w.stopBtn.Emit("clicked") // Stop again, then the root step ends under it
		}),
		step(rootUp(false), func() { toUpdater() }),
		step(noDialog, func() {
			c.ok(aborts() == 1 && !w.closed, "the root step ended under the Stop question: aborts %d closed %v, want the run left alone", aborts(), w.closed)
			// An updater step: no question, Stop acts, Close asks the plain one.
			c.ok(!w.rootRunning(), "an updater step counts as a root step")
			w.stopBtn.Emit("clicked")
			c.ok(w.rootDialog == nil && aborts() == 2, "Stop on an updater: dialog %v aborts %d, want none and 2", w.rootDialog != nil, aborts())
			w.win.Close()
		}),
		step(func() bool { return w.quitDialog != nil && w.win.VisibleDialog() != nil }, func() {
			c.ok(w.rootDialog == nil, "an updater step got the root question")
			c.press(w.quitDialog, "cancel")
		}),
		step(noDialog, func() {
			// The root step ends under the quit question: it closes, the
			// window stays, the run goes on.
			queue()
			w.win.Close()
		}),
		step(rootUp(true), func() { toUpdater() }),
		step(noDialog, func() {
			c.ok(!w.closed && !w.quitting && aborts() == 2, "the root step ended under the quit question: closed %v quitting %v aborts %d", w.closed, w.quitting, aborts())
			// Stop's question open, then the X: the quit's replaces it.
			queue()
			w.stopBtn.Emit("clicked")
		}),
		// The window's X with the Stop question open: libadwaita closes
		// the dialog first (Keep running), nothing is sent; the next X
		// asks the quit question, and Stop anyway on it closes the window.
		step(rootUp(false), func() { w.win.Close() }),
		step(noDialog, func() {
			c.ok(!w.closed && !w.quitting && aborts() == 2, "X over the Stop question: closed %v quitting %v aborts %d", w.closed, w.quitting, aborts())
			w.win.Close()
		}),
		step(rootUp(true), func() { c.press(w.rootDialog, "stop") }),
		step(func() bool { return w.closed }, func() {
			c.ok(w.rootDialog == nil, "the question outlived the close")
			w.busy = false
			w.stopBtn.Emit("clicked") // nothing running: nothing sent
			c.ok(aborts() == 2, "Stop with no run sent an Abort (%d)", aborts())
		}),
	)
}
