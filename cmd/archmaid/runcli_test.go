package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"sync"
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
	old := newCLIDriver
	t.Cleanup(func() { newCLIDriver = old })
	newCLIDriver = func(*termhost.Host, actions.Env, <-chan *privilege.Request) engine.Driver {
		return stub.New(nil, stub.Options{Clock: stub.NewFakeClock(time.Now()), Scripts: stub.Catalog(time.Now())})
	}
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
