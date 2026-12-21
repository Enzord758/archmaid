package proc

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// sudoShim writes an executable named sudo into a fresh dir (so its Comm
// is "sudo") running body, and returns its path.
func sudoShim(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sudo")
	if err := os.WriteFile(path, []byte("#!/bin/bash\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// readOrder is the order file's lines.
func readOrder(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Fields(string(b))
}

// killPidFile SIGKILLs the pid written in path, if any, at the test's end,
// with its children: a shim the test meant to outlive its parent never
// outlives the test, nor does the sleep of its loop. The shim is stopped
// first, so it starts no child between the read of its children and their
// SIGKILL, and can't reap one (whose pid could then be reused).
func killPidFile(t *testing.T, path string) {
	t.Cleanup(func() {
		b, err := os.ReadFile(path)
		if err != nil {
			return
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil || syscall.Kill(pid, syscall.SIGSTOP) != nil {
			return
		}
		p := strconv.Itoa(pid)
		kids, _ := os.ReadFile("/proc/" + p + "/task/" + p + "/children")
		for _, f := range strings.Fields(string(kids)) {
			if kid, err := strconv.Atoi(f); err == nil {
				_ = syscall.Kill(kid, syscall.SIGKILL)
			}
		}
		_ = syscall.Kill(pid, syscall.SIGKILL)
	})
}

// TestStopInterruptsSudoBeforeTheChild (#352): a child that runs sudo (the
// update's yay) gets its SIGINT only after the sudo has had its own and is
// gone, and a second Stop (the Driver's Close after the Abort) changes
// nothing. A SIGINT to yay first SIGKILLs its sudo, which then can't relay
// the interrupt to pacman.
func TestStopInterruptsSudoBeforeTheChild(t *testing.T) {
	dir := t.TempDir()
	order := filepath.Join(dir, "order")
	sudo := sudoShim(t, `echo $$ >`+dir+`/sudo.pid
trap 'echo sudo >>`+order+`; exit 130' INT
echo ready
while :; do sleep 0.02; done
`)
	killPidFile(t, filepath.Join(dir, "sudo.pid"))
	// The child, like yay, waits for its sudo, then for its own SIGINT. Its
	// -n is for CheckSudo, which reads the script; the shim ignores it.
	script := `env --default-signal=INT ` + sudo + ` -n &
s=$!
trap 'echo child >>` + order + `; exit 130' INT
wait $s
echo sudo-gone >>` + order + `
while :; do sleep 0.02; done
`
	ch := make(chan Msg, 8)
	c := New(Options{KillGrace: 10 * time.Second, SudoGrace: 10 * time.Second}).Start(bash(script), ch, nil)
	if c == nil {
		t.Fatal("did not start")
	}
	if msg := <-ch; msg.Line != "ready" {
		t.Fatalf("got %#v, want the sudo's ready line", msg)
	}
	began := time.Now()
	c.Stop()
	c.Stop()
	_, err := drain(t, ch)
	if !signalled(err, syscall.SIGINT) && !exitedWith(err, 130) {
		t.Fatalf("child's done = %v, want the end of its SIGINT", err)
	}
	if got, want := readOrder(t, order), []string{"sudo", "sudo-gone", "child"}; !slices.Equal(got, want) {
		t.Fatalf("order %q, want %q: the sudo gets the SIGINT first, the child once it is gone", got, want)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("stop took %v: the child should get its SIGINT as soon as the sudo is gone", took)
	}
}

// exitedWith reports whether err is an exit with code.
func exitedWith(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

// TestStopSudoGraceIsABound: a sudo that doesn't end on its SIGINT (pacman
// finishing a package or a hook) holds the child's SIGINT back for
// SudoGrace, no longer; the child is then stopped as before.
func TestStopSudoGraceIsABound(t *testing.T) {
	const sudoGrace = 300 * time.Millisecond
	dir := t.TempDir()
	order := filepath.Join(dir, "order")
	sudo := sudoShim(t, `echo $$ >`+dir+`/sudo.pid
trap 'echo sudo >>`+order+`' INT
echo ready
while :; do sleep 0.02; done
`)
	killPidFile(t, filepath.Join(dir, "sudo.pid"))
	// The sudo outlives the child and holds its pipe: WaitDelay ends that.
	script := `env --default-signal=INT ` + sudo + ` -n &
trap 'echo child >>` + order + `; exit 130' INT
while :; do sleep 0.02; done
`
	ch := make(chan Msg, 8)
	c := New(Options{KillGrace: 10 * time.Second, SudoGrace: sudoGrace, WaitDelay: 100 * time.Millisecond}).Start(bash(script), ch, nil)
	if c == nil {
		t.Fatal("did not start")
	}
	if msg := <-ch; msg.Line != "ready" {
		t.Fatalf("got %#v, want the sudo's ready line", msg)
	}
	began := time.Now()
	c.Stop()
	drain(t, ch)
	took := time.Since(began)
	if got, want := readOrder(t, order), []string{"sudo", "child"}; !slices.Equal(got, want) {
		t.Fatalf("order %q, want %q", got, want)
	}
	if took < sudoGrace || took > sudoGrace+5*time.Second {
		t.Fatalf("child stopped after %v, want just after the %v SudoGrace", took, sudoGrace)
	}
}

// TestStopHangsUpADetachedSudo (#358): a detached child's (the GUI's) sudo
// that is still there after its SIGINT gets SIGHUP, and only then is the
// child stopped. Without a pty sudo relays to pacman's pid alone, and
// pacman ignores SIGINT while its sandboxed download child runs; its
// SIGHUP handler (the SIGINT one) unlocks and exits. A sudo on a pty (the
// TUI's and CLI's, not detached) never gets the SIGHUP: there the
// monitor's relay reaches pacman's whole group, and the SIGINT is enough.
func TestStopHangsUpADetachedSudo(t *testing.T) {
	const sudoGrace = 2 * time.Second
	for _, tc := range []struct {
		name   string
		detach bool
		want   []string
	}{
		{"detached", true, []string{"int", "hup", "child"}},
		{"not detached", false, []string{"int", "child"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			order := filepath.Join(dir, "order")
			sudo := sudoShim(t, `echo $$ >`+dir+`/sudo.pid
trap 'echo int >>`+order+`' INT
trap 'echo hup >>`+order+`; exit 129' HUP
echo ready
while :; do sleep 0.02; done
`)
			killPidFile(t, filepath.Join(dir, "sudo.pid"))
			script := `env --default-signal=INT ` + sudo + ` -n &
trap 'echo child >>` + order + `; exit 130' INT
while :; do sleep 0.02; done
`
			ch := make(chan Msg, 8)
			c := New(Options{Detach: tc.detach, KillGrace: 10 * time.Second, SudoGrace: sudoGrace, WaitDelay: 100 * time.Millisecond}).
				Start(bash(script), ch, nil)
			if c == nil {
				t.Fatal("did not start")
			}
			if msg := <-ch; msg.Line != "ready" {
				t.Fatalf("got %#v, want the sudo's ready line", msg)
			}
			began := time.Now()
			c.Stop()
			drain(t, ch)
			took := time.Since(began)
			select {
			case <-c.GroupStopped():
			case <-time.After(15 * time.Second):
				t.Fatal("GroupStopped still open 15 s after the stop")
			}
			if got := readOrder(t, order); !slices.Equal(got, tc.want) {
				t.Fatalf("order %q, want %q", got, tc.want)
			}
			// Detached, the hang-up comes a quarter of SudoGrace (at most
			// hangUpAfter) after the SIGINT, and the child's SIGINT as soon
			// as the sudo has gone; on a pty the sudo holds it SudoGrace.
			lo, hi := sudoGrace, sudoGrace+5*time.Second
			if tc.detach {
				lo, hi = sudoGrace/4, sudoGrace-100*time.Millisecond
			}
			if took < lo || took > hi {
				t.Fatalf("child stopped after %v, want between %v and %v", took, lo, hi)
			}
		})
	}
}

// TestStopChildThatIsSudo: a step whose child is sudo itself (archmaid's
// own `sudo -A …` steps) gets one SIGINT, and is SIGKILLed if it outlives
// SudoGrace and KillGrace.
func TestStopChildThatIsSudo(t *testing.T) {
	sudo := sudoShim(t, `trap 'echo int' INT
echo ready
while :; do sleep 0.02; done
`)
	ch := make(chan Msg, 8)
	c := New(Options{KillGrace: 200 * time.Millisecond, SudoGrace: 200 * time.Millisecond}).Start(Spec{Name: sudo, Args: []string{"-n", "true"}}, ch, nil)
	if c == nil {
		t.Fatal("did not start")
	}
	if msg := <-ch; msg.Line != "ready" {
		t.Fatalf("got %#v, want the ready line", msg)
	}
	c.Stop()
	lines, err := drain(t, ch)
	if !signalled(err, syscall.SIGKILL) {
		t.Fatalf("done = %v, want SIGKILL after the graces", err)
	}
	if n := strings.Count(strings.Join(lines, "\n"), "int"); n < 1 {
		t.Fatalf("the sudo child got no SIGINT before its SIGKILL: %q", lines)
	}
}

// TestSudosInFindsTheTopmost: sudosIn returns the topmost sudos of a tree
// (the child itself when it is one), never a sudo's own descendants (its
// monitor, the command), and nothing for a tree without sudo.
func TestSudosInFindsTheTopmost(t *testing.T) {
	inner := sudoShim(t, `echo inner $$
while :; do sleep 0.02; done
`)
	outer := sudoShim(t, `env `+inner+` -n &
echo outer $$
while :; do sleep 0.02; done
`)
	ch := make(chan Msg, 8)
	c := New(Options{KillGrace: time.Second}).Start(bash(`echo child $$; `+outer+` -n & wait`), ch, nil)
	if c == nil {
		t.Fatal("did not start")
	}
	t.Cleanup(func() { drain(t, ch) })
	pids := map[string]int{}
	for len(pids) < 3 {
		msg := <-ch
		f := strings.Fields(msg.Line)
		if msg.Done || len(f) != 2 {
			t.Fatalf("got %#v, want a pid line", msg)
		}
		pids[f[0]], _ = strconv.Atoi(f[1])
	}
	t.Cleanup(func() {
		for _, k := range []string{"inner", "outer"} {
			_ = syscall.Kill(pids[k], syscall.SIGKILL)
		}
		_ = syscall.Kill(c.Pid, syscall.SIGKILL)
	})
	var got []int
	for _, s := range sudosIn(c.Pid, c.Start) {
		got = append(got, s.pid)
	}
	if want := []int{pids["outer"]}; !slices.Equal(got, want) {
		t.Fatalf("sudosIn(child) = %v, want %v (outer %d, inner %d)", got, want, pids["outer"], pids["inner"])
	}
	got = got[:0]
	outerInfo, err := Read(pids["outer"])
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sudosIn(pids["outer"], outerInfo.Start) {
		got = append(got, s.pid)
	}
	if want := []int{pids["outer"]}; !slices.Equal(got, want) {
		t.Fatalf("sudosIn(a sudo) = %v, want itself %v", got, want)
	}
}

// TestKillGroupCutsTheSudoWait: a detached child's Stop waiting out
// SudoGrace for a sudo that doesn't end (here a minute) ends at once on
// KillGroup (the GUI's second signal), and GroupStopped closes.
func TestKillGroupCutsTheSudoWait(t *testing.T) {
	dir := t.TempDir()
	sudo := sudoShim(t, `echo $$ >`+dir+`/sudo.pid
trap '' INT HUP
echo ready
while :; do sleep 0.02; done
`)
	killPidFile(t, filepath.Join(dir, "sudo.pid"))
	ch := make(chan Msg, 8)
	c := New(Options{Detach: true, KillGrace: time.Minute, SudoGrace: time.Minute, WaitDelay: 50 * time.Millisecond}).
		Start(bash(`env --default-signal=INT `+sudo+` -n & wait`), ch, nil)
	if c == nil {
		t.Fatal("did not start")
	}
	if msg := <-ch; msg.Line != "ready" {
		t.Fatalf("got %#v, want the sudo's ready line", msg)
	}
	c.Stop()
	c.KillGroup()
	select {
	case <-c.GroupStopped():
	case <-time.After(5 * time.Second):
		t.Fatal("GroupStopped still open 5 s after KillGroup: the sudo wait wasn't cut")
	}
	drain(t, ch)
}

// TestSudosInAReapedRoot: a root that is gone has no tree to search.
func TestSudosInAReapedRoot(t *testing.T) {
	ch := make(chan Msg, 1)
	c := New(Options{}).Start(Spec{Name: "true"}, ch, nil)
	if c == nil {
		t.Fatal("did not start")
	}
	drain(t, ch)
	if !gonePid(c.Pid, 5*time.Second) {
		t.Fatalf("pid %d not reaped", c.Pid)
	}
	if s := sudosIn(c.Pid, c.Start); s != nil {
		t.Fatalf("sudosIn(a reaped pid) = %v, want nil", s)
	}
}

// gonePid waits until pid has no /proc entry, up to within.
func gonePid(pid int, within time.Duration) bool {
	deadline := time.Now().Add(within)
	for {
		if _, err := os.Stat("/proc/" + strconv.Itoa(pid)); os.IsNotExist(err) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestStopNeverSearchesAReusedPid: a Stop that comes once the child is
// reaped must not search the tree of whatever process has its pid since.
// The Driver can Stop a reaped child: it keeps it in its map until the
// done is handled, and cmd.Wait reaps it up to WaitDelay before the done
// (and before reaped is closed). A sudo in that stranger's tree (the
// user's own, in another terminal) is not the step's, and must not get
// its SIGINT. Here the stranger holds the child's pid with another start
// time, as a reused pid does.
func TestStopNeverSearchesAReusedPid(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reaped bool // reaped closed already, or not yet (cmd.Wait's WaitDelay)
	}{
		{"reaped", true},
		{"reaped, not yet known", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			got := filepath.Join(dir, "got")
			sudo := sudoShim(t, `echo $$ >`+dir+`/sudo.pid
trap 'echo int >>`+got+`; exit 130' INT
echo ready
while :; do sleep 0.02; done
`)
			stranger := exec.Command("bash", "-c", `env --default-signal=INT `+sudo+` -n & wait`)
			out, err := stranger.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := stranger.Start(); err != nil {
				t.Fatal(err)
			}
			// The sudo ends on its SIGINT once its sleep is done (a SIGKILL
			// would leave that sleep behind), and the stranger with it.
			t.Cleanup(func() {
				if b, err := os.ReadFile(filepath.Join(dir, "sudo.pid")); err == nil {
					if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
						_ = syscall.Kill(pid, syscall.SIGINT)
					}
				}
				done := make(chan struct{})
				go func() { _ = stranger.Wait(); close(done) }()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					_ = stranger.Process.Kill()
					<-done
				}
			})
			line := make([]byte, len("ready\n"))
			if _, err := io.ReadFull(out, line); err != nil || string(line) != "ready\n" {
				t.Fatalf("stranger's sudo: %q, %v; want its ready line", line, err)
			}
			info, err := Read(stranger.Process.Pid)
			if err != nil {
				t.Fatal(err)
			}
			// The step's child: ended and reaped, its pid now the stranger's.
			gone := exec.Command("true")
			if err := gone.Run(); err != nil {
				t.Fatal(err)
			}
			reaped := make(chan struct{})
			if tc.reaped {
				close(reaped)
			}
			c := &Child{Pid: stranger.Process.Pid, Start: info.Start + 1, p: gone.Process,
				grace: 50 * time.Millisecond, sudoGrace: 50 * time.Millisecond, reaped: reaped}
			c.Stop()
			time.Sleep(300 * time.Millisecond)
			if b, _ := os.ReadFile(got); len(b) > 0 {
				t.Fatalf("Stop of a reaped child SIGINTed a sudo in the tree of the process that has its pid now")
			}
		})
	}
}
