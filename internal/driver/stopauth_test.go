package driver

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/privilege/privtest"
	"github.com/Enzord758/archmaid/internal/proc"
	"github.com/Enzord758/archmaid/internal/steps"
)

// A stop while yay's sudo waits at its askpass prompt (#355). The chain is
// stopChain's (yay → sudo → pacman), with a sudo that first authenticates
// the way sudo 1.9.17 does in askpass mode (read from its source, never
// run):
//
//   - it blocks SIGINT while it authenticates (sudo_auth.c, verify_user);
//     with the askpass, its handler only marks the signal pending, and the
//     command gets it once it runs;
//   - its askpass helper exiting with nothing (archmaid hung up on the
//     request) is a failed PAM conversation: pam_unix fails and Arch's
//     system-auth runs `pam_faillock authfail`, one row. The shim writes
//     that row into its dir's `faillock`, before its message (PAM counts
//     it before sudo prints a word: a sudo whose output pipe is gone, the
//     step's child reaped, still costs the row);
//   - SIGKILLed while it waits, it writes nothing.
//
// The test is the askpass relay: what the Driver writes to the request
// (the password, or nothing on a hang-up) goes into the shim's `answer`
// file, which the shim's auth waits for.
const authSudoPrelude = `echo $$ >"$dir/sudo.pid"
pending=
trap 'pending=1' INT
while [ ! -e "$dir/answer" ]; do sleep 0.02; done
if [ ! -s "$dir/answer" ]; then
	echo row >>"$dir/faillock"
	echo "sudo: a password is required"
	exit 1
fi
echo "$$ authenticated" >>"$dir/sudo.log"
`

// authChain is stopChain with authSudoPrelude in its sudo, which also logs
// each SIGINT it relays to pacman (the sudo-first stop reached it, alive).
func authChain(t *testing.T) string {
	t.Helper()
	dir := stopChain(t)
	sudo := strings.Replace(stopChainSudo, "env --default-signal=INT setsid", authSudoPrelude+"env --default-signal=INT setsid", 1)
	relay := "trap 'relay INT' INT\n"
	sudo = strings.Replace(sudo, relay,
		"trap 'echo relayed >>\"$dir/sudo.log\"; relay INT' INT\n"+
			"[ -n \"$pending\" ] && { echo relayed >>\"$dir/sudo.log\"; relay INT; }\n", 1)
	if !strings.Contains(sudo, authSudoPrelude) || !strings.Contains(sudo, "relayed") {
		t.Fatal("authChain: stopChainSudo changed; update the shim")
	}
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(sudo), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// authRig runs the update step (the chain's yay) on a Driver with an
// askpass channel and deps, and waits until its sudo authenticates. It
// returns the rig, the chain's dir, the requests channel and the sudo's
// pid.
func authRig(t *testing.T, detach bool, deps Deps) (*rig, string, chan *privilege.Request, int) {
	t.Helper()
	return authRigOn(t, detach, deps, authChain(t))
}

// authRigOn is authRig on the chain in dir.
func authRigOn(t *testing.T, detach bool, deps Deps, dir string) (*rig, string, chan *privilege.Request, int) {
	t.Helper()
	t.Setenv("SUDO_MODE", map[bool]string{false: "pty", true: "nopty"}[detach])
	reqs := make(chan *privilege.Request)
	update := steps.Step{ID: "update", Title: "Updating system", LogLabel: "Update",
		Argv: []string{filepath.Join(dir, "yay")}, NeedsPriv: true, AlwaysLog: true}
	deps.Askpass, deps.Detach = reqs, detach
	r := newRig(t, engine.Options{}, deps, action("u", update))
	r.d.Send(engine.Start{Action: "u"})
	pidFile := filepath.Join(dir, "sudo.pid")
	deadline := time.Now().Add(eventWait)
	for {
		if b, err := os.ReadFile(pidFile); err == nil && len(b) > 0 && b[len(b)-1] == '\n' {
			pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				t.Fatal(err)
			}
			return r, dir, reqs, pid
		}
		if time.Now().After(deadline) {
			stuck(t, "the chain's sudo never started its auth")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// sudoRelay is the askpass relay for the shim's sudo: a request from a
// fake helper that sudoPid (the shim) ran, which Verify takes as ours.
// Whatever the Driver writes (the password, or nothing when it hangs up)
// goes into the shim's answer file, once.
func sudoRelay(t *testing.T, dir string, sudoPid int) *askpassClient {
	t.Helper()
	return sudoRelayFrom(t, dir, sudoPid, "")
}

// sudoRelayFrom is sudoRelay with sudo's caller (the chain's yay, the
// step's child) shown as callerExe, when not empty: "/usr/bin/yay" makes
// the request one the kept password may answer (KeptMayAnswer).
func sudoRelayFrom(t *testing.T, dir string, sudoPid int, callerExe string) *askpassClient {
	t.Helper()
	sudo, err := proc.Read(sudoPid)
	if err != nil {
		t.Fatal(err)
	}
	privtest.FakeSystem(t, func() int { return ourUID }, "/fake/archmaid", func(p int) (proc.Info, error) {
		switch {
		case p == helperPid:
			return proc.Info{PPid: sudoPid, Start: sudo.Start + 10, Exe: "/fake/archmaid"}, nil
		case p == sudoPid:
			in, err := proc.Read(p)
			in.Exe = "/usr/bin/sudo"
			return in, err
		case p == sudo.PPid && callerExe != "":
			in, err := proc.Read(p)
			in.Exe = callerExe
			return in, err
		}
		return proc.Read(p)
	})
	server, client := net.Pipe()
	c := &askpassClient{
		req:  privtest.NewRequest(server, "[sudo] password for me:", privilege.Peer{Pid: helperPid, UID: ourUID, Start: sudo.Start + 10}),
		got:  make(chan string, 1),
		peer: privilege.Peer{Pid: helperPid, UID: ourUID, Start: sudo.Start + 10},
	}
	go func() {
		line, _ := privilege.ReadAnswer(client, nil)
		client.Close()
		tmp := filepath.Join(dir, "answer.tmp")
		if err := os.WriteFile(tmp, []byte(strings.TrimSuffix(line, "\n")), 0o600); err == nil {
			_ = os.Rename(tmp, filepath.Join(dir, "answer"))
		}
		c.got <- line
	}()
	t.Cleanup(func() { server.Close(); client.Close() })
	return c
}

// awaitEv returns the first event of type E, failing on Finished first
// unless E is Finished.
func awaitEv[E engine.Event](t *testing.T, r *rig, what string) E {
	t.Helper()
	for {
		ev, ok := r.next()
		if !ok {
			stuck(t, "Events closed before "+what)
		}
		if e, ok := ev.(E); ok {
			return e
		}
		if _, ok := ev.(engine.Finished); ok {
			t.Fatalf("the run finished before %s", what)
		}
	}
}

// finish aborts the run, waits for its Finished (aborted) and closes the
// Driver: every child of the chain is reaped when Close returns.
func finish(t *testing.T, r *rig) {
	t.Helper()
	r.d.Send(engine.Abort{})
	for {
		ev, ok := r.next()
		if !ok {
			stuck(t, "Events closed before Finished")
		}
		if fin, ok := ev.(engine.Finished); ok {
			if fin.Outcome != engine.OutcomeAborted {
				t.Fatalf("Finished = %+v, want aborted", fin)
			}
			break
		}
	}
	r.d.Close()
}

// noFaillockRow fails if the shim's sudo recorded a failed conversation.
func noFaillockRow(t *testing.T, dir string) {
	t.Helper()
	if b, err := os.ReadFile(filepath.Join(dir, "faillock")); err == nil {
		t.Fatalf("sudo's PAM conversation failed %d time(s): a stop at the askpass prompt cost faillock rows", strings.Count(string(b), "row"))
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// sudoLog is the shim sudo's log: "authenticated" once it had its
// password, "relayed" for each SIGINT it passed on to pacman.
func sudoLog(t *testing.T, dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "sudo.log"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(b)
}

// TestStopAtSudoPromptCostsNoFaillockRow: Abort (then Close) while yay's
// sudo waits at an open askpass prompt kills that sudo before the request
// is hung up on, so its PAM conversation never fails: no faillock row, in
// the TUI's and CLI's mode and in the GUI's. On 70fba24 the SIGINT the
// stop sent sudo stayed pending, the abort's hang-up failed the
// conversation, and every such stop cost a row.
func TestStopAtSudoPromptCostsNoFaillockRow(t *testing.T) {
	for _, detach := range []bool{false, true} {
		t.Run(map[bool]string{false: "tui and cli", true: "gui: detached"}[detach], func(t *testing.T) {
			r, dir, reqs, sudoPid := authRig(t, detach, Deps{})
			relay := sudoRelay(t, dir, sudoPid)
			sendReq(t, reqs, relay.req)
			awaitEv[engine.NeedsPassword](t, r, "the askpass prompt")
			finish(t, r)
			noFaillockRow(t, dir)
			if line := got(t, relay); line != "" {
				t.Fatalf("the stopped sudo got %q", line)
			}
			if !gone(sudoPid, eventWait) {
				t.Fatal("the stopped sudo is still there")
			}
			if s := sudoLog(t, dir); s != "" {
				t.Fatalf("sudo log %q: the stopped sudo authenticated or relayed", s)
			}
			if rep := r.reports.text(); rep != "" {
				t.Fatalf("reports: %s", rep)
			}
		})
	}
}

// TestStopAfterSudoAnsweredStaysSudoFirst: once the prompt is answered
// and pacman runs (holding its lock), a stop goes the #352 way: sudo is
// not killed but gets the SIGINT, relays it, and pacman unlocks.
func TestStopAfterSudoAnsweredStaysSudoFirst(t *testing.T) {
	suShim(t)
	for _, detach := range []bool{false, true} {
		t.Run(map[bool]string{false: "tui and cli", true: "gui: detached"}[detach], func(t *testing.T) {
			r, dir, reqs, sudoPid := authRig(t, detach, Deps{})
			relay := sudoRelay(t, dir, sudoPid)
			sendReq(t, reqs, relay.req)
			p := awaitEv[engine.NeedsPassword](t, r, "the askpass prompt")
			r.d.Send(engine.SubmitPassword{Prompt: p.ID, Password: "good"})
			for locked := false; !locked; {
				c := awaitEv[engine.OutputChunk](t, r, "pacman's lock")
				for _, l := range c.Lines {
					locked = locked || l == "pacman locked"
				}
			}
			finish(t, r)
			noFaillockRow(t, dir)
			if _, err := os.Stat(filepath.Join(dir, "db.lck")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("db.lck after the stop: %v (pacman never got the SIGINT through sudo)", err)
			}
			if s := sudoLog(t, dir); !strings.Contains(s, "authenticated") || !strings.Contains(s, "relayed") {
				t.Fatalf("sudo log %q: want it authenticated and relaying the stop's SIGINT", s)
			}
		})
	}
}

// TestStopDuringSuCheckCostsNoFaillockRow: the answer-in-flight race. A
// stop while su still checks the password the user typed wins: the sudo
// is killed, the answer su then accepts is never written, and no row is
// counted. (Once su has accepted and the answer is going out, the answer
// wins and the stop goes sudo-first: privilege's
// TestStopSudoLosesToAnAnswerGoingOut and the test above.)
func TestStopDuringSuCheckCostsNoFaillockRow(t *testing.T) {
	su := t.TempDir()
	script := "#!/bin/sh\n: > \"" + su + "/su.running\"\nwhile [ ! -e \"" + su + "/su.go\" ]; do sleep 0.01; done\nread pw\n[ \"$pw\" = good ]\n"
	if err := os.WriteFile(filepath.Join(su, "su"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", su+":"+os.Getenv("PATH"))
	r, dir, reqs, sudoPid := authRig(t, false, Deps{})
	t.Cleanup(func() { _ = os.WriteFile(filepath.Join(su, "su.go"), nil, 0o600) }) // before Close, which waits for su
	relay := sudoRelay(t, dir, sudoPid)
	sendReq(t, reqs, relay.req)
	p := awaitEv[engine.NeedsPassword](t, r, "the askpass prompt")
	r.d.Send(engine.SubmitPassword{Prompt: p.ID, Password: "good"})
	deadline := time.Now().Add(eventWait)
	for {
		if _, err := os.Stat(filepath.Join(su, "su.running")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			stuck(t, "su never ran")
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.d.Send(engine.Abort{})
	awaitEv[engine.Aborted](t, r, "the step's Aborted")
	if !gone(sudoPid, eventWait) {
		t.Fatal("the sudo is still there with su's check in flight")
	}
	if err := os.WriteFile(filepath.Join(su, "su.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if line := got(t, relay); line != "" {
		t.Fatalf("the stopped sudo got %q", line)
	}
	finish(t, r)
	noFaillockRow(t, dir)
	if s := sudoLog(t, dir); s != "" {
		t.Fatalf("sudo log %q: the stopped sudo authenticated", s)
	}
}

// TestSudoAskingAfterTheStopIsKilled: a sudo that was starting when the
// stop came (the SIGINT it got is pending through its auth) asks only
// afterwards. Its request, verified against the stopped step's child, is
// not handed to the Session (which would hang up on it: a row) but ends
// with the kill.
//
// The kill grace is long here, so the sudo-first wait (3 × KillGrace)
// can't run out and have yay's own SIGKILL end the sudo first.
func TestSudoAskingAfterTheStopIsKilled(t *testing.T) {
	r, dir, reqs, sudoPid := authRig(t, false, Deps{KillGrace: 10 * time.Second})
	r.d.Send(engine.Abort{})
	awaitEv[engine.Aborted](t, r, "the step's Aborted")
	relay := sudoRelay(t, dir, sudoPid)
	sendReq(t, reqs, relay.req)
	if line := got(t, relay); line != "" {
		t.Fatalf("the late request got %q", line)
	}
	if !gone(sudoPid, eventWait) {
		t.Fatal("the late-asking sudo is still there")
	}
	r.d.Close()
	noFaillockRow(t, dir)
}

// slowSu puts an su first on PATH that takes "good" only, and only once
// the file it returns (go) exists; its own file running exists while it
// waits. The go file is written when the test ends, before the rig's
// Close (which waits for su), whatever happened.
func slowSu(t *testing.T) (running, goFile string) {
	t.Helper()
	su := t.TempDir()
	running, goFile = filepath.Join(su, "su.running"), filepath.Join(su, "su.go")
	script := "#!/bin/sh\n: > \"" + running + "\"\nwhile [ ! -e \"" + goFile + "\" ]; do sleep 0.01; done\nread pw\n[ \"$pw\" = good ]\n"
	if err := os.WriteFile(filepath.Join(su, "su"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", su+":"+os.Getenv("PATH"))
	return running, goFile
}

// awaitFile waits until path exists, or fails as stuck on what.
func awaitFile(t *testing.T, path, what string) {
	t.Helper()
	deadline := time.Now().Add(eventWait)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			stuck(t, what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestStopDuringKeptSuCheckKillsTheSudo: the GUI keeps the run's password
// and answers a later sudo prompt from it on a worker (askpassRequest),
// su's check first, without the Session. A stop during that check wins as
// it does over the user's answer (TestStopDuringSuCheckCostsNoFaillockRow):
// the sudo is killed and nothing is written. On 2d33fb4 the kept answer's
// request had left d.asks, so the Stop never reached it: once su accepted
// the kept password, the stopped step's sudo got it and authenticated,
// after the stop.
func TestStopDuringKeptSuCheckKillsTheSudo(t *testing.T) {
	running, goFile := slowSu(t)
	// The kill grace is long, so the sudo-first wait (3 × KillGrace) can't
	// run out and have yay's own SIGKILL end the sudo first.
	r, dir, reqs, sudoPid := authRig(t, false, Deps{KeepPassword: true, KillGrace: 10 * time.Second})
	t.Cleanup(func() { _ = os.WriteFile(goFile, nil, 0o600) }) // before Close, which waits for su
	// As if an earlier prompt of the run kept it.
	if !r.d.keep.Keep([]byte("good")) {
		t.Fatal("the kept password was not kept")
	}
	relay := sudoRelayFrom(t, dir, sudoPid, "/usr/bin/yay")
	sendReq(t, reqs, relay.req)
	awaitFile(t, running, "su never checked the kept password")
	r.d.Send(engine.Abort{})
	awaitEv[engine.Aborted](t, r, "the step's Aborted")
	if !gone(sudoPid, 5*time.Second) {
		t.Error("the sudo is still there with the kept password's su check in flight")
	}
	if err := os.WriteFile(goFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if line := got(t, relay); line != "" {
		t.Fatalf("the stopped sudo got %q", line)
	}
	finish(t, r)
	noFaillockRow(t, dir)
	if s := sudoLog(t, dir); s != "" {
		t.Fatalf("sudo log %q: the stopped sudo authenticated", s)
	}
	if rep := r.reports.text(); rep != "" {
		t.Fatalf("reports: %s", rep)
	}
}

// makepkgChain is authChain with a makepkg between yay and sudo, as in
// yay's AUR phase (makepkg runs sudo pacman -U): a SIGINT to yay SIGKILLs
// its own child, makepkg, and the sudo below it is orphaned, still at its
// prompt, out of reach of the step's stop. Only a kill through its
// request (StopSudo) ends it without a failed conversation.
func makepkgChain(t *testing.T) string {
	t.Helper()
	dir := authChain(t)
	mk := "#!/bin/bash\ndir=$(dirname \"$0\")\necho $$ >>\"$dir/pids\"\n\"$dir/sudo\" \"$dir/pacman\"\n"
	yay := strings.Replace(stopChainYay, `env --default-signal=INT "$dir/sudo" "$dir/pacman" &`, `env --default-signal=INT "$dir/makepkg" &`, 1)
	if yay == stopChainYay {
		t.Fatal("makepkgChain: stopChainYay changed; update the shim")
	}
	for name, body := range map[string]string{"makepkg": mk, "yay": yay} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestCloseKillsTheSudoOfARequestNotYetTaken: an askpass request the
// Driver's reader has taken from the Server but the loop has not (still
// queued when Close begins its teardown, or posted only once the teardown
// has stopped the Driver) is ended the way a stopped step's request is:
// verified against the step's child, its sudo killed, then hung up on.
// No faillock row. Before #362 it was hung up on (the drain at the end of
// the teardown, or post once stopped): with sudo under makepkg (yay's AUR
// phase) yay's stop orphans that sudo at its prompt, the hang-up failed
// its PAM conversation, and the Close cost a row (Dev 3's review of #357).
func TestCloseKillsTheSudoOfARequestNotYetTaken(t *testing.T) {
	for _, late := range []bool{false, true} {
		for _, detach := range []bool{false, true} {
			name := map[bool]string{false: "queued", true: "posted after the stop"}[late] + ", " +
				map[bool]string{false: "tui and cli", true: "gui: detached"}[detach]
			t.Run(name, func(t *testing.T) {
				r, dir, reqs, sudoPid := authRigOn(t, detach, Deps{}, makepkgChain(t))
				relay := sudoRelay(t, dir, sudoPid)
				entered, release := make(chan struct{}), make(chan struct{})
				var once sync.Once
				open := func() { once.Do(func() { close(release) }) }
				t.Cleanup(open) // before the rig's Close: the teardown never stays held
				r.d.beforeStop = func() { close(entered); <-release }
				closed := make(chan struct{})
				go func() { r.d.Close(); close(closed) }()
				select {
				case <-entered:
				case <-time.After(eventWait):
					stuck(t, "Close never began its teardown")
				}
				if late {
					// As the askpass reader or a kept-password worker
					// posting just after the teardown closed stop.
					posted := make(chan struct{})
					go func() { <-r.d.stop; r.d.post(msg{ask: relay.req}); close(posted) }()
					open()
					select {
					case <-posted:
					case <-time.After(eventWait):
						stuck(t, "the late post never returned")
					}
				} else {
					// The loop is in its teardown: the reader takes the
					// request and queues it, and nothing takes it from there.
					sendReq(t, reqs, relay.req)
					deadline := time.Now().Add(eventWait)
					for len(r.d.inputs) == 0 {
						if time.Now().After(deadline) {
							stuck(t, "the request never reached the loop's queue")
						}
						time.Sleep(time.Millisecond)
					}
					open()
				}
				select {
				case <-closed:
				case <-time.After(eventWait):
					stuck(t, "Close never returned")
				}
				if line := got(t, relay); line != "" {
					t.Fatalf("the sudo got %q", line)
				}
				// An orphaned sudo is the test binary's (testenv's subreaper),
				// which never reaps it: a zombie is gone too.
				for deadline := time.Now().Add(eventWait); !gone(sudoPid, 0) && !zombie(sudoPid); {
					if time.Now().After(deadline) {
						t.Fatal("the sudo is still there")
					}
					time.Sleep(2 * time.Millisecond)
				}
				noFaillockRow(t, dir)
				if s := sudoLog(t, dir); s != "" {
					t.Fatalf("sudo log %q: the sudo authenticated or relayed", s)
				}
				if rep := r.reports.text(); rep != "" {
					t.Fatalf("reports: %s", rep)
				}
			})
		}
	}
}
