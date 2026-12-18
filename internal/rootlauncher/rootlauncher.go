// Package rootlauncher reads an argv for a program that gets root (sudo, su,
// doas, pkexec, run0 ...), also behind a launcher or a shell. It is text
// only, a leaf package: privilege (the run-time refusal, UserCommand) and
// updaters (the same refusal when updaters.json is read) both use it.
package rootlauncher

import (
	"path/filepath"
	"slices"
	"strings"
)

// Programs are the names that get root: what privilege's DenyDir shadows and
// what Find refuses.
var Programs = []string{"sudo", "sudoedit", "doas", "pkexec", "su", "run0"}

// launchers run another program named in their arguments (any word, not only
// the first: nice -n 5 sudo, env -S 'sudo id', find -exec sudo); a shell does
// so from the string after -c. Both are read the same way: every word, split
// the way a shell would split it (Find).
var (
	launchers = []string{"env", "nice", "ionice", "nohup", "timeout", "stdbuf", "setsid", "chrt",
		"taskset", "command", "exec", "time", "xargs", "flock", "unshare", "nsenter", "systemd-run",
		"busctl", "machinectl", "script", "watch", "eval", "busybox", "setpriv", "find", "strace",
		"ltrace", "parallel", "bwrap", "chroot", "runuser", "ssh"}
	shellNames = []string{"sh", "bash", "dash", "zsh", "fish", "ksh", "mksh", "ash", "busybox"}
)

// Find returns the root-getting program argv names ("" if none): its
// argv[0], or a word behind a launcher (env, nice, timeout, busybox, find
// -exec ...) or a shell, however nested (timeout 5 env sh -c 'sudo id'). A word
// is split the way a shell (or env -S) splits a string, on spaces, quotes,
// backslashes and the characters that start a command, and each piece's base
// name is compared, so /usr/bin/sudo, "sudo" and \sudo are all sudo. It reads
// text, not scripts: a program that reaches sudo through a file, a variable
// built from parts, an interpreter's -c string (python -c, perl -e) or a
// renamed link is not seen. It is the accident guard for a custom
// [[updater]], not the boundary (the ticket drop is).
func Find(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	base := filepath.Base(argv[0])
	if slices.Contains(Programs, base) {
		return base
	}
	if !slices.Contains(launchers, base) && !slices.Contains(shellNames, base) {
		return ""
	}
	for _, w := range argv[1:] {
		for _, t := range strings.FieldsFunc(w, func(r rune) bool {
			return strings.ContainsRune(" \t\n;&|()`$<>'\"{}=\\", r)
		}) {
			t = strings.TrimPrefix(t, "-S") // env -Ssudo: the string stuck to its option
			if b := filepath.Base(t); slices.Contains(Programs, b) {
				return b
			}
		}
	}
	return ""
}
