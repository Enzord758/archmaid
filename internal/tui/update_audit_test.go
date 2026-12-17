package tui

import (
	"os"
	"strings"
	"testing"

	"github.com/Enzord758/archmaid/internal/steps"
)

// ── Update system's AUR audit gate ─────────────────────────────────────────────
//
// The standalone action opens with the same audit step as Full Cleanup and is
// gated the same way. These tests build the real updateSteps queue, then swap
// its update step for harmlessUpdate so nothing real can run.

// standaloneUpdate is the Update system action's update step.
func standaloneUpdate() steps.Step {
	list := updateSteps()
	return list[findStep(list, "Updating system")]
}

// startUpdateAction runs the Update system queue on the engine, with
// update itself replaced by a stand-in, up to its first prompt or end.
func startUpdateAction(t *testing.T) auditQueue {
	t.Helper()
	list := updateSteps()
	if len(list) != 2 || findStep(list, "Updating system") != 1 {
		t.Fatalf("Update system queue = %+v, want [audit, update]", list)
	}
	return startQueue(t, list[0], harmlessUpdate())
}

// TestUpdateActionAuditsFirst: the action's first step is the in-process
// audit, directly in front of update.
func TestUpdateActionAuditsFirst(t *testing.T) {
	s := updateSteps()[0]
	if s.Run == nil || s.Command() != "" || s.Category != logCategoryAudit || !s.AlwaysLog {
		t.Fatalf("first step = %+v, want the in-process AUR audit", s)
	}
	if s.NeedsPriv || s.Confirm != "" {
		t.Fatalf("audit step needs no sudo and no confirm, got %+v", s)
	}
	if i := findStep(updateSteps(), "Updating system"); i != 1 {
		t.Fatalf("update at index %d, want 1 (directly after the audit)", i)
	}
}

// TestUpdateActionGatedOnHighFinding: a maintainer change puts a named
// confirm, defaulting to No, in front of update before it starts.
func TestUpdateActionGatedOnHighFinding(t *testing.T) {
	takeoverFixture(t)
	got := startUpdateAction(t).m

	if got.screen != screenConfirm || got.bg != screenRunning {
		t.Fatalf("expected the gate confirm over the running screen, got screen=%d bg=%d", got.screen, got.bg)
	}
	if got.confirmMsg != "victim changed maintainer since the last audit. Update anyway?" || got.confirmYes {
		t.Fatalf("confirm = %q (yes=%v), want the named warning defaulting to No", got.confirmMsg, got.confirmYes)
	}
	if got.queue[1].status != steps.Pending || !got.queue[1].plan.Optional {
		t.Fatalf("update must wait, optional, for the answer: %+v", got.queue[1])
	}
}

// TestUpdateActionDeclineSkipsAndKeepsAlarm: "no" skips the update (on
// record), saves nothing, and the next run gates again.
func TestUpdateActionDeclineSkipsAndKeepsAlarm(t *testing.T) {
	takeoverFixture(t)
	got := startUpdateAction(t).answer("n").m

	if got.queue[1].status != steps.Skipped || got.screen != screenSummary || got.errs != 0 {
		t.Fatalf("update status=%d screen=%d errs=%d, want skipped/summary/0", got.queue[1].status, got.screen, got.errs)
	}
	if log, _ := os.ReadFile(logPath(logCategoryUpdate)); !strings.Contains(string(log), "SKIP: System updated (declined)") {
		t.Fatalf("update.log should record the declined update:\n%s", log)
	}
	if snap, _ := loadBaseline(); snap["victim"].Maintainer != "bob" {
		t.Fatalf("declining must not record the new maintainer, snapshot = %v", snap)
	}
	if again := startUpdateAction(t).m; again.screen != screenConfirm {
		t.Fatalf("the next run should gate again, screen=%d", again.screen)
	}
}

// TestUpdateActionAcceptRunsAndCommits: "yes" launches update and saves
// the snapshot (logged ACCEPT), so the next run doesn't gate.
func TestUpdateActionAcceptRunsAndCommits(t *testing.T) {
	takeoverFixture(t)
	got := startUpdateAction(t).answer("y").m

	if got.queue[1].status != steps.OK {
		t.Fatalf("update should have run, status=%d", got.queue[1].status)
	}
	if snap, _ := loadBaseline(); snap["victim"].Maintainer != "mallory" {
		t.Fatalf("accepting should record the new maintainer, snapshot = %v", snap)
	}
	if log, _ := os.ReadFile(logPath(logCategoryAudit)); !strings.Contains(string(log), "ACCEPT: AUR maintainer changes accepted") {
		t.Fatalf("audit.log:\n%s", log)
	}
	if again := startUpdateAction(t).m; again.queue[1].plan.Confirm || again.queue[1].status != steps.OK {
		t.Fatalf("an accepted change must not gate again, confirm=%v status=%d", again.queue[1].plan.Confirm, again.queue[1].status)
	}
}

// TestUpdateActionAuditFailureDoesNotGate: an unreachable AUR fails the
// audit step but update still runs, unconfirmed.
func TestUpdateActionAuditFailureDoesNotGate(t *testing.T) {
	auditEnv(t)
	shimPacmanForeign(t, "something\n") // aurRPCURL stays TestMain's closed port
	got := startUpdateAction(t).m

	if got.queue[0].status != steps.Failed || got.errs != 1 {
		t.Fatalf("audit status=%d errs=%d, want failed/1", got.queue[0].status, got.errs)
	}
	if got.queue[1].plan.Confirm || got.queue[1].status != steps.OK {
		t.Fatalf("a failed audit must not gate update, confirm=%v status=%d", got.queue[1].plan.Confirm, got.queue[1].status)
	}
}

// TestUpdateActionDryRunNeverCommits: a dry run audits and gates, but
// accepting saves nothing.
func TestUpdateActionDryRunNeverCommits(t *testing.T) {
	takeoverFixture(t)
	dryRun = true
	defer func() { dryRun = false }()

	gated := startUpdateAction(t)
	if gated.m.screen != screenConfirm {
		t.Fatalf("a dry run should still gate, screen=%d", gated.m.screen)
	}
	gated.answer("y")
	if snap, _ := loadBaseline(); snap["victim"].Maintainer != "bob" {
		t.Fatalf("a dry run must not advance the snapshot, snapshot = %v", snap)
	}
}
