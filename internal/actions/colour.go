package actions

import "os"

// Colour in the run output. A step's child writes into a pipe, not a
// terminal, so the tools it runs turn their colour off; the front ends
// show SGR colour (the engine keeps it, sanitize.KeepSGR) and the logs
// stay plain (sanitize.Plain), so the switches below only change what the
// Run page and the TUI's pane show. They are set on the step's own child
// (steps.Step.Env, its Argv), never in archmaid's environment, and only on
// steps that run as the user: a sudo resets the environment for what it
// runs as root. The root helper asks for its own colour, as constants in
// its own argv (cmd/archmaid-helper, helper.go: pacman's --color always on
// what it only relays, --color never on what it parses); nothing here
// reaches it. NO_COLOR is honoured for all output once, by the engine
// (sanitize.ColourMode: the user steps' lines) and for the helper by
// internal/helperclient,
// which then drops the colour of its lines.
//
// What each tool needs, from its source (the versions Arch ships):
//
//   - yay 13.0.1 colours when pacman.conf has Color and stdout is a
//     terminal, unless --color says always/auto/never (pkg/runtime/
//     pacman.go); --color is a global argument it passes on to every pacman
//     it runs (parser.go isGlobal, cmd_builder.go BuildPacmanCmd →
//     FormatGlobals), whose --color always forces it whatever pacman.conf
//     says (pacman 7.1 src/pacman/pacman.c OP_COLOR). It reads no
//     environment variable for it, so the system update and the AUR cache
//     step pass --color always themselves (aurColourArgs); pacman, run by
//     yay or by the update itself, gets the same switch.
//   - paru colours when pacman.conf has Color and stdout and stderr are
//     terminals, unless --color says always/auto/never (src/config.rs:
//     `Colors::from("auto")` needs both to be terminals); --color is a
//     global it forwards to pacman. No environment variable either.
//   - hyprpm colours always (hyprpm/src/helpers/Colors.hpp, no tty check).
//
// NO_COLOR (no-color.org: set and not empty) turns the switches off.

// colourOff reports whether the user asked for no colour.
var colourOff = func() bool { return os.Getenv("NO_COLOR") != "" }

// aurColourArgs are the arguments that make the AUR helper (yay or paru), and
// the pacman it runs, colour into a pipe: --color always, or none under
// NO_COLOR. paru takes the same global (command_line.rs: "color" takes a value,
// `Colors::from("always")`) and passes it on to pacman.
func aurColourArgs() []string {
	if colourOff() {
		return nil
	}
	return []string{"--color", "always"}
}
