// Package tui is archmaid's terminal front end: a Bubble Tea model on an
// engine.Driver, with its view, styles and what the actions get from it:
// the shared audit and downloads glue (internal/frontend) on the TUI's
// settings, the log store, and sudo with the askpass wrapper. It is the
// only package that may import Bubble Tea,
// lipgloss or bubbles (scripts/check.sh, layering); cmd/archmaid is a thin
// main around the functions in this file.
package tui

import (
	"io"
	"os"
	"os/signal"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/termhost"
)

// Configure applies the command line: --dryrun and --downloads' folder
// ("" for none). Call it on main's goroutine before anything else here.
func Configure(dry bool, downloads string) {
	dryRun, downloadsFlag = dry, downloads
}

// The rest of this file forwards to the shared host (internal/termhost) with
// the TUI's settings (glue.go).

// StartFullCleanup makes the TUI open Full Cleanup at once (-fc,
// --full-cleanup), as if it had been picked in the menu: its gate shows first
// and nothing runs before the user answers. Declining lands on the menu. Call
// it with Configure, before Run.
func StartFullCleanup(on bool) {
	startAction = ""
	if on {
		startAction = actions.IDFullCleanup
	}
}

// startAction is the menu action Init starts at once ("" for none).
var startAction string

// ActionEnv is what the actions get from the TUI; main builds the Session
// with it and checks it with Validate. See actionEnv for what it reads when.
func ActionEnv() actions.Env { return actionEnv() }

// EngineOptions is how main builds the TUI's Session. GateAfterAuth: the
// password popup cannot show a gated action's question, so Update system and
// Full Cleanup ask their confirm after the password as they do with a cached
// sudo ticket (#332). dryRun is the Session's dry-run flag, whatever the
// package's settings say (#348: main passes the --dryrun it gave Configure).
func EngineOptions(dryRun bool, env actions.Env) engine.Options {
	o := host.EngineOptions(env)
	o.DryRun = dryRun
	return o
}

// StartAskpass starts the session's askpass Server and wires its wrapper
// up for the sudo steps; nil when askpass can't be wired up (sudo steps
// then run -n). Stop it with StopAskpass after the Driver is closed.
func StartAskpass() *privilege.Server { return startAskpassServer() }

// StopAskpass closes s and unwires its wrapper; nil is a no-op.
func StopAskpass(s *privilege.Server) { stopAskpassServer(s) }

// NewDriver builds the Driver the binary runs on, around s; askpass is the
// askpass Server's requests, nil when it isn't wired up. Call it after
// Configure and StartAskpass, before Run.
func NewDriver(s *engine.Session, askpass <-chan *privilege.Request) engine.Driver {
	return newDriver(s, askpass)
}

// Run runs the TUI on drv, on the alt screen, until the user quits. It
// doesn't close drv: main does, then calls Finish.
//
// While it runs, the terminal it reads keys from (stdin) is held exclusive
// (internal/ttyguard): a step's child that opens /dev/tty — git or ssh
// asking for credentials — is refused instead of reading the same keys as
// the TUI. Bubble Tea reads stdin, which is already open; with a stdin that
// isn't a terminal Bubble Tea opens /dev/tty itself, and nothing is held.
func Run(drv engine.Driver) error {
	defer host.HoldTerminal(os.Stdin)()
	m := initialModel()
	m.eng = newEngineState(drv)
	p := tea.NewProgram(m, tea.WithAltScreen())
	go forwardEvents(drv.Events(), p.Send)
	// Bubble Tea ends the program on SIGINT and SIGTERM; SIGHUP (the
	// terminal closing, or a kill -HUP) quits it too, instead of killing
	// the process, so main's exit path (Finish, DropSudoTicket) still runs.
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer func() {
		signal.Stop(hup) // first: no signal is sent on the closed channel
		close(hup)
	}()
	go func() {
		if _, ok := <-hup; ok {
			p.Quit()
		}
	}()
	_, err := p.Run()
	return err
}

// DropSudoTicket runs `sudo -k` once the TUI is done, however it ended, so
// the ticket it primed doesn't outlive it (termhost.Host.DropSudoTicket).
func DropSudoTicket(w io.Writer) { host.DropSudoTicket(w) }

// DisableCoreDumps marks the process non-dumpable (termhost.DisableCoreDumps):
// main calls it once it knows it runs the TUI, never in the --askpass relay.
func DisableCoreDumps() error { return termhost.DisableCoreDumps() }

// Finish runs once the program has ended and the Driver is closed: it
// writes what the Driver reported to w, then waits for an aborted downloads
// deletion to finish (termhost.Host.Finish).
func Finish(w io.Writer) { host.Finish(w) }
