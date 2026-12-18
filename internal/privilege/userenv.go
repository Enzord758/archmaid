package privilege

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Enzord758/archmaid/internal/proc"
	"github.com/Enzord758/archmaid/internal/rootlauncher"
)

// The privilege boundary of user-level updaters (docs/design/update-privilege.md,
// question 1). A user-level updater (flatpak --user, Oh My Zsh, cargo, a custom
// [[updater]] ...) runs after the system update, on the terminal whose sudo
// ticket the run primed and kept alive (TUI), or as a direct child of a process
// that holds a ppid ticket (GUI). Anything it starts could call sudo and get
// root without a prompt. Three layers, strongest first:
//
//  1. Ordering (the caller, Dev 1): every step that needs root runs first;
//     DropTicket (`sudo -k`) runs before the first user-level updater, so
//     there is no ticket to reuse and a sudo asks for a password.
//  2. DenyDir: a directory of refusing `sudo`, `doas`, `pkexec`, `su`, `run0`
//     first on the PATH of a user-level step (Sudo.UserEnv), so a root tool
//     started by name fails at once with a message, never prompts on the
//     terminal (a setuid sudo can open /dev/tty even under ttyguard).
//  3. RootLauncher: the step's own argv may not name one of them (an
//     accident guard: `env sudo ...`, `sh -c 'sudo ...'`).
//
// None of these stops a program that execs /usr/bin/sudo by absolute path
// once a ticket exists: that is why layer 1 is the real one.

// RootPrograms are the names that get root: what DenyDir shadows and what
// RootLauncher refuses.
var RootPrograms = rootlauncher.Programs

// ErrRootLauncher is returned for a user-level step whose argv starts a
// program that gets root.
var ErrRootLauncher = errors.New("privilege: a user-level updater may not start sudo, doas, pkexec, su or run0")

// denyDirName is the directory inside DenyDir's parent.
const denyDirName = "deny"

// DenyDir is a private directory of scripts named like RootPrograms, each
// refusing with exit 126.
type DenyDir struct {
	root string // the directory we created: removed by Close
	bin  string // root/deny: what goes on PATH
}

// NewDenyDir creates a 0700 directory under parent ("" is os.TempDir) and
// writes the refusing scripts into it. Close removes it.
func NewDenyDir(parent string) (*DenyDir, error) {
	root, err := os.MkdirTemp(parent, "archmaid-deny-")
	if err != nil {
		return nil, err
	}
	d := &DenyDir{root: root, bin: filepath.Join(root, denyDirName)}
	if err := os.Mkdir(d.bin, 0o700); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	for _, name := range RootPrograms {
		if err := os.WriteFile(filepath.Join(d.bin, name), []byte(denyScript(name)), 0o700); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
	}
	return d, nil
}

// Path is the directory to put first on PATH ("" for a nil DenyDir).
func (d *DenyDir) Path() string {
	if d == nil {
		return ""
	}
	return d.bin
}

// Close removes the directory.
func (d *DenyDir) Close() error {
	if d == nil {
		return nil
	}
	return os.RemoveAll(d.root)
}

// denyScript is the refusing program for name: it ignores its arguments and
// its environment (only reserved words and special builtins, like the sudo
// wrapper: printf is not used, an exported shell function cannot replace
// `exec` or `exit`).
func denyScript(name string) string {
	return `#!/bin/sh
# archmaid: a user-level updater gets no root (internal/privilege/userenv.go).
echo "archmaid: ` + name + ` is refused for user-level updaters; they run without root." >&2
exit 126
`
}

// UserEnv is the environment of a user-level (Root None or Polkit) step: the
// process environment without any SUDO_ASKPASS and, when s.DenyDir is set,
// the refusing directory first on PATH (on every PATH= entry; without one,
// before execvp's default /bin:/usr/bin). It never carries the askpass or the
// sudo wrapper, whatever Wrapper and SudoDir are.
func (s Sudo) UserEnv() []string { return UserEnv(os.Environ(), s.DenyDir) }

// UserEnv is Sudo.UserEnv on an explicit environment.
func UserEnv(environ []string, denyDir string) []string {
	env := make([]string, 0, len(environ)+1)
	path := false
	for _, kv := range environ {
		switch {
		case strings.HasPrefix(kv, "SUDO_ASKPASS="):
		case denyDir != "" && strings.HasPrefix(kv, "PATH="):
			env = append(env, "PATH="+denyDir+string(os.PathListSeparator)+strings.TrimPrefix(kv, "PATH="))
			path = true
		default:
			env = append(env, kv)
		}
	}
	if denyDir != "" && !path {
		env = append(env, "PATH="+denyDir+string(os.PathListSeparator)+"/bin:/usr/bin")
	}
	return env
}

// UserExtraEnv is a user-level step's own variables (proc.Spec.ExtraEnv, which
// the child gets after UserEnv, so a name in both takes this one's value) made
// safe to follow it: no SUDO_ASKPASS, and a PATH= entry keeps the refusing
// directory first. Without it a registry or custom entry that set PATH for
// its tool would put the real sudo back in front of the refusing one.
func (s Sudo) UserExtraEnv(extra []string) []string {
	if len(extra) == 0 {
		return extra
	}
	out := make([]string, 0, len(extra))
	for _, kv := range extra {
		switch {
		case strings.HasPrefix(kv, "SUDO_ASKPASS="):
		case s.DenyDir != "" && strings.HasPrefix(kv, "PATH="):
			out = append(out, "PATH="+s.DenyDir+string(os.PathListSeparator)+strings.TrimPrefix(kv, "PATH="))
		default:
			out = append(out, kv)
		}
	}
	return out
}

// UserCommand is how argv runs as a user-level step: its own argv, from
// PATH (nothing is mapped to sysbin), with UserEnv. A launcher of root
// (RootLauncher) is refused with ErrRootLauncher.
func (s Sudo) UserCommand(argv []string) (proc.Spec, error) {
	if len(argv) == 0 {
		return proc.Spec{}, nil
	}
	if bad := RootLauncher(argv); bad != "" {
		return proc.Spec{}, fmt.Errorf("%w (%s)", ErrRootLauncher, bad)
	}
	return proc.Spec{
		Name: argv[0], Args: argv[1:], Env: s.UserEnv(),
		Display: strings.Join(argv, " "),
	}, nil
}

// RootLauncher returns the root-getting program argv names ("" if none): its
// argv[0], or a word behind a launcher (env, nice, timeout, busybox, find
// -exec ...) or a shell, however nested. See internal/rootlauncher, which
// updaters' config check shares (privilege cannot be imported there).
func RootLauncher(argv []string) string { return rootlauncher.Find(argv) }
