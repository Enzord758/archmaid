package cli

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/engine/stub"
	runreport "github.com/Enzord758/archmaid/internal/report"
	"github.com/Enzord758/archmaid/internal/steps"
	"golang.org/x/sys/unix"
)

func TestGateYesRunsToTheEnd(t *testing.T) {
	s := start(t, stubDriver(t, catalog()), actions.IDFullCleanup, nil)
	s.waitFor("Proceed with full cleanup? [y/N]")
	out := s.out.String()
	for _, want := range []string{"Plan", " 1. Auditing AUR packages", "[root]", "(y = Proceed)"} {
		if !strings.Contains(out, want) {
			t.Errorf("gate shows no %q:\n%s", want, out)
		}
	}
	s.send("y")
	s.waitFor("Remove 2 orphaned package(s)")
	s.send("n")
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d:\n%s", code, s.out.String())
	}
	out = s.out.String()
	for _, want := range []string{"==> Updating system", "OK", "skipped", "Summary", "Finished in"} {
		if !strings.Contains(out, want) {
			t.Errorf("output has no %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "Plan\n") != 1 {
		t.Errorf("the plan is printed twice:\n%s", out)
	}
}

func TestGateNoCancels(t *testing.T) {
	s := start(t, stubDriver(t, catalog()), actions.IDFullCleanup, nil)
	s.waitFor("Proceed with full cleanup? [y/N]")
	s.send("")
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if out := s.out.String(); !strings.Contains(out, "Nothing was run.") || strings.Contains(out, "==>") {
		t.Errorf("a declined gate:\n%s", out)
	}
}

func TestBadAnswerAsksAgain(t *testing.T) {
	s := start(t, stubDriver(t, catalog()), actions.IDFullCleanup, nil)
	s.waitFor("[y/N]")
	s.send("maybe")
	s.waitFor("Please answer y or n")
	s.send("no")
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
}

func TestOrphanConfirmShowsBothListsAndNeverDefaultsYes(t *testing.T) {
	s := start(t, stubDriver(t, catalog()), actions.IDFullCleanup, nil)
	s.waitFor("[y/N]")
	s.send("y")
	s.waitFor("Remove 2 orphaned package(s)")
	out := s.out.String()
	for _, want := range []string{"Orphaned packages (2):", "  libfoo", "Removed with them (1):", "  libbaz", "[y/N] (y = Remove)"} {
		if !strings.Contains(out, want) {
			t.Errorf("orphan confirm lacks %q:\n%s", want, out)
		}
	}
	s.send("") // Enter: destructive is never yes
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if out := s.out.String(); strings.Contains(out, "removing libbaz") {
		t.Errorf("Enter removed the orphans:\n%s", out)
	}
}

func TestOrphanYesRemoves(t *testing.T) {
	s := start(t, stubDriver(t, catalog()), actions.IDFullCleanup, nil)
	s.waitFor("[y/N]")
	s.send("y")
	s.waitFor("(y = Remove)")
	s.send("yes")
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if out := s.out.String(); !strings.Contains(out, "removing libbaz...") {
		t.Errorf("no removal output:\n%s", out)
	}
}

func TestDefaultYesGateShowsCapitalY(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event {
		switch c.(type) {
		case engine.Start:
			return []engine.Event{engine.NeedsConfirm{ID: 1, Title: "Go on?", Msg: "Go on?", Default: true}}
		case engine.Confirm:
			return []engine.Event{finished(engine.OutcomeCompleted, 0)}
		}
		return nil
	})
	s := start(t, f, "x", nil)
	s.waitFor("Go on? [Y/n]")
	s.send("")
	s.wait()
	if c := f.lastCmd().(engine.Confirm); !c.Yes {
		t.Errorf("Enter on [Y/n] sent %+v", c)
	}
}

func TestConfirmWithTitleBodyAndItems(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event {
		if _, ok := c.(engine.Start); ok {
			return []engine.Event{engine.NeedsConfirm{ID: 1, Title: "Delete 2 files?", Body: "They are old.", Items: []string{"a.iso", "b.iso"}, Destructive: true, Default: true}}
		}
		return []engine.Event{finished(engine.OutcomeCompleted, 0)}
	})
	s := start(t, f, "x", nil)
	s.waitFor("[y/N]")
	out := s.out.String()
	for _, want := range []string{"2 item(s):", "  a.iso", "Delete 2 files?\nThey are old. [y/N]"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q:\n%s", want, out)
		}
	}
	s.send("")
	s.wait()
	if f.lastCmd().(engine.Confirm).Yes {
		t.Error("a destructive confirm took Enter as yes")
	}
}

func servicesFake() *fake {
	return newFake(func(c engine.Command) []engine.Event {
		switch c.(type) {
		case engine.Start:
			return []engine.Event{engine.NeedsSelection{
				ID: 1, Title: "Pick services", Go: "disable",
				Items: []string{"a.service", "b.service", "c.service", "d.service"},
				Rows: []actions.PickRow{
					{Label: "a.service"}, {Label: "b.service", Note: "needed by x"},
					{Label: "c.service", Disabled: true, Note: "running now"}, {Label: "d.service"},
				},
			}}
		case engine.Select:
			return []engine.Event{finished(engine.OutcomeCompleted, 0)}
		}
		return nil
	})
}

func TestSelectionNumbers(t *testing.T) {
	f := servicesFake()
	s := start(t, f, actions.IDServices, nil)
	s.waitFor("Which to disable?")
	out := s.out.String()
	for _, want := range []string{" 1. a.service", " 2. b.service  (needed by x)", "-  c.service  (running now)", " 4. d.service"} {
		if !strings.Contains(out, want) {
			t.Errorf("list lacks %q:\n%s", want, out)
		}
	}
	s.send("3")
	s.waitFor("can't be picked: running now")
	s.send("9")
	s.waitFor("not in the list (1-4)")
	s.send("x")
	s.waitFor(`"x" is not a number`)
	s.send("4, 1 4")
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	sel := f.lastCmd().(engine.Select)
	if got := strings.Join(sel.Picked, ","); got != "d.service,a.service" {
		t.Errorf("picked %v", sel.Picked)
	}
}

func TestSelectionAllSkipsDisabledAndEnterPicksNone(t *testing.T) {
	f := servicesFake()
	s := start(t, f, actions.IDServices, nil)
	s.waitFor("Which to disable?")
	s.send("ALL")
	s.wait()
	if got := strings.Join(f.lastCmd().(engine.Select).Picked, ","); got != "a.service,b.service,d.service" {
		t.Errorf("all picked %q", got)
	}
	f = servicesFake()
	s = start(t, f, actions.IDServices, nil)
	s.waitFor("Which to disable?")
	s.send("")
	s.wait()
	if p := f.lastCmd().(engine.Select).Picked; len(p) != 0 {
		t.Errorf("Enter picked %v", p)
	}
}

func TestSelectionWithoutRowsAndVerb(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event {
		if _, ok := c.(engine.Start); ok {
			return []engine.Event{engine.NeedsSelection{ID: 1, Items: []string{"one", "two"}}}
		}
		return []engine.Event{finished(engine.OutcomeCancelled, 0)}
	})
	s := start(t, f, "x", nil)
	s.waitFor("Which to pick?")
	s.send("2")
	s.wait()
	if p := f.lastCmd().(engine.Select).Picked; len(p) != 1 || p[0] != "two" {
		t.Errorf("picked %v", p)
	}
}

func TestWrongPasswordThenRight(t *testing.T) {
	d := stubDriver(t, stub.CatalogUncached(t0))
	s := start(t, d, actions.IDFullCleanup, nil)
	s.waitFor("Proceed with full cleanup? [y/N]")
	if !s.tty.echoOn() || strings.Contains(s.out.String(), "Password for sudo") {
		t.Error("the password was asked before the gate")
	}
	s.send("maybe")
	s.waitFor("Please answer y or n")
	s.send("y")
	s.waitFor("Password for sudo")
	waitEcho(t, s, false)
	s.send(stub.WrongPassword)
	s.waitFor("Incorrect password — 2 attempts left")
	waitEcho(t, s, false)
	if got := strings.Count(s.out.String(), "attempts left") + strings.Count(s.out.String(), "attempt(s) left"); got != 1 {
		t.Errorf("the attempts left are said %d times, want once:\n%s", got, s.out.String())
	}
	s.send("hunter2")
	s.waitFor("Checking the password")
	s.waitFor("Remove 2 orphaned package(s)")
	if !s.tty.echoOn() {
		t.Error("echo stayed off after the password was read")
	}
	s.send("n")
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if out := s.out.String(); strings.Contains(out, "hunter2") || strings.Contains(out, stub.WrongPassword+"\n") {
		t.Errorf("a password is in the output:\n%s", out)
	}
	// Termios through the seam: the run's mode first (ISIG off), then echo
	// off (get, set) per prompt and back after each, then the terminal as
	// it was.
	s.tty.mu.Lock()
	defer s.tty.mu.Unlock()
	if got, want := strings.Join(s.tty.calls, " "), "get set get set set get set set set"; got != want {
		t.Errorf("termios calls %q, want %s", got, want)
	}
	for i, l := range s.tty.lastL {
		wantOff, wantISIG := i == 1 || i == 3, i == len(s.tty.lastL)-1
		if (l&unix.ECHO == 0) != wantOff || (l&unix.ISIG != 0) != wantISIG {
			t.Errorf("set %d: Lflag %#x, echo off = %v and ISIG = %v wanted", i, l, wantOff, wantISIG)
		}
	}
	if s.tty.cur != fakeOrig() {
		t.Errorf("the terminal was left as %+v", s.tty.cur)
	}
}

// waitEcho waits for the fake terminal's echo to be on or off.
func waitEcho(t *testing.T, s *sess, on bool) {
	t.Helper()
	for i := 0; i < 5000; i++ {
		if s.tty.echoOn() == on {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("echo never went %v", on)
}

func TestGateInFrontOfThePasswordDeclined(t *testing.T) {
	d := stubDriver(t, stub.CatalogUncached(t0))
	s := start(t, d, actions.IDFullCleanup, nil)
	s.waitFor("Proceed with full cleanup? [y/N]")
	s.send("n")
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d:\n%s", code, s.out.String())
	}
	out := s.out.String()
	if strings.Contains(out, "Password") || strings.Count(out, "Nothing was run.") < 1 || strings.Contains(out, "==>") {
		t.Errorf("a declined gate:\n%s", out)
	}
	s.tty.mu.Lock()
	defer s.tty.mu.Unlock()
	for i, l := range s.tty.lastL {
		if l&unix.ECHO == 0 {
			t.Errorf("set %d turned the echo off: Lflag %#x", i, l)
		}
	}
	if s.tty.cur != fakeOrig() {
		t.Errorf("the terminal was left as %+v", s.tty.cur)
	}
}

func TestGateAsConfirmWithACachedTicket(t *testing.T) {
	// A cached ticket: no password prompt, the gate is a NeedsConfirm.
	s := start(t, stubDriver(t, catalog()), actions.IDFullCleanup, nil)
	s.waitFor("Proceed with full cleanup? [y/N]")
	s.send("n")
	s.wait()
	if strings.Contains(s.out.String(), "Password") {
		t.Errorf("a password was asked:\n%s", s.out.String())
	}
}

func TestPasswordGivenUpIsRefused(t *testing.T) {
	d := stubDriver(t, stub.CatalogUncached(t0))
	s := start(t, d, actions.IDFullCleanup, nil)
	s.waitFor("Proceed with full cleanup? [y/N]")
	s.send("y")
	for i := 0; i < 3; i++ {
		s.waitForN("Password for sudo", i+1)
		s.send(stub.WrongPassword)
	}
	s.wait()
	if out := s.out.String(); !strings.Contains(out, "Authentication failed.") {
		t.Errorf("no failure line:\n%s", out)
	}
}

func TestEmptyPasswordCancels(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event {
		switch c.(type) {
		case engine.Start:
			return []engine.Event{engine.NeedsPassword{ID: 1, Kind: engine.PasswordUpFront, AttemptsLeft: 3}}
		case engine.CancelPrompt:
			return []engine.Event{finished(engine.OutcomeCancelled, 0)}
		}
		return nil
	})
	s := start(t, f, "x", nil)
	s.waitFor("Password for sudo")
	s.send("")
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if _, ok := f.lastCmd().(engine.CancelPrompt); !ok {
		t.Errorf("last command %#v", f.lastCmd())
	}
}

func TestAskpassAndPolkitPromptsNameWhoAsks(t *testing.T) {
	for _, tc := range []struct {
		ev   engine.NeedsPassword
		want string
	}{
		{engine.NeedsPassword{ID: 1, Kind: engine.PasswordAskpass, Requester: "helper (pid 42)", Prompt: "[sudo] password for me:"}, "helper (pid 42) asks:\n[sudo] password for me: (typing is hidden; Enter alone cancels)"},
		{engine.NeedsPassword{ID: 1, Kind: engine.PasswordAskpass}, "a program asks:\npassword (typing is hidden; Enter alone cancels)"},
		{engine.NeedsPassword{ID: 1, Polkit: true, Action: "org.archmaid.helper.clean"}, "polkit action org.archmaid.helper.clean"},
	} {
		f := newFake(func(c engine.Command) []engine.Event {
			if _, ok := c.(engine.Start); ok {
				return []engine.Event{tc.ev}
			}
			return []engine.Event{finished(engine.OutcomeCompleted, 0)}
		})
		s := start(t, f, "x", nil)
		s.waitFor(tc.want)
		s.send("pw")
		s.wait()
		if sp, ok := f.lastCmd().(engine.SubmitPassword); !ok || string(sp.Password) != "pw" {
			t.Errorf("sent %#v", f.lastCmd())
		}
	}
}

// runningRoot starts a fake whose root step runs until it is stopped.
func runningRoot() *fake {
	return newFake(func(c engine.Command) []engine.Event {
		switch c.(type) {
		case engine.Start:
			return []engine.Event{
				engine.QueueStarted{Action: "fullcleanup", Steps: []engine.PlanStep{rootStep, userStep}},
				engine.StepStarted{ID: rootStep.ID, Index: 0},
				engine.OutputChunk{ID: rootStep.ID, Lines: []string{"working"}},
			}
		case engine.Abort:
			return []engine.Event{
				engine.Aborted{ID: rootStep.ID, Index: 0},
				engine.Finished{Action: "fullcleanup", Outcome: engine.OutcomeAborted, NotRun: 1},
			}
		}
		return nil
	})
}

func TestCtrlCAskedThenDeclined(t *testing.T) {
	f := runningRoot()
	s := start(t, f, actions.IDFullCleanup, nil)
	s.waitFor("working")
	s.ctrlC()
	s.waitFor("Stop the run? [y/N]")
	if !strings.Contains(s.out.String(), RootWarning) {
		t.Errorf("no pacman warning while a root step runs:\n%s", s.out.String())
	}
	s.send("") // No is the default
	f.ev <- engine.StepDone{ID: rootStep.ID, Index: 0, Status: steps.OK}
	f.ev <- finished(engine.OutcomeCompleted, 0)
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d:\n%s", code, s.out.String())
	}
	for _, c := range f.sent() {
		if _, ok := c.(engine.Abort); ok {
			t.Error("a declined Ctrl+C aborted")
		}
	}
}

func TestCtrlCTwiceAborts(t *testing.T) {
	f := runningRoot()
	s := start(t, f, actions.IDFullCleanup, nil)
	s.waitFor("working")
	s.ctrlC()
	s.waitFor("Stop the run?")
	s.ctrlC()
	if code := s.wait(); code != ExitAborted {
		t.Fatalf("exit %d:\n%s", code, s.out.String())
	}
	if _, ok := f.lastCmd().(engine.Abort); !ok {
		t.Errorf("last command %#v", f.lastCmd())
	}
	if out := s.out.String(); !strings.Contains(out, "Stopped by you") || !strings.Contains(out, "stopped") {
		t.Errorf("no stop notice:\n%s", out)
	}
}

func TestCtrlCYesAbortsAndNoWarningForAUserStep(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event {
		switch c.(type) {
		case engine.Start:
			return []engine.Event{
				engine.QueueStarted{Steps: []engine.PlanStep{userStep}},
				engine.StepStarted{ID: userStep.ID, Index: 0},
			}
		case engine.Abort:
			return []engine.Event{engine.Finished{Outcome: engine.OutcomeAborted}}
		}
		return nil
	})
	s := start(t, f, "x", nil)
	s.waitFor("==> Updating Hyprland plugins")
	s.ctrlC()
	s.waitFor("Stop the run?")
	if strings.Contains(s.out.String(), "pacman") {
		t.Error("a user step shows the pacman warning")
	}
	s.send("y")
	if code := s.wait(); code != ExitAborted {
		t.Fatalf("exit %d", code)
	}
}

// TestCtrlCTypedIsReadNotSignalled: during the run ISIG is off and Ctrl+C
// ends a line (VEOL), so the reader gets it: the first asks, the second
// stops. Afterwards the terminal is as it was. (TestCtrlCOnTheTerminal-
// ReachesNoStep is the same in a real terminal, with a real step child.)
func TestCtrlCTypedIsReadNotSignalled(t *testing.T) {
	f := runningRoot()
	s := start(t, f, actions.IDFullCleanup, nil)
	s.waitFor("working")
	if cur := s.tty.now(); cur.Lflag&unix.ISIG != 0 || cur.Cc[unix.VEOL] != 3 || cur.Lflag&unix.ECHO == 0 {
		t.Errorf("during the run: Lflag %#x, VEOL %d; want ISIG off, echo on, VEOL Ctrl+C", cur.Lflag, cur.Cc[unix.VEOL])
	}
	io.WriteString(s.in, "half typed\x03")
	s.waitFor("Stop the run? [y/N]")
	io.WriteString(s.in, "\x03")
	if code := s.wait(); code != ExitAborted {
		t.Fatalf("exit %d:\n%s", code, s.out.String())
	}
	if _, ok := f.lastCmd().(engine.Abort); !ok {
		t.Errorf("last command %#v", f.lastCmd())
	}
	if cur := s.tty.now(); cur != fakeOrig() {
		t.Errorf("the terminal was left as %+v", cur)
	}
}

// TestNoInterruptCharacterLeavesTheTerminal: with VINTR disabled there is no
// Ctrl+C to take over, and the terminal's modes are not touched.
func TestNoInterruptCharacterLeavesTheTerminal(t *testing.T) {
	f := newFake(func(engine.Command) []engine.Event { return []engine.Event{finished(engine.OutcomeCompleted, 0)} })
	tty := newFakeTTY()
	tty.cur.Cc[unix.VINTR] = 0
	s := start(t, f, "x", func(o *Options) { o.TTY = tty })
	s.wait()
	tty.mu.Lock()
	defer tty.mu.Unlock()
	if got := strings.Join(tty.calls, " "); got != "get" {
		t.Errorf("termios calls %q, want only a get", got)
	}
}

func TestCtrlCWhileAbortingAndTerminate(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event {
		if _, ok := c.(engine.Start); ok {
			return []engine.Event{engine.QueueStarted{Steps: []engine.PlanStep{userStep}}, engine.StepStarted{ID: userStep.ID}}
		}
		return nil // an Abort that takes its time
	})
	s := start(t, f, "x", nil)
	s.waitFor("==>")
	s.term <- nil
	s.waitFor("Stopping the run")
	f.waitCmd(t, 2)
	s.ctrlC()
	s.waitFor("Already stopping")
	s.term <- nil // a second one changes nothing
	time.Sleep(20 * time.Millisecond)
	f.ev <- engine.Finished{Outcome: engine.OutcomeAborted}
	if code := s.wait(); code != ExitAborted {
		t.Fatalf("exit %d", code)
	}
	n := 0
	for _, c := range f.sent() {
		if _, ok := c.(engine.Abort); ok {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d aborts sent", n)
	}
}

func TestCtrlCDuringPasswordRestoresEcho(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event {
		switch c.(type) {
		case engine.Start:
			return []engine.Event{engine.NeedsPassword{ID: 1, AttemptsLeft: 3}}
		case engine.Abort:
			return []engine.Event{engine.PromptClosed{ID: 1}, finished(engine.OutcomeAborted, 0)}
		}
		return nil
	})
	s := start(t, f, "x", nil)
	s.waitFor("Password for sudo")
	waitEcho(t, s, false)
	s.ctrlC()
	s.waitFor("Stop the run?")
	waitEcho(t, s, true)
	s.send("n")
	s.waitForN("Password for sudo", 2) // asked again
	waitEcho(t, s, false)
	s.ctrlC()
	s.ctrlC()
	if code := s.wait(); code != ExitAborted {
		t.Fatalf("exit %d", code)
	}
	if !s.tty.echoOn() {
		t.Error("the terminal was left without echo")
	}
}

func TestFailedStepExits1(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event {
		return []engine.Event{
			engine.QueueStarted{Steps: []engine.PlanStep{rootStep, userStep}, DryRun: true},
			engine.StepStarted{ID: rootStep.ID, Index: 0},
			engine.StepDone{ID: rootStep.ID, Index: 0, Status: steps.Failed, Err: "exit status 1"},
			engine.StepStarted{ID: userStep.ID, Index: 1},
			engine.StepDone{ID: userStep.ID, Index: 1, Status: steps.Skipped, Err: "nothing to do"},
			engine.Finished{Outcome: engine.OutcomeCompleted, Errs: 1, Skipped: 1},
		}
	})
	s := start(t, f, "x", nil)
	if code := s.wait(); code != ExitFailed {
		t.Fatalf("exit %d", code)
	}
	out := s.out.String()
	for _, want := range []string{"FAILED: exit status 1", "skipped: nothing to do", "Dry run", "Finished with problems", "1 failed (Updating system), 1 skipped"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q:\n%s", want, out)
		}
	}
}

func TestRefusedAuthExits1(t *testing.T) {
	f := newFake(func(engine.Command) []engine.Event {
		return []engine.Event{
			engine.QueueStarted{Steps: []engine.PlanStep{rootStep}},
			engine.StepDone{ID: rootStep.ID, Status: steps.AuthRefused},
			engine.Finished{Outcome: engine.OutcomeCompleted, Skipped: 1, Refused: 1},
		}
	})
	s := start(t, f, "x", nil)
	if code := s.wait(); code != ExitFailed {
		t.Fatalf("exit %d", code)
	}
	if out := s.out.String(); !strings.Contains(out, "skipped, not authorised") || !strings.Contains(out, "1 not authorised") {
		t.Errorf("output:\n%s", out)
	}
}

func TestAbortedEventExits130(t *testing.T) {
	f := newFake(func(engine.Command) []engine.Event {
		return []engine.Event{
			engine.QueueStarted{Steps: []engine.PlanStep{rootStep}},
			engine.StepStarted{ID: rootStep.ID},
			engine.Aborted{ID: rootStep.ID},
			engine.Finished{Outcome: engine.OutcomeAborted},
		}
	})
	s := start(t, f, "x", nil)
	if code := s.wait(); code != ExitAborted {
		t.Fatalf("exit %d", code)
	}
}

func TestDeclinedRequiredStepIsNotAnAbort(t *testing.T) {
	f := newFake(func(engine.Command) []engine.Event {
		return []engine.Event{engine.Finished{Outcome: engine.OutcomeAborted}}
	})
	s := start(t, f, "x", nil)
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(s.out.String(), "required step was declined") {
		t.Errorf("output:\n%s", s.out.String())
	}
}

func TestDiscoveryNothingAndFailed(t *testing.T) {
	for _, tc := range []struct {
		out  engine.DiscoveryOutcome
		code int
	}{{engine.DiscoveryNothing, 0}, {engine.DiscoveryFailed, 1}} {
		f := newFake(func(engine.Command) []engine.Event {
			return []engine.Event{
				engine.PhaseChanged{Phase: engine.PhaseDiscovering, Busy: "Scanning…"},
				engine.DiscoveryResult{Outcome: engine.DiscoveryFound, Summary: "Checked 3"},
				engine.DiscoveryResult{Outcome: tc.out, Summary: "Summary line", Details: []string{"detail one"}},
				engine.Notice{Text: "No broken packages found."},
				engine.Finished{Outcome: engine.OutcomeNotice},
			}
		})
		s := start(t, f, "x", nil)
		if code := s.wait(); code != tc.code {
			t.Errorf("%v: exit %d", tc.out, code)
		}
		out := s.out.String()
		for _, want := range []string{"Scanning…", "Summary line", "  detail one", "No broken packages found."} {
			if !strings.Contains(out, want) {
				t.Errorf("%v: no %q:\n%s", tc.out, want, out)
			}
		}
	}
}

func TestPlanChangesAndInsertions(t *testing.T) {
	f := newFake(func(engine.Command) []engine.Event {
		changed := userStep
		changed.Confirm, changed.Optional = true, true
		return []engine.Event{
			engine.QueueStarted{Steps: []engine.PlanStep{rootStep, userStep}},
			engine.StepInserted{Index: 1, Step: engine.PlanStep{ID: "rm", Title: "Removing orphans…"}},
			engine.PlanChanged{Index: 2, Step: changed},
			engine.PlanChanged{Index: 9, Step: changed},
			engine.StepStarted{ID: "rm", Index: 1},
			engine.StepStarted{ID: "gone", Index: 9},
			engine.OutputChunk{Lines: []string{"\x1b[31mred\x1b[0m"}, Dropped: 4},
			engine.Finished{Outcome: engine.OutcomeCompleted},
		}
	})
	s := start(t, f, "x", nil)
	s.wait()
	out := s.out.String()
	for _, want := range []string{"Added to the plan: Removing orphans", "Updating Hyprland plugins changed (asks first) (optional)", "==> Removing orphans", "==> gone", "4 lines skipped", "\nred\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q:\n%s", want, out)
		}
	}
}

func TestColour(t *testing.T) {
	run := func(term bool, env string) string {
		f := newFake(func(engine.Command) []engine.Event {
			return []engine.Event{
				engine.QueueStarted{Steps: []engine.PlanStep{rootStep}},
				engine.StepStarted{ID: rootStep.ID},
				engine.OutputChunk{Lines: []string{"\x1b[32mgreen\x1b[0m"}},
				engine.StepDone{ID: rootStep.ID, Status: steps.OK},
				engine.Finished{Outcome: engine.OutcomeCompleted},
			}
		})
		s := start(t, f, "x", func(o *Options) {
			o.IsTerminal = func(io.Writer) bool { return term }
			o.Getenv = func(k string) string {
				if k == "NO_COLOR" {
					return env
				}
				return ""
			}
		})
		s.wait()
		return s.out.String()
	}
	if out := run(true, ""); !strings.Contains(out, "\x1b[1m==> Updating system") || !strings.Contains(out, "\x1b[32mgreen") {
		t.Errorf("no colour on a terminal:\n%q", out)
	}
	for name, out := range map[string]string{"NO_COLOR": run(true, "1"), "not a terminal": run(false, "")} {
		if strings.Contains(out, "\x1b[") {
			t.Errorf("%s: escapes in the output:\n%q", name, out)
		}
		if !strings.Contains(out, "green") {
			t.Errorf("%s: output text lost:\n%q", name, out)
		}
	}
}

func TestEndOfInputDeclines(t *testing.T) {
	again := false
	f := newFake(func(c engine.Command) []engine.Event {
		switch c.(type) {
		case engine.Start:
			return []engine.Event{engine.NeedsConfirm{ID: 1, Msg: "Proceed?"}}
		case engine.CancelPrompt:
			if !again {
				again = true
				return []engine.Event{engine.NeedsConfirm{ID: 2, Msg: "Again?"}}
			}
		}
		return nil
	})
	s := start(t, f, "x", nil)
	s.waitFor("Proceed? [y/N]")
	s.in.Close()
	s.waitFor("Again? [y/N]")
	f.waitCmd(t, 3)
	f.ev <- finished(engine.OutcomeCancelled, 0)
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if got := s.out.String(); strings.Count(got, "no answer: cancelled") != 2 {
		t.Errorf("output:\n%s", got)
	}
}

func TestPromptClosedWithdrawsTheQuestion(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event {
		if _, ok := c.(engine.Start); ok {
			return []engine.Event{engine.NeedsConfirm{ID: 1, Msg: "Proceed?"}}
		}
		return nil
	})
	s := start(t, f, "x", nil)
	s.waitFor("Proceed? [y/N]")
	f.ev <- engine.PromptClosed{ID: 7} // another prompt's: ignored
	f.ev <- engine.PromptClosed{ID: 1}
	s.waitFor("the question was withdrawn")
	s.send("y") // goes nowhere
	f.ev <- finished(engine.OutcomeCancelled, 0)
	s.wait()
	if n := len(f.sent()); n != 1 {
		t.Errorf("%d commands sent: %v", n, f.sent())
	}
}

func TestPromptAfterStopQuestionWaitsForIt(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event {
		if _, ok := c.(engine.Start); ok {
			return []engine.Event{engine.QueueStarted{Steps: []engine.PlanStep{userStep}}, engine.StepStarted{ID: userStep.ID}}
		}
		return nil
	})
	s := start(t, f, "x", nil)
	s.waitFor("==>")
	s.ctrlC()
	s.waitFor("Stop the run?")
	f.ev <- engine.NeedsConfirm{ID: 1, Msg: "Late question?"}
	f.ev <- engine.PhaseChanged{Phase: engine.PhaseRunning}
	time.Sleep(50 * time.Millisecond)
	if strings.Contains(s.out.String(), "Late question?") {
		t.Error("a prompt was drawn over the stop question")
	}
	s.send("n")
	s.waitFor("Late question? [y/N]")
	s.send("n")
	f.ev <- finished(engine.OutcomeCancelled, 0)
	s.wait()
}

func TestReportAcceptAndDismiss(t *testing.T) {
	mk := func(can bool) *fake {
		return newFake(func(c engine.Command) []engine.Event {
			switch c.(type) {
			case engine.Start:
				return []engine.Event{engine.OutputReport{ID: 1, Text: "2 findings", Audit: &engine.AuditReport{CanAccept: can}}}
			case engine.Confirm:
				return []engine.Event{engine.ReportAccepted{ID: 1, Saved: true, Text: "Maintainer changes accepted"}, engine.Finished{Outcome: engine.OutcomeReport}}
			}
			return nil
		})
	}
	f := mk(true)
	s := start(t, f, "x", nil)
	s.waitFor("Accept the flagged findings as checked? [y/N]")
	s.send("y")
	s.wait()
	if !f.lastCmd().(engine.Confirm).Yes || !strings.Contains(s.out.String(), "Maintainer changes accepted") {
		t.Errorf("accept: %v\n%s", f.sent(), s.out.String())
	}
	f = mk(false)
	s = start(t, f, "x", nil)
	s.wait()
	if f.lastCmd().(engine.Confirm).Yes || strings.Contains(s.out.String(), "Accept the flagged") {
		t.Errorf("a report that can't be accepted asked:\n%s", s.out.String())
	}
	f = mk(true)
	s = start(t, f, "x", nil)
	s.waitFor("[y/N]")
	s.send("later")
	s.waitFor("Please answer y or n")
	s.send("n")
	s.wait()
}

func TestAuthMessages(t *testing.T) {
	f := newFake(func(engine.Command) []engine.Event {
		return []engine.Event{
			engine.AuthWaiting{Kind: engine.WaitPolkit},
			engine.AuthWaiting{Kind: engine.WaitPasswordCheck},
			engine.FaillockState{Failures: 2, Deny: 3},
			engine.FaillockState{Failures: 0, Deny: 3},
			engine.FaillockState{Locked: true, Unlock: t0},
			engine.FaillockState{Locked: true},
			engine.AuthResolved{Granted: true, Detail: "archmaid asks each time"},
			engine.AuthResolved{AttemptsLeft: 0},
			engine.StatusUpdated{},
			engine.Finished{Outcome: engine.OutcomeCompleted},
		}
	})
	s := start(t, f, "x", nil)
	s.wait()
	out := s.out.String()
	for _, want := range []string{"polkit dialog", "Checking the password", "One more wrong password locks", "locked after failed logins, until 10:00.", "failed logins.", "archmaid asks each time", "Authentication failed."} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q:\n%s", want, out)
		}
	}
}

func TestSummaryReport(t *testing.T) {
	rep := runreport.Report{
		Steps: runreport.StepTally{Done: 8, Skipped: 1},
		Packages: &runreport.Packages{
			Upgraded: make([]runreport.Pkg, 47), AURUpgraded: 6,
			Installed: make([]runreport.Pkg, 3), Removed: make([]runreport.Pkg, 2), Partial: true,
		},
		Orphans:    &runreport.Orphans{Names: []string{"a", "b"}, Total: 3},
		Freed:      []runreport.Area{{Label: "Package cache", Bytes: 2 << 30, Known: true}, {Label: "Journal"}},
		FreedBytes: 2 << 30, FreedPartial: true,
		Cache:     &runreport.CacheHold{Bytes: 1 << 20, Packages: 5},
		Attention: []runreport.Attention{{Kind: "restart", Text: "Restart recommended"}},
	}
	f := newFake(func(engine.Command) []engine.Event {
		return []engine.Event{engine.RunReport{Report: rep}, finished(engine.OutcomeCompleted, 0)}
	})
	dir := t.TempDir()
	s := start(t, f, "x", func(o *Options) { o.LogDir = func() string { return dir } })
	s.wait()
	out := s.out.String()
	for _, want := range []string{"Steps: 8 done, 1 skipped, 0 failed", "47 upgraded (6 AUR)", "Installed: 3", "Removed:   2", "counts are partial",
		"2 removed, 3 with their dependencies", "at least 2 GiB", "Journal", "unknown", "still holds 1 MiB (5 packages)",
		"Needs your attention", "! Restart recommended", "Logs: " + dir} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q:\n%s", want, out)
		}
	}
}

func TestLogFolderIsTheNewestRun(t *testing.T) {
	state := t.TempDir()
	for _, n := range []string{"20261219-0900", "20261220-0801", "20261220-0801-02", "junk"} {
		mustMkdir(t, state+"/"+n)
	}
	f := newFake(func(engine.Command) []engine.Event { return []engine.Event{finished(engine.OutcomeCompleted, 0)} })
	s := start(t, f, "x", func(o *Options) { o.StateDir = state })
	s.wait()
	if want := "Logs: " + state + "/20261220-0801-02"; !strings.Contains(s.out.String(), want) {
		t.Errorf("want %q:\n%s", want, s.out.String())
	}
	mustMkdir(t, state+"/dryrun")
	f = newFake(func(engine.Command) []engine.Event { return []engine.Event{finished(engine.OutcomeCompleted, 0)} })
	s = start(t, f, "x", func(o *Options) { o.StateDir, o.DryRun = state, true })
	s.wait()
	if want := "Logs: " + state + "/dryrun"; !strings.Contains(s.out.String(), want) {
		t.Errorf("dry run: want %q:\n%s", want, s.out.String())
	}
}

func TestPauseWaitsForEnter(t *testing.T) {
	done := func(engine.Command) []engine.Event { return []engine.Event{finished(engine.OutcomeCompleted, 0)} }
	s := start(t, newFake(done), "x", func(o *Options) { o.Pause = true })
	s.waitFor("Press Enter to close")
	select {
	case <-s.done:
		t.Fatal("Run returned before Enter")
	case <-time.After(50 * time.Millisecond):
	}
	s.send("")
	if code := s.wait(); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	// With the input gone, the pause doesn't hang.
	s = start(t, newFake(done), "x", func(o *Options) { o.Pause = true })
	s.in.Close()
	s.wait()
}

func TestDriverTroubles(t *testing.T) {
	f := newFake(nil)
	close(f.ev)
	s := start(t, f, "x", nil)
	if code := s.wait(); code != ExitFailed || !strings.Contains(s.out.String(), "ended without a result") {
		t.Errorf("a closed driver: exit %d\n%s", code, s.out.String())
	}
	s = start(t, refusing{}, "x", nil)
	if code := s.wait(); code != ExitFailed || !strings.Contains(s.out.String(), "could not be started") {
		t.Errorf("a full driver: exit %d\n%s", code, s.out.String())
	}
}

type refusing struct{}

func (refusing) Events() <-chan engine.Event { return nil }
func (refusing) Send(engine.Command) bool    { return false }
func (refusing) Close()                      {}

func TestAnswerWithoutPromptIsIgnored(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event { return nil })
	s := start(t, f, "x", nil)
	s.send("hello")
	time.Sleep(30 * time.Millisecond)
	f.ev <- finished(engine.OutcomeCompleted, 0)
	s.wait()
	if n := len(f.sent()); n != 1 {
		t.Errorf("commands %v", f.sent())
	}
}

func TestInputEndsWithNothingOpenAndOptionalSteps(t *testing.T) {
	opt := userStep
	opt.Optional = true
	f := newFake(func(engine.Command) []engine.Event {
		return []engine.Event{
			engine.QueueStarted{Steps: []engine.PlanStep{rootStep, opt}},
			engine.StepStarted{ID: rootStep.ID, Index: 0},
		}
	})
	s := start(t, f, "x", nil)
	s.waitFor("==> Updating system")
	s.in.Close() // no question is open: nothing to cancel
	s.ctrlC()
	s.waitFor("Stop the run?")
	s.in.Close()
	if out := s.out.String(); !strings.Contains(out, "(optional)") {
		t.Errorf("no optional mark:\n%s", out)
	}
	f.ev <- engine.StepDone{ID: rootStep.ID, Status: steps.Skipped, Err: "why"}
	f.ev <- finished(engine.OutcomeCompleted, 0)
	s.wait()
	if !strings.Contains(s.out.String(), "skipped: why") {
		t.Errorf("output:\n%s", s.out.String())
	}
}

func TestDisabledRowWithoutANote(t *testing.T) {
	f := newFake(func(c engine.Command) []engine.Event {
		if _, ok := c.(engine.Start); ok {
			return []engine.Event{engine.NeedsSelection{ID: 1, Items: []string{"a", "b"}, Rows: []actions.PickRow{{Label: "a", Disabled: true}, {Label: "b"}}}}
		}
		return []engine.Event{finished(engine.OutcomeCancelled, 0)}
	})
	s := start(t, f, "x", nil)
	s.waitFor("Which to pick?")
	s.send("1")
	s.waitFor("1 can't be picked: can't be picked.")
	s.send("")
	s.wait()
}
