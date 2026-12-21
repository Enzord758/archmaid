package privilege

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A stop while an askpass request is open (#355): StopSudo SIGKILLs the
// sudo that asked, then hangs up, so sudo's PAM conversation never fails
// and pam_faillock counts nothing. It and an answer claim the request in
// one state: whichever claims it first acts, the other does nothing. These
// tests stand in a fake kill (sys.kill) that records what it was asked and
// checks the helper's connection is still open when it runs.

// killLog records StopSudo's kills.
type killLog struct {
	mu    sync.Mutex
	kills [][2]uint64
}

func (k *killLog) count() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.kills)
}

// fakeKill makes StopSudo's kill record into k, and fail with err, until
// the test ends. open, when not nil, is asked at each kill whether the
// helper's connection is still open: the kill must come before the
// hang-up.
func fakeKill(t *testing.T, k *killLog, err error, open func() bool) {
	t.Helper()
	old := sys
	t.Cleanup(func() { sys = old })
	sys.kill = func(pid int, start uint64) error {
		if open != nil && !open() {
			t.Error("the helper was hung up on before its sudo was killed")
		}
		k.mu.Lock()
		k.kills = append(k.kills, [2]uint64{uint64(pid), start})
		k.mu.Unlock()
		return err
	}
}

// stillOpen reports whether the helper's end is open with nothing to read.
func stillOpen(helper net.Conn) func() bool {
	return func() bool {
		helper.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
		defer helper.SetReadDeadline(time.Time{})
		n, err := helper.Read(make([]byte, 64))
		return n == 0 && errors.Is(err, os.ErrDeadlineExceeded)
	}
}

// hungUp waits for the helper's end to read end of file (nothing written).
func hungUp(t *testing.T, helper net.Conn) {
	t.Helper()
	helper.SetReadDeadline(time.Now().Add(askpassTimeout))
	n, err := helper.Read(make([]byte, 64))
	if n != 0 || err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("helper read n=%d err=%v; want a hang-up with nothing written", n, err)
	}
}

// TestStopSudoKillsTheVerifiedSudoFirst: an open, verified request's sudo
// (the pid and start time Verify found) is killed while the helper is
// still connected, then hung up on. A second StopSudo, a Cancel and an
// answer after it do nothing more; the answer never runs su.
func TestStopSudoKillsTheVerifiedSudoFirst(t *testing.T) {
	dir := shimAuth(t, 0, 0, "")
	req, helper := pipeRequest(t)
	var k killLog
	fakeKill(t, &k, nil, stillOpen(helper))
	if err := req.StopSudo(); err != nil {
		t.Fatalf("StopSudo = %v", err)
	}
	if len(k.kills) != 1 || k.kills[0] != [2]uint64{fakeSudoPid, 300} {
		t.Fatalf("kills = %v, want the verified sudo (pid %d, start 300) once", k.kills, fakeSudoPid)
	}
	hungUp(t, helper)
	if err := req.StopSudo(); err != nil {
		t.Fatalf("a second StopSudo = %v, want nil", err)
	}
	req.Cancel()
	if _, err := req.Answer("secret"); !errors.Is(err, ErrEnded) {
		t.Fatalf("Answer after StopSudo = %v, want ErrEnded", err)
	}
	if _, err := req.AnswerBytes(t.Context(), []byte("secret")); !errors.Is(err, ErrEnded) {
		t.Fatalf("AnswerBytes after StopSudo = %v, want ErrEnded", err)
	}
	if _, ok := called(t, dir, "su"); ok {
		t.Fatal("su ran for a request whose sudo was stopped")
	}
	if k.count() != 1 {
		t.Fatalf("kills = %v, want one", k.kills)
	}
}

// TestStopSudoUnverifiedOrCancelled: a request Verify never passed is
// left alone (ErrUnverified: its peer is not known to be our sudo, so
// nothing is killed and nothing hung up); one already hung up on kills
// nothing.
func TestStopSudoUnverifiedOrCancelled(t *testing.T) {
	var k killLog
	fakeKill(t, &k, nil, nil)
	req, helper := unverifiedPipeRequest(t)
	if err := req.StopSudo(); !errors.Is(err, ErrUnverified) {
		t.Fatalf("StopSudo on an unverified request = %v, want ErrUnverified", err)
	}
	requireNothingWritten(t, helper)

	req, helper = pipeRequest(t)
	req.Cancel()
	hungUp(t, helper)
	if err := req.StopSudo(); err != nil {
		t.Fatalf("StopSudo after Cancel = %v, want nil", err)
	}
	if k.count() != 0 {
		t.Fatalf("kills = %v, want none", k.kills)
	}
}

// TestStopSudoKillFails: a sudo that can't be killed (gone, another
// process now) is hung up on all the same, and the error says so.
func TestStopSudoKillFails(t *testing.T) {
	var k killLog
	fakeKill(t, &k, errors.New("no such process"), nil)
	req, helper := pipeRequest(t)
	if err := req.StopSudo(); err == nil {
		t.Fatal("StopSudo = nil for a kill that failed")
	}
	hungUp(t, helper)
}

// TestStopSudoDuringSuCheck: StopSudo while su still checks an answer
// wins: sudo is killed and hung up on, and the answer, once su accepts
// it, ends with ErrEnded, accepted never run and nothing written.
func TestStopSudoDuringSuCheck(t *testing.T) {
	dir := t.TempDir()
	su := "#!/bin/sh\n: > \"" + dir + "/su.running\"\nwhile [ ! -e \"" + dir + "/su.go\" ]; do sleep 0.01; done\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "su"), []byte(su), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	req, helper := pipeRequest(t)
	var k killLog
	fakeKill(t, &k, nil, stillOpen(helper))
	type result struct {
		err      error
		accepted bool
	}
	done := make(chan result, 1)
	go func() {
		accepted := false
		_, err := req.AnswerThen("secret", func() { accepted = true })
		done <- result{err, accepted}
	}()
	waitFile(t, filepath.Join(dir, "su.running"))
	if err := req.StopSudo(); err != nil {
		t.Fatalf("StopSudo during su's check = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "su.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var res result
	select {
	case res = <-done:
	case <-time.After(askpassTimeout):
		t.Fatal("AnswerThen never returned")
	}
	if !errors.Is(res.err, ErrEnded) || res.accepted {
		t.Fatalf("AnswerThen = %v, accepted %v; want ErrEnded and accepted never run", res.err, res.accepted)
	}
	if k.count() != 1 {
		t.Fatalf("kills = %v, want one", k.kills)
	}
	hungUp(t, helper)
}

// TestStopSudoLosesToAnAnswerGoingOut: once su has accepted an answer and
// it is being written, StopSudo and Cancel leave it alone: no kill (that
// sudo has its password and may run pacman as root: it is stopped the
// sudo-first way), no hang-up; the password arrives whole. After it,
// StopSudo still kills nothing.
func TestStopSudoLosesToAnAnswerGoingOut(t *testing.T) {
	shimAuth(t, 0, 0, "")
	req, helper := pipeRequest(t)
	var k killLog
	fakeKill(t, &k, nil, nil)
	sending, release := make(chan struct{}), make(chan struct{})
	req.beforeSend = func() { close(sending); <-release }
	got := make(chan string, 1)
	go func() {
		pw, _ := ReadAnswer(helper, nil)
		got <- pw
	}()
	answered := make(chan error, 1)
	go func() {
		_, err := req.Answer("secret")
		answered <- err
	}()
	select {
	case <-sending:
	case <-time.After(askpassTimeout):
		t.Fatal("the answer never reached its write")
	}
	if err := req.StopSudo(); !errors.Is(err, ErrAnswered) {
		t.Fatalf("StopSudo with an answer going out = %v, want ErrAnswered", err)
	}
	req.Cancel()
	close(release)
	if err := <-answered; err != nil {
		t.Fatalf("Answer = %v", err)
	}
	if pw := recv(t, got, "the password"); pw != "secret\n" {
		t.Fatalf("helper received %q, want the whole password", pw)
	}
	if err := req.StopSudo(); !errors.Is(err, ErrAnswered) {
		t.Fatalf("StopSudo after the answer = %v, want ErrAnswered", err)
	}
	if k.count() != 0 {
		t.Fatalf("kills = %v, want none: that sudo has its password", k.kills)
	}
}

// waitFile waits for path to exist.
func waitFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(askpassTimeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never appeared", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
