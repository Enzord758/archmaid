package actions

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/Enzord758/archmaid/internal/logstore"
	"github.com/Enzord758/archmaid/internal/proc"
	"github.com/Enzord758/archmaid/internal/steps"
	"github.com/Enzord758/archmaid/internal/updaters"
)

// The updater steps (docs/design/topgrade-catalog.md, Part 2): what replaced
// topgrade's other steps. Update system and Full Cleanup run every detected
// and enabled updater of internal/updaters after the system update.
//
// Step shape. A Spec becomes ordinary steps, so the engine, the Driver and the
// front ends need nothing new, and each updater's output, exit code, timeout
// and log entry are the existing machinery's:
//
//   - one Argv step per updaters.Cmd ("updater-<id>", or "updater-<id>-<n>"
//     when the Spec has several, as git-repos has one per repository), with
//     the Cmd's Env, OKExit and Timeout. The engine runs it as a child with
//     live output, abort, the timeout's SIGINT-then-kill and the OKExit
//     rule; an in-process step could do none of that for a child;
//   - a Spec with a Gate gets one in-process step in front ("updater-<id>-gate")
//     that runs the probe (updaters.Gate, with its timeout) and, when it
//     passes, puts the Cmd steps right behind itself (Result.InsertNext, and
//     InsertThen for a Spec with several: DMS plugins has one per plugin); when
//     it does not, it ends Skipped with the Gate's reason (Result.Skip) and
//     the Cmd step never exists. A Spec without a Gate has no extra row. The
//     probe is the only thing that is a step of its own, so a skipped
//     updater shows one row with its reason, a gated one that ran two;
//   - a Cmd with no Argv and a Skip reason is a row that only says why
//     nothing runs for it (a DMS plugin that is a local folder): Skipped, no
//     process, no failure;
//   - a failed updater ends its own step only: the engine goes on to the next
//     (only Packages and AUR queues stop at the first failure).
//
// Privilege. Every one of these steps is NeedsPriv=false and SudoByName=false,
// so the Driver gives it no askpass and no sudo wrapper, in the TUI and the
// GUI; flatpak-system (Root Polkit) is the same, since flatpak asks polkit
// itself. updaterEnv and finishQueue are the two places that decide the
// env such a step gets and where the steps sit in a queue.

// UpdaterSource is where a queue gets its updaters from: the machine's PATH
// and home (Detect), updaters.json (Config) and the Gate probe (Probe). Each
// is read when a queue is built, so a tool installed a minute ago is found.
// Env.Updaters nil means no updaters at all (tests; the front ends set
// RealUpdaters).
type UpdaterSource struct {
	// Detect is what discovery looks at; nil means updaters.NewDetectEnv.
	Detect func() updaters.DetectEnv
	// Config is the user's settings; nil means updaters.Load of
	// updaters.DefaultConfigPath. An error means the run goes ahead with no
	// updaters and says why.
	Config func() (updaters.Config, error)
	// Probe runs a Gate's argv under ctx and returns its exit code, stdout
	// and stderr (both bounded); err only when it could not run at all. Nil means the real one
	// (stdin /dev/null, the user's PATH).
	Probe func(ctx context.Context, argv []string) (exit int, stdout, stderr string, err error)
	// TTYHeld is set by the TUI only: it reports whether the TUI holds its
	// controlling terminal exclusive (internal/ttyguard), so that a step
	// child cannot open /dev/tty. An updater whose tool asks polkit itself
	// (Root Polkit: flatpak-system) runs only then, since without the hold
	// flatpak's text agent could prompt for a password on the terminal. Nil
	// (the GUI: its children have no terminal at all) means no such gate.
	TTYHeld func() bool
	// UserEnv is the environment of a user-level program (privilege.Sudo.
	// UserEnv: no SUDO_ASKPASS, the refusing sudo/su/pkexec directory first
	// on PATH): the real Probe runs a Gate's argv with it, as the front ends'
	// Driver runs every updater's own command. The probe runs behind the
	// ticket drop like the updaters, so it gets no more than they do. Nil
	// means archmaid's own environment less SUDO_ASKPASS (tests).
	UserEnv func() []string
}

// RealUpdaters is the source for a real run.
func RealUpdaters() *UpdaterSource { return &UpdaterSource{} }

func (u *UpdaterSource) detect() updaters.DetectEnv {
	if u.Detect != nil {
		return u.Detect()
	}
	return updaters.NewDetectEnv()
}

func (u *UpdaterSource) config() (updaters.Config, error) {
	if u.Config != nil {
		return u.Config()
	}
	return updaters.Load(updaters.DefaultConfigPath())
}

func (u *UpdaterSource) probe(ctx context.Context, argv []string) (int, string, string, error) {
	if u.Probe != nil {
		return u.Probe(ctx, argv)
	}
	var env []string
	if u.UserEnv != nil {
		env = u.UserEnv()
	}
	out, err := proc.QueryIn(ctx, "", env, argv[0], argv[1:]...)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		// os/exec keeps the head and tail of stderr (32 KiB): bounded.
		return exit.ExitCode(), string(out), string(exit.Stderr), nil
	}
	return 0, string(out), "", err
}

// IDUpdatersConfig is the step that says updaters.json could not be used.
const IDUpdatersConfig = "updaters-config"

// updaterStepID is the step ID of a Spec's command number i of n.
func updaterStepID(s updaters.Spec, i, n int) string {
	if n > 1 {
		return "updater-" + s.ID + "-" + strconv.Itoa(i+1)
	}
	return "updater-" + s.ID
}

// finishQueue is the tail of a queue that has the system update: the drop of
// the sudo ticket, then the user-level updaters. The ONE place that decides
// where they sit: behind every root step and hyprpm (hyprpm drops the ticket
// itself, and the engine keeps it ahead of the drop step), so that no step
// that needs root comes after the first updater, and no updater starts while
// the ticket or the kept password is live (docs/design/update-privilege.md).
// A failed or skipped system update skips the updaters (RequiresOK) but not
// the drop.
//
// Without updaters there is no drop step: the Driver drops the ticket when
// the run ends (driver.dropAtEnd), as it does for any run that ends early, so
// a queue with nothing after the root steps is the queue it was.
func finishQueue(queue, ups []steps.Step) []steps.Step {
	if len(ups) == 0 {
		return queue
	}
	return append(append(queue, dropTicketStep()), ups...)
}

// dropTicketStep is the step the Driver drops the sudo ticket at (steps.
// IDDropTicket): it stops the keep-alive, wipes the kept password and runs
// `sudo -k`. It does nothing itself, so a front end without a Driver (the
// demo engine) can run it, and it needs no root.
func dropTicketStep() steps.Step {
	return steps.Step{
		ID: steps.IDDropTicket, Title: "Dropping root access…", LogLabel: "Root access dropped",
		Category: logstore.Update,
		Run: func(_ context.Context, env steps.Env) steps.Result {
			if env.DryRun {
				return steps.Result{Output: "[dry-run] would drop root access: the ticket and the kept password"}
			}
			return steps.Result{} // silent: the pane keeps showing the last step's output
		},
	}
}

// updaterEnv is the env an updater's child gets on top of archmaid's own:
// the Cmd's, which names the tool's no-prompt switches. The ONE place that
// decides it; no SUDO_ASKPASS is ever added (the step is no NeedsPriv or
// SudoByName step, and proc strips an inherited one).
func updaterEnv(c updaters.Cmd) []string { return slices.Clone(c.Env) }

// UpdaterSteps discovers again and builds the steps of every detected, enabled
// updater, grouped by category in registry order. A broken updaters.json
// gives one skipped step that says so and no updaters: the user's choices are
// never trimmed or guessed.
func UpdaterSteps(env Env) []steps.Step {
	src := env.Updaters
	if src == nil {
		return nil
	}
	cfg, err := src.config()
	if err != nil {
		return []steps.Step{{
			ID: IDUpdatersConfig, Title: "Checking updater settings…", LogLabel: "Updater settings checked",
			Category: logstore.Update,
			Run: func(context.Context, steps.Env) steps.Result {
				return steps.Result{Skip: "updaters.json is invalid: " + err.Error()}
			},
		}}
	}
	denv := src.detect()
	var on []updaters.Found
	for _, f := range updaters.Discover(denv, cfg) {
		if f.Enabled {
			on = append(on, f)
		}
	}
	on = groupByCategory(on)
	var out []steps.Step
	for _, f := range on {
		out = append(out, specSteps(f.Spec, f.Spec.Commands(denv, cfg), src)...)
	}
	return out
}

// groupByCategory keeps the order of first appearance of each category and
// the registry order inside it.
func groupByCategory(fs []updaters.Found) []updaters.Found {
	var cats []string
	for _, f := range fs {
		if !slices.Contains(cats, f.Spec.Category) {
			cats = append(cats, f.Spec.Category)
		}
	}
	var out []updaters.Found
	for _, c := range cats {
		for _, f := range fs {
			if f.Spec.Category == c {
				out = append(out, f)
			}
		}
	}
	return out
}

// specSteps is one updater's steps (see the top of this file).
func specSteps(s updaters.Spec, cmds []updaters.Cmd, src *UpdaterSource) []steps.Step {
	if len(cmds) == 0 {
		return nil
	}
	if s.Root == updaters.RootSudo {
		// No v1.1.0 entry needs sudo, and the front ends give no askpass to
		// an updater: refuse rather than start sudo without one.
		return []steps.Step{skippedUpdater(s, "needs sudo, which updaters do not get")}
	}
	var out []steps.Step
	for i, c := range cmds {
		out = append(out, cmdStep(s, c, i, len(cmds)))
	}
	if needTTY := s.Root == updaters.RootPolkit && src != nil && src.TTYHeld != nil; s.Gate != nil || needTTY {
		// The gate puts every step of the Spec behind itself (InsertNext,
		// InsertThen): one probe, however many commands.
		out = []steps.Step{gateStep(s, out[0], out[1:], src)}
	}
	return out
}

func skippedUpdater(s updaters.Spec, why string) steps.Step {
	return steps.Step{
		ID: "updater-" + s.ID, Title: "Updating " + s.Title + "…", LogLabel: s.Title + " updated",
		Category: logstore.Update,
		Run:      func(context.Context, steps.Env) steps.Result { return steps.Result{Skip: why} },
	}
}

// cmdStep is the Argv step of command i of n. A zero Timeout is the default
// one: no updater runs unbounded.
func cmdStep(s updaters.Spec, c updaters.Cmd, i, n int) steps.Step {
	if len(c.Argv) == 0 && c.Skip != "" {
		return skippedCmd(s, c, i, n)
	}
	title, label, fail := "Updating "+s.Title, s.Title+" updated", s.Title+" update failed"
	if c.Label != "" {
		title += " (" + c.Label + ")"
		label = s.Title + " (" + c.Label + ") updated"
		fail = s.Title + " (" + c.Label + ") update failed"
	} else if n > 1 {
		title += " (" + strconv.Itoa(i+1) + "/" + strconv.Itoa(n) + ")"
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = updaters.DefaultTimeout
	}
	return steps.Step{
		ID: updaterStepID(s, i, n), Title: title + "…", LogLabel: label, FailLabel: fail,
		Argv: slices.Clone(c.Argv), Env: updaterEnv(c), InHome: c.InHome,
		OKExit: slices.Clone(c.OKExit), Timeout: timeout,
		Category: logstore.Update, AlwaysLog: true, LogArgv: true,
		// Runs as the user through privilege's UserCommand, and only when the
		// system update finished OK.
		UserLevel: true, RequiresOK: steps.IDUpdate,
	}
}

// skippedCmd is the row of a Cmd that only says why nothing runs for it
// (Cmd.Skip): Skipped with the reason, no process, never a failure.
func skippedCmd(s updaters.Spec, c updaters.Cmd, i, n int) steps.Step {
	title := "Updating " + s.Title
	label := s.Title
	if c.Label != "" {
		title += " (" + c.Label + ")"
		label += " (" + c.Label + ")"
	}
	why := c.Skip
	return steps.Step{
		ID: updaterStepID(s, i, n), Title: title + "…", LogLabel: label + " updated",
		Category: logstore.Update,
		Run:      func(context.Context, steps.Env) steps.Result { return steps.Result{Skip: why} },
	}
}

// gateStep probes s's Gate and, when it says run, puts next behind itself.
// In a dry run it starts nothing: it lists the probe and assumes yes, so
// the dry run shows the updater's argv.
func gateStep(s updaters.Spec, next steps.Step, then []steps.Step, src *UpdaterSource) steps.Step {
	var g updaters.Gate
	if s.Gate != nil {
		g = *s.Gate
	}
	name := strings.Join(g.Argv, " ")
	needTTY := s.Root == updaters.RootPolkit && src != nil && src.TTYHeld != nil
	return steps.Step{
		ID: "updater-" + s.ID + "-gate", Title: "Checking " + s.Title + "…", LogLabel: s.Title + " checked",
		Category: logstore.Update,
		Run: func(ctx context.Context, env steps.Env) steps.Result {
			if env.DryRun {
				what := "would check: " + name
				if needTTY && s.Gate == nil {
					what = "would check that the terminal is held"
				}
				return steps.Result{Output: "[dry-run] " + what, InsertNext: &next, InsertThen: then}
			}
			if needTTY && !src.TTYHeld() {
				return steps.Result{Skip: "the terminal is not held, " + s.Title + " could ask for a password on it"}
			}
			if s.Gate == nil {
				return steps.Result{Output: "the terminal is held: no password prompt can reach it", InsertNext: &next, InsertThen: then}
			}
			d := g.Timeout
			if d <= 0 {
				d = updaters.GateTimeout
			}
			pctx, cancel := context.WithTimeout(ctx, d)
			defer cancel()
			exit, out, errOut, err := src.probe(pctx, g.Argv)
			if err != nil {
				why := fmt.Sprintf("%q could not run: %v", name, err)
				if errors.Is(pctx.Err(), context.DeadlineExceeded) {
					why = fmt.Sprintf("%q timed out after %s", name, d)
				}
				return steps.Result{Skip: why}
			}
			if run, why := g.EvalErr(exit, out, errOut); !run {
				return steps.Result{Skip: why}
			}
			return steps.Result{Output: name + ": ok", InsertNext: &next, InsertThen: then}
		},
	}
}
