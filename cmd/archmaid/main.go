// Command archmaid is a Bubble Tea TUI for Arch Linux maintenance. It drives
// package-cache cleanup, orphan/broken-package handling, log vacuuming, service
// pruning, and system updates from one menu, with live output, in-TUI sudo,
// and a --dryrun mode.
//
// This is a thin main: the command line, the askpass relay, building the
// Session and the Driver, and running the TUI on them. The TUI itself is
// internal/tui, the only package that may import Bubble Tea, lipgloss or
// bubbles (scripts/check.sh, layering).
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/cli"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/health"
	"github.com/Enzord758/archmaid/internal/logstore"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/termhost"
	"github.com/Enzord758/archmaid/internal/tui"
	"github.com/Enzord758/archmaid/internal/version"
)

func main() {
	f, code, start := startup(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	if !start {
		os.Exit(code)
	}
	// Not dumpable from here on: no core file can hold the password typed
	// into the TUI or the CLI. Only now, never in the --askpass relay above,
	// whose /proc the askpass Server must read (termhost.DisableCoreDumps).
	if err := termhost.DisableCoreDumps(); err != nil {
		fmt.Fprintln(os.Stderr, "archmaid: warning: can't turn core dumps off:", err)
	}
	if f.action != "" {
		os.Exit(runCLI(f, os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(runTUI(f))
}

// runTUI opens the TUI, the menu (no action flag).
func runTUI(f flags) int {
	tui.Configure(f.dryRun, f.downloads)

	// A missing piece of the actions' wiring would otherwise panic mid-action.
	env := tui.ActionEnv()
	if err := env.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "archmaid:", err)
		return 1
	}

	srv := tui.StartAskpass() // nil: askpass isn't wired, sudo steps run -n
	defer tui.StopAskpass(srv)

	// The TUI is a front end to the engine: the Driver owns the Session and
	// takes the askpass requests itself.
	var reqs <-chan *privilege.Request
	if srv != nil {
		reqs = srv.Requests()
	}
	drv := tui.NewDriver(engine.New(tui.EngineOptions(f.dryRun, env)), reqs)
	err := tui.Run(drv)
	closeDriver(drv, os.Stderr, closeNotice) // stops what runs and waits for its workers
	// What the Driver reported, then an aborted downloads deletion finishing
	// its current entry and logging what it deleted: don't cut that short.
	tui.Finish(os.Stderr)
	// However the TUI ended: its sudo ticket goes with it (never prompts,
	// never blocks the exit).
	tui.DropSudoTicket(os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

// runCLI runs one action in the terminal (internal/cli) on a Driver built
// by the shared wiring (internal/termhost). The gate is asked before the
// password (GateAfterAuth false), so "no" costs nothing.
func runCLI(f flags, in *os.File, out, errw io.Writer) int {
	h := termhost.New(termhost.Options{GateAfterAuth: false})
	h.Configure(f.dryRun, f.downloads)
	env := h.Env()
	if err := env.Validate(); err != nil {
		fmt.Fprintln(errw, "archmaid:", err)
		return 1
	}
	srv := h.StartAskpass() // nil: askpass isn't wired, sudo steps run -n
	var reqs <-chan *privilege.Request
	if srv != nil {
		reqs = srv.Requests()
	}
	drv := newCLIDriver(h, env, reqs)
	// From the terminal hold to the ticket drop, a late Ctrl+C, a closed
	// terminal or a kill can't end archmaid half way: cli.Run handles them
	// while it runs, and its handlers are gone once it returns. Without this
	// the default action killed the process with the terminal still
	// exclusive (the shell's next sudo or ssh can't open /dev/tty) and the
	// sudo ticket primed. Every step of the wind-down is bounded (the
	// Driver's kill grace, sudo -k's 3 s).
	held := make(chan os.Signal, 3)
	signal.Notify(held, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(held)
	// Step commands may not open the terminal the prompts are read from.
	release := h.HoldTerminal(in)
	// Deferred: a panic in the run still releases the terminal and drops
	// the ticket before it goes on.
	defer func() {
		closeDriver(drv, errw, closeNotice) // stops what runs and waits for its workers
		release()
		h.StopAskpass(srv)
		h.Finish(errw)
		h.DropSudoTicket(errw)
	}()
	return cli.Run(drv, f.action, in, out, cli.Options{
		DryRun: f.dryRun,
		Pause:  f.pause,
		LogDir: func() string { return h.Logs().RunDir() },
	})
}

// closeNotice is how long closing the Driver may take before closeDriver
// says why archmaid hasn't exited yet.
const closeNotice = time.Second

// closeDriver closes drv. When that takes longer than after, it says so on
// w, once: a stopped step is still winding down. Since #352 a stop gives
// the step's sudo (pacman unlocking, or finishing the package it is on) up
// to SudoGrace before the step's own SIGINT and SIGKILL, about 22 s in all
// (pacman unlocking, or finishing a package; the notice stays neutral, the
// step may only have been at a password prompt), and archmaid used to sit silent through it after the TUI or the run had
// ended (#354).
func closeDriver(drv interface{ Close() }, w io.Writer, after time.Duration) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		drv.Close()
	}()
	t := time.NewTimer(after)
	defer t.Stop()
	select {
	case <-done:
		return
	case <-t.C:
	}
	fmt.Fprintln(w, "archmaid: waiting for the stopped step to end…")
	<-done
}

// newCLIDriver builds the Driver an action runs on; a test swaps in the
// stub.
var newCLIDriver = func(h *termhost.Host, env actions.Env, reqs <-chan *privilege.Request) engine.Driver {
	return h.NewDriver(engine.New(h.EngineOptions(env)), reqs)
}

// usage is what --help prints. TestUsageMatchesTheFlags keeps it in step with
// parseArgs.
const usage = `Usage: archmaid [action] [--dryrun] [--pause]
       archmaid -dd [--downloads <folder>] [--dryrun] [--pause]
       archmaid -l [<category>] [--pause]
       archmaid --health-report | --version | --help

A terminal tool for Arch Linux maintenance. With no action flag it opens the
TUI (the menu). With an action flag it runs that menu action straight in the
terminal, line by line, with no TUI: it prints the plan, asks its questions
([y/N], a numbered list, the password without echo), streams the output and
ends with a summary. Only one action per call.

Actions (each one is the menu entry of the same name):
  -fc, --full-cleanup       Full Cleanup: update, caches, orphans, logs, checks
  -u,  --update             look for updates and list them, like apt update;
                            installs nothing and needs no password or terminal.
                            Runs the widget's update check (checkupdates and
                            the AUR helper's query; the system's package
                            database is not touched) and so refreshes the
                            widget's count too. Repositories and AUR only:
                            flatpak, npm and the other updaters have no
                            read-only check yet
  -ug, --upgrade            install the updates: the "Update system" action,
                            like apt upgrade
  -cc, --clear-caches       Clear caches: pick ~/.cache and/or the package cache
  -rp, --repair             Repair broken packages
  -dd, --delete-downloads   Delete old downloads (see --downloads)
  -ds, --disable-services   Disable unused services: pick from a list
  -aa, --aur-audit          Audit AUR packages (read-only report)
  -l,  --log [<category>]   print the newest run's logs, every category with a
                            header, or only <category>; only reads, may be
                            piped (also --log=<category>). Categories:
%s
Options:
  --dryrun                  log what each step would run instead of running
                            it; goes with every action, with the TUI too
                            (with -l it reads the dry-run log)
  --downloads <folder>      the folder -dd (and the TUI's "Delete old
                            downloads") cleans (also --downloads=<folder>)
  -p,  --pause              after the action, print "Press Enter to close" and
                            wait (for a terminal opened just for the run)
  --health-report           run the read-only system health checks, write
                            ~/.local/state/archmaid/health.json (for the desktop
                            widget) and exit; takes no other option
  -h,  --help               show this help and exit
  --version                 print the version and exit

-cc, -ds and -dd ask through their pick or their own question, not a
"Proceed?" gate; -rp asks for the password first, as it needs root to scan. A
dry run still asks the orphan question.

Every action but -u and -l refuses to start unless stdin is a terminal (it
asks questions and may need your password), and exits 2. Ctrl+C asks
"Stop the run?"; a second Ctrl+C at that question stops it.

Exit codes: 0 done, 1 a step failed (or -u's check failed), 2 bad command
line or no terminal, 130 stopped by you.
`

// usageText is usage with the log categories filled in.
func usageText() string { return fmt.Sprintf(usage, categoryHelp()) }

// categoryHelp is the --log category ids, wrapped under the flag's text. The
// old topgrade category is marked so it doesn't look current.
func categoryHelp() string {
	const indent, width = "                            ", 80
	var b strings.Builder
	line := indent
	ids := cli.CategoryIDs()
	for i, id := range ids {
		if id == string(logstore.Topgrade) {
			id += " (old runs, before 1.1)"
		}
		if i < len(ids)-1 {
			id += ","
		}
		if len(line)+len(id)+1 > width && line != indent {
			b.WriteString(strings.TrimRight(line, " ") + "\n")
			line = indent
		}
		line += id + " "
	}
	b.WriteString(strings.TrimRight(line, " ") + "\n")
	return b.String()
}

// errHelp is parseArgs' answer to --help or -h: print usage, exit 0.
var errHelp = errors.New("help requested")

// errVersion is parseArgs' answer to --version: print the version, exit 0.
var errVersion = errors.New("version requested")

// flags is the command line.
type flags struct {
	// action is the menu action to run in the terminal (actions.ID*), or
	// actionUpdateCheck or actionLog, the two read-only ones that run in
	// startup and never on a Driver; "" opens the TUI.
	action       string
	logCat       logstore.Category // -l's category, "" for all
	flagName     string            // the action flag as typed, for messages
	pause        bool
	dryRun       bool
	downloads    string
	healthReport bool
}

// The two actions that are not engine actions: --update only looks (the
// widget's update check), --log only reads.
const (
	actionUpdateCheck = "update-check"
	actionLog         = "log"
)

// actionFlags maps each action flag to its action.
var actionFlags = []struct{ short, long, id string }{
	{"-fc", "--full-cleanup", actions.IDFullCleanup},
	{"-u", "--update", actionUpdateCheck},
	{"-ug", "--upgrade", actions.IDUpdate},
	{"-cc", "--clear-caches", actions.IDClearCaches},
	{"-rp", "--repair", actions.IDRepair},
	{"-dd", "--delete-downloads", actions.IDDownloads},
	{"-ds", "--disable-services", actions.IDServices},
	{"-aa", "--aur-audit", actions.IDAURAudit},
	{"-l", "--log", actionLog},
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

// Seams for the tests: the terminal check, the state folder --log reads
// and the update check script --update runs ("" is the real one).
var (
	stdinIsTerminal = func() bool { return cli.FileTTY(os.Stdin) != nil }
	logStateDir     = ""
	updateScript    = ""
)

// startup is everything main does before the TUI or the CLI run: the askpass
// relay, the command line, the read-only commands (--health-report, -u, -l,
// which run here and return start=false with their exit code) and the
// refusal of an action without a terminal. It returns start=false with the
// exit code when the process must stop there. Apart from --health-report
// (health.json) and -u (updates-cache.json, through the widget's check) it
// writes nothing under the state dir and deletes nothing: history is only
// rotated when a real run writes its first log entry (see internal/tui's
// logKeepRuns), so --help, a bad flag, the askpass relay, -l or a dry run
// leave ~/.local/state/archmaid as they found it.
func startup(args []string, stdin io.Reader, stdout, stderr io.Writer) (f flags, code int, start bool) {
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
		fmt.Fprint(stdout, usageText())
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
	switch {
	case f.healthReport:
		return flags{}, runHealthReport(stderr), false
	case f.action == actionLog:
		code = cli.Log(stdout, stderr, logStateDir, f.dryRun, f.logCat)
		pauseAfter(f, stdin, stdout)
		return flags{}, code, false
	case f.action == actionUpdateCheck:
		code = cli.Update(stdout, stderr, cli.UpdateOptions{Script: updateScript, StateDir: logStateDir})
		pauseAfter(f, stdin, stdout)
		return flags{}, code, false
	case f.action != "" && !stdinIsTerminal():
		fmt.Fprintf(stderr, "archmaid: %s asks questions and may need your password, so it needs a terminal "+
			"(stdin is not one) and was not started.\n", f.flagName)
		fmt.Fprintln(stderr, "Run it from a terminal. Only -u (look for updates) and -l (print the logs) work without one.")
		pauseAfter(f, stdin, stdout)
		return flags{}, 2, false
	}
	return f, 0, true
}

// pauseAfter is -p for the commands that end in startup.
func pauseAfter(f flags, stdin io.Reader, stdout io.Writer) {
	if !f.pause {
		return
	}
	fmt.Fprintln(stdout, "Press Enter to close")
	bufio.NewReader(stdin).ReadString('\n')
}

// parseArgs reads the command line. Each action has its own flag (see
// actionFlags; a short one like -fc is one token, never -f and -c combined)
// and only one action may be given (the same one twice is harmless).
// -l takes an optional category, as the next argument when that does not
// start with "-", or as --log=<category>. --dryrun and --pause go with every
// action; --pause needs one; --downloads <dir> goes with -dd (or no action,
// the TUI). --help and -h return errHelp, --version errVersion. Anything
// else is an error: an ignored typo used to start the TUI, and a mistyped
// --dryrun would make that a real run.
//
// A --downloads value starting with "-" is refused rather than taken as the
// folder: in `archmaid --downloads --dryrun` the user meant two flags, and
// swallowing --dryrun as a folder name would turn a dry run into a real one.
func parseArgs(args []string) (flags, error) {
	var f flags
	setAction := func(name, id string) error {
		if f.action != "" && f.action != id {
			return fmt.Errorf("%s and %s are two actions; give one per call", f.flagName, name)
		}
		if f.action == "" {
			f.flagName = name
		}
		f.action = id
		return nil
	}
args:
	for i := 0; i < len(args); i++ {
		a := args[i]
		for _, af := range actionFlags {
			switch {
			case a == af.short || a == af.long:
				if err := setAction(a, af.id); err != nil {
					return flags{}, err
				}
				if af.id != actionLog {
					continue args
				}
				// -l takes a category if the next argument is not an option.
				if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					i++
					if err := setLogCat(&f, args[i]); err != nil {
						return flags{}, err
					}
				}
				continue args
			case af.id == actionLog && strings.HasPrefix(a, af.long+"="):
				if err := setAction(af.long, af.id); err != nil {
					return flags{}, err
				}
				if err := setLogCat(&f, strings.TrimPrefix(a, af.long+"=")); err != nil {
					return flags{}, err
				}
				continue args
			}
		}
		switch {
		case a == "--dryrun":
			f.dryRun = true
		case a == "-p" || a == "--pause":
			f.pause = true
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
	switch {
	case f.healthReport && (f.dryRun || f.action != "" || f.downloads != "" || f.pause):
		return flags{}, errors.New("--health-report takes no other option")
	case f.downloads != "" && f.action != "" && f.action != actions.IDDownloads:
		return flags{}, fmt.Errorf("--downloads goes with -dd (or the TUI), not with %s", f.flagName)
	case f.pause && f.action == "" && !f.healthReport:
		return flags{}, errors.New("--pause needs an action (the TUI has no use for it)")
	}
	return f, nil
}

// setLogCat reads -l's category.
func setLogCat(f *flags, id string) error {
	c, err := cli.ParseCategory(id)
	if err != nil {
		return err
	}
	f.logCat = c
	return nil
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
