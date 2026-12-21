package driver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/helperclient"
	"github.com/Enzord758/archmaid/internal/logstore"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/proc"
	"github.com/Enzord758/archmaid/internal/sanitize"
	"github.com/Enzord758/archmaid/internal/steps"
	"github.com/Enzord758/archmaid/internal/sysbin"
)

// effect starts one Effect, on the loop (see the package doc). WriteLog is
// not here: apply carries it out itself (writeLog), to know what was written.
func (d *Driver) effect(e engine.Effect) {
	switch e := e.(type) {
	case engine.Probe:
		d.work(func() engine.Input { return engine.ProbeDone{Cached: d.cfg.Priv.Probe(d.root)} })
	case engine.Authenticate:
		d.rootRan = true         // a ticket may be minted from here on: the run's end drops it
		pw := string(e.Password) // only in this closure, for privilege
		d.work(func() engine.Input {
			detail, err := d.cfg.Priv.Authenticate(d.root, pw)
			return engine.AuthDone{OK: err == nil, Detail: detail, Err: err,
				NoTicket: errors.Is(err, privilege.ErrNoTicket)}
		})
	case engine.KeepAlive:
		if e.On {
			d.rootRan = true // a cached ticket is being kept alive: the run's end drops it
		}
		d.setKeepAlive(e.On)
	case engine.ReadFaillock:
		d.work(func() engine.Input {
			return d.cfg.Faillock()
		})
	case engine.Discover:
		ctx, cancel := context.WithCancelCause(d.root)
		d.cancels[e.Seq] = cancel
		d.work(func() engine.Input { return engine.Discovered{Seq: e.Seq, Discovery: e.Run(ctx, e.Env)} })
	case engine.StartStep:
		d.startStep(e)
	case engine.Stop:
		if c := d.children[e.Seq]; c != nil {
			// A sudo of this step that waits at its password prompt is
			// killed first, never hung up on (stopAsk, #355); then the
			// sudo-first stop (#352).
			d.stopping[e.Seq] = true
			for id, a := range d.asks {
				if s, ok := a.(sudoAsk); ok && s.seq == e.Seq {
					d.stopAsk(id)
				}
			}
			d.stopChild(c) // SIGINT (its sudos first), SIGKILL after the graces; its pump reaps it
		}
		d.release(e.Seq, nil) // plain context.Canceled: an abort
	case engine.RunHook:
		err := e.Fn()
		if err != nil {
			d.report(fmt.Errorf("driver: hook of step %q: %w", e.Step, err))
		}
		d.local = append(d.local, msg{in: engine.HookDone{Seq: e.Seq, Err: err}})
	case engine.WriteLastRun:
		if err := d.cfg.Log.WriteLastRun(e.Record); err != nil {
			d.report(fmt.Errorf("driver: writing the last run: %w", err))
		}
	case engine.RefreshUpdates:
		if f := d.cfg.RefreshUpdates; f != nil {
			d.goRun(func() {
				if err := f(d.root); err != nil {
					d.refreshFailed(err)
				}
			})
		}
	case engine.StartPrefetch:
		if d.cfg.Prefetch == nil || d.prefetch[e.Name] != nil {
			return
		}
		if p := d.cfg.Prefetch(e.Name); p != nil {
			d.prefetch[e.Name] = p
		}
	case engine.CancelPrefetch:
		d.cancelPrefetch(e.Name)
	case engine.AnswerAskpass:
		a := d.asks[e.Req]
		if a == nil {
			return // hung up already; the Session asks only for an open one
		}
		pw := string(e.Password)
		d.work(func() engine.Input {
			detail, err := d.answerUser(a, pw)
			return engine.AskpassAnswered{Req: e.Req, OK: err == nil, Detail: detail}
		})
	case engine.HangUpAskpass:
		if a := d.asks[e.Req]; a != nil {
			a.cancel()
			delete(d.asks, e.Req)
		}
	}
}

// stopAsk ends open request id because its step is being stopped. A
// sudo request verified against the step's child is ended by
// privilege.Request.StopSudo: that sudo is still inside pam_authenticate,
// waiting for this request, so it is SIGKILLed and only then hung up on.
// A hang-up alone (the Session's HangUpAskpass, which comes after the
// Stop and then finds nothing) fails sudo's PAM conversation, and Arch's
// system-auth counts that as a pam_faillock failure: before #352 yay's
// SIGKILL to sudo mostly beat the hang-up, since #352 it never did (#354,
// #355). The SIGINT the sudo-first stop sends does nothing there: sudo
// blocks it while it authenticates.
//
// An answer su has accepted and that is going out wins over the stop
// (privilege.ErrAnswered): that sudo has its password and may be running
// pacman as root, so it is left to the sudo-first stop, never killed. An
// answer still in su's check loses: it ends with ErrEnded, nothing
// written. Anything else (an unverified request, polkit's agent, whose
// cancel cost is decided in HANDOVER) is hung up on as before.
func (d *Driver) stopAsk(id uint64) {
	a := d.asks[id]
	delete(d.asks, id)
	s, ok := a.(sudoAsk)
	if !ok || s.seq == 0 {
		if a != nil {
			a.cancel()
		}
		return
	}
	d.stopSudo(s.r)
}

// stopSudo ends r, a request of a step being stopped (stopAsk) or one
// that reached the Driver as it tore down (end): StopSudo kills a verified
// request's sudo, then hangs up; an answer going out is left alone; an
// unverified request is hung up on. Safe on any goroutine.
func (d *Driver) stopSudo(r *privilege.Request) {
	switch err := r.StopSudo(); {
	case err == nil, errors.Is(err, privilege.ErrAnswered):
	case errors.Is(err, privilege.ErrUnverified):
		r.Cancel()
	default:
		d.report(fmt.Errorf("driver: a stopped step's sudo was waiting for its password: %w", err))
	}
}

// writeLog carries out a WriteLog and reports whether the entry is written.
func (d *Driver) writeLog(e engine.WriteLog) bool {
	if err := d.cfg.Log.Append(e.Category, e.Kind, e.Label, e.Body); err != nil {
		d.report(fmt.Errorf("driver: writing the %s log: %w", e.Category, err))
		return false
	}
	return true
}

// refreshFailed records a RefreshUpdates that failed (no user manager or
// unit and no installed check, as on a machine running the TUI over ssh;
// a hung systemctl): one WARN line in the run's update log, never a
// Report, which the TUI prints on the terminal after it quits. The refresh
// is best effort and the run is over. Only a failed log write is reported.
// It runs on a worker: a Store is safe for that (Append opens its file
// each time, O_APPEND).
func (d *Driver) refreshFailed(err error) {
	label := "Widget update count not refreshed: " + sanitize.OneLine(err.Error())
	if lerr := d.cfg.Log.Append(logstore.Update, "WARN", label, ""); lerr != nil {
		d.report(fmt.Errorf("driver: writing the %s log: %w (the update count refresh failed: %v)", logstore.Update, lerr, err))
	}
}

// cancelPrefetch drops a running prefetch and reaps it.
func (d *Driver) cancelPrefetch(name string) {
	p := d.prefetch[name]
	if p == nil {
		return
	}
	delete(d.prefetch, name)
	p.Cancel()
	d.goRun(func() { <-p.Done() })
}

// setKeepAlive turns the sudo ticket refresh on or off. Off waits for the
// refresh to be over: its context is cancelled, so a `sudo -n -v` in flight
// is killed, and none runs after this returns. Without that, one that was
// running when the ticket was dropped could write it back.
func (d *Driver) setKeepAlive(on bool) {
	switch {
	case on && d.keepAlive == nil:
		off := make(chan struct{})
		done := make(chan struct{})
		ctx, cancel := context.WithCancel(d.root)
		d.keepAlive, d.keepAliveDone = off, done
		d.keepAliveCancel = cancel
		d.goRun(func() { defer close(done); d.refresh(ctx, off) })
	case !on && d.keepAlive != nil:
		close(d.keepAlive)
		d.keepAliveCancel()
		<-d.keepAliveDone
		d.keepAlive, d.keepAliveDone, d.keepAliveCancel = nil, nil, nil
	}
}

// refresh extends the ticket every KeepAliveEvery until off closes.
func (d *Driver) refresh(ctx context.Context, off <-chan struct{}) {
	t := time.NewTicker(d.cfg.KeepAliveEvery)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			d.cfg.Priv.Refresh(ctx)
		case <-off:
			return
		case <-d.stop:
			return
		}
	}
}

// startStep starts a step: in-process on a worker, a helper step through
// the Helper (Polkit), anything else as a child through Priv's command.
func (d *Driver) startStep(e engine.StartStep) {
	st := e.Step
	if d.dropped && !e.Env.DryRun && (st.Asks() || st.Verb != "" || st.Combine != "") {
		// The root part of the queue ended at the drop step: no ticket and no
		// kept password are left, and the user-level steps behind it run with
		// the idea that nothing after the drop gets root. A step that wants it
		// anyway (a queue builder that appended one) is refused, not started.
		err := errors.New("refused: a step that needs root cannot run after the ticket drop (the updaters run without root)")
		d.post(msg{in: engine.StepResult{Seq: e.Seq, Result: steps.Result{Err: err}}})
		return
	}
	if st.NeedsPriv && !e.Env.DryRun {
		d.rootRan = true
	}
	if st.ID == steps.IDDropTicket && !e.Env.DryRun && st.Run != nil {
		// The root part of the queue is over: nothing after this step may
		// find a ticket or a kept password, and the keep-alive stops (it
		// would only extend what the drop removes).
		d.setKeepAlive(false)
		d.keep.Wipe()
		d.dropped = true
		inner := st.Run
		st.Run = func(ctx context.Context, env steps.Env) steps.Result {
			d.dropTicket(ctx)
			return inner(ctx, env)
		}
		e.Step = st
	}
	if run := st.Run; run != nil {
		ctx, cancel := context.WithCancelCause(d.root)
		d.cancels[e.Seq] = cancel
		if p := d.prefetch[st.Prefetch]; st.Prefetch != "" && p != nil {
			run = func(ctx context.Context, _ steps.Env) steps.Result { return p.Run(ctx) }
		}
		d.goRun(func() {
			// Step.Timeout is the step's deadline: its ctx expires, and a
			// step that failed with it has run out of time.
			runCtx := ctx
			if st.Timeout > 0 {
				var stop context.CancelFunc
				runCtx, stop = context.WithTimeout(ctx, st.Timeout)
				defer stop()
			}
			res, failed := runStep(run, runCtx, e.Env)
			if failed != nil {
				d.report(failed)
			} else if res.Err != nil && st.Timeout > 0 && ctx.Err() == nil && errors.Is(runCtx.Err(), context.DeadlineExceeded) {
				res.Err = &TimeoutError{After: st.Timeout}
			}
			d.post(msg{in: engine.StepResult{Seq: e.Seq, Result: res}})
		})
		return
	}
	if d.cfg.Polkit && !e.Env.DryRun && st.Verb != "" {
		d.startHelper(e)
		return
	}
	if d.cfg.Polkit && e.Env.DryRun && st.Verb != "" {
		// A dry run previews the polkit route (the pkexec line, a combined
		// call's parts) and starts nothing: no pkexec, no agent, no dialog.
		d.work(func() engine.Input {
			helperclient.DryRun(e.Seq, st, func(in engine.Input) { d.post(msg{in: in}) })
			return nil
		})
		return
	}
	ch := make(chan proc.Msg, proc.BatchMax)
	opts := proc.Options{DryRun: e.Env.DryRun, WaitDelay: d.cfg.WaitDelay, KillGrace: d.cfg.KillGrace, Detach: d.cfg.Detach}
	if d.cfg.Detach && d.cfg.Pty {
		opts.Pty = true
		if d.cfg.TermCols != nil {
			opts.Cols = d.cfg.TermCols()
		}
	}
	var spec proc.Spec
	if st.UserLevel {
		var err error
		if spec, err = d.userCommand(st.Argv); err != nil {
			// A launcher of root (privilege.ErrRootLauncher): the step fails
			// with that text and nothing starts.
			d.post(msg{in: engine.StepResult{Seq: e.Seq, Result: steps.Result{Output: err.Error(), Err: err}}})
			return
		}
	} else {
		spec = d.cfg.Priv.Command(st.Argv, st.Asks())
	}
	if st.InHome {
		home := os.Getenv("HOME")
		if !filepath.IsAbs(home) {
			err := fmt.Errorf("HOME is %q, not an absolute path: %s is not run outside the home folder", home, st.Title)
			d.post(msg{in: engine.StepResult{Seq: e.Seq, Result: steps.Result{Output: err.Error(), Err: err}}})
			return
		}
		spec.Dir = home
	}
	spec.ExtraEnv = st.Env // the step's own variables (a program's colour switch), for its child only
	if x, ok := d.cfg.Priv.(interface{ UserExtraEnv([]string) []string }); ok && st.UserLevel {
		spec.ExtraEnv = x.UserExtraEnv(st.Env) // never a PATH without the refusing dir first
	}
	d.guardPath(e, spec) // the kept password's PATH guard (pathguard.go)
	c := proc.New(opts).Start(spec, ch, nil)
	if c != nil {
		d.children[e.Seq] = c
		d.childPriv[e.Seq] = st.Asks()
		d.lastChild = e.Seq
		if d.cfg.Detach {
			d.detachedMu.Lock()
			d.detached = append(d.detached, c)
			d.detachedMu.Unlock()
		}
	}
	d.goRun(func() { d.pump(e.Seq, ch, c, st) })
}

// stopChild stops c (proc.Child.Stop); a detached one is kept so teardown
// waits for its whole group (Deps.Detach).
func (d *Driver) stopChild(c *proc.Child) {
	c.Stop()
	if d.cfg.Detach && !slices.Contains(d.stopped, c) {
		d.stopped = append(d.stopped, c)
	}
}

// runStep runs an in-process step, turning a panic into a failed result.
func runStep(run func(context.Context, steps.Env) steps.Result, ctx context.Context, env steps.Env) (res steps.Result, failed error) {
	defer func() {
		if r := recover(); r != nil {
			failed = fmt.Errorf("driver: an in-process step panicked: %v", r)
			res = steps.Result{Err: failed}
		}
	}()
	return run(ctx, env), nil
}

// TimeoutError is the Err of a step that ran past its Step.Timeout and was
// stopped for it.
type TimeoutError struct{ After time.Duration }

func (e *TimeoutError) Error() string { return "timed out after " + e.After.String() }

// pump streams a child's output to the loop, sanitized, up to its done
// (StepExited). It always runs to the done, after a Stop too: that is how
// the child is known to be reaped. It also applies the step's own exit
// rules to the done: an exit code in Step.OKExit is no error, and a child
// stopped by Step.Timeout fails with a *TimeoutError, whatever it exited
// with.
func (d *Driver) pump(seq uint64, ch <-chan proc.Msg, c *proc.Child, st steps.Step) {
	var timedOut atomic.Bool
	if c != nil && st.Timeout > 0 {
		done := make(chan struct{})
		defer close(done)
		d.goRun(func() {
			t := time.NewTimer(st.Timeout)
			defer t.Stop()
			select {
			case <-t.C:
				timedOut.Store(true)
				// The same stop an abort gives: SIGINT, SIGKILL after the
				// grace (the whole group for a detached child). Teardown
				// waits for that group (d.timedOut).
				d.detachedMu.Lock()
				if d.cfg.Detach {
					d.timedOut = append(d.timedOut, c)
				}
				d.detachedMu.Unlock()
				c.Stop()
			case <-done:
			case <-d.stop:
			}
		})
	}
	for {
		b, _ := proc.Next(ch, nil, proc.BatchMax) // no quit channel: Next waits for the done
		if len(b.Lines) > 0 {
			d.post(msg{in: engine.StepOutput{Seq: seq, Lines: clean(b.Lines), Replace: b.Replace}})
		}
		if b.Done {
			d.post(msg{in: engine.StepExited{Seq: seq, Err: exitErr(b.Err, st, timedOut.Load())}})
			return
		}
	}
}

// exitErr is a child's exit error err as its step sees it: nil for an exit
// code the step accepts (Step.OKExit), a *TimeoutError for a child that was
// stopped for running past Step.Timeout, else err itself.
func exitErr(err error, st steps.Step, timedOut bool) error {
	if err == nil {
		return nil
	}
	if timedOut {
		return &TimeoutError{After: st.Timeout}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 && slices.Contains(st.OKExit, exit.ExitCode()) {
		return nil
	}
	return err
}

// clean sanitizes raw output lines, keeping SGR colour (StepOutput's
// contract).
func clean(raw []string) []string {
	lines := make([]string, len(raw))
	for i, l := range raw {
		lines[i] = sanitize.String(l, sanitize.KeepSGR)
	}
	return lines
}

// userCommand is how a UserLevel step's argv runs: privilege's UserCommand
// (no askpass, no sudo wrapper, the refusing dir first on PATH, a launcher of
// root refused) when Priv has one (privilege.Sudo does), else the plain
// command without privilege.
func (d *Driver) userCommand(argv []string) (proc.Spec, error) {
	if u, ok := d.cfg.Priv.(interface {
		UserCommand([]string) (proc.Spec, error)
	}); ok {
		return u.UserCommand(argv)
	}
	return d.cfg.Priv.Command(argv, false), nil
}

// dropTicket drops the sudo ticket (Deps.DropTicket); an error is reported.
// A shutdown does not cancel it: the ticket must go however the run ended
// (privilege.DropTicket bounds it itself). With Deps.Detach (the GUI) the
// default `sudo -k` runs in a session of its own, like every step child: the
// GUI process may have a controlling terminal (it was started from a shell),
// and its children must never reach one. That is also the right key: the GUI
// does no priming of its own (engine.AuthPolkit: no `sudo -v`, no keep-alive),
// so the only ticket it can hold is one a step's own sudo made (`sudo -A
// pacman -Syu` with no AUR helper), made without a terminal and so keyed on
// its parent pid, this process; a terminal-less `sudo -k` from here matches
// that record (sudo timestamp.c: ts_init_key, ts_match_record) and disables it.
func (d *Driver) dropTicket(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)
	drop := d.cfg.DropTicket
	if drop == nil {
		if _, ok := d.cfg.Priv.(privilege.Sudo); !ok {
			return
		}
		drop = privilege.DropTicket
		if d.cfg.Detach {
			drop = detachedSudoK
		}
	} else {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}
	if err := drop(ctx); err != nil {
		d.report(fmt.Errorf("driver: dropping the sudo ticket: %w", err))
	}
}

// dropAtEnd ends a real run that used root and never reached its drop-ticket
// step (an abort, a failed password, a queue that ended early): the ticket
// goes now, on a worker, and the keep-alive stops. A run that had its drop
// step is not dropped twice.
func (d *Driver) dropAtEnd() {
	ran, done := d.rootRan, d.dropped
	d.rootRan, d.dropped = false, false
	if !ran || done {
		return
	}
	d.setKeepAlive(false)
	d.goRun(func() { d.dropTicket(d.root) })
}

// detachedSudoK is privilege.DropTicket for the GUI: the same `sudo -k`, with
// the same bounds (3 s, no SUDO_ASKPASS, stdin /dev/null), in a session of its
// own so that it has no controlling terminal.
func detachedSudoK(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sysbin.Sudo, "-k")
	cmd.Env = privilege.Sudo{}.Env(false)
	cmd.WaitDelay = time.Second
	proc.SetDetached(cmd)
	return cmd.Run()
}
