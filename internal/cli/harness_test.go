package cli

import (
	"bytes"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/engine/stub"
	"github.com/Enzord758/archmaid/internal/steps"
	"golang.org/x/sys/unix"
)

var t0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

// buf is a concurrency-safe output buffer.
type buf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *buf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *buf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// fakeTTY records every termios call.
type fakeTTY struct {
	mu      sync.Mutex
	cur     unix.Termios
	calls   []string
	lastL   []uint32
	onFlush func() // what Flush discards (a typedInput's queue)
}

// Flush is TCIFLUSH: input typed but not read yet is gone.
func (f *fakeTTY) Flush() error {
	f.mu.Lock()
	on := f.onFlush
	f.mu.Unlock()
	if on != nil {
		on()
	}
	return nil
}

// fakeOrig is the fake terminal as a run finds it: a shell's cooked mode,
// Ctrl+C the interrupt character.
func fakeOrig() unix.Termios {
	var tio unix.Termios
	tio.Lflag = unix.ECHO | unix.ICANON | unix.ISIG
	tio.Cc[unix.VINTR] = 3
	return tio
}

func newFakeTTY() *fakeTTY { return &fakeTTY{cur: fakeOrig()} }

func (f *fakeTTY) now() unix.Termios {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cur
}

func (f *fakeTTY) Get() (unix.Termios, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "get")
	return f.cur, nil
}

func (f *fakeTTY) Set(t unix.Termios) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "set")
	f.cur = t
	f.lastL = append(f.lastL, t.Lflag)
	return nil
}

func (f *fakeTTY) echoOn() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cur.Lflag&unix.ECHO != 0
}

// sess is one Run in a goroutine, with a pipe for input.
type sess struct {
	t    *testing.T
	out  *buf
	in   *io.PipeWriter
	sigs chan os.Signal
	term chan os.Signal
	done chan int
	tty  *fakeTTY
}

func start(t *testing.T, drv engine.Driver, action string, mod func(*Options)) *sess {
	t.Helper()
	pr, pw := io.Pipe()
	s := &sess{t: t, out: &buf{}, in: pw, sigs: make(chan os.Signal, 4), term: make(chan os.Signal, 1), done: make(chan int, 1), tty: newFakeTTY()}
	opts := Options{
		StateDir:   t.TempDir(),
		Getenv:     func(string) string { return "" },
		IsTerminal: func(io.Writer) bool { return false },
		TTY:        s.tty,
		Interrupt:  s.sigs,
		Terminate:  s.term,
	}
	if mod != nil {
		mod(&opts)
	}
	go func() { s.done <- Run(drv, action, pr, s.out, opts) }()
	t.Cleanup(func() { pw.Close() })
	return s
}

// waitFor waits until the output holds sub.
func (s *sess) waitFor(sub string) {
	s.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(s.out.String(), sub) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	s.t.Fatalf("output never held %q:\n%s", sub, s.out.String())
}

// waitForN waits until sub is in the output n times.
func (s *sess) waitForN(sub string, n int) {
	s.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Count(s.out.String(), sub) >= n {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	s.t.Fatalf("output never held %q %d times:\n%s", sub, n, s.out.String())
}

func (s *sess) send(line string) {
	s.t.Helper()
	if _, err := io.WriteString(s.in, line+"\n"); err != nil {
		s.t.Fatal(err)
	}
}

func (s *sess) ctrlC() { s.sigs <- os.Interrupt }

func (s *sess) wait() int {
	s.t.Helper()
	select {
	case c := <-s.done:
		return c
	case <-time.After(20 * time.Second):
		s.t.Fatalf("Run never returned:\n%s", s.out.String())
	}
	return -1
}

func stubDriver(t *testing.T, scripts map[string]stub.Script) *stub.Driver {
	t.Helper()
	d := stub.New(nil, stub.Options{Clock: stub.NewFakeClock(t0), Scripts: scripts})
	t.Cleanup(d.Close)
	return d
}

func catalog() map[string]stub.Script { return stub.Catalog(t0) }

// fake is an engine.Driver that replays what a test says and records the
// commands it gets.
type fake struct {
	ev    chan engine.Event
	mu    sync.Mutex
	cmds  []engine.Command
	react func(engine.Command) []engine.Event
}

func newFake(react func(engine.Command) []engine.Event) *fake {
	return &fake{ev: make(chan engine.Event, 256), react: react}
}

func (f *fake) Events() <-chan engine.Event { return f.ev }
func (f *fake) Close()                      {}
func (f *fake) Send(c engine.Command) bool {
	f.mu.Lock()
	f.cmds = append(f.cmds, c)
	f.mu.Unlock()
	if f.react != nil {
		for _, e := range f.react(c) {
			f.ev <- e
		}
	}
	return true
}

func (f *fake) sent() []engine.Command {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]engine.Command(nil), f.cmds...)
}

func (f *fake) lastCmd() engine.Command {
	c := f.sent()
	return c[len(c)-1]
}

func (f *fake) waitCmd(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < 5000; i++ {
		if len(f.sent()) >= n {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("driver got %d commands, want %d: %v", len(f.sent()), n, f.sent())
}

var (
	rootStep = engine.PlanStep{ID: steps.IDUpdate, Title: "Updating system…", NeedsPriv: true}
	userStep = engine.PlanStep{ID: steps.IDHyprpm, Title: "Updating Hyprland plugins…"}
)

func finished(o engine.Outcome, errs int) engine.Finished {
	return engine.Finished{Action: "fullcleanup", Outcome: o, Errs: errs, Elapsed: 3 * time.Second}
}

func mustMkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o700); err != nil {
		t.Fatal(err)
	}
}
