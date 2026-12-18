package actions

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"github.com/Enzord758/archmaid/internal/aurhelper"
	"github.com/Enzord758/archmaid/internal/logstore"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/proc"
	"github.com/Enzord758/archmaid/internal/steps"
	"github.com/Enzord758/archmaid/internal/sysbin"
)

// The fixed queues. Optional or destructive steps carry their own confirm, so
// a front end drives every queue the same way.

func fullCleanupSteps(env Env) []steps.Step {
	aur := env.aurHelper()
	queue := []steps.Step{
		// The AUR audit runs first, directly in front of the update, so a
		// maintainer change can gate the update before the AUR helper builds anything
		// (see Env.AuditStep). Read-only; one network call.
		env.AuditStep(),
		// Then the system update (updateStep), then clean up the result. It's
		// also non-destructive and abortable, so it doubles as a soft buffer
		// before the destructive steps begin. NeedsPriv so credentials are
		// primed + kept alive — the AUR helper shells out to sudo pacman itself,
		// and that sudo reads the primed ticket. In the TUI, NeedsPriv also
		// puts archmaid's sudo wrapper first on its PATH
		// (privilege/sudowrap.go): a sudo the helper, makepkg or the step itself
		// start by name asks through archmaid's popup whenever it needs the
		// password (no reusable ticket, or one that lapsed mid-run), never on
		// the tty.
		//
		// hyprpm is run as the LAST step: hyprpm drops the sudo ticket on exit
		// (NSys::root::dropSudo → sudo -k), which would kill the primed
		// credentials mid-queue and force a re-prompt for every later sudo step.
		updateStep(env),
		{
			ID: steps.IDPaccache, Verb: steps.VerbPaccache,
			Title: "Cleaning package cache…", LogLabel: "Old package cache cleaned",
			Argv: []string{"sudo", "paccache", "-r"}, NeedsPriv: true,
		},
		// Orphans are looked for here, after the update, not when the queue
		// is built: an upgrade can orphan packages of its own, and the list
		// the removal acts on must be the one its confirm showed. The probe
		// puts the removal step right after itself when it finds any (see
		// findOrphans), so building this queue runs nothing.
		orphanProbeStep(env),
		aurCacheStep(aur, false),
		// Temp files are aged out by the system's own tmpfiles.d rules (on
		// Arch: /tmp after 10 days, /var/tmp after 30), not a hand-rolled
		// find/rm. The rules know what must survive — the sockets and lock
		// dirs of running sessions, and their x/X exclusions — where a blanket
		// `rm -rf` of anything two days old pulled those out from under live
		// programs.
		{
			ID: steps.IDTmpfiles, Verb: steps.VerbCleanTmp,
			Title: "Cleaning old temp files…", LogLabel: "Temp files cleaned per tmpfiles.d rules",
			Argv: []string{"sudo", "systemd-tmpfiles", "--clean"}, NeedsPriv: true,
			AlwaysLog: true,
		},
		{
			ID: steps.IDJournal, Verb: steps.VerbVacuumJournal,
			Title: "Vacuuming logs…", LogLabel: "Old logs removed",
			Argv: []string{"sudo", "journalctl", "--vacuum-time=2weeks"}, NeedsPriv: true,
			AlwaysLog: true,
		},
		{
			ID: steps.IDIntegrity, Verb: steps.VerbCheckFiles,
			Title: "Checking package integrity…", LogLabel: "Package integrity check completed",
			Argv: []string{"sudo", "pacman", "-Qkq"}, NeedsPriv: true,
		},
	}

	if env.Polkit {
		queue = polkitFullCleanup(queue, aur)
	}

	// Hyprland plugins go last: hyprpm drops the sudo ticket on exit, so after
	// this step nothing must need sudo anymore (see the hyprpm note above).
	if _, err := env.lookPath("hyprpm"); err == nil {
		queue = append(queue, steps.Step{
			ID:    steps.IDHyprpm,
			Title: "Updating Hyprland plugins…", LogLabel: "Hyprland plugins updated",
			Argv: []string{"hyprpm", "update"},
			// hyprpm elevates itself (sudo by name, to install its headers)
			// and is no root step: SudoByName gives its child the askpass
			// and the sudo wrapper in the TUI, so that sudo never prompts
			// on the tty (#194). The GUI's child has no tty and keeps none.
			SudoByName: !env.Polkit,
		})
	}

	// After the last root step: the ticket drop, then the updaters.
	return finishQueue(queue, UpdaterSteps(env))
}

// fullCleanupRoot are Full Cleanup's root steps, in the order the root
// helper's full-cleanup runs them (after the orphan removal, which the
// probe inserts in front of them).
var fullCleanupRoot = []string{steps.IDPaccache, steps.IDPkgCacheUninstalled, steps.IDTmpfiles,
	steps.IDJournal, steps.IDIntegrity}

// aurCacheStep is Full Cleanup's AUR cache step for the AUR helper h (paru or
// yay, internal/aurhelper). Its ID stays IDYayCache: renaming it would break
// the logs and transcripts that key on it.
//
// Under sudo (aurOnly false) the helper runs `sudo pacman -Sc` itself.
// NeedsPriv gives its child what the update step's gets in the TUI, the askpass and
// the sudo wrapper first on its PATH, so that sudo asks through the popup
// whenever it has no reusable ticket, never on the tty (it did, #194). Under
// polkit (the GUI, aurOnly) the step is split (polkitFullCleanup): pacman -Sc
// goes into the root helper's one call, and the helper cleans only its own
// cache with --aur, without sudo, so it is no root step there.
//
// With no helper installed the step is an in-process one that says so and
// does nothing, so the checklist shows why there is no AUR cleaning.
func aurCacheStep(h aurhelper.Helper, aurOnly bool) steps.Step {
	st := steps.Step{ID: steps.IDYayCache, Title: "Cleaning AUR cache…", LogLabel: "AUR cache cleaned"}
	if h.None() {
		st.Run = func(context.Context, steps.Env) steps.Result {
			return steps.Result{Output: "No AUR helper (paru or yay) is installed: nothing to clean."}
		}
		return st
	}
	st.Argv = h.CleanArgv(aurOnly, aurColourArgs())
	st.NeedsPriv = !aurOnly
	return st
}

// polkitFullCleanup is Full Cleanup's queue under polkit, where the owner's
// rule is ONE polkit dialog per run (as the TUI asks one sudo password):
// its root steps run as one root-helper full-cleanup call (Step.Combine;
// the engine asks their confirms first, then shows one dialog). For that
// they must be consecutive, so the orphan probe moves up to right after
// the update (the removal it inserts is the call's first part), the root
// steps follow in the helper's order, and the AUR cache moves behind them.
//
// The GUI's other rule is as few password prompts as possible, and none
// stored. Without a terminal, sudo's ticket is keyed on its parent process,
// so the AUR helper's `sudo pacman -Sc` asked through askpass again after
// the update's. It is split instead: pacman -Sc becomes a part of the one
// call (IDPkgCacheUninstalled, the helper's clean-uninstalled, after the
// orphan removal so their packages go too), and the AUR cache step runs
// `<helper> -Sc --aur --noconfirm`, which cleans only the helper's own build
// cache as the user: in yay (v13.0.1, clean.go and parser.go) and paru
// (command_line.rs, clean.rs) --aur sets the AUR mode, in which -Sc runs no
// pacman and needs no root, so no sudo. That leaves the update as the only step
// with an askpass. The sudo queue (the TUI) is untouched.
func polkitFullCleanup(queue []steps.Step, aur aurhelper.Helper) []steps.Step {
	byID := map[string]steps.Step{}
	for _, s := range queue {
		byID[s.ID] = s
	}
	byID[steps.IDPkgCacheUninstalled] = steps.Step{
		ID: steps.IDPkgCacheUninstalled, Verb: steps.VerbFullCleanup,
		Title: "Removing uninstalled packages from cache…", LogLabel: "Uninstalled packages' cache removed",
		// What the helper runs as root, shown, never started: the step
		// runs only as a part of the full-cleanup call.
		Argv: []string{"pacman", "-Sc", "--noconfirm"}, NeedsPriv: true,
	}
	byID[steps.IDYayCache] = aurCacheStep(aur, true) // no sudo here: a plain user step
	out := []steps.Step{byID[steps.IDAURAudit], byID[steps.IDUpdate], byID[steps.IDOrphansProbe]}
	for _, id := range fullCleanupRoot {
		s := byID[id]
		s.Combine = steps.VerbFullCleanup
		out = append(out, s)
	}
	return append(out, byID[steps.IDYayCache])
}

// updateSteps is the Update system action's queue: the same AUR audit gate
// as Full Cleanup (the AUR helper builds what it updates, so a maintainer
// change must be able to stop the update; see Env.AuditStep), then the
// update.
func updateSteps(env Env) []steps.Step {
	return finishQueue([]steps.Step{env.AuditStep(), updateStep(env)}, UpdaterSteps(env))
}

// updateStep is the system update: with an AUR helper, its -Syu, which
// updates the repos and the AUR in one run (so there is no separate pacman
// step); without one, `sudo pacman -Syu`. NeedsPriv: both run sudo, so
// credentials are primed and kept alive and, in the TUI, the sudo they start
// by name asks through archmaid's popup (see fullCleanupSteps). AlwaysLog: it
// changes more than any other step (a full system upgrade), so its output is
// kept even when it succeeds.
func updateStep(env Env) steps.Step {
	return steps.Step{
		ID:    steps.IDUpdate,
		Title: "Updating system…", LogLabel: "System updated",
		Argv: updateArgv(env.aurHelper(), env.helperSudo(), env.helperSudoFlag(), aurColourArgs()), NeedsPriv: true,
		Category: logstore.Update, AlwaysLog: true, LogArgv: true,
	}
}

// updateArgv is the update's command line for AUR helper h (none: pacman),
// and colour (aurColourArgs). Display, the dry-run text and the logs all come
// from it, so they show every flag.
//
// With a helper it is `<h> -Syu --noconfirm` plus the flags that keep every
// interactive menu from waiting for input, which nothing feeds (stdin is
// /dev/null, or no tty at all):
//
//   - yay v13.1.0: --noconfirm makes its menus answer themselves with their
//     default (pkg/text/input.go:13-19 GetInput returns the answer, empty, at
//     once; pkg/upgrade/service.go:392 the upgrade menu, pkg/menus/
//     clean_menu.go:55, diff_menu.go:202 and edit_menu.go:130 the others) —
//     but a diff or edit menu whose answer is non-empty (answerdiff or
//     answeredit in the owner's config) goes on to "Proceed with install?",
//     which ignores --noconfirm (diff_menu.go:213 and edit_menu.go:143 call
//     ContinueTask(…, true, false)) and would wait on stdin. The menus run
//     as hooks only while cleanmenu, diffmenu and editmenu are on
//     (pkg/sync/workdir/preparer.go:73,81,89), and --cleanmenu=false,
//     --diffmenu=false and --editmenu=false turn them off from the command
//     line (pkg/settings/args.go:158-163; doc/yay.8, "--cleanmenu"). Every
//     other question takes settings.NoConfirm (clean.go:101,111;
//     pkg/sync/workdir/preparer.go:125; pkg/sync/srcinfo/pgp/keys.go:88;
//     pkg/sync/sync.go:152).
//   - paru v2.2.1: --noconfirm makes ask() take its default and input() return
//     "" (src/util.rs:187,211), but review() still pipes the PKGBUILD diffs
//     through a pager unless --skipreview (Arg::Long("skipreview") in
//     src/command_line.rs; src/install.rs review) is given, so the argv has
//     it. The upgrade menu, which input() would feed an empty answer, is
//     turned off for good by --noupgrademenu (src/command_line.rs:241,
//     src/upgrade.rs:279: with it off the AUR and devel upgrades are taken
//     without a menu).
//
// Both take --color as a global they hand to pacman (aurColourArgs), and
// the programs they run are pinned on the command line (privilege.HelperPins,
// docs/design/update-privilege.md, question 3): sudo is the given sudo, the
// rest Arch's own, so a config file cannot swap them. `sudo pacman -Syu` has
// no helper and no pins.
func updateArgv(h aurhelper.Helper, sudo, sudoFlag string, colour []string) []string {
	var a []string
	switch h.Name {
	case aurhelper.Yay:
		a = append([]string{h.Name, "-Syu", "--noconfirm", "--cleanmenu=false", "--diffmenu=false", "--editmenu=false"}, helperPins(h.Name, sudo, sudoFlag)...)
	case aurhelper.Paru:
		a = append([]string{h.Name, "-Syu", "--noconfirm", "--skipreview", "--noupgrademenu"}, helperPins(h.Name, sudo, sudoFlag)...)
	default:
		a = []string{"sudo", "pacman", "-Syu", "--noconfirm"}
	}
	return append(a, colour...)
}

// orphanProbeStep is Full Cleanup's orphan check: an in-process step that runs
// after the update and, if it finds orphans, puts their removal right after
// itself (see findOrphans; under polkit, findOrphansPolkit). It only reads,
// so it runs in a dry run too.
func orphanProbeStep(env Env) steps.Step {
	run := findOrphans
	if env.Polkit {
		run = findOrphansPolkit(env.PlanOrphans)
	}
	return steps.Step{
		ID: steps.IDOrphansProbe, Verb: steps.VerbPlanOrphans,
		Title: "Finding orphaned packages…", LogLabel: "Orphaned packages checked",
		Category: logstore.Orphans,
		Run:      run,
	}
}

// findOrphans lists the orphans as they are now — after the update, which can
// orphan packages itself — and previews what `pacman -Rns` would take with
// them. With any found, the result inserts the removal step after the probe,
// with exactly these names and a confirm that shows both counts; with none,
// nothing follows. A failing query fails the step and inserts nothing: no
// removal is offered without its preview.
func findOrphans(ctx context.Context, _ steps.Env) steps.Result {
	orphans, err := orphanPackages(ctx)
	if err != nil {
		return steps.Result{Output: "Couldn't list orphaned packages: " + err.Error(), Err: err}
	}
	if len(orphans) == 0 {
		return steps.Result{Output: "No orphaned packages."}
	}
	cascade, err := orphanRemovalPreview(ctx, orphans)
	if err != nil {
		return steps.Result{Output: "Couldn't preview the orphan removal: " + err.Error(), Err: err}
	}
	st := orphanRemoval(orphans, cascade)
	st.Argv = append([]string{"sudo", "pacman", "-Rns", "--noconfirm", "--"}, orphans...)
	return steps.Result{Output: orphanSummary(orphans, cascade), InsertNext: &st}
}

// errNoPlanner fails the polkit probe when the front end handed in no
// Env.PlanOrphans.
var errNoPlanner = errors.New("no plan-orphans runner for the root helper")

// findOrphansPolkit is the orphan probe under polkit. There the removal runs
// as the root helper's remove-orphans, which takes nothing but a plan hash,
// so the probe asks the helper for the plan (plan-orphans: as the user,
// read-only, never through pkexec) instead of running pacman itself. The
// removal's Items and Cascade, which its confirm lists, are the plan's
// Direct and Cascade, and its Plan carries the hash committing to them; the
// helper removes nothing unless the plan, recomputed as root, still has that
// hash. A failed plan fails the probe and inserts nothing.
func findOrphansPolkit(plan func(context.Context) (steps.OrphanPlan, error)) func(context.Context, steps.Env) steps.Result {
	return func(ctx context.Context, _ steps.Env) steps.Result {
		if plan == nil {
			return steps.Result{Output: "Couldn't plan the orphan removal: " + errNoPlanner.Error(), Err: errNoPlanner}
		}
		p, err := plan(ctx)
		if err != nil {
			return steps.Result{Output: "Couldn't plan the orphan removal: " + err.Error(), Err: err}
		}
		if len(p.Direct) == 0 {
			return steps.Result{Output: "No orphaned packages."}
		}
		direct, cascade := slices.Clone(p.Direct), slices.Clone(p.Cascade)
		st := orphanRemoval(direct, cascade)
		// What the helper runs as root, without sudo. It is shown, never
		// started: the helper gets only the hash (helperclient.Argv).
		st.Argv = append([]string{"pacman", "-Rns", "--noconfirm", "--"}, direct...)
		st.Plan = &steps.OrphanPlan{Hash: p.Hash, Direct: slices.Clone(direct), Cascade: slices.Clone(cascade)}
		// The first part of Full Cleanup's one root-helper call
		// (polkitFullCleanup): its hash goes to full-cleanup --orphans.
		st.Combine = steps.VerbFullCleanup
		return steps.Result{Output: orphanSummary(direct, cascade), InsertNext: &st}
	}
}

// orphanRemoval is the removal step for orphans and their cascade, all but
// its Argv: Items are the orphans, Cascade everything -Rns takes with them,
// and the confirm gives both counts.
func orphanRemoval(orphans, cascade []string) steps.Step {
	msg := fmt.Sprintf("Remove %d orphaned package(s)?", len(orphans))
	if total := len(cascade); total > len(orphans) {
		msg = fmt.Sprintf("Remove %d orphaned package(s) — %d total once dependencies cascade?",
			len(orphans), total)
	}
	return steps.Step{
		ID: steps.IDOrphansRemove, Verb: steps.VerbRemoveOrphans,
		Title: "Removing orphaned packages…", LogLabel: "Orphaned packages removed",
		NeedsPriv: true, Optional: true,
		Confirm:   msg,
		Items:     orphans,
		Cascade:   cascade,
		Category:  logstore.Orphans,
		AlwaysLog: true,
	}
}

// orphanSummary is the probe's output: the orphans, then the cascade.
func orphanSummary(orphans, cascade []string) string {
	out := fmt.Sprintf("%d orphaned package(s): %s\npacman -Rns would remove %d package(s)",
		len(orphans), strings.Join(orphans, " "), len(cascade))
	if len(cascade) > 0 {
		out += ":\n  " + strings.Join(cascade, "\n  ")
	}
	return out
}

// orphanPackages lists packages installed as dependencies that nothing needs
// anymore (pacman -Qdtq). pacman reports "none" by exiting 1 without a word,
// so that is an empty list; any other failure is an error.
func orphanPackages(ctx context.Context) ([]string, error) {
	out, err := proc.Query(ctx, "pacman", "-Qdtq", "--color", "never")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && len(out) == 0 && len(exit.Stderr) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := nonEmptyLines(string(out))
	if err := checkPackageNames("pacman -Qdtq", names); err != nil {
		return nil, err
	}
	return names, nil
}

// orphanRemovalPreview lists what `pacman -Rns <orphans>` will actually
// remove: -s recursively drops each target's own dependencies too, once
// nothing else needs them, so the true total can run well past len(orphans)
// (a real run confirmed 23 and removed 46). --print performs no changes and
// needs no root; it conflicts with -n/--nosave, so this probe uses -Rs, not
// -Rns — the dropped -n only affects whether removed configs are kept as
// .pacsave, not what gets selected.
func orphanRemovalPreview(ctx context.Context, orphans []string) ([]string, error) {
	out, err := proc.Query(ctx, "pacman", append([]string{"-Rs", "--print", "--color", "never", "--"}, orphans...)...)
	if err != nil {
		return nil, err
	}
	return nonEmptyLines(string(out)), nil
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// helperPins is privilege.HelperPins for the update; the sudo is always
// absolute here, and the helper one of the two it knows.
func helperPins(helper, sudo, sudoFlag string) []string {
	if !strings.HasPrefix(sudo, "/") {
		sudo = "/usr/bin/" + sudo // a test or e2e build's bare sysbin name
	}
	pins, err := privilege.HelperPinsFlag(helper, sudo, sudoFlag)
	if err != nil {
		panic(err) // unreachable: see above
	}
	return pins
}

// helperSudo is the sudo the AUR helper is pinned to (Env.HelperSudo).
func (e Env) helperSudo() string {
	if e.HelperSudo != nil {
		if s := e.HelperSudo(); s != "" {
			return s
		}
	}
	return sysbin.Sudo
}

// helperSudoFlag is the flag the AUR helper's sudo gets (--sudoflags): -A, to
// ask through the askpass, unless the front end has none wired up
// (Env.HelperNoAskpass), when it is -n.
func (e Env) helperSudoFlag() string {
	if e.HelperNoAskpass != nil && e.HelperNoAskpass() {
		return "-n"
	}
	return "-A"
}
