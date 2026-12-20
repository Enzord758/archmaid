package termhost

import (
	"os"
	"path/filepath"

	"github.com/Enzord758/archmaid/internal/privilege"
)

// Privileged is how steps get root: sudo, with the askpass wrapper and the
// sudo wrapper while they're wired up. Call it on main's goroutine (it reads
// the wiring StartAskpass sets).
func (h *Host) Privileged() privilege.Privileged {
	return privilege.Sudo{Wrapper: h.wrapper, SudoDir: h.sudoDir, DenyDir: h.deny.Path()}
}

// UserEnv is the environment of a user-level program the front end starts
// itself (an updater's gate probe): privilege.UserEnv with the session's deny
// dir first on the PATH.
func (h *Host) UserEnv() []string { return privilege.UserEnv(os.Environ(), h.deny.Path()) }

// helperSudo is the sudo the AUR helper is pinned to for the system update
// (actions.Env.HelperSudo): the sudo wrapper's absolute path while askpass is
// wired up, so the helper's sudo asks through the front end's own prompt; ""
// (the default, sysbin.Sudo) otherwise.
func (h *Host) helperSudo() string {
	if h.sudoDir == "" {
		return ""
	}
	return filepath.Join(h.sudoDir, "sudo")
}

// AskpassWrapper is the SUDO_ASKPASS wrapper sudo steps get, "" while askpass
// isn't wired up.
func (h *Host) AskpassWrapper() string { return h.wrapper }

// AskpassSudoDir is the server's sudo wrapper directory, "" while askpass
// isn't wired up.
func (h *Host) AskpassSudoDir() string { return h.sudoDir }

// SetAskpass wires wrapper and sudoDir as if a Server had been started, for
// tests that need the wiring without a socket. "" for both unwires.
func (h *Host) SetAskpass(wrapper, sudoDir string) { h.wrapper, h.sudoDir = wrapper, sudoDir }

// DenyDir is the session's directory of refusing sudo, su, pkexec... that goes
// first on the PATH of every user-level (updater) step; nil when it could not
// be made or before StartAskpass.
func (h *Host) DenyDir() *privilege.DenyDir { return h.deny }

// StartAskpass starts the session's askpass Server under XDG_RUNTIME_DIR,
// with the sudo wrapper, and wires both up for Privileged. Best-effort: on any
// error it returns nil, askpass simply isn't wired up, and sudo steps run
// `sudo -n`: they rely on the primed ticket and fail cleanly without it,
// never prompting on the tty (and a ticket that can't be reused refuses the
// run: privilege.ErrNoTicket). The deny dir is made whether or not the server
// starts. Stop it with StopAskpass after the Driver is closed.
func (h *Host) StartAskpass() *privilege.Server {
	if h.deny == nil {
		h.deny, _ = privilege.NewDenyDir(os.Getenv("XDG_RUNTIME_DIR")) // nil on failure: see DenyDir
	}
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	s, err := privilege.Listen(os.Getenv("XDG_RUNTIME_DIR"), exe, privilege.ServerOptions{SudoWrapper: true})
	if err != nil {
		return nil
	}
	h.wrapper, h.sudoDir = s.Wrapper(), s.SudoDir()
	return s
}

// StopAskpass closes s, which removes its directory with both wrappers, and
// unwires them; it also removes the deny dir. A nil s is a no-op for the
// server.
func (h *Host) StopAskpass(s *privilege.Server) {
	h.deny.Close()
	h.deny = nil
	if s == nil {
		return
	}
	s.Close()
	if h.wrapper == s.Wrapper() {
		h.wrapper, h.sudoDir = "", ""
	}
}
