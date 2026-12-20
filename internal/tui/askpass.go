package tui

import (
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/sanitize"
)

// The TUI's side of askpass: the socket server, the client (RunClient), the
// peer check (Verify) and answering a request (Request.Answer) live in
// internal/privilege. Here the server is started for the session and its
// requests handed to the Driver (newDriver), which verifies each against the
// running step's child before the Session sees it; the model shows the
// popup the Session asks for (NeedsPassword, PasswordAskpass).

// privileged is how steps get root: sudo, with the askpass wrapper and the
// sudo wrapper while they're wired up (termhost.Host.Privileged). Call it on
// main's goroutine.
func privileged() privilege.Privileged { return host.Privileged() }

// userEnv is the environment of a user-level program the TUI starts itself
// (an updater's gate probe): privilege.UserEnv with the session's deny dir.
func userEnv() []string { return host.UserEnv() }

// startAskpassServer starts the session's askpass server and wires it up
// (termhost.Host.StartAskpass); stopAskpassServer closes it and unwires it.
func startAskpassServer() *privilege.Server { return host.StartAskpass() }

func stopAskpassServer(s *privilege.Server) { host.StopAskpass(s) }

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
