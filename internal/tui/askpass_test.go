package tui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/proc"
	"github.com/Enzord758/archmaid/internal/steps"
	"github.com/Enzord758/archmaid/internal/sysbin"
	"github.com/Enzord758/archmaid/internal/testenv"
)

// The TUI's side of askpass: the session's server wired up for privileged() and
// unwired on stop, the env reaching a real step child, and the model answering
// a request from the popup — su first, the password written only once it's
// right — or cancelling it. The server, the client, the peer check and the
// Request itself are internal/privilege's, and tested there.

// askpassTimeout bounds every wait here, so a broken round trip fails instead
// of hanging the suite.
const askpassTimeout = 3 * time.Second

// recv waits for one value on ch, failing the test after askpassTimeout.
func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(askpassTimeout):
		t.Fatalf("timed out waiting for %s", what)
	}
	var zero T
	return zero
}

// TestStepChildSeesAskpassEnv: the env reaches the real child — a shimmed
// update (a needsSudo step) sees the wrapper, a plain step sees nothing.
func TestStepChildSeesAskpassEnv(t *testing.T) {
	t.Setenv("SUDO_ASKPASS", "/from/the/users/shell")
	withAskpassWrapper(t, "/wrapper")

	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '[%s]\\n' \"$SUDO_ASKPASS\"\n"
	for _, name := range []string{"update", "yay"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, c := range []struct {
		s    steps.Step
		want string
	}{
		{steps.Step{Argv: []string{"update"}, NeedsPriv: true}, "[/wrapper]"},
		{steps.Step{Argv: []string{"yay"}}, "[]"},
	} {
		ch := make(chan proc.Msg, 8)
		runStep(c.s, ch, nil)
		lines, err := drainStep(ch)
		if err != nil || len(lines) != 1 || lines[0] != c.want {
			t.Fatalf("%s saw SUDO_ASKPASS %v (err %v), want %s", c.s.Command(), lines, err, c.want)
		}
	}
}

// TestTUIServerWritesTheSudoWrapper: the TUI's askpass Server writes the
// sudo wrapper (a 0700 file in a 0700 dir inside its own) and
// privileged() puts it first on the PATH of a step that gets the askpass,
// only that step; stopping the Server removes it and unwires it.
func TestTUIServerWritesTheSudoWrapper(t *testing.T) {
	testenv.UseSysbin(t, &sysbin.Sudo, "exit 0")
	rt := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", rt)
	t.Setenv("PATH", "/x:/y")
	withAskpassWrapper(t, "")
	t.Cleanup(func() { host.SetAskpass("", "") })

	s := startAskpassServer()
	if s == nil {
		t.Fatal("no server")
	}
	dir := host.AskpassSudoDir()
	if dir == "" || dir != s.SudoDir() || filepath.Dir(dir) != filepath.Dir(s.Wrapper()) {
		t.Fatalf("host.AskpassSudoDir() = %q, want the server's sudo dir beside %s", dir, s.Wrapper())
	}
	for path, want := range map[string]os.FileMode{dir: os.ModeDir | 0o700, filepath.Join(dir, "sudo"): 0o700} {
		if fi, err := os.Lstat(path); err != nil || fi.Mode() != want {
			t.Fatalf("%s: %v (err %v), want %v", path, fi.Mode(), err, want)
		}
	}
	pathOf := func(env []string) string {
		return privilege.ChildPATH(env, nil)
	}
	if got := pathOf(privileged().Command([]string{"update"}, true).Env); got != dir+":/x:/y" {
		t.Fatalf("a NeedsPriv step's PATH = %q, want the sudo dir first", got)
	}
	if got := pathOf(privileged().Command([]string{"yay", "-Sc"}, false).Env); got != "/x:/y" {
		t.Fatalf("a plain step's PATH = %q, want it untouched", got)
	}
	// The AUR helper is pinned to that wrapper (--sudo): the update's pins
	// name it, as the TUI's Env gives them.
	if got := actionEnv().HelperSudo(); got != filepath.Join(dir, "sudo") {
		t.Fatalf("HelperSudo = %q, want the wrapper %q", got, filepath.Join(dir, "sudo"))
	}
	if actionEnv().HelperNoAskpass() {
		t.Fatal("HelperNoAskpass is true while the askpass is wired up")
	}
	stopAskpassServer(s)
	if !actionEnv().HelperNoAskpass() {
		t.Fatal("HelperNoAskpass is false without an askpass")
	}
	if got := actionEnv().HelperSudo(); got != "" {
		t.Fatalf("HelperSudo = %q after stop, want \"\" (sysbin.Sudo)", got)
	}
	if host.AskpassSudoDir() != "" || host.AskpassWrapper() != "" {
		t.Fatalf("still wired after stop: %q, %q", host.AskpassSudoDir(), host.AskpassWrapper())
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the sudo wrapper's dir is still there after stop (err %v)", err)
	}
}

// TestFullCleanupSudoStepsGetTheWrapper (#194): the children of Full
// Cleanup's AUR cache step (yay runs sudo pacman -Sc) and of hyprpm (which
// elevates itself) get the askpass and the sudo wrapper's dir first on their
// PATH in the TUI, the steps as the action builds them, like update's; the
// steps that run no program of their own with sudo (the audit's in-process
// step, the user cache's bash) get neither.
func TestFullCleanupSudoStepsGetTheWrapper(t *testing.T) {
	t.Setenv("SUDO_ASKPASS", "/from/the/users/shell")
	oldW, oldD := host.AskpassWrapper(), host.AskpassSudoDir()
	host.SetAskpass("/wrapper", "/sudodir/bin")
	t.Cleanup(func() { host.SetAskpass(oldW, oldD) })

	dir := t.TempDir()
	script := "#!/bin/sh\nfirst=${PATH%%:*}\nprintf '[%s][%s]\\n' \"$SUDO_ASKPASS\" \"$first\"\n"
	for _, name := range []string{"yay", "hyprpm"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	fc, _ := actions.ByID(actions.IDFullCleanup)
	queue := fc.Steps(ActionEnv())
	for _, id := range []string{steps.IDYayCache, steps.IDHyprpm} {
		i := slices.IndexFunc(queue, func(s steps.Step) bool { return s.ID == id })
		if i < 0 {
			t.Fatalf("Full Cleanup has no %s step", id)
		}
		ch := make(chan proc.Msg, 8)
		runStep(queue[i], ch, nil)
		lines, err := drainStep(ch)
		if want := "[/wrapper][/sudodir/bin]"; err != nil || len(lines) != 1 || lines[0] != want {
			t.Errorf("%s's child saw %v (err %v), want %s: the wrapper's dir first on PATH and SUDO_ASKPASS", id, lines, err, want)
		}
	}
}
