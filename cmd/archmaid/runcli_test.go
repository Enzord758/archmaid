package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/engine/stub"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/termhost"
)

type safeBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *safeBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// runCLIOnStub runs runCLI on the stub Driver (the real termhost wiring up to
// the Driver: Configure, Env, askpass server, terminal hold, Finish, ticket
// drop) and feeds answers when their prompt shows.
func runCLIOnStub(t *testing.T, f flags, steps ...[2]string) (int, string, string) {
	t.Helper()
	return runCLIOn(t, newStub, f, steps...)
}

func newStub() engine.Driver {
	return stub.New(nil, stub.Options{Clock: stub.NewFakeClock(time.Now()), Scripts: stub.Catalog(time.Now())})
}

// runCLIOn is runCLIOnStub on the Driver mk builds.
func runCLIOn(t *testing.T, mk func() engine.Driver, f flags, steps ...[2]string) (int, string, string) {
	t.Helper()
	old := newCLIDriver
	t.Cleanup(func() { newCLIDriver = old })
	newCLIDriver = func(*termhost.Host, actions.Env, <-chan *privilege.Request) engine.Driver { return mk() }
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	var out, errb safeBuf
	done := make(chan int, 1)
	go func() { done <- runCLI(f, r, &out, &errb) }()
	for _, st := range steps {
		deadline := time.Now().Add(20 * time.Second)
		for !strings.Contains(out.String(), st[0]) {
			if time.Now().After(deadline) {
				t.Fatalf("never saw %q:\n%s", st[0], out.String())
			}
			time.Sleep(2 * time.Millisecond)
		}
		io.WriteString(w, st[1]+"\n")
	}
	select {
	case code := <-done:
		return code, out.String(), errb.String()
	case <-time.After(30 * time.Second):
		t.Fatalf("runCLI never returned:\n%s", out.String())
	}
	return -1, "", ""
}

func TestRunCLIDeclinedGate(t *testing.T) {
	code, out, errs := runCLIOnStub(t, flags{action: actions.IDFullCleanup, dryRun: true},
		[2]string{"Proceed with full cleanup? [y/N]", "n"})
	if code != 0 || !strings.Contains(out, "Nothing was run.") || errs != "" {
		t.Errorf("code %d\n%s\n%s", code, out, errs)
	}
}

func TestRunCLIRunsToTheEndWithPause(t *testing.T) {
	code, out, _ := runCLIOnStub(t, flags{action: actions.IDFullCleanup, dryRun: true, pause: true},
		[2]string{"Proceed with full cleanup? [y/N]", "y"},
		[2]string{"Remove 2 orphaned package(s)", "n"},
		[2]string{"Press Enter to close", ""})
	if code != 0 || !strings.Contains(out, "Summary") {
		t.Errorf("code %d\n%s", code, out)
	}
}

// TestRealDriverFactoryAndTerminalCheck: the defaults behind the seams build
// a Driver (closed at once, nothing started) and say stdin is no terminal
// under go test.
func TestRealDriverFactoryAndTerminalCheck(t *testing.T) {
	h := termhost.New(termhost.Options{})
	h.Configure(true, "")
	drv := newCLIDriver(h, h.Env(), nil)
	drv.Close()
	if stdinIsTerminal() {
		t.Error("go test's stdin is a terminal")
	}
}

// exitProbe is the stub Driver with a say in how the run ends: Send panics
// on Start, or Close gets the signals a user sends while the run winds down
// (Ctrl+C pressed again, the terminal closed, a kill).
type exitProbe struct {
	engine.Driver
	panicOnStart bool
	signals      []syscall.Signal
	closed       atomic.Bool
}

func (p *exitProbe) Send(c engine.Command) bool {
	if _, ok := c.(engine.Start); ok && p.panicOnStart {
		panic("a bug in the run")
	}
	return p.Driver.Send(c)
}

func (p *exitProbe) Close() {
	for _, sig := range p.signals {
		if err := syscall.Kill(os.Getpid(), sig); err != nil {
			panic(err)
		}
	}
	// Time for a signal that isn't held to end the process.
	time.Sleep(300 * time.Millisecond)
	p.Driver.Close()
	p.closed.Store(true)
}

// TestRunCLICleanupSurvivesLateSignals: SIGINT, SIGTERM and SIGHUP after
// cli.Run returned (its handlers are gone then) are held until runCLI has
// closed the Driver, released the terminal and dropped the sudo ticket.
// Before, the default action killed archmaid in the middle of that: the
// terminal stayed exclusive (TIOCEXCL: the shell's next sudo or ssh could not
// open /dev/tty) and the ticket stayed primed. (Before the fix this test
// binary died of the SIGINT.)
func TestRunCLICleanupSurvivesLateSignals(t *testing.T) {
	p := &exitProbe{signals: []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP}}
	code, out, errs := runCLIOn(t, func() engine.Driver { p.Driver = newStub(); return p },
		flags{action: actions.IDFullCleanup, dryRun: true},
		[2]string{"Proceed with full cleanup? [y/N]", "n"})
	if code != 0 || !p.closed.Load() || !strings.Contains(out, "Nothing was run.") {
		t.Errorf("code %d, closed %v\n%s\n%s", code, p.closed.Load(), out, errs)
	}
}

// TestRunCLICleanupRunsOnAPanic: a panic in the run still closes the Driver
// (and releases the terminal and drops the ticket after it), then goes on
// as a panic. Before, nothing of runCLI's cleanup ran.
func TestRunCLICleanupRunsOnAPanic(t *testing.T) {
	p := &exitProbe{panicOnStart: true}
	old := newCLIDriver
	t.Cleanup(func() { newCLIDriver = old })
	newCLIDriver = func(*termhost.Host, actions.Env, <-chan *privilege.Request) engine.Driver {
		p.Driver = newStub()
		return p
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	var out, errb safeBuf
	func() {
		defer func() {
			if v := recover(); v != "a bug in the run" {
				t.Errorf("recovered %v, want the run's panic", v)
			}
		}()
		runCLI(flags{action: actions.IDFullCleanup, dryRun: true}, r, &out, &errb)
	}()
	if !p.closed.Load() {
		t.Error("the Driver was not closed after a panic: the cleanup was skipped")
	}
}
