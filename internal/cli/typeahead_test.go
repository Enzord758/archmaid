package cli

import (
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/engine"
)

// typedInput is a terminal's input queue: what the user typed and the CLI
// has not read yet. Read waits for input (and, while hold is set, for the
// test to let it through); flush discards the queue, as TCIFLUSH does.
type typedInput struct {
	mu      sync.Mutex
	cond    *sync.Cond
	q       []byte
	hold    bool
	closed  bool
	readOut chan struct{} // gets a value after each Read that returned data
}

func newTypedInput() *typedInput {
	in := &typedInput{readOut: make(chan struct{}, 16)}
	in.cond = sync.NewCond(&in.mu)
	return in
}

func (in *typedInput) Read(p []byte) (int, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	for (len(in.q) == 0 || in.hold) && !in.closed {
		in.cond.Wait()
	}
	if in.closed {
		return 0, io.EOF
	}
	n := copy(p, in.q)
	in.q = in.q[n:]
	select {
	case in.readOut <- struct{}{}:
	default:
	}
	return n, nil
}

func (in *typedInput) typeIn(s string) { in.do(func() { in.q = append(in.q, s...) }) }
func (in *typedInput) setHold(h bool)  { in.do(func() { in.hold = h }) }
func (in *typedInput) flush()          { in.do(func() { in.q = nil }) }
func (in *typedInput) close()          { in.do(func() { in.closed = true }) }

func (in *typedInput) do(f func()) {
	in.mu.Lock()
	f()
	in.mu.Unlock()
	in.cond.Broadcast()
}

// typeAheadRun opens q (a destructive confirm, or a password prompt) after
// a burst of output, with ahead typed before it, and then answers it with
// answer once it is shown. It returns the first answer the Driver got.
// held: the CLI had already read ahead before the question opened (its
// reader holds the line); else ahead still waits in the terminal's queue.
func typeAheadRun(t *testing.T, q engine.Event, shown, ahead, answer string, held bool) engine.Command {
	t.Helper()
	in := newTypedInput()
	in.typeIn(ahead)
	in.setHold(!held)
	f := newFake(func(c engine.Command) []engine.Event {
		switch c.(type) {
		case engine.Start:
			if held {
				// The reader has the line; let it get to its send.
				<-in.readOut
				time.Sleep(100 * time.Millisecond)
			}
			return []engine.Event{engine.OutputChunk{Lines: []string{"lots of output"}}, q}
		case engine.CancelPrompt, engine.Confirm, engine.SubmitPassword:
			return []engine.Event{finished(engine.OutcomeCompleted, 0)}
		}
		return nil
	})
	tty := newFakeTTY()
	tty.onFlush = in.flush
	out := &buf{}
	done := make(chan int, 1)
	go func() {
		done <- Run(f, "x", in, out, Options{StateDir: t.TempDir(), Getenv: func(string) string { return "" },
			IsTerminal: func(io.Writer) bool { return false }, TTY: tty,
			Interrupt: make(chan os.Signal), Terminate: make(chan os.Signal)})
	}()
	t.Cleanup(in.close)
	s := &sess{t: t, out: out}
	s.waitFor(shown)
	// Whatever is still queued now reaches the reader.
	in.setHold(false)
	time.Sleep(50 * time.Millisecond)
	in.typeIn(answer)
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("Run never returned:\n%s", out.String())
	}
	for _, c := range f.sent() {
		switch c.(type) {
		case engine.CancelPrompt, engine.Confirm, engine.SubmitPassword:
			return c
		}
	}
	t.Fatalf("the question was never answered: %v", f.sent())
	return nil
}

// TestTypeAheadNeverAnswersAQuestion: a line typed before a question was
// shown (Enter or "y" pressed while output scrolled, or a password typed
// early, with echo on) is not its answer: when a question opens the
// terminal's input queue is flushed (TCIFLUSH) and a line the reader already
// holds is dropped. Before, the reader's line and the prompt's event raced
// in loop's select, and a queued line was read after the prompt opened: a
// stray "y" removed orphans, and a password typed with echo on was sent.
func TestTypeAheadNeverAnswersAQuestion(t *testing.T) {
	orphans := engine.NeedsConfirm{ID: 1, Kind: engine.ConfirmOrphans, Direct: []string{"a", "b"},
		Destructive: true, Msg: "Remove 2 orphaned package(s)?", YesLabel: "Remove"}
	gate := engine.NeedsPassword{ID: 2, Kind: engine.PasswordUpFront, Gate: "Update the system?", AttemptsLeft: 3}
	askpass := engine.NeedsPassword{ID: 3, Kind: engine.PasswordAskpass, Requester: "yay", Prompt: "[sudo] password", AttemptsLeft: 3}
	for i := 0; i < 8; i++ {
		for _, held := range []bool{false, true} {
			if c := typeAheadRun(t, orphans, "[y/N]", "y\n", "n\n", held); c != (engine.Confirm{Prompt: 1, Yes: false}) {
				t.Fatalf("held %v, run %d: a stray y answered the orphan removal: %#v", held, i, c)
			}
			if c := typeAheadRun(t, gate, "[y/N]", "y\n", "n\n", held); c != (engine.CancelPrompt{Prompt: 2}) {
				t.Fatalf("held %v, run %d: a stray y answered the gate: %#v", held, i, c)
			}
			if c := typeAheadRun(t, askpass, "Enter alone cancels", "hunter2\n", "\n", held); c != (engine.CancelPrompt{Prompt: 3}) {
				t.Fatalf("held %v, run %d: a line typed (echoed) before the prompt was sent as the password: %#v", held, i, c)
			}
		}
	}
}
