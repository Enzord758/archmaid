package termhost

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/report"
	"github.com/Enzord758/archmaid/internal/sysbin"
	"github.com/Enzord758/archmaid/internal/testenv"
)

// TestEnvCarriesTheSettings: the dry-run flag and the downloads folder given
// to Configure reach the actions.Env (DryRun, and the Downloads options the
// discovery and the delete step read), the engine.Options carry the dry run
// and the front end's GateAfterAuth, and nothing here is Bubble Tea.
func TestEnvCarriesTheSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	folder := t.TempDir()
	for _, gate := range []bool{true, false} {
		h := New(Options{GateAfterAuth: gate})
		h.Configure(true, folder)
		env := h.Env()
		if !env.DryRun {
			t.Error("Env.DryRun is false after Configure(true, ...)")
		}
		if o := env.Downloads(); o.Flag != folder || !o.DryRun {
			t.Errorf("Env.Downloads() = flag %q dry %v, want %q and dry", o.Flag, o.DryRun, folder)
		}
		if env.AuditStep == nil || env.AuditReport == nil || env.DeleteDownloads == nil {
			t.Error("the audit and downloads glue is not in the Env")
		}
		if env.RepairWorkers <= 0 || env.LookPath == nil {
			t.Errorf("Env.RepairWorkers %d, LookPath nil %v", env.RepairWorkers, env.LookPath == nil)
		}
		o := h.EngineOptions(env)
		if !o.DryRun || o.GateAfterAuth != gate {
			t.Errorf("EngineOptions: dry %v gate %v, want true and %v", o.DryRun, o.GateAfterAuth, gate)
		}
	}
	h := New(Options{})
	if h.Env().DryRun || h.Env().Downloads().Flag != "" {
		t.Error("an unconfigured Host is a real run with no downloads folder")
	}
}

// TestLiveSettingsAreReadAtEachUse: with Live the settings are read when
// they are needed, so a value changed after the Host was built still counts.
func TestLiveSettingsAreReadAtEachUse(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	s := Settings{}
	h := New(Options{Live: func() Settings { return s }})
	env := h.Env()
	s.Downloads, s.DownloadsNow = "/data/dl", func() time.Time { return time.Unix(42, 0) }
	o := env.Downloads()
	if o.Flag != "/data/dl" || !o.Now().Equal(time.Unix(42, 0)) {
		t.Errorf("Downloads() = %q, now %v: a later setting was not read", o.Flag, o.Now())
	}
	s.DryRun = true
	if !h.DryRun() || !h.EngineOptions(env).DryRun {
		t.Error("DryRun did not follow the live setting")
	}
}

// TestAskpassServerWiring: StartAskpass starts a server under
// XDG_RUNTIME_DIR and wires its wrapper up for Privileged (sudo steps get
// -A), without ever setting SUDO_ASKPASS in archmaid's own environment;
// StopAskpass removes it and unwires the wrapper. Without XDG_RUNTIME_DIR
// askpass stays unwired, with no /tmp fallback, and stopping a nil server is
// safe.
func TestAskpassServerWiring(t *testing.T) {
	testenv.UseSysbin(t, &sysbin.Sudo, "exit 0")
	runtimeDir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	t.Setenv("SUDO_ASKPASS", "/from/the/users/shell")
	h := New(Options{})

	s := h.StartAskpass()
	if s == nil {
		t.Fatal("no server with a usable XDG_RUNTIME_DIR")
	}
	w := h.AskpassWrapper()
	if w == "" || w != s.Wrapper() || filepath.Dir(filepath.Dir(w)) != runtimeDir {
		t.Fatalf("wrapper = %q, want the server's wrapper under %s", w, runtimeDir)
	}
	if h.AskpassSudoDir() != s.SudoDir() || h.AskpassSudoDir() == "" {
		t.Fatalf("sudo dir = %q, want the server's %q", h.AskpassSudoDir(), s.SudoDir())
	}
	if got := os.Getenv("SUDO_ASKPASS"); got != "/from/the/users/shell" {
		t.Fatalf("SUDO_ASKPASS = %q: the server must not touch archmaid's own environment", got)
	}
	if spec := h.Privileged().Command([]string{"sudo", "true"}, true); spec.Args[0] != "-A" {
		t.Fatalf("sudo step args = %v with askpass wired, want -A first", spec.Args)
	}
	env := h.Env()
	if got := env.HelperSudo(); got != filepath.Join(s.SudoDir(), "sudo") || env.HelperNoAskpass() {
		t.Fatalf("HelperSudo %q, HelperNoAskpass %v while wired", got, env.HelperNoAskpass())
	}
	h.StopAskpass(s)
	if h.AskpassWrapper() != "" || h.AskpassSudoDir() != "" {
		t.Fatalf("still wired after stop: %q, %q", h.AskpassWrapper(), h.AskpassSudoDir())
	}
	if got := env.HelperSudo(); got != "" || !env.HelperNoAskpass() {
		t.Fatalf("HelperSudo %q, HelperNoAskpass %v after stop", got, env.HelperNoAskpass())
	}
	if _, err := os.Stat(filepath.Dir(s.Wrapper())); !os.IsNotExist(err) {
		t.Fatalf("askpass dir still exists after stop (err %v)", err)
	}

	tmp := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", tmp)
	if s := h.StartAskpass(); s != nil || h.AskpassWrapper() != "" {
		t.Fatalf("server %v, wrapper %q without XDG_RUNTIME_DIR; want askpass unwired", s, h.AskpassWrapper())
	}
	// The refusing sudo dir exists with askpass off (it is the only entry),
	// and is gone after the stop.
	entries, _ := os.ReadDir(tmp)
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "archmaid-deny-") || h.DenyDir().Path() == "" {
		t.Fatalf("TMPDIR holds %v, want just the deny dir", entries)
	}
	if got := h.Privileged().(privilege.Sudo).DenyDir; got != h.DenyDir().Path() {
		t.Fatalf("Privileged() DenyDir %q, want %q", got, h.DenyDir().Path())
	}
	h.StopAskpass(nil)
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 || h.DenyDir() != nil {
		t.Fatalf("left %v after stop", entries)
	}
}

// TestDriverDepsAreTheTerminalOnes: the Deps a terminal front end gets: sudo
// from the Host, plain children (no Detach, no pty), the Host's Reports as the
// error log, the real timings, and the audit's prefetch for the audit only.
func TestDriverDepsAreTheTerminalOnes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	h := New(Options{RunReport: func() *report.Config { return nil }, RefreshUpdates: func(context.Context) error { return nil }})
	reqs := make(chan *privilege.Request)
	d := h.DriverDeps(reqs)
	if d.Detach || d.Pty || d.TermCols != nil {
		t.Error("a terminal front end's children share its session and keep their pipes")
	}
	// No kept password (the GUI's one-per-run, driver/keep.go): sudo's own
	// ticket is the TUI's only memory of the password. Faillock nil is the
	// Driver's own reader.
	if d.KeepPassword || d.Faillock != nil {
		t.Errorf("KeepPassword %v, Faillock set %v: a terminal front end keeps no password", d.KeepPassword, d.Faillock != nil)
	}
	if _, ok := d.Priv.(privilege.Sudo); !ok {
		t.Errorf("Priv is a %T, want privilege.Sudo", d.Priv)
	}
	if d.KillGrace != 5*time.Second || d.WaitDelay != 2*time.Second {
		t.Errorf("KillGrace %v, WaitDelay %v", d.KillGrace, d.WaitDelay)
	}
	if d.Askpass == nil || d.Priv == nil || d.Log == nil || d.Report == nil || d.RefreshUpdates == nil {
		t.Errorf("a dependency is missing: %+v", d)
	}
	if d.RunReport != nil {
		t.Error("RunReport is not the Options' (nil here)")
	}
	if d.Prefetch("something-else") != nil {
		t.Error("a prefetch for a name that isn't the audit")
	}
	d.Report(os.ErrClosed)
	var b bytes.Buffer
	h.Finish(&b)
	if !strings.Contains(b.String(), "archmaid: file already closed") {
		t.Errorf("Finish wrote %q, want the Driver's report", b.String())
	}
}

// TestFinishIsQuietWithNothingToSay: Finish returns at once with no deletion in
// flight and nothing reported, and writes nothing.
func TestFinishIsQuietWithNothingToSay(t *testing.T) {
	h := New(Options{})
	var b bytes.Buffer
	h.Finish(&b)
	if b.Len() != 0 {
		t.Fatalf("Finish with nothing to say wrote %q", b.String())
	}
}

// TestDropSudoTicketDryRunLeavesItAlone: a dry run primed no ticket and runs
// no sudo.
func TestDropSudoTicketDryRunLeavesItAlone(t *testing.T) {
	h := New(Options{})
	h.Configure(true, "")
	var b bytes.Buffer
	h.DropSudoTicket(&b)
	if b.Len() != 0 {
		t.Fatalf("wrote %q", b.String())
	}
}

// TestNewDriverRunsOnTheHost: NewDriver builds the real Driver around a
// Session on the Host's Env and options, and closes cleanly. UserEnv puts the
// session's deny dir first on the PATH of a user-level program.
func TestNewDriverRunsOnTheHost(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	h := New(Options{
		RunReport:      func() *report.Config { return nil },
		RefreshUpdates: func(context.Context) error { return nil },
	})
	h.Configure(true, "")
	s := h.StartAskpass()
	defer h.StopAskpass(s)
	if h.Deletions() == nil {
		t.Fatal("no Deletions")
	}
	opts := h.EngineOptions(h.Env())
	if err := opts.Validate(); err != nil {
		t.Fatal(err)
	}
	var reqs <-chan *privilege.Request
	if s != nil {
		reqs = s.Requests()
	}
	d := h.NewDriver(engine.New(opts), reqs)
	if d == nil || d.Events() == nil {
		t.Fatal("no Driver")
	}
	d.Close()
	path := ""
	for _, kv := range h.UserEnv() {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	if dir := h.DenyDir().Path(); dir == "" || !strings.HasPrefix(path, dir+":") {
		t.Errorf("UserEnv PATH %q, want the deny dir %q first", path, h.DenyDir().Path())
	}
}
