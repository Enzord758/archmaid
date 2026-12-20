package tui

import (
	"time"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/steps"
)

// stepState is a step of the checklist: as the engine planned it, and its
// live status.
type stepState struct {
	step   steps.Step // the plan as the checklist and confirms read it (planned)
	status steps.Status
	plan   engine.PlanStep
	// reason is why a step that ran ended Skipped (steps.Result.Skip), shown
	// after "skipped" in the checklist; "" for every other step.
	reason string
}

// stepWaitDelay is how long a step's output pipe is still read after its
// child has exited (driver.Deps.WaitDelay): something the child left
// running in the background can't keep the finished step "running". A var
// so tests can shrink it.
var stepWaitDelay = 2 * time.Second

// sigkillGrace is how long a stopped child gets to honour SIGINT before it
// is killed (driver.Deps.KillGrace). A var so tests can shrink it.
var sigkillGrace = 5 * time.Second

// ── actions ──────────────────────────────────────────────────────────────────
//
// The menu and its queues are data in internal/actions; the engine runs
// them (adapter.go).

// repairScanWorkers is how many `pacman -Qkq` Repair's user-level scan runs
// side by side (actions.Env.RepairWorkers). A variable so tests can pin the
// chunking.
var repairScanWorkers = actions.DefaultRepairWorkers

// actionEnv is what the actions get from the TUI: termhost.Host.Env on the
// TUI's settings (glue.go). main builds the Session with it, before the
// program starts. See termhost.Host.Env for what it reads when.
func actionEnv() actions.Env { return host.Env() }
