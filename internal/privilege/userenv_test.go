package privilege

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestDenyDirRefuses runs each refusing script for real: exit 126, a message
// naming the program, nothing else.
func TestDenyDirRefuses(t *testing.T) {
	d, err := NewDenyDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(d.Path()); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("deny dir mode: %v %v", fi, err)
	}
	for _, name := range RootPrograms {
		out, err := exec.Command(filepath.Join(d.Path(), name), "-n", "true").CombinedOutput()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 126 {
			t.Errorf("%s: err = %v, want exit 126", name, err)
		}
		if !strings.Contains(string(out), name+" is refused") {
			t.Errorf("%s: output %q", name, out)
		}
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.Path()); !os.IsNotExist(err) {
		t.Error("Close left the directory")
	}
	var nilDir *DenyDir
	if nilDir.Path() != "" || nilDir.Close() != nil {
		t.Error("nil DenyDir")
	}
}

// TestDenyDirWinsPATHLookup: with UserEnv's PATH, a lookup of sudo finds the
// refusing script before any other, and an exec by name fails with 126.
func TestDenyDirWinsPATHLookup(t *testing.T) {
	d, err := NewDenyDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "sudo"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := UserEnv([]string{"PATH=" + other, "SUDO_ASKPASS=/x/askpass"}, d.Path())
	cmd := exec.Command("/bin/sh", "-c", "sudo -n true")
	cmd.Env = env
	if err := cmd.Run(); err == nil {
		t.Fatal("sudo by name was not refused")
	} else if ee := (*exec.ExitError)(nil); !errors.As(err, &ee) || ee.ExitCode() != 126 {
		t.Fatalf("err = %v, want exit 126", err)
	}
}

func TestUserEnv(t *testing.T) {
	got := UserEnv([]string{"A=1", "SUDO_ASKPASS=/a", "PATH=/usr/bin:/bin", "B=2"}, "/deny")
	if !slices.Equal(got, []string{"A=1", "PATH=/deny:/usr/bin:/bin", "B=2"}) {
		t.Errorf("got %v", got)
	}
	got = UserEnv([]string{"A=1", "SUDO_ASKPASS=/a"}, "/deny")
	if !slices.Equal(got, []string{"A=1", "PATH=/deny:/bin:/usr/bin"}) {
		t.Errorf("no PATH: %v", got)
	}
	got = UserEnv([]string{"SUDO_ASKPASS=/a", "PATH=/p"}, "")
	if !slices.Equal(got, []string{"PATH=/p"}) {
		t.Errorf("no deny dir: %v", got)
	}
}

// TestUserEnvNeverCarriesAskpassOrWrapper: even a Sudo wired for the TUI
// (Wrapper and SudoDir set) gives a user-level step neither.
func TestUserEnvNeverCarriesAskpassOrWrapper(t *testing.T) {
	t.Setenv("SUDO_ASKPASS", "/inherited")
	t.Setenv("PATH", "/usr/bin")
	s := Sudo{Wrapper: "/run/askpass.sh", SudoDir: "/run/bin", DenyDir: "/run/deny"}
	env := s.UserEnv()
	for _, kv := range env {
		if strings.HasPrefix(kv, "SUDO_ASKPASS=") || strings.Contains(kv, "/run/bin") {
			t.Errorf("env carries %q", kv)
		}
	}
	if !slices.Contains(env, "PATH=/run/deny:/usr/bin") {
		t.Errorf("PATH not guarded: %v", env)
	}
	spec, err := s.UserCommand([]string{"flatpak", "update", "--user", "-y"})
	if err != nil || spec.Name != "flatpak" || !slices.Equal(spec.Args, []string{"update", "--user", "-y"}) || !slices.Equal(spec.Env, env) {
		t.Errorf("spec %+v err %v", spec, err)
	}
}

func TestRootLauncher(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"flatpak", "update", "--user", "-y"}, ""},
		{[]string{"git", "-C", "/r", "pull"}, ""},
		{[]string{"git", "commit", "-m", "sudo"}, ""},
		{[]string{"sudo", "-n", "true"}, "sudo"},
		{[]string{realSudo, "true"}, "sudo"},
		{[]string{"env", "FOO=1", "sudo", "true"}, "sudo"},
		{[]string{"env", "/usr/bin/doas", "id"}, "doas"},
		{[]string{"timeout", "5", "pkexec", "id"}, "pkexec"},
		{[]string{"nice", "-n", "5", "su", "-c", "id"}, "su"},
		{[]string{"sh", "-c", "cd /x && sudo make install"}, "sudo"},
		{[]string{"bash", "-c", "echo $(/usr/bin/sudo id)"}, "sudo"},
		{[]string{"zsh", "-c", "run0 id"}, "run0"},
		{[]string{"sh", "-c", "echo sudoku"}, ""},
		{[]string{"rustup", "update"}, ""},
		{nil, ""},
	} {
		if got := RootLauncher(c.argv); got != c.want {
			t.Errorf("RootLauncher(%q) = %q, want %q", c.argv, got, c.want)
		}
	}
	_, err := Sudo{}.UserCommand([]string{"env", "sudo", "id"})
	if !errors.Is(err, ErrRootLauncher) {
		t.Errorf("UserCommand(env sudo id) = %v", err)
	}
}
