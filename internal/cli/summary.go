package cli

import (
	"fmt"
	"strings"

	"github.com/Enzord758/archmaid/internal/engine"
	runreport "github.com/Enzord758/archmaid/internal/report"
)

// summary prints the end of the run: how it ended, the steps' tally and what
// the run changed (the Driver's RunReport, sized with report.HumanBytes as
// the TUI does), then the folder of the run's logs.
func (r *runner) summary(f engine.Finished) {
	if f.Outcome == engine.OutcomeCancelled && !r.aborted {
		// A declined gate or a cancelled password: no run, no summary.
		r.printf("Nothing was run.\n")
		return
	}
	if r.aborted && !r.ran {
		// Stopped at a question, before any step.
		r.printf("%s\n", r.yellow("Stopped. Nothing was run."))
		return
	}
	r.printf("\n%s\n", r.bold("Summary"))
	switch {
	case r.aborted || f.Outcome == engine.OutcomeAborted && r.aborting:
		r.printf("%s\n", r.yellow("Stopped by you after "+fmtDur(f.Elapsed)+"."))
	case f.Outcome == engine.OutcomeAborted:
		r.printf("%s\n", r.yellow("Ended early: a required step was declined, after "+fmtDur(f.Elapsed)+"."))
	case f.Outcome == engine.OutcomeNotice, f.Outcome == engine.OutcomeReport:
		if r.failed {
			r.printf("%s\n", r.red("Failed."))
		} else {
			r.printf("Done.\n")
		}
	case r.problems(&f):
		r.printf("%s\n", r.red("Finished with problems in "+fmtDur(f.Elapsed)+"."))
	default:
		r.printf("%s\n", r.green("Finished in "+fmtDur(f.Elapsed)+"."))
	}
	if r.report != nil {
		r.reportLines(r.report.Report)
	} else if f.Outcome == engine.OutcomeCompleted || f.Outcome == engine.OutcomeAborted {
		f.Errs, f.Refused = max(f.Errs, r.stepErrs), max(f.Refused, r.stepRefused)
		r.printf("Steps: %s\n", tally(f, r.failedSteps))
	}
	if dir := r.logFolder(); dir != "" {
		r.printf("Logs: %s\n", dir)
	}
}

// failedNames is " (A, B)" for the steps that failed, "" for none.
func failedNames(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return " (" + strings.Join(names, ", ") + ")"
}

func tally(f engine.Finished, failed []string) string {
	parts := []string{fmt.Sprintf("%d failed%s", f.Errs, failedNames(failed)), fmt.Sprintf("%d skipped", f.Skipped)}
	if f.Refused > 0 {
		parts = append(parts, fmt.Sprintf("%d not authorised", f.Refused))
	}
	if f.NotRun > 0 {
		parts = append(parts, fmt.Sprintf("%d not run", f.NotRun))
	}
	return strings.Join(parts, ", ")
}

func (r *runner) reportLines(rep runreport.Report) {
	if rep.Steps.Total() > 0 {
		r.printf("Steps: %d done, %d skipped, %d failed%s\n", rep.Steps.Done, rep.Steps.Skipped, rep.Steps.Failed, failedNames(r.failedSteps))
	}
	if p := rep.Packages; p != nil {
		if n := len(p.Upgraded); n > 0 {
			s := fmt.Sprintf("%d upgraded", n)
			if p.AURUpgraded > 0 {
				s += fmt.Sprintf(" (%d AUR)", p.AURUpgraded)
			}
			r.printf("Packages:  %s\n", s)
		}
		if n := len(p.Installed); n > 0 {
			r.printf("Installed: %d\n", n)
		}
		if n := len(p.Removed); n > 0 {
			r.printf("Removed:   %d\n", n)
		}
		if p.Partial {
			r.printf("%s\n", r.dim("(pacman.log was rotated during the run: the counts are partial)"))
		}
	}
	if o := rep.Orphans; o != nil {
		r.printf("Orphans:   %d removed, %d with their dependencies\n", len(o.Names), o.Total)
	}
	if len(rep.Freed) > 0 {
		s := runreport.HumanBytes(rep.FreedBytes)
		if rep.FreedPartial {
			s = "at least " + s
		}
		r.printf("Freed:     %s\n", s)
		for _, a := range rep.Freed {
			v := "unknown"
			if a.Known {
				v = runreport.HumanBytes(a.Bytes)
			}
			r.printf("  %-30s %s\n", a.Label, v)
		}
	}
	if c := rep.Cache; c != nil {
		r.printf("The package cache still holds %s (%d packages); \"Clear caches\" frees it.\n", runreport.HumanBytes(c.Bytes), c.Packages)
	}
	if len(rep.Attention) > 0 {
		r.printf("%s\n", r.bold("Needs your attention"))
	}
	for _, a := range rep.Attention {
		r.printf("  %s %s\n", r.yellow("!"), a.Text)
	}
}

// logFolder names the run's log folder: Options.LogDir, else the newest run
// under the state folder (the dry-run slot for a dry run) if it exists.
func (r *runner) logFolder() string {
	if r.opts.LogDir != nil {
		if d := r.opts.LogDir(); d != "" {
			return d
		}
	}
	return RunFolder(r.opts.StateDir, r.opts.DryRun)
}
