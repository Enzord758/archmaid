package tui

import (
	"os"
	"path/filepath"

	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/sanitize"
)

// The TUI's side of askpass: the socket server, the client (RunClient), the
// peer check (Verify) and answering a request (Request.Answer) live in
// internal/privilege. Here the server is started for the session and its
// requests handed to the Driver (newDriver), which verifies each against the
// running step's child before the Session sees it; the model shows the
// popup the Session asks for (NeedsPassword, PasswordAskpass).

// askpassWrapper is the SUDO_ASKPASS wrapper sudo steps get, or "" while
// askpass isn't wired up (no server, or it couldn't start). Set by
// startAskpassServer, cleared by stopAskpassServer.
var askpassWrapper string

// askpassSudoDir is the server's sudo wrapper directory, put first on the
// PATH of the steps that get the askpass, so that a sudo paru, yay or
// makepkg start by name asks through the TUI's popup, never on its
// terminal (privilege's sudowrap.go); "" while askpass isn't wired up. Set
// and cleared with askpassWrapper.
var askpassSudoDir string

// privileged is how steps get root: sudo, with the askpass wrapper and the
// sudo wrapper while they're wired up. Call it on main's goroutine (it
// reads askpassWrapper and askpassSudoDir).
func privileged() privilege.Privileged {
	return privilege.Sudo{Wrapper: askpassWrapper, SudoDir: askpassSudoDir, DenyDir: denyDir.Path()}
}

// denyDir is the session's directory of refusing sudo, su, pkexec... that goes
// first on the PATH of every user-level (updater) step. It exists whether or
// not askpass could be wired up; nil only when it could not be made (then the
// updaters still run without root by the ticket drop and RootLauncher, which
// are the other layers). Made by startAskpassServer, removed by
// stopAskpassServer.
var denyDir *privilege.DenyDir

// userEnv is the environment of a user-level program the TUI starts itself
// (an updater's gate probe): privilege.UserEnv with the session's deny dir.
func userEnv() []string { return privilege.UserEnv(os.Environ(), denyDir.Path()) }

// helperSudo is the sudo the AUR helper is pinned to for the system update
// (actions.Env.HelperSudo): the sudo wrapper's absolute path while askpass is
// wired up, so that the helper's sudo asks through archmaid's popup; "" (the
// default, sysbin.Sudo) otherwise.
func helperSudo() string {
	if askpassSudoDir == "" {
		return ""
	}
	return filepath.Join(askpassSudoDir, "sudo")
}

// startAskpassServer starts the session's askpass server under
// XDG_RUNTIME_DIR, with the sudo wrapper, and wires both up for
// privileged. Best-effort: on any error it returns nil, askpass simply
// isn't wired up, and sudo steps run `sudo -n` — they rely on the primed
// ticket and fail cleanly without it, never prompting on the tty (and a
// ticket that can't be reused refuses the run: privilege.ErrNoTicket).
func startAskpassServer() *privilege.Server {
	if denyDir == nil {
		denyDir, _ = privilege.NewDenyDir(os.Getenv("XDG_RUNTIME_DIR")) // nil on failure: see denyDir
	}
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	s, err := privilege.Listen(os.Getenv("XDG_RUNTIME_DIR"), exe, privilege.ServerOptions{SudoWrapper: true})
	if err != nil {
		return nil
	}
	askpassWrapper, askpassSudoDir = s.Wrapper(), s.SudoDir()
	return s
}

// stopAskpassServer closes s, which removes its directory with both
// wrappers, and unwires them. A nil s is a no-op.
func stopAskpassServer(s *privilege.Server) {
	denyDir.Close()
	denyDir = nil
	if s == nil {
		return
	}
	s.Close()
	if askpassWrapper == s.Wrapper() {
		askpassWrapper, askpassSudoDir = "", ""
	}
}

// askpassRequester is who the open askpass request came from, for the popup.
type askpassRequester struct {
	step   string // title of the running step it belongs to
	caller string // the engine's Requester: "<exe> (pid N)", verified by the Driver
	prompt string // sudo's prompt, sanitized; untrusted (sudo -p sets it)
}

// askpassPromptText is sudo's prompt as the popup shows it: untrusted (sudo -p
// lets whoever runs sudo set it), so stripped of escapes and control
// characters, kept to one line and clipped.
func askpassPromptText(prompt string) string {
	return sanitize.Clip(sanitize.OneLine(prompt), 48)
}
