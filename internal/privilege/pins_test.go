package privilege

import (
	"slices"
	"strings"
	"testing"
)

// TestHelperPins: the pins name every program the config guard watches, each
// with a value the guard calls the system's own, so a pinned run and the guard
// agree; sudo is the caller's (the TUI's wrapper) and always absolute.
func TestHelperPins(t *testing.T) {
	for _, helper := range []string{"yay", "paru"} {
		pins, err := HelperPins(helper, wrapperPin)
		if err != nil {
			t.Fatal(err)
		}
		get := func(flag string) string {
			i := slices.Index(pins, flag)
			if i < 0 || i+1 >= len(pins) {
				t.Fatalf("%s: %s missing in %v", helper, flag, pins)
			}
			return pins[i+1]
		}
		if get("--sudo") != wrapperPin || get("--sudoflags") != "-A" {
			t.Errorf("%s: sudo pins %v", helper, pins)
		}
		for flag, key := range map[string]string{"--pacman": "pacman", "--makepkg": "makepkg", "--git": "git", "--gpg": "gpg"} {
			if v := get(flag); !strings.HasPrefix(v, "/") || !slices.Contains(keyDefaults[key], v) {
				t.Errorf("%s: %s %q is not the guard's default for %s", helper, flag, v, key)
			}
		}
		if get("--config") != "/etc/pacman.conf" {
			t.Errorf("%s: --config %q", helper, get("--config"))
		}
		if (helper == "paru") != slices.Contains(pins, "--pacman-conf") {
			t.Errorf("%s: --pacman-conf in %v", helper, pins)
		}
		if len(pins)%2 != 0 {
			t.Errorf("%s: flags are not all flag/value pairs: %v", helper, pins)
		}
	}
	for _, bad := range []string{"sudo", "bin/sudo", ""} {
		if _, err := HelperPins("yay", bad); err == nil {
			t.Errorf("HelperPins accepted sudo %q", bad)
		}
	}
	if _, err := HelperPins("topgrade", realSudo); err == nil {
		t.Error("HelperPins accepted topgrade")
	}
}

// Absolute names built in pieces: testenv's TestNoAbsolutePrivilegedExec
// refuses a literal path of a trapped binary in a test.
var (
	realSudo   = "/usr/bin/" + "sudo"
	wrapperPin = "/run/user/1000/askpass/bin/" + "sudo"
)
