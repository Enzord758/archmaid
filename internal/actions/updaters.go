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
//     passes, puts the Cmd step right behind itself (Result.InsertNext); when
//     it does not, it ends Skipped with the Gate's reason (Result.Skip) and
//     the Cmd step never exists. A Spec without a Gate has no extra row. The
//     probe is the only thing that is a step of its own, so a skipped
//     updater shows one row with its reason, a gated one that ran two;
//   - a failed updater ends its own step only: the engine goes on to the next
//     (only Packages and AUR queues stop at the first failure).
//
// Privilege. Every one of these steps is NeedsPriv=false and SudoByName=false,
// so the Driver gives it no askpass and no sudo wrapper, in the TUI and the
// GUI; flatpak-system (Root Polkit) is the same, since flatpak asks polkit
// itself. updaterEnv and placeUpdaters are the two places that decide the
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
	// Probe runs a Gate's argv under ctx and returns its exit code and
	// stdout; err only when it could not run at all. Nil means the real one
	// (stdin /dev/null, the user's PATH).
	Probe func(ctx context.Context, argv []string) (exit int, stdout string, err error)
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

func (u *UpdaterSource) probe(ctx context.Context, argv []string) (int, string, error) {
	if u.Probe != nil {
		return u.Probe(ctx, argv)
	}
	out, err := proc.Query(ctx, argv[0], argv[1:]...)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), string(out), nil
	}
	return 0, string(out), err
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

// placeUpdaters puts the updater steps into a queue: right behind the system
// update, before the cleanup steps (and under polkit before the orphan probe,
// so the root helper's consecutive steps stay consecutive). The ONE place
// that decides where they sit; a queue without the update step gets none.
func placeUpdaters(queue, ups []steps.Step) []steps.Step {
	if len(ups) == 0 {
		return queue
	}
	i := slices.IndexFunc(queue, func(s steps.Step) bool { return s.ID == steps.IDUpdate })
	if i < 0 {
		return queue
	}
	return slices.Insert(queue, i+1, ups...)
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
	if s.Gate != nil && len(cmds) > 1 {
		// A gate step can put one step behind itself (Result.InsertNext).
		return []steps.Step{skippedUpdater(s, "a gate with several commands is not supported")}
	}
	var out []steps.Step
	for i, c := range cmds {
		out = append(out, cmdStep(s, c, i, len(cmds)))
	}
	if s.Gate != nil {
		out = []steps.Step{gateStep(s, out[0], src)}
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
	title, label := "Updating "+s.Title, s.Title+" updated"
	if c.Label != "" {
		title += " (" + c.Label + ")"
		label = s.Title + " (" + c.Label + ") updated"
	} else if n > 1 {
		title += " (" + strconv.Itoa(i+1) + "/" + strconv.Itoa(n) + ")"
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = updaters.DefaultTimeout
	}
	return steps.Step{
		ID: updaterStepID(s, i, n), Title: title + "…", LogLabel: label,
		Argv: slices.Clone(c.Argv), Env: updaterEnv(c),
		OKExit: slices.Clone(c.OKExit), Timeout: timeout,
		Category: logstore.Update, AlwaysLog: true,
	}
}

// gateStep probes s's Gate and, when it says run, puts next behind itself.
// In a dry run it starts nothing: it lists the probe and assumes yes, so
// the dry run shows the updater's argv.
func gateStep(s updaters.Spec, next steps.Step, src *UpdaterSource) steps.Step {
	g := *s.Gate
	name := strings.Join(g.Argv, " ")
	return steps.Step{
		ID: "updater-" + s.ID + "-gate", Title: "Checking " + s.Title + "…", LogLabel: s.Title + " checked",
		Category: logstore.Update,
		Run: func(ctx context.Context, env steps.Env) steps.Result {
			if env.DryRun {
				return steps.Result{Output: "[dry-run] would check: " + name, InsertNext: &next}
			}
			d := g.Timeout
			if d <= 0 {
				d = updaters.GateTimeout
			}
			pctx, cancel := context.WithTimeout(ctx, d)
			defer cancel()
			exit, out, err := src.probe(pctx, g.Argv)
			if err != nil {
				why := fmt.Sprintf("%q could not run: %v", name, err)
				if errors.Is(pctx.Err(), context.DeadlineExceeded) {
					why = fmt.Sprintf("%q timed out after %s", name, d)
				}
				return steps.Result{Skip: why}
			}
			if run, why := g.Eval(exit, out); !run {
				return steps.Result{Skip: why}
			}
			return steps.Result{Output: name + ": ok", InsertNext: &next}
		},
	}
}
