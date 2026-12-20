// Package termhost is what a terminal front end needs around the engine,
// whatever it draws with: the command line's settings (dry run, downloads
// folder), the actions.Env, the engine.Options, the askpass server with its
// sudo wrapper, the real Driver, the hold on the terminal (internal/ttyguard,
// with the answer the flatpak updater's TTYHeld reads), the sudo-ticket drop,
// the core-dump guard and the exit-time Finish (the Driver's reports and the
// wait for a downloads deletion).
//
// The Bubble Tea front end (internal/tui) and the line-based one
// (internal/cli) both build a Host and call the same methods in the same
// order, so they cannot drift apart on what a step gets (env, askpass, sudo
// wrapper, deny dir, terminal hold). It is the one place the process-wide
// state of that wiring lives, as fields of a Host, not package globals.
//
// Why not internal/frontend: frontend is the stateless glue the TUI and the
// GUI share (audit, downloads delete step, Glue.Env). A Host is a terminal
// process's own state (the controlling tty, stderr reports, sudo -k, the
// askpass server it starts), which the GUI neither has nor wants. termhost
// builds on frontend and is UI-free: neither charmbracelet nor gotk4 may be
// among its dependencies (scripts/check.sh, layering).
//
// Goroutines: build and configure a Host, StartAskpass and NewDriver on
// main's goroutine before the front end starts; Stop on it after the Driver
// is closed. The seams the actions read later (HelperSudo, HelperNoAskpass,
// TTYHeld, Downloads) are read from the Driver's goroutines, after that setup.
package termhost

import (
	"context"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/audit"
	"github.com/Enzord758/archmaid/internal/downloads"
	"github.com/Enzord758/archmaid/internal/driver"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/frontend"
	"github.com/Enzord758/archmaid/internal/logstore"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/report"
	"github.com/Enzord758/archmaid/internal/ttyguard"
)

// Settings is what the command line (and the test seams) decide. The zero
// value is the real thing: no downloads folder, real clocks, endpoints and
// timings.
type Settings struct {
	// DryRun is --dryrun: mutating commands are logged, not executed.
	DryRun bool
	// Downloads is --downloads' folder, "" for none (discovery decides).
	Downloads string

	// The rest are seams for tests; zero values are the defaults.

	// DownloadsNow is the clock of the downloads age check (default time.Now).
	DownloadsNow func() time.Time
	// DownloadsEntryHook runs before each downloads entry is handled.
	DownloadsEntryHook func(name string)
	// AuditRPCURL is the AUR RPC endpoint (default audit.DefaultRPCURL).
	AuditRPCURL string
	// AuditDeadline bounds a whole audit (default audit.DefaultDeadline).
	AuditDeadline time.Duration
	// RepairWorkers is how many `pacman -Qkq` Repair's scan runs side by side
	// (default actions.DefaultRepairWorkers).
	RepairWorkers int
	// KillGrace is how long a stopped child gets to honour SIGINT (default 5 s).
	KillGrace time.Duration
	// WaitDelay is how long a step's pipe is read after its child exited
	// (default 2 s).
	WaitDelay time.Duration
}

// Options builds a Host.
type Options struct {
	// Settings are the command line's settings, fixed for the Host's life.
	Settings Settings
	// Live, when set, is read at every use instead of Settings: a front end
	// whose settings are package variables (the TUI's, which its tests move)
	// gives the current ones each time, as it always did.
	Live func() Settings

	// GateAfterAuth is engine.Options.GateAfterAuth: ask a gated action's
	// confirm (Update system, Full Cleanup) after the password, not with it.
	// True when the front end's password prompt cannot show the gate's
	// question (#332).
	GateAfterAuth bool

	// Logs is the log store; nil makes one the Host keeps (a fresh run
	// directory, the real rotation), rebuilt only if DryRun changes.
	Logs func() *logstore.Store
	// Render draws the menu audit's report; nil is plain text.
	Render func(audit.Result) string
	// Deletions counts downloads deletions in flight; nil is the Host's own.
	Deletions *frontend.Deletions

	// RunReport is driver.Deps.RunReport's source (nil: report.DefaultConfig).
	RunReport func() *report.Config
	// RefreshUpdates is driver.Deps.RefreshUpdates (nil: driver.RefreshUpdates).
	RefreshUpdates func(ctx context.Context) error

	// ControllingTTY is the path a child opens its controlling terminal
	// through (default /dev/tty); a seam for tests.
	ControllingTTY string
}

// Host is a terminal front end's wiring of the engine. Build one with New.
type Host struct {
	opts Options

	// askpass wiring, set by StartAskpass and cleared by StopAskpass.
	wrapper, sudoDir string
	deny             *privilege.DenyDir

	hold    atomic.Pointer[ttyguard.Guard]
	reports Reports
	dels    *frontend.Deletions

	logMu  sync.Mutex
	logs   *logstore.Store
	logDry bool
}

// New is a Host for o.
func New(o Options) *Host {
	h := &Host{opts: o, dels: o.Deletions}
	if h.dels == nil {
		h.dels = new(frontend.Deletions)
	}
	if o.ControllingTTY == "" {
		h.opts.ControllingTTY = "/dev/tty"
	}
	return h
}

// Settings is the settings now in force.
func (h *Host) Settings() Settings {
	if h.opts.Live != nil {
		return h.opts.Live()
	}
	return h.opts.Settings
}

// Configure replaces the fixed settings: --dryrun and --downloads' folder
// ("" for none), the way the TUI's Configure does. Call it before anything
// else, on main's goroutine. A Host built with Live takes its settings from
// Live only, so Configure on one panics: a dry run asked for there would
// otherwise be a real run (#348).
func (h *Host) Configure(dry bool, downloads string) {
	if h.opts.Live != nil {
		panic("termhost: Configure on a Host built with Live: set the settings Live returns")
	}
	h.opts.Settings.DryRun, h.opts.Settings.Downloads = dry, downloads
}

// DryRun reports whether this is a dry run.
func (h *Host) DryRun() bool { return h.Settings().DryRun }

// Logs is the process's log store.
func (h *Host) Logs() *logstore.Store {
	if h.opts.Logs != nil {
		return h.opts.Logs()
	}
	dry := h.DryRun()
	h.logMu.Lock()
	defer h.logMu.Unlock()
	if h.logs == nil || h.logDry != dry {
		h.logs = logstore.New(logstore.Options{DryRun: dry, Fresh: true, KeepRuns: logstore.KeepRuns})
		h.logDry = dry
	}
	return h.logs
}

// Deletions is the count of downloads deletions in flight.
func (h *Host) Deletions() *frontend.Deletions { return h.dels }

// AuditConfig is every setting an audit reads, from the Settings and the log
// store. Call it on main's goroutine or the Driver's loop, before the audit
// goes off on its own.
func (h *Host) AuditConfig() audit.Config {
	s := h.Settings()
	return frontend.AuditConfig(h.Logs(), frontend.AuditOptions{
		RPCURL: s.AuditRPCURL, Deadline: s.AuditDeadline, DryRun: s.DryRun,
	})
}

// Prefetch is driver.Deps.Prefetch: the AUR audit's lookup, nil for any
// other name.
func (h *Host) Prefetch(name string) driver.Prefetch {
	return frontend.Prefetcher(h.AuditConfig)(name)
}

// DownloadsOptions gathers the process state the downloads package takes as
// values. It is read when a discovery or step runs, so settings set later
// still count.
func (h *Host) DownloadsOptions() downloads.Options {
	s := h.Settings()
	o := frontend.DownloadsOptions(s.Downloads, s.DryRun)
	o.Now, o.EntryHook = s.DownloadsNow, s.DownloadsEntryHook
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

// Env is what the actions get from a terminal front end: the run's flags,
// LookPath, the sudo wrapper the AUR helper is pinned to (HelperSudo), whether
// askpass is unwired (HelperNoAskpass), the updaters with the terminal-held
// answer and the deny dir (UpdaterSource), and the audit and downloads glue.
// The caller builds the Session with it and checks it with Validate.
//
// What it reads when: here, DryRun, RepairWorkers, the menu audit's config
// and the log store (captured); when the Session builds a queue, on the
// Driver's loop, the audit step's config; when a discovery or the delete
// step runs, on a Driver worker, DownloadsOptions (so --downloads, $HOME and
// the seams are read then); the askpass wiring and the terminal hold when an
// updater or the helper step is built.
func (h *Host) Env() actions.Env {
	s := h.Settings()
	workers := s.RepairWorkers
	if workers == 0 {
		workers = actions.DefaultRepairWorkers
	}
	return frontend.Glue{
		AuditConfig: h.AuditConfig,
		Render:      h.opts.Render,
		Downloads:   h.DownloadsOptions,
		Store:       h.Logs(),
		Deletions:   h.dels,
	}.Env(actions.Env{
		DryRun:          s.DryRun,
		LookPath:        exec.LookPath,
		HelperSudo:      h.helperSudo,
		HelperNoAskpass: func() bool { return h.wrapper == "" },
		Updaters:        &actions.UpdaterSource{TTYHeld: h.TerminalHeld, UserEnv: h.UserEnv},
		RepairWorkers:   workers,
	})
}

// EngineOptions is how a front end builds its Session: env (from Env, or a
// test's) with the dry-run flag and the Host's GateAfterAuth.
func (h *Host) EngineOptions(env actions.Env) engine.Options {
	return engine.Options{DryRun: h.DryRun(), Env: env, GateAfterAuth: h.opts.GateAfterAuth}
}
