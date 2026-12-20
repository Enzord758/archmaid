package tui

import (
	"io"
	"time"

	"github.com/Enzord758/archmaid/internal/audit"
	"github.com/Enzord758/archmaid/internal/downloads"
	"github.com/Enzord758/archmaid/internal/driver"
	"github.com/Enzord758/archmaid/internal/frontend"
	"github.com/Enzord758/archmaid/internal/termhost"
)

// ── the TUI's settings for the front-end glue ────────────────────────────────
//
// The audit and downloads glue every front end shares lives in
// internal/frontend. This file holds what is the TUI's own: the command
// line and the test seams it is configured from (package vars that only
// main, before the program starts, and tests set), and the wait for an
// aborted deletion before the process exits.

// aurRPCURL is the AUR RPC endpoint. A var so tests can point it at an
// httptest server.
var aurRPCURL = audit.DefaultRPCURL

// auditDeadline bounds a whole audit (see audit.Config.Deadline). A var so
// tests can shrink it.
var auditDeadline = audit.DefaultDeadline

// settings is what the shared host reads, from the package vars above and
// in log.go, tasks.go and adapter.go, at every use (termhost.Options.Live):
// tests and main change those vars, and what reads them later sees the
// change.
func settings() termhost.Settings {
	return termhost.Settings{
		DryRun: dryRun, Downloads: downloadsFlag,
		DownloadsNow: downloadsNow, DownloadsEntryHook: downloadsEntryHook,
		AuditRPCURL: aurRPCURL, AuditDeadline: auditDeadline,
		RepairWorkers: repairScanWorkers,
		KillGrace:     sigkillGrace, WaitDelay: stepWaitDelay,
	}
}

// host is the front-end wiring shared with the line CLI: env, askpass, the
// Driver, the terminal hold, the ticket drop and Finish (internal/termhost).
// GateAfterAuth: the password popup cannot show a gated action's question
// (#332).
var host = termhost.New(termhost.Options{
	Live:          settings,
	GateAfterAuth: true,
	Logs:          logs,
	Render:        renderAudit,
	Deletions:     &downloadsRunning,
})

// currentAuditConfig is every setting an audit reads: see
// termhost.Host.AuditConfig. It is called before the program starts
// (actionEnv, for the menu audit) or on the Driver's loop (the audit step
// when a queue is built, the prefetch), before the audit goes off on its own,
// so the audit never reads those vars while something else (a test, mostly)
// changes them.
func currentAuditConfig() audit.Config { return host.AuditConfig() }

// startPrefetch starts the prefetch named name (driver.Deps.Prefetch): the
// AUR audit's lookup, so it runs behind the password prompt or the gate;
// nil for a name the TUI doesn't know.
func startPrefetch(name string) driver.Prefetch { return host.Prefetch(name) }

// downloadsFlag is set by --downloads <dir>. It overrides discovery and may
// point outside $HOME (a data disk), but never at a home folder, an ancestor
// of one, or /.
var downloadsFlag string

// downloadsNow is the clock for the age check: a seam for tests, which can't
// set ctimes and instead move "now".
var downloadsNow = time.Now

// downloadsEntryHook, if set, runs before each entry is handled (before the
// abort check): a seam for tests to abort mid-deletion.
var downloadsEntryHook func(name string)

// downloadsOptions gathers the process state the downloads package takes as
// values; read when a discovery or step runs.
func downloadsOptions() downloads.Options { return host.DownloadsOptions() }

// downloadsRunning counts deletions (and their pending abort records) still
// in flight, so main can let them finish before the process exits.
var downloadsRunning frontend.Deletions

// waitForDownloads blocks until no deletion is in flight (see
// termhost.Host.WaitDownloads).
func waitForDownloads(w io.Writer) { host.WaitDownloads(w) }
