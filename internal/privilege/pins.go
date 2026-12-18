package privilege

import "fmt"

// The system update's command-line pins (docs/design/update-privilege.md,
// question 3). yay and paru take the programs they run from their config
// (a file a build script of an earlier run could have planted), and the
// command line wins over the config file (yay doc/lua.md; paru parses the
// config first, the arguments after it). Giving each program on the command
// line therefore closes the "config names sudo, pacman, makepkg, git or gpg"
// class without reading text. It does not cover what only a config file can
// say (yay's init.lua code, paru's PreBuildCommand, Include and SudoLoop =
// args): the config guard (configguard.go) stays for those.
//
// The paths are Arch's, fixed here; the lead may move them into
// internal/sysbin with the other absolute names.
const (
	PacmanBin     = "/usr/bin/pacman"
	PacmanConfBin = "/usr/bin/pacman-conf"
	MakepkgBin    = "/usr/bin/makepkg"
	GitBin        = "/usr/bin/git"
	GpgBin        = "/usr/bin/gpg"
	PacmanConfig  = "/etc/pacman.conf"
)

// HelperPins returns the arguments that fix the programs an AUR helper runs
// for its system update, to go anywhere after the verb (-Syu):
//
//	--sudo <sudo> --sudoflags -A --pacman /usr/bin/pacman --config /etc/pacman.conf
//	--makepkg /usr/bin/makepkg --git /usr/bin/git --gpg /usr/bin/gpg
//
// (paru adds --pacman-conf /usr/bin/pacman-conf). sudo is what the helper
// must run as sudo: in the TUI the sudo wrapper's path (Server.SudoDir +
// "/sudo": an absolute /usr/bin/sudo would skip it and ask on the terminal),
// in the GUI sysbin.Sudo. -A: the helper's sudo, its sudo loop's `sudo -A -v`
// included, asks through SUDO_ASKPASS. helper is "yay" or "paru"; any other
// name is an error. sudo must be absolute.
func HelperPins(helper, sudo string) ([]string, error) { return HelperPinsFlag(helper, sudo, "-A") }

// HelperPinsFlag is HelperPins with the flag the helper's sudo is given:
// "-A" when askpass is wired up, "-n" when it is not (the TUI without a
// runtime dir, the GUI with NoAskpass), as Sudo.Command does for a step's
// own sudo. With no SUDO_ASKPASS, -A would fall back to a graphical program
// sudo.conf names (a prompt that is not archmaid's) instead of failing
// cleanly when the ticket is gone; -n never asks.
func HelperPinsFlag(helper, sudo, sudoFlag string) ([]string, error) {
	if len(sudo) == 0 || sudo[0] != '/' {
		return nil, fmt.Errorf("privilege: pinned sudo %q is not an absolute path", sudo)
	}
	if sudoFlag != "-A" && sudoFlag != "-n" {
		return nil, fmt.Errorf("privilege: pinned sudo flag %q is neither -A nor -n", sudoFlag)
	}
	pins := []string{
		"--sudo", sudo, "--sudoflags", sudoFlag,
		"--pacman", PacmanBin, "--config", PacmanConfig,
		"--makepkg", MakepkgBin, "--git", GitBin, "--gpg", GpgBin,
	}
	switch helper {
	case "yay":
	case "paru":
		pins = append(pins, "--pacman-conf", PacmanConfBin)
	default:
		return nil, fmt.Errorf("privilege: no pins for AUR helper %q", helper)
	}
	return pins, nil
}
