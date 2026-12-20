package tui

import (
	"testing"

	"github.com/Enzord758/archmaid/internal/actions"
)

// TestEngineOptionsHonoursItsDryRun (#348): EngineOptions(dryRun, env) is the
// Session's dry-run flag, as it was before the wiring moved to
// internal/termhost. The move made it read the package's dryRun instead and
// drop the argument, so a caller that asked for a dry run without going
// through Configure first got a Session that runs every step for real.
func TestEngineOptionsHonoursItsDryRun(t *testing.T) {
	old := dryRun
	t.Cleanup(func() { dryRun = old })
	dryRun = false
	env := actions.Env{}
	if o := EngineOptions(true, env); !o.DryRun {
		t.Fatal("EngineOptions(true, ...) built a real Session: the dry-run argument was dropped")
	}
	if o := EngineOptions(true, env); !o.GateAfterAuth {
		t.Error("GateAfterAuth is false: the TUI's password popup can't show a gate (#332)")
	}
	dryRun = true
	if o := EngineOptions(false, env); o.DryRun {
		t.Error("EngineOptions(false, ...) gave a dry Session: the argument decides, as before the move")
	}
}
