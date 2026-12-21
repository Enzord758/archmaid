package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/steps"
)

// Exit codes of Run.
const (
	ExitOK      = 0
	ExitFailed  = 1   // a step failed, or the run could not be completed
	ExitUsage   = 2   // the command line (main's, not Run's)
	ExitAborted = 130 // the user stopped the run
)

// RootWarning is what the stop question says while a root step runs; it is
// the TUI's wording (v1.3, #342).
const RootWarning = "pacman is still working. Stopping now can leave the package database locked or a package half-installed."

// Options configure Run. The zero value is the real thing.
type Options struct {
	// DryRun says the run only logs what it would do; it picks the dry-run
	// slot for the log folder the summary names.
	DryRun bool
	// Pause prints "Press Enter to close" after the run and waits for a line.
	Pause bool
	// StateDir is the folder of the run logs ("" is archmaid's state
	// folder). Only read, to name the run's folder at the end.
	StateDir string
	// LogDir, when set, gives the run's log folder, as the Driver's store
	// names it, read at the end of the run; nil or "" finds the newest run
	// under StateDir.
	LogDir func() string
	// Getenv reads NO_COLOR; nil is os.Getenv.
	Getenv func(string) string
	// IsTerminal says whether out is a terminal (colour only then); nil is
	// the real check.
	IsTerminal func(io.Writer) bool
	// TTY is the input terminal's attributes, for reading a password without
	// echo; nil is in's own terminal when it is one, else no echo control
	// (input from a pipe).
	TTY TTY
	// Interrupt delivers Ctrl+C; nil subscribes to SIGINT. Terminate delivers
	// SIGTERM and SIGHUP (they abort at once); nil subscribes to both.
	Interrupt, Terminate <-chan os.Signal
}

// lineMsg is one line of input, or a Ctrl+C typed (intr); ok false is the
// end of the input.
type lineMsg struct {
	b     []byte
	ok    bool
	intr  bool
	epoch uint64 // runner.epoch when the line was read
}

// prompt is the question the engine has open.
type prompt struct {
	id       engine.PromptID
	ev       engine.Event
	needGate bool     // an up-front password prompt whose gate is asked first
	items    []string // a pick list's rows' answers, by number-1
	disabled []string // "" or the note of a row that can't be picked
}

type runner struct {
	drv  engine.Driver
	out  io.Writer
	opts Options

	colour bool
	echo   echo

	plan          []engine.PlanStep
	planShown     bool
	running       int             // plan index of the running step, -1 none
	headed        map[string]bool // steps whose "==> title" line was printed
	discoverySaid string          // the last discovery summary printed, so a Notice repeating it is not
	pending       *prompt
	asking        bool // the "Stop the run?" question is open
	aborting      bool // an Abort was sent
	aborted       bool // an Aborted event, or aborting
	eof           bool
	// epoch counts the questions shown; a line read before the current one
	// was shown is not its answer (typeAhead).
	epoch    atomic.Uint64
	gateDone bool // the proceed-gate was answered yes in front of a password
	failed   bool // a discovery failed
	// ran is set when a step started: a stop before that ran nothing.
	ran bool
	// failedSteps are the titles of the steps that failed, for the summary.
	failedSteps []string
	// askShown is set once the stop question was shown again after output
	// arrived while it was open.
	askShown bool
	// probe holds the orphan probe's output and its "OK" line until the
	// removal's own question shows the list (probeLines, probeDone).
	probing    bool
	probeLines []string
	probeDone  string
	// stepErrs and stepRefused count the Failed and AuthRefused StepDones
	// shown, so the exit code and the summary never say success after one,
	// whatever the Driver's Finished tally says (problems).
	stepErrs, stepRefused int
	report                *engine.RunReport
	finished              *engine.Finished
	action                string
	started               time.Time
}

var sgrRE = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// Run runs the menu action (an actions.ID*) on drv, line by line on in and
// out, and returns the exit code: 0 ok, 1 a step failed, 130 aborted. It
// never closes drv.
func Run(drv engine.Driver, action string, in io.Reader, out io.Writer, opts Options) int {
	r := &runner{drv: drv, out: out, opts: opts, running: -1, action: action}
	getenv, isTerm := opts.Getenv, opts.IsTerminal
	if getenv == nil {
		getenv = os.Getenv
	}
	if isTerm == nil {
		isTerm = IsTerminal
	}
	r.colour = isTerm(out) && getenv("NO_COLOR") == ""
	tty := opts.TTY
	if tty == nil {
		if f, ok := in.(*os.File); ok {
			tty = FileTTY(f)
		}
	}
	r.echo.tty = tty
	// Ctrl+C is read, not signalled, while the run goes on (echo.begin).
	// Whatever happens, the terminal comes back as it was.
	defer r.echo.end()
	intr, err := r.echo.begin()
	if err != nil {
		fmt.Fprintln(out, "(can't set the terminal up: "+err.Error()+"; Ctrl+C reaches the running step too)")
	}

	sigs, term := opts.Interrupt, opts.Terminate
	if sigs == nil {
		c := make(chan os.Signal, 2)
		signal.Notify(c, syscall.SIGINT)
		defer signal.Stop(c)
		sigs = c
	}
	if term == nil {
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGTERM, syscall.SIGHUP)
		defer signal.Stop(c)
		term = c
	}

	lines := make(chan lineMsg)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		lr := newLineReader(in, intr)
		for {
			b, isIntr, err := lr.next()
			if err != nil {
				select {
				case lines <- lineMsg{}:
				case <-stop:
				}
				return
			}
			select {
			case lines <- lineMsg{b: b, ok: true, intr: isIntr, epoch: r.epoch.Load()}:
			case <-stop:
				clear(b)
				return
			}
		}
	}()

	code := r.loop(lines, sigs, term)
	if opts.Pause {
		r.pause(lines)
	}
	return code
}

// pause is -p: wait for Enter (or Ctrl+C), so a terminal opened just for
// the run stays until it was read.
func (r *runner) pause(lines <-chan lineMsg) {
	r.echo.restore()
	fmt.Fprintln(r.out, "Press Enter to close")
	if !r.eof {
		clear((<-lines).b)
	}
}

func (r *runner) loop(lines <-chan lineMsg, sigs, term <-chan os.Signal) int {
	if !r.drv.Send(engine.Start{Action: r.action}) {
		fmt.Fprintln(r.out, r.red("archmaid: the run could not be started"))
		return ExitFailed
	}
	events := r.drv.Events()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				r.echo.restore()
				fmt.Fprintln(r.out, r.red("archmaid: the run ended without a result"))
				return ExitFailed
			}
			if r.event(ev) {
				return r.exitCode()
			}
		case m := <-lines:
			if !m.ok {
				r.eof, lines = true, nil
				r.inputGone()
				continue
			}
			if m.intr {
				r.interrupt()
				continue
			}
			if m.epoch != r.epoch.Load() {
				clear(m.b) // typed before the question was shown
				continue
			}
			r.line(m.b)
		case <-sigs:
			r.interrupt()
		case <-term:
			r.echo.restore()
			if !r.aborting {
				fmt.Fprintln(r.out, "\nStopping the run…")
				r.abort()
			}
		}
	}
}

func (r *runner) exitCode() int {
	f := r.finished
	switch {
	case r.aborted:
		return ExitAborted
	case r.failed || r.problems(f):
		return ExitFailed
	}
	return ExitOK
}

// problems reports a step that failed or was refused its privilege: by the
// Driver's tally, or by a StepDone the run showed.
func (r *runner) problems(f *engine.Finished) bool {
	return r.stepErrs > 0 || r.stepRefused > 0 || (f != nil && (f.Errs > 0 || f.Refused > 0))
}

// abort sends engine.Abort.
func (r *runner) abort() {
	r.aborting, r.aborted = true, true
	r.asking = false
	r.drv.Send(engine.Abort{})
}

// interrupt is Ctrl+C: the first asks, the second at the question stops.
func (r *runner) interrupt() {
	switch {
	case r.aborting:
		fmt.Fprintln(r.out, "\nAlready stopping; waiting for the step to end.")
	case r.asking:
		fmt.Fprintln(r.out, "\nStopping the run…")
		r.abort()
		r.syncEcho()
	default:
		r.asking = true
		r.syncEcho()
		fmt.Fprintln(r.out)
		r.askStop()
	}
}

func (r *runner) askStop() {
	r.typeAhead()
	if r.rootRunning() {
		fmt.Fprintln(r.out, r.yellow(RootWarning))
	}
	r.askShown = false
	fmt.Fprint(r.out, stopQuestion)
}

const stopQuestion = "Stop the run? [y/N] (Ctrl+C again stops) "

// reask shows the stop question again, once, after output arrived while it
// was open: a download's progress lines would otherwise bury it. It starts
// on a fresh line and leaves what the user has typed alone (no flush).
func (r *runner) reask() {
	if !r.asking || r.askShown {
		return
	}
	r.askShown = true
	fmt.Fprint(r.out, "\n"+stopQuestion)
}

func (r *runner) rootRunning() bool {
	if r.running < 0 || r.running >= len(r.plan) {
		return false
	}
	p := r.plan[r.running]
	return p.NeedsPriv || p.Verb != ""
}

// inputGone: the input ended. What waits for an answer is declined.
func (r *runner) inputGone() {
	r.syncEcho()
	r.asking = false
	r.cancelPending()
}

func (r *runner) cancelPending() {
	if r.pending == nil {
		return
	}
	id := r.pending.id
	r.pending = nil
	r.syncEcho()
	fmt.Fprintln(r.out, "(no answer: cancelled)")
	r.drv.Send(engine.CancelPrompt{Prompt: id})
}

// syncEcho keeps echo off exactly while a password is being asked and no
// other question is open.
func (r *runner) syncEcho() {
	if r.pending != nil && !r.asking && !r.pending.needGate {
		if _, ok := r.pending.ev.(engine.NeedsPassword); ok {
			if err := r.echo.off(); err != nil {
				fmt.Fprintln(r.out, "(can't turn the echo off:", err.Error()+")")
			}
			return
		}
	}
	r.echo.restore()
}

// line handles one input line: the stop question first, else the prompt.
// raw is zeroed when it returns: it may be a password, and it stays []byte
// (no string copy) until the engine.Secret it becomes.
func (r *runner) line(raw []byte) {
	defer clear(raw)
	switch {
	case r.asking:
		if yes, ok := parseYesNo(raw, false); ok && yes {
			fmt.Fprintln(r.out, "Stopping the run…")
			r.abort()
			r.syncEcho()
			return
		}
		r.asking = false
		r.syncEcho()
		r.show()
	case r.pending != nil:
		r.answer(raw)
	}
}

// parseYesNo reads a [y/N] answer. It takes the line as typed, with no
// string copy: a password typed at the gate by mistake leaves none.
func parseYesNo(b []byte, def bool) (yes, ok bool) {
	b = bytes.TrimSpace(b)
	switch {
	case len(b) == 0:
		return def, true
	case bytes.EqualFold(b, []byte("y")), bytes.EqualFold(b, []byte("yes")):
		return true, true
	case bytes.EqualFold(b, []byte("n")), bytes.EqualFold(b, []byte("no")):
		return false, true
	}
	return false, false
}

// ── output helpers ───────────────────────────────────────────────────────────

func (r *runner) sgr(code, s string) string {
	if !r.colour {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}
func (r *runner) bold(s string) string   { return r.sgr("1", s) }
func (r *runner) dim(s string) string    { return r.sgr("2", s) }
func (r *runner) red(s string) string    { return r.sgr("31", s) }
func (r *runner) green(s string) string  { return r.sgr("32", s) }
func (r *runner) yellow(s string) string { return r.sgr("33", s) }

func (r *runner) printf(format string, a ...any) { fmt.Fprintf(r.out, format, a...) }

func stepTitle(p engine.PlanStep) string {
	return strings.TrimSuffix(strings.TrimSuffix(p.Title, "…"), "...")
}

func (r *runner) printPlan(plan []engine.PlanStep) {
	r.printf("%s\n", r.bold("Plan"))
	for i, p := range plan {
		root := ""
		if p.NeedsPriv || p.Verb != "" {
			root = r.yellow("  [root]")
		}
		opt := ""
		if p.Optional {
			opt = r.dim("  (optional)")
		}
		r.printf("  %2d. %s%s%s\n", i+1, stepTitle(p), root, opt)
	}
}

// titleOf is the plan's title of the step ev is about.
func (r *runner) titleOf(ev engine.StepDone) string {
	if ev.Index >= 0 && ev.Index < len(r.plan) && r.plan[ev.Index].ID == ev.ID {
		return stepTitle(r.plan[ev.Index])
	}
	for _, p := range r.plan {
		if p.ID == ev.ID {
			return stepTitle(p)
		}
	}
	return ev.ID
}

// flushProbe shows what the orphan probe printed, and its result line.
func (r *runner) flushProbe() {
	for _, l := range r.probeLines {
		r.printf("%s\n", l)
	}
	r.out.Write([]byte(r.probeDone))
	r.probeLines, r.probeDone = nil, ""
}

func fmtDur(d time.Duration) string {
	if d < time.Second {
		return "<1s"
	}
	return d.Round(time.Second).String()
}

// ── events ───────────────────────────────────────────────────────────────────

// event shows ev; it returns true when the run is over.
func (r *runner) event(ev engine.Event) bool {
	switch ev.(type) {
	case engine.OutputChunk, engine.StepDone, engine.StepInserted:
	default:
		r.flushProbe() // the probe's lines wait only for its removal step
	}
	switch ev := ev.(type) {
	case engine.PhaseChanged:
		if ev.Phase == engine.PhaseDiscovering && ev.Busy != "" {
			r.printf("%s\n", r.dim(ev.Busy))
		}
	case engine.DiscoveryResult:
		r.discovery(ev)
	case engine.QueueStarted:
		r.plan = append([]engine.PlanStep(nil), ev.Steps...)
		if !r.planShown {
			r.printPlan(r.plan)
		}
		r.planShown = false
		if ev.DryRun {
			r.printf("%s\n", r.yellow("Dry run: nothing is changed, each step is only logged."))
		}
	case engine.StepInserted:
		i := min(max(ev.Index, 0), len(r.plan))
		r.plan = append(r.plan[:i], append([]engine.PlanStep{ev.Step}, r.plan[i:]...)...)
		if ev.Step.ID == steps.IDOrphansRemove {
			// Its question lists the orphans: the probe's own preview of
			// them is dropped, not shown a second time.
			r.probeLines = nil
		}
		r.flushProbe()
		r.printf("%s\n", r.dim("Added to the plan: "+stepTitle(ev.Step)))
	case engine.PlanChanged:
		if ev.Index >= 0 && ev.Index < len(r.plan) {
			r.plan[ev.Index] = ev.Step
		}
		extra := ""
		if ev.Step.Confirm {
			extra = " (asks first)"
		}
		if ev.Step.Optional {
			extra += " (optional)"
		}
		r.printf("%s\n", r.dim("Plan: "+stepTitle(ev.Step)+" changed"+extra))
	case engine.StepStarted:
		r.running, r.ran = ev.Index, true
		if r.headed == nil {
			r.headed = map[string]bool{}
		}
		r.headed[ev.ID] = true
		r.probing = ev.ID == steps.IDOrphansProbe
		title := ev.ID
		if ev.Index >= 0 && ev.Index < len(r.plan) {
			title = stepTitle(r.plan[ev.Index])
		}
		r.printf("%s\n", r.bold("==> "+title))
	case engine.OutputChunk:
		if r.probing {
			for _, l := range ev.Lines {
				if !r.colour {
					l = sgrRE.ReplaceAllString(l, "")
				}
				r.probeLines = append(r.probeLines, l)
			}
			break
		}
		if ev.Dropped > 0 {
			r.printf("%s\n", r.dim(fmt.Sprintf("… %d lines skipped, the log has them", ev.Dropped)))
		}
		for _, l := range ev.Lines {
			if !r.colour {
				l = sgrRE.ReplaceAllString(l, "")
			}
			r.printf("%s\n", l)
		}
		r.reask()
	case engine.StepDone:
		if r.probing {
			r.probing = false
			var b strings.Builder
			save := r.out
			r.out = &b
			r.stepDone(ev)
			r.out = save
			r.probeDone = b.String()
		} else {
			r.stepDone(ev)
		}
		r.running = -1
	case engine.Aborted:
		r.aborted, r.running = true, -1
		r.printf("%s\n", r.yellow("    stopped"))
	case engine.NeedsConfirm:
		r.open(&prompt{id: ev.ID, ev: ev})
	case engine.NeedsSelection:
		r.open(selectionPrompt(ev))
	case engine.NeedsPassword:
		// The gate comes before the password (termhost's GateAfterAuth
		// false): "no" costs nothing, and the password is typed only for a
		// run the user has said yes to.
		r.open(&prompt{id: ev.ID, ev: ev, needGate: ev.Gate != "" && ev.Error == "" && !r.gateDone})
	case engine.OutputReport:
		r.report0(ev)
	case engine.ReportAccepted:
		r.printf("%s\n", ev.Text)
	case engine.PromptClosed:
		if r.pending != nil && r.pending.id == ev.ID {
			r.pending = nil
			r.syncEcho()
			if !r.aborting {
				// An abort withdraws the question itself: the summary says it.
				r.printf("\n%s\n", r.dim("(the question was withdrawn)"))
			}
		}
	case engine.AuthWaiting:
		if ev.Kind == engine.WaitPolkit {
			r.printf("%s\n", r.dim("Waiting for the polkit dialog…"))
		} else {
			r.printf("%s\n", r.dim("Checking the password…"))
		}
	case engine.AuthResolved:
		if ev.Detail != "" {
			r.printf("%s\n", ev.Detail)
		}
		if !ev.Granted && ev.AttemptsLeft == 0 {
			r.printf("%s\n", r.red("Authentication failed."))
		}
	case engine.FaillockState:
		if ev.Locked {
			r.printf("%s\n", r.red("The account is locked after failed logins"+untilText(ev)+"."))
		} else if ev.Deny > 0 && ev.Failures+1 >= ev.Deny {
			r.printf("%s\n", r.yellow("One more wrong password locks the account."))
		}
	case engine.Notice:
		// The discovery that ended the action already printed its summary,
		// which is the notice's text (-dd with nothing old said "Checked N
		// items in …" twice): say it once.
		if ev.Text != r.discoverySaid {
			r.printf("%s\n", ev.Text)
		}
		r.discoverySaid = ""
	case engine.RunReport:
		rep := ev
		r.report = &rep
	case engine.Finished:
		f := ev
		r.finished = &f
		r.echo.restore()
		r.summary(f)
		return true
	}
	return false
}

func untilText(ev engine.FaillockState) string {
	if ev.Unlock.IsZero() {
		return ""
	}
	return ", until " + ev.Unlock.Format("15:04")
}

func (r *runner) discovery(ev engine.DiscoveryResult) {
	r.discoverySaid = ev.Summary
	if ev.Outcome == engine.DiscoveryFound {
		if ev.Summary != "" {
			r.printf("%s\n", r.dim(ev.Summary))
		}
		return
	}
	if ev.Outcome == engine.DiscoveryFailed {
		r.failed = true
		r.printf("%s\n", r.red(ev.Summary))
	} else {
		r.printf("%s\n", ev.Summary)
	}
	for _, d := range ev.Details {
		r.printf("  %s\n", d)
	}
}

// skipHead is what starts a skipped step's line: its title when no "==>
// title" line came before it, else the indent under that line.
func (r *runner) skipHead(ev engine.StepDone) string {
	if r.headed[ev.ID] {
		return "    "
	}
	return r.titleOf(ev) + ": "
}

func (r *runner) stepDone(ev engine.StepDone) {
	msg := ""
	if ev.Err != "" {
		msg = ": " + ev.Err
	}
	switch ev.Status {
	case steps.OK:
		r.printf("    %s %s\n", r.green("OK"), r.dim("("+fmtDur(ev.Elapsed)+")"))
	case steps.Failed:
		r.stepErrs++
		r.failedSteps = append(r.failedSteps, r.titleOf(ev))
		r.printf("    %s%s\n", r.red("FAILED"), msg)
	case steps.AuthRefused:
		r.stepRefused++
		r.printf("%s%s\n", r.skipHead(ev), r.yellow("skipped, not authorised")+msg)
	default:
		if !r.headed[ev.ID] && ev.Err != "" {
			// A step that never started has no "==> title" line above it:
			// the line names it, "Cleaning caches: skipped (the update step
			// did not finish OK)".
			r.printf("%s%s\n", r.skipHead(ev), r.yellow("skipped")+" ("+ev.Err+")")
			return
		}
		r.printf("%s%s\n", r.skipHead(ev), r.yellow("skipped")+msg)
	}
}

// ── prompts ──────────────────────────────────────────────────────────────────

func selectionPrompt(ev engine.NeedsSelection) *prompt {
	p := &prompt{id: ev.ID, ev: ev}
	p.items = ev.Items
	p.disabled = make([]string, len(ev.Items))
	for i := range ev.Items {
		if i < len(ev.Rows) && ev.Rows[i].Disabled {
			p.disabled[i] = ev.Rows[i].Note
			if p.disabled[i] == "" {
				p.disabled[i] = "can't be picked"
			}
		}
	}
	return p
}

// open makes p the open question and shows it, unless the stop question is
// open (it is shown once that is answered) or the input is gone.
func (r *runner) open(p *prompt) {
	r.pending = p
	if r.eof {
		r.show()
		r.cancelPending()
		return
	}
	if !r.asking {
		r.show()
	}
}

// show prints the open question and sets the terminal for its answer.
func (r *runner) show() {
	p := r.pending
	if p == nil {
		return
	}
	r.typeAhead()
	switch ev := p.ev.(type) {
	case engine.NeedsConfirm:
		r.showConfirm(ev)
	case engine.NeedsSelection:
		r.showSelection(p, ev)
	case engine.NeedsPassword:
		if p.needGate {
			// The gate stands in front of the password: the plan first, as
			// for the confirm of a cached ticket.
			if len(ev.Plan) > 0 {
				r.printPlan(ev.Plan)
				r.planShown = true
			}
			hint := ""
			if ev.YesLabel != "" {
				hint = " (y = " + ev.YesLabel + ")"
			}
			r.printf("%s [y/N]%s ", ev.Gate, hint)
		} else {
			r.showPassword(ev)
		}
	case engine.OutputReport:
		r.printf("Accept the flagged findings as checked? [y/N] ")
	}
	r.syncEcho()
}

func confirmDefault(ev engine.NeedsConfirm) bool { return ev.Default && !ev.Destructive }

func (r *runner) showConfirm(ev engine.NeedsConfirm) {
	if len(ev.Plan) > 0 {
		r.printPlan(ev.Plan)
		r.planShown = true
	}
	switch {
	case len(ev.Direct) > 0:
		r.printf("%s\n", r.bold(fmt.Sprintf("Orphaned packages (%d):", len(ev.Direct))))
		for _, s := range ev.Direct {
			r.printf("  %s\n", s)
		}
		// The cascade is pacman's list, the orphans included: what goes
		// with them is the rest (as the GUI's second column).
		var extra []string
		for _, c := range ev.Cascade {
			if name, _, _ := strings.Cut(c, " "); !slices.Contains(ev.Direct, name) {
				extra = append(extra, c)
			}
		}
		if len(extra) > 0 {
			r.printf("%s\n", r.bold(fmt.Sprintf("Removed with them (%d):", len(extra))))
			for _, s := range extra {
				r.printf("  %s\n", s)
			}
		}
	case len(ev.Items) > 0:
		r.printf("%s\n", r.bold(fmt.Sprintf("%d item(s):", len(ev.Items))))
		for _, s := range ev.Items {
			r.printf("  %s\n", s)
		}
	}
	q := ev.Msg
	if q == "" {
		q = ev.Title
		if ev.Body != "" {
			q += "\n" + ev.Body
		}
	}
	if len(ev.Items) > 0 && len(ev.Direct) == 0 && ev.Title != "" {
		// The items are listed above: the question's own copy of the list
		// (the first names and "…and N more") goes, and the question stands
		// on a line of its own after the list.
		q = ev.Title
		if body := bodyWithoutItems(ev.Body, ev.Items); body != "" {
			q += "\n" + body
		}
	}
	if ev.Destructive {
		q = r.red(q)
	}
	choice := "[y/N]"
	if confirmDefault(ev) {
		choice = "[Y/n]"
	}
	hint := ""
	if ev.YesLabel != "" {
		hint = " (y = " + ev.YesLabel + ")"
	}
	r.printf("%s %s%s ", q, choice, hint)
}

var moreLine = regexp.MustCompile(`^(…|\.\.\.)and \d+ more$`)

// bodyWithoutItems is body without the lines that list items (or the "…and
// N more" line), as the GUI's confirm does.
func bodyWithoutItems(body string, items []string) string {
	var keep []string
	for _, l := range strings.Split(body, "\n") {
		t := strings.TrimSpace(l)
		if t != "" && (moreLine.MatchString(t) || slices.Contains(items, t) || shortened(t, items)) {
			continue
		}
		keep = append(keep, l)
	}
	return strings.Trim(strings.Join(keep, "\n"), "\n")
}

// shortened: the TUI's text cuts a long name with "…".
func shortened(line string, items []string) bool {
	cut, ok := strings.CutSuffix(line, "…")
	return ok && slices.ContainsFunc(items, func(it string) bool { return strings.HasPrefix(it, cut) })
}

func (r *runner) showSelection(p *prompt, ev engine.NeedsSelection) {
	if ev.Title != "" {
		r.printf("%s\n", r.bold(ev.Title))
	}
	n := 0
	for i, it := range ev.Items {
		label, note := it, ""
		if i < len(ev.Rows) {
			if ev.Rows[i].Label != "" {
				label = ev.Rows[i].Label
			}
			note = ev.Rows[i].Note
		}
		if p.disabled[i] != "" {
			r.printf("   -  %s  %s\n", r.dim(label), r.dim("("+p.disabled[i]+")"))
			continue
		}
		n++
		line := fmt.Sprintf("  %2d. %s", i+1, label)
		if note != "" {
			line += "  " + r.yellow("("+note+")")
		}
		r.printf("%s\n", line)
	}
	verb := ev.Go
	if verb == "" {
		verb = "pick"
	}
	r.printf("Which to %s? Numbers separated by spaces or commas, \"all\", or Enter for none: ", verb)
}

func (r *runner) showPassword(ev engine.NeedsPassword) {
	if ev.Error != "" {
		r.printf("%s\n", r.red(ev.Error))
		// The engine's "Incorrect password — 2 attempts left" says it
		// already; a lockout notice in its place doesn't.
		if ev.AttemptsLeft > 0 && !strings.Contains(ev.Error, "attempt") {
			n := "attempts"
			if ev.AttemptsLeft == 1 {
				n = "attempt"
			}
			r.printf("%d %s left.\n", ev.AttemptsLeft, n)
		}
	}
	switch {
	case ev.Polkit:
		r.printf("Password for the polkit action %s", ev.Action)
	case ev.Kind == engine.PasswordAskpass:
		who := ev.Requester
		if who == "" {
			who = "a program"
		}
		prompt := ev.Prompt
		if prompt == "" {
			prompt = "password"
		}
		// Who asks on its own line, then the prompt with a short hint: one
		// line held a path, a pid, the prompt and the hint (#361).
		r.printf("%s asks:\n%s (typing is hidden; Enter alone cancels) ", who, prompt)
		return
	default:
		r.printf("Password for sudo")
	}
	r.printf(" (nothing is shown as you type; Enter alone cancels): ")
}

// answer handles the line typed to the open question (line zeroes raw).
func (r *runner) answer(raw []byte) {
	p := r.pending
	switch ev := p.ev.(type) {
	case engine.NeedsPassword:
		if p.needGate {
			yes, ok := parseYesNo(raw, false)
			switch {
			case !ok:
				r.printf("Please answer y or n: ")
			case yes:
				p.needGate, r.gateDone = false, true
				r.show()
			default:
				r.pending = nil
				r.drv.Send(engine.CancelPrompt{Prompt: ev.ID})
			}
			return
		}
		r.syncEchoAfterLine()
		if len(raw) == 0 {
			r.pending = nil
			r.printf("%s\n", r.dim("(cancelled)"))
			r.drv.Send(engine.CancelPrompt{Prompt: ev.ID})
			return
		}
		// The one copy the engine keeps (a Go string, as in the TUI: the
		// process is not dumpable, termhost.DisableCoreDumps).
		pw := engine.Secret(raw)
		r.pending = nil
		r.drv.Send(engine.SubmitPassword{Prompt: ev.ID, Password: pw})
	case engine.NeedsConfirm:
		yes, ok := parseYesNo(raw, confirmDefault(ev))
		if !ok {
			r.printf("Please answer y or n: ")
			return
		}
		r.pending = nil
		r.drv.Send(engine.Confirm{Prompt: ev.ID, Yes: yes})
	case engine.NeedsSelection:
		picked, msg := parsePick(string(raw), p)
		if msg != "" {
			r.printf("%s\n", r.red(msg))
			r.show()
			return
		}
		r.pending = nil
		r.drv.Send(engine.Select{Prompt: ev.ID, Picked: picked})
	case engine.OutputReport:
		yes, ok := parseYesNo(raw, false)
		if !ok {
			r.printf("Please answer y or n: ")
			return
		}
		r.pending = nil
		r.drv.Send(engine.Confirm{Prompt: ev.ID, Yes: yes})
	}
}

// typeAhead is called as a question is shown: nothing typed before it can
// answer it. A stray Enter or "y" typed while output scrolled, or a password
// typed early (with echo on, so it is on the screen), would otherwise be read
// as the answer: from the terminal's queue (flushed here, TCIFLUSH), or as
// the line the reader already holds, which raced the prompt's event in
// loop's select (dropped there: it carries an older epoch). Flush comes
// first, so a line read in between is dropped rather than kept. The one
// window left is the nanoseconds between the reader's read returning and its
// epoch load; nobody can type into it.
func (r *runner) typeAhead() {
	if r.echo.tty != nil {
		r.echo.tty.Flush() // a failure only leaves type-ahead in the queue
	}
	r.epoch.Add(1)
}

// syncEchoAfterLine restores echo right after the password line, before
// anything else is printed.
func (r *runner) syncEchoAfterLine() { r.echo.restore() }

// parsePick reads a pick list's answer: numbers separated by spaces or
// commas, "all", or nothing. msg is why it is wrong, "" when it is not.
func parsePick(s string, p *prompt) (picked []string, msg string) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return nil, ""
	}
	if s == "all" {
		for i, it := range p.items {
			if p.disabled[i] == "" {
				picked = append(picked, it)
			}
		}
		return picked, ""
	}
	seen := map[int]bool{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' }) {
		var n int
		if _, err := fmt.Sscanf(f, "%d", &n); err != nil || fmt.Sprint(n) != f {
			return nil, fmt.Sprintf("%q is not a number from the list.", f)
		}
		if n < 1 || n > len(p.items) {
			return nil, fmt.Sprintf("%d is not in the list (1-%d).", n, len(p.items))
		}
		if note := p.disabled[n-1]; note != "" {
			return nil, fmt.Sprintf("%d can't be picked: %s.", n, note)
		}
		if !seen[n] {
			seen[n] = true
			picked = append(picked, p.items[n-1])
		}
	}
	return picked, ""
}

func (r *runner) report0(ev engine.OutputReport) {
	r.printf("%s\n", ev.Text)
	if ev.Audit != nil && ev.Audit.CanAccept {
		r.open(&prompt{id: ev.ID, ev: ev})
		return
	}
	r.drv.Send(engine.Confirm{Prompt: ev.ID, Yes: false})
}
