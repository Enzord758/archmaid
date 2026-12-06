// Command archmaid is a Bubble Tea TUI for Arch Linux maintenance. It drives
// package-cache cleanup, orphan/broken-package handling, log vacuuming, service
// pruning, and topgrade updates from one menu, with live output, in-TUI sudo,
// and a --dryrun mode.
//
// This is a thin main: the command line, the askpass relay, building the
// Session and the Driver, and running the TUI on them. The TUI itself is
// internal/tui, the only package that may import Bubble Tea, lipgloss or
// bubbles (scripts/check.sh, layering).
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/health"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/tui"
	"github.com/Enzord758/archmaid/internal/version"
)

func main() {
	f, code, start := startup(os.Args[1:], os.Stdout, os.Stderr)
	if !start {
		os.Exit(code)
	}
	// Not dumpable from here on: no core file can hold the password typed
	// into the TUI. Only now, never in the --askpass relay above, whose
	// /proc the askpass Server must read (tui.DisableCoreDumps).
	if err := tui.DisableCoreDumps(); err != nil {
		fmt.Fprintln(os.Stderr, "archmaid: warning: can't turn core dumps off:", err)
	}
	tui.Configure(f.dryRun, f.downloads)
	tui.StartFullCleanup(f.fullCleanup)

	// A missing piece of the actions' wiring would otherwise panic mid-action.
	env := tui.ActionEnv()
	env.TopgradeVersion = actions.NewTopgradeVersion() // only the binary asks topgrade; tests leave it nil
	if err := env.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "archmaid:", err)
		os.Exit(1)
	}

	srv := tui.StartAskpass() // nil: askpass isn't wired, sudo steps run -n
	defer tui.StopAskpass(srv)

	// The TUI is a front end to the engine: the Driver owns the Session and
	// takes the askpass requests itself.
	var reqs <-chan *privilege.Request
	if srv != nil {
		reqs = srv.Requests()
	}
	drv := tui.NewDriver(engine.New(engine.Options{DryRun: f.dryRun, Env: env}), reqs)
	err := tui.Run(drv)
	drv.Close() // stops what runs and waits for its workers
	// What the Driver reported, then an aborted downloads deletion finishing
	// its current entry and logging what it deleted: don't cut that short.
	tui.Finish(os.Stderr)
	// However the TUI ended: its sudo ticket goes with it (never prompts,
	// never blocks the exit).
	tui.DropSudoTicket(os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		tui.StopAskpass(srv) // os.Exit skips the defer: remove the socket and wrapper
		os.Exit(1)
	}
}

// usage is what --help prints.
const usage = `Usage: archmaid [-fc] [--dryrun] [--downloads <folder>] | --health-report | --version

A terminal UI for Arch Linux maintenance.

Options:
  -fc, --full-cleanup   open Full Cleanup straight away (asks before anything runs)
  --dryrun              log what each step would run instead of running it
  --downloads <folder>  the folder "Delete old downloads" cleans
                        (also --downloads=<folder>)
  --health-report       run the read-only system health checks, write
                        ~/.local/state/archmaid/health.json (for the desktop
                        widget) and exit; starts no TUI, needs no terminal
  -h, --help            show this help and exit
  --version             print the version and exit
`

// errHelp is parseArgs' answer to --help or -h: print usage, exit 0.
var errHelp = errors.New("help requested")

// errVersion is parseArgs' answer to --version: print the version, exit 0.
var errVersion = errors.New("version requested")

// flags is the command line: --dryrun, --downloads' folder ("" for none),
// -fc / --full-cleanup and --health-report.
type flags struct {
	fullCleanup  bool
	dryRun       bool
	downloads    string
	healthReport bool
}

// healthDeps are the seams --health-report runs the checks with; a test swaps
// them for fakes (the real ones reach systemctl, the network and the state dir).
var healthDeps = health.DefaultDeps

// healthStateDir is where health.json goes ("" is archmaid's state dir).
var healthStateDir = ""

// runHealthReport is --health-report: the read-only checks (the same caches
// and ignore list as the GUI), health.json written atomically, no TUI. It
// returns 0 when the file was written and 1 when it could not be.
func runHealthReport(stderr io.Writer) int {
	r := health.Run(context.Background(), healthDeps())
	if err := health.WriteReportFile(healthStateDir, r); err != nil {
		fmt.Fprintln(stderr, "archmaid: --health-report:", err)
		return 1
	}
	return 0
}

// startup is everything main does before the TUI: the askpass relay, the
// command line and --health-report (which writes health.json and nothing
// else). It returns start=false with the exit code when the process
// must stop there. Apart from --health-report it writes nothing under the state dir and deletes nothing:
// history is only rotated when a real run writes its first log entry (see
// internal/tui's logKeepRuns), so --help, a bad flag, the askpass relay or a
// dry run leave ~/.local/state/archmaid as they found it.
func startup(args []string, stdout, stderr io.Writer) (f flags, code int, start bool) {
	// SUDO_ASKPASS helper mode: sudo runs the wrapper, which execs us with
	// --askpass <sock> [prompt]. Relay to the running TUI and exit.
	if len(args) >= 2 && args[0] == "--askpass" {
		prompt := ""
		if len(args) >= 3 {
			prompt = args[2]
		}
		return flags{}, privilege.RunClient(args[1], prompt), false
	}

	f, err := parseArgs(args)
	switch {
	case errors.Is(err, errHelp):
		fmt.Fprint(stdout, usage)
		return flags{}, 0, false
	case errors.Is(err, errVersion):
		// Like --help: nothing is read or written, only printed.
		fmt.Fprintln(stdout, "archmaid", version.String())
		return flags{}, 0, false
	case err != nil:
		fmt.Fprintln(stderr, "archmaid:", err)
		fmt.Fprintln(stderr, "Try 'archmaid --help'.")
		return flags{}, 2, false
	}
	if f.healthReport {
		return flags{}, runHealthReport(stderr), false
	}
	return f, 0, true
}

// parseArgs reads the command-line flags: --dryrun, -fc / --full-cleanup
// (open Full Cleanup's gate at start-up; repeating it is harmless), and --downloads <dir>
// (or --downloads=<dir>), the folder "Delete old downloads" cleans. --help
// and -h return errHelp. Anything else is an error: an ignored typo used to
// start the TUI, and a mistyped --dryrun would make that a real run.
//
// A --downloads value starting with "-" is refused rather than taken as the
// folder: in `archmaid --downloads --dryrun` the user meant two flags, and
// swallowing --dryrun as a folder name would turn a dry run into a real one.
func parseArgs(args []string) (flags, error) {
	var f flags
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--dryrun":
			f.dryRun = true
		case a == "-fc" || a == "--full-cleanup":
			// One token, not -f and -c combined: both alone stay unknown.
			f.fullCleanup = true
		case a == "--downloads":
			if i+1 >= len(args) {
				return flags{}, errors.New("--downloads needs a folder")
			}
			i++
			if err := checkDownloadsFlag(args[i]); err != nil {
				return flags{}, err
			}
			f.downloads = args[i]
		case strings.HasPrefix(a, "--downloads="):
			v := strings.TrimPrefix(a, "--downloads=")
			if err := checkDownloadsFlag(v); err != nil {
				return flags{}, err
			}
			f.downloads = v
		case a == "--health-report":
			f.healthReport = true
		case a == "--help" || a == "-h":
			return flags{}, errHelp
		case a == "--version":
			return flags{}, errVersion
		case strings.HasPrefix(a, "-"):
			return flags{}, fmt.Errorf("unknown option %q", a)
		default:
			return flags{}, fmt.Errorf("unexpected argument %q", a)
		}
	}
	if f.healthReport && (f.dryRun || f.fullCleanup || f.downloads != "") {
		return flags{}, errors.New("--health-report takes no other option")
	}
	return f, nil
}

// checkDownloadsFlag vets --downloads' folder.
func checkDownloadsFlag(v string) error {
	switch {
	case v == "":
		return errors.New("--downloads needs a folder")
	case strings.HasPrefix(v, "-"):
		return fmt.Errorf("--downloads needs a folder, not the option %q "+
			"(write a folder whose name starts with \"-\" as %q)", v, "./"+v)
	}
	return nil
}
