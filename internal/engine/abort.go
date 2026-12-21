package engine

import (
	"strings"

	"github.com/Enzord758/archmaid/internal/steps"
)

// abort ends the action in progress at once, as the TUI's abortRunning
// does, from wherever it stands:
//
//   - a discovery in flight is stopped (Stop with its Seq);
//   - an open prompt is withdrawn (PromptClosed), a password check in
//     flight resolves as not granted (AuthResolved{}), and a probe or
//     faillock read in flight is forgotten: their late answers are ignored;
//   - a running step is stopped (Stop: the Driver sends SIGINT and, after
//     its grace, SIGKILL, or cancels an in-process step's ctx with plain
//     context.Canceled, which the downloads delete logs as its own ABORT),
//     its askpass request hung up on (the Driver has already killed a sudo
//     still at its prompt on the Stop: see Stop), its polkit wait resolved, and it ends
//     with Aborted. A child step gets an ABORT entry, "Run aborted", in its
//     category's log with the output so far (logAborted); an in-process
//     step writes its own (the downloads delete).
//
// Steps still pending get no event: Finished counts them in NotRun. The
// action is OutcomeAborted once any step started, else OutcomeCancelled;
// last-run.json says the same, counting the aborted step and the pending
// ones as skipped (record).
func (s *Session) abort(o *Output) {
	r := s.run
	if r.discoverSeq != 0 {
		o.effect(Stop{Seq: r.discoverSeq})
		r.discoverSeq = 0
	}
	if r.prompt != 0 && r.promptFor != promptAskpass { // an askpass prompt goes with its step
		o.event(PromptClosed{ID: r.prompt})
		r.prompt = 0
	}
	if r.checking {
		o.event(AuthResolved{})
		r.checking = false
	}
	r.probing, r.faillockFor, r.root = false, faillockNone, nil
	if st := r.running(); st != nil {
		o.effect(Stop{Seq: r.stepSeq})
		r.stepSeq = 0
		s.dropAskpass(o)
		if r.polkitWait {
			s.resolvePolkit(o, AuthResolved{})
		}
		st.status = steps.Aborted
		s.logAborted(o, st.step)
		o.event(Aborted{ID: st.step.ID, Index: r.cur, Elapsed: s.now().Sub(r.stepAt)})
	} else if r.comb != nil && r.comb.running && r.stepSeq != 0 {
		// A combined call between two parts: stop it all the same (once
		// the helper runs as root, the Driver can only note the stop).
		o.effect(Stop{Seq: r.stepSeq})
		r.stepSeq = 0
	}
	outcome := OutcomeCancelled
	switch {
	case r.report != nil:
		outcome = OutcomeReport // the report was the action's end
	case r.anyStarted():
		outcome = OutcomeAborted
	}
	s.finish(o, outcome)
}

// anyStarted reports whether any step of the plan started.
func (r *run) anyStarted() bool {
	for _, sl := range r.plan {
		switch sl.status {
		case steps.OK, steps.Failed, steps.Aborted, steps.Running:
			return true
		}
	}
	return false
}

// logAborted writes the ABORT entry of the step the user stopped, so its
// category log exists after a stop (the run folder held only audit.log
// before) and says "Run aborted" with whatever the step had printed. An
// in-process step is left out: its Run writes its own record of what it
// did (the downloads delete's ABORT).
func (s *Session) logAborted(o *Output, st steps.Step) {
	r := s.run
	if st.Run != nil {
		return
	}
	body := strings.Join(r.out, "\n")
	if len(r.out) > 0 {
		body += "\n"
	}
	r.out, r.childRun = nil, 0
	what := strings.TrimSuffix(strings.TrimSuffix(st.Title, "…"), "...")
	if what == "" {
		what = st.LogLabel
	}
	s.log(o, st.LogCategory(), "ABORT", "Run aborted: "+what, body)
}
