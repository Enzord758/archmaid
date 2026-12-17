package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/steps"
	"github.com/charmbracelet/bubbles/spinner"
)

// These tests close spots that were once untested (see TESTING.md → Coverage map).

// ── password masking (rendered, not just configured) ───────────────────────────

// TestPasswordInputIsMasked: typed characters render as the mask glyph, never as
// cleartext.
func TestPasswordInputIsMasked(t *testing.T) {
	m := fixedModel()
	m.screen = screenPassword
	m.password.Focus()
	for _, r := range "secret" {
		m = update(m, key(string(r)))
	}

	view := m.viewPassword()
	if strings.Contains(view, "secret") {
		t.Fatal("password rendered in cleartext")
	}
	if !strings.Contains(view, strings.Repeat("•", 6)) {
		t.Fatalf("expected 6 mask glyphs, got:\n%s", view)
	}
}

// ── running-screen checklist (spinner pinned for determinism) ───────────────────

// TestChecklistRendersAllStatuses: every step status renders its expected glyph
// and label. The spinner is pinned to a single frame so the running row is
// deterministic.
func TestChecklistRendersAllStatuses(t *testing.T) {
	m := fixedModel()
	m.spinner.Spinner = spinner.Spinner{Frames: []string{"*"}, FPS: time.Second}
	m.queue = []stepState{
		{step: steps.Step{Title: "run", LogLabel: "run"}, status: steps.Running},
		{step: steps.Step{Title: "ok", LogLabel: "did ok"}, status: steps.OK},
		{step: steps.Step{Title: "boom", LogLabel: "boom"}, status: steps.Failed},
		{step: steps.Step{Title: "skip", LogLabel: "skip"}, status: steps.Skipped},
		{step: steps.Step{Title: "pend", LogLabel: "pend"}, status: steps.Pending},
	}

	out := m.checklist()
	for _, want := range []string{
		"* run",
		"✔ did ok",
		"✖ boom failed",
		"– skip (skipped)",
		"○ pend",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("checklist missing %q, got:\n%s", want, out)
		}
	}
}

// TestChecklistShowsTheSkipReason: a step that ended Skipped at run time
// (steps.Result.Skip) shows why after "skipped"; a declined one has no reason.
func TestChecklistShowsTheSkipReason(t *testing.T) {
	m := fixedModel()
	m.queue = []stepState{
		{step: steps.Step{Title: "flatpak", LogLabel: "flatpak"}, status: steps.Skipped, reason: "flatpak is not installed"},
		{step: steps.Step{Title: "declined", LogLabel: "declined"}, status: steps.Skipped},
	}
	out := m.checklist()
	for _, want := range []string{"– flatpak (skipped: flatpak is not installed)", "– declined (skipped)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("checklist missing %q, got:\n%s", want, out)
		}
	}
}

// ── system status / refresh wiring ──────────────────────────────────────────────

// TestSystemStatusFormat: the status line always carries its three labels,
// regardless of the machine's actual df/free/du output.
func TestSystemStatusFormat(t *testing.T) {
	s := systemStatus()
	for _, want := range []string{"Free:", "RAM avail:", "Cache:"} {
		if !strings.Contains(s, want) {
			t.Fatalf("status %q missing %q", s, want)
		}
	}
}

// TestStatusMsgUpdatesHeader: a statusMsg refreshes m.status (and schedules the
// next tick).
func TestStatusMsgUpdatesHeader(t *testing.T) {
	m := fixedModel()
	next, cmd := m.Update(statusMsg("pinned value"))
	got := next.(model)
	if got.status != "pinned value" {
		t.Fatalf("status = %q, want pinned value", got.status)
	}
	if cmd == nil {
		t.Fatal("expected a follow-up tick cmd")
	}
}

// ── summary messages for every outcome ──────────────────────────────────────────

// TestSummaryMessages: the summary line distinguishes success, failures, skips,
// their combination, and an aborted queue (finding 1 & 2's user-facing result).
func TestSummaryMessages(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*model)
		want  string
	}{
		{"success", func(m *model) {}, "completed successfully"},
		{"issues", func(m *model) { m.errs = 2 }, "2 issue(s)"},
		{"skipped", func(m *model) { m.skipped = 3 }, "3 step(s) skipped"},
		{"issues+skipped", func(m *model) { m.errs = 1; m.skipped = 2 }, "1 issue(s), 2 skipped"},
		{"aborted", func(m *model) { m.aborted = true }, "Aborted"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := fixedModel()
			c.setup(&m)
			out := m.viewSummary()
			if !strings.Contains(out, c.want) {
				t.Fatalf("summary missing %q, got:\n%s", c.want, out)
			}
		})
	}
}
