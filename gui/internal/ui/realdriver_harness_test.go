package ui

// The real Driver (internal/driver, through gui/internal/realdriver) under
// the headless harness, on the polkit path. Every privileged binary is a
// shim first on PATH, ahead of testenv's traps: pkexec speaks the root
// helper's JSON lines (granted, or refused with 127), sudo asks through
// $SUDO_ASKPASS — archmaid's wrapper, which execs this test binary in
// --askpass mode (TestMain's Relay) — and records what it got, su takes
// one password. topgrade and yay are shims too; the faillock count, the
// orphan plan and the foreign-package list are fakes. The real pkexec,
// sudo, su and helper are never reached (the traps would fail the
// package), and HOME and the XDG dirs are testenv's scratch ones.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/Enzord758/archmaid/gui/internal/polkitagent/agenttest"
	"github.com/Enzord758/archmaid/gui/internal/realdriver"
	"github.com/Enzord758/archmaid/gui/internal/runview"
	"github.com/Enzord758/archmaid/gui/internal/settings"
	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/helperclient"
	"github.com/Enzord758/archmaid/internal/helperclient/helpertest"
	"github.com/Enzord758/archmaid/internal/logstore"
	"github.com/Enzord758/archmaid/internal/privilege/privtest"
	"github.com/Enzord758/archmaid/internal/proc"
	"github.com/Enzord758/archmaid/internal/steps"
)

// The child's view of the shims (set by the parent).
const (
	envShims    = "ARCHMAID_GUI_SHIMS"    // the shim dir (also first on PATH)
	envFaillock = "ARCHMAID_GUI_FAILLOCK" // "", "last" or "locked"
	shimPw      = "hunter2"               // what the su shim takes
)

// helperStandIn is the empty file in the shim dir that Run's install check
// finds (helpertest.UseHelperFile); nothing runs it.
const helperStandIn = "archmaid-helper"

// childTB is enough of a testing.TB for privtest.FakeSystem in the child,
// which runs its scenario from TestMain, outside any test.
type childTB struct {
	testing.TB
	cleanups []func()
}

func (*childTB) Helper()            {}
func (c *childTB) Cleanup(f func()) { c.cleanups = append(c.cleanups, f) }

var fakeTB childTB

// closeFakeSystem restores privilege's real view of the system.
func closeFakeSystem() {
	for _, f := range slices.Backward(fakeTB.cleanups) {
		f()
	}
	fakeTB.cleanups = nil
}

// startRealWiring is the child's Wiring: the real Driver with fakes for
// what reads the system, and a view of /proc in which the sudo shim (a
// shell script named sudo) is /usr/bin/sudo, so Request.Verify walks the
// real process tree (askpass client → sudo shim → topgrade shim, the
// running step) and passes it; the topgrade and yay shims are
// /usr/bin/topgrade and /usr/bin/yay, the binaries the kept password may
// answer a sudo for (privilege.Requester.KeptMayAnswer).
func startRealWiring(fail func(string, ...any)) *realdriver.Wiring {
	shims := os.Getenv(envShims)
	if shims == "" {
		fail("%s not set", envShims)
	}
	privtest.FakeSystem(&fakeTB, os.Getuid, "", func(pid int) (proc.Info, error) {
		in, err := proc.Read(pid)
		if err == nil {
			switch in.Comm {
			case "sudo":
				in.Exe = "/usr/bin/sudo"
			case "topgrade":
				// topgrade is no kept caller since #325: the shim that
				// stands for the update step's program is yay's stand-in.
				in.Exe = "/usr/bin/yay"
			case "yay":
				in.Exe = "/usr/bin/yay"
			}
		}
		return in, err
	})
	// The helper isn't installed here: Run's install check stats installShims'
	// stand-in instead (pkexec still names helperclient.HelperPath).
	helpertest.UseHelperFile(&fakeTB, filepath.Join(shims, helperStandIn))
	direct, cascade := []string{"oldlib"}, []string{"oldlib 1.0-1"}
	switch os.Getenv("ARCHMAID_GUI_CHILD") {
	case "real-narrow":
		// The test VM's real plan (Dev 5, b5r): its names and versions.
		direct, cascade = vmOrphans, vmCascade
	case "real-small":
		// As the live VM had it: 15 orphans, 44 packages with what cascades.
		direct, cascade = nil, nil
		for i := range 44 {
			if i < 15 {
				direct = append(direct, fmt.Sprintf("orphan%02d", i))
				cascade = append(cascade, fmt.Sprintf("orphan%02d 1.0-1", i))
			} else {
				cascade = append(cascade, fmt.Sprintf("dep%02d 2.0-1", i))
			}
		}
	}
	lock := engine.FaillockRead{Deny: 3}
	switch os.Getenv(envFaillock) {
	case "last":
		lock.Failures = 2
	case "locked":
		lock.Failures, lock.Unlock = 3, time.Now().Add(10*time.Minute)
	}
	var now func() time.Time
	if os.Getenv("ARCHMAID_GUI_CHILD") == "real-runs" {
		now = runsClock()
	}
	grace := 100 * time.Millisecond // proc.Child.Stop's SIGKILL timer outlives Close by this much
	if os.Getenv("ARCHMAID_GUI_CHILD") == "real-sigint-twice" {
		// Far past the exit: only the second signal's KillNow can end
		// what the step left running.
		grace = 30 * time.Second
	}
	return realdriver.Start(realdriver.Config{
		Now:        now,
		StateDir:   os.Getenv("ARCHMAID_GUI_STATE"),
		RuntimeDir: shims,
		Faillock:   func() engine.FaillockRead { return lock },
		TTYAgent:   os.Getenv("ARCHMAID_GUI_TTYAGENT"),
		PlanOrphans: func(context.Context) (steps.OrphanPlan, error) {
			return steps.OrphanPlan{Hash: helperclient.PlanHash(direct, cascade), Direct: direct, Cascade: cascade}, nil
		},
		Foreign:   func(context.Context) ([]string, error) { return nil, nil },
		LookPath:  func(string) (string, error) { return "", errors.New("not found") },
		KillGrace: grace,
		WaitDelay: 500 * time.Millisecond,
		// Never the real systemctl or the packaged check script.
		RefreshUpdates: func(context.Context) error { return nil },
		Report:         func(err error) { fail("driver report: %v", err) },
	})
}

// realRuns is how many real runs real-runs makes in one window: one more
// than the history keeps.
const realRuns = logstore.KeepRuns + 1

// runsStart is real-runs' clock's start; runsClock steps a minute per
// read, so each Driver (one per Start) stamps its own run directory.
var runsStart = time.Date(2026, 10, 4, 9, 0, 0, 0, time.Local)

func runsClock() func() time.Time {
	var n atomic.Int64
	return func() time.Time { return runsStart.Add(time.Duration(n.Add(1)) * time.Minute) }
}

// childStarted: for the scenarios that stop a hanging topgrade (real-close,
// real-close-topgrade, real-sigint, real-sighup), the topgrade shim has
// written its pid and its leftover's (so the parent can check both are
// gone); for real-close-finished, the topgrade shim has started; true for
// every other scenario.
func childStarted(scenario string) bool {
	file := "topgrade.bg"
	switch scenario {
	case "real-close", "real-close-topgrade", "real-sigint", "real-sighup", "real-sigint-twice":
	case "real-close-finished":
		file = "topgrade.pid"
	default:
		return true
	}
	_, err := os.Stat(filepath.Join(os.Getenv(envShims), file))
	return err == nil
}

// pkexecWaiting: the pkexec shim (shimOpts.pkexecWait) has started and
// waits, as pkexec does while its polkit dialog is up.
func pkexecWaiting() bool {
	_, err := os.Stat(filepath.Join(os.Getenv(envShims), "pkexec.pid"))
	return err == nil
}

// shimOpts: refuse are the helper verbs pkexec refuses (exit 127, as for a
// dismissed dialog); topgrade is what the yay shim's -Syu branch does after its
// first line: "" exits 0, "sudo" runs sudo, "hang" sleeps, "slow" exits 0
// a second later; yay "sudo" has the yay shim run `sudo pacman -Sc` as yay
// -Sc does, unless it is given --aur (yay's AUR mode runs no pacman); pkexecWait has pkexec write its pid and then wait without a
// start line, as pkexec does while its polkit dialog is up, until it is
// killed.
//
// systemctl, when set, writes a systemctl shim that logs its argv to
// systemctl.log: "units" answers list-units and is-enabled from
// internal/actions/testdata (a machine with enabled-but-inactive
// services), "none" lists nothing, "fail" fails as systemctl does
// without its bus. Unset, a systemctl call reaches testenv's trap.
//
// colour has topgrade and yay print what they print in a terminal, in
// colour only when their switch asks for it (actions/colour.go), as the
// real ones do into a pipe: topgrade its own lines under CLICOLOR_FORCE
// (the console crate; the pacman lines under it stay plain), yay under
// --color always.
type shimOpts struct {
	refuse     []string
	topgrade   string
	yay        string
	pkexecWait bool
	systemctl  string
	colour     bool
}

// colourTopgrade and colourYay are shimOpts.colour's shim bodies: SGR as
// the console crate (bold, then the colour) and yay (bold colour) write it.
// topgrade takes half a second first, so the gate's dialog has faded out
// of the end's screenshot.
const (
	colourTopgrade = `sleep 0.5
case " $* " in *' --color always '*) c=1;; *) c=0;; esac
if [ "$c" != 0 ]; then b=$(printf '\033[1m') g=$(printf '\033[32m') y=$(printf '\033[33m') o=$(printf '\033[0m'); else b= g= y= o=; fi
printf '%s\n' "${b}―― 09:00:01 - System update ――${o}" ':: Synchronizing package databases...' ' core is up to date' ':: Starting full system upgrade...' ' there is nothing to do'
printf '%s\n' "${b}―― 09:00:04 - Flatpak ――${o}" 'Nothing to do.' "${b}―― 09:00:05 - Summary ――${o}"
printf '%s\n' "System update: ${b}${g}OK${o}" "Flatpak: ${b}${g}OK${o}" "Rustup: ${b}${y}SKIPPED${o}"
`
	colourYay = `case " $* " in *' --color always '*) c=$(printf '\033[1;34m') w=$(printf '\033[1m') o=$(printf '\033[0m');; *) c= w= o=;; esac
printf '%s\n' "${c}::${o}${w} Cleaning AUR cache...${o}" "${c}==>${o}${w} Removing untracked AUR files from cache...${o}" "${w}Cleaned 3 build directories${o}"
`
)

// installShims writes the shims into a fresh dir and returns it, with the
// child's environment (PATH first).
func installShims(t *testing.T, o shimOpts) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	pkexec := `#!/bin/sh
printf '%s\n' "$*" >> ` + q(dir+"/pkexec.log") + `
[ "$1" = ` + helperclient.DisableInternalAgent + ` ] && [ "$2" = ` + helperclient.HelperPath + ` ] || exit 126
verb=$3
case " ` + strings.Join(o.refuse, " ") + ` " in *" $verb "*) exit 127;; esac
` + map[bool]string{true: "echo $$ > " + q(dir+"/pkexec.pid") + "\nexec sleep 30\n"}[o.pkexecWait] + `
# polkit: the agent registered for archmaid-gui (the pkttyagent shim) asks
# if one runs; otherwise the desktop's agent (polkit-gnome) would have,
# which gnome.log records.
agent=$(cat ` + q(dir+"/agent.pid") + ` 2>/dev/null)
if [ -n "${PKEXEC_FOREIGN:-}" ] && [ -n "$agent" ]; then
	# Something else asks polkit first with archmaid-gui as its subject
	# (not archmaid's action): the agent cancels it. Then polkitd asks
	# whichever agent is registered for our request: a new one, if the old
	# one was spent. Our request comes once the spent agent is gone, however
	# long its Stop takes (a fixed 0.3 s once sent it to a spent agent that
	# lived until Stop's SIGKILL); if it is never stopped (5 s), it gets
	# the request, as from polkitd, and fails it.
	rm -f ` + q(dir+"/result") + `
	printf 'org.freedesktop.systemd1.manage-units' > ` + q(dir+"/request.tmp") + `
	mv ` + q(dir+"/request.tmp") + ` ` + q(dir+"/request") + `
	i=0
	while [ ! -f ` + q(dir+"/result") + ` ] && [ $i -lt 250 ]; do sleep 0.02; i=$((i+1)); done
	printf '%s\n' "$(cat ` + q(dir+"/result") + ` 2>/dev/null)" >> ` + q(dir+"/foreign.log") + `
	i=0
	while kill -0 "$agent" 2>/dev/null && [ $i -lt 250 ]; do sleep 0.02; i=$((i+1)); done
	i=0
	while [ $i -lt 250 ]; do
		agent=$(cat ` + q(dir+"/agent.pid") + ` 2>/dev/null)
		kill -0 "$agent" 2>/dev/null && break
		sleep 0.02; i=$((i+1))
	done
fi
if [ -n "$agent" ] && kill -0 "$agent" 2>/dev/null; then
	rm -f ` + q(dir+"/result") + `
	printf 'org.archmaid.helper.%s' "$verb" > ` + q(dir+"/request.tmp") + `
	mv ` + q(dir+"/request.tmp") + ` ` + q(dir+"/request") + `
	i=0
	while [ ! -f ` + q(dir+"/result") + ` ] && [ $i -lt 1500 ] && kill -0 "$agent" 2>/dev/null; do sleep 0.02; i=$((i+1)); done
	[ "$(cat ` + q(dir+"/result") + ` 2>/dev/null)" = ok ] || exit 127
else
	printf '%s\n' "$verb" >> ` + q(dir+"/gnome.log") + `
	sleep 1.2 # a user at the desktop's dialog
fi
sleep 0.3
printf '{"v":1,"t":"start","verb":"%s","version":"0.1.0"}\n' "$verb"
if [ "$verb" = full-cleanup ]; then
	parts=
	case " $* " in *" --orphans "*) parts=remove-orphans;; esac
	parts="$parts paccache"
	case " $* " in *" --uninstalled "*) parts="$parts clean-uninstalled";; esac
	parts="$parts clean-tmp vacuum-journal check-files"
	of=$(echo $parts | wc -w) n=0
	for p in $parts; do
		n=$((n+1))
		printf '{"v":1,"t":"progress","step":%d,"of":%d,"label":"shim %s","part":"%s"}\n' $n $of "$p" "$p"
		printf '{"v":1,"t":"line","stream":"out","text":"shim %s"}\n' "$p"
		printf '{"v":1,"t":"done","step":%d,"of":%d,"part":"%s","ok":true,"code":0}\n' $n $of "$p"
	done
	printf '{"v":1,"t":"result","ok":true,"code":0,"child_exit":0,"skipped":[]}\n'
	exit 0
fi
printf '{"v":1,"t":"line","stream":"out","text":"shim %s"}\n' "$verb"
[ "$verb" = check-files ] && printf '{"v":1,"t":"check","checked":["linux"],"broken":[]}\n'
printf '{"v":1,"t":"result","ok":true,"code":0,"child_exit":0,"skipped":[]}\n'
`
	// The real sudo prefers a terminal to SUDO_ASKPASS: with a controlling
	// terminal it would prompt there, where a GUI's user isn't looking.
	// So the shim refuses to run with one at all. It looks where sudo
	// does: its tty from tty_nr in /proc/self/stat (0: none), then
	// /dev/tty; and at its stdin. Its stdout and stderr may be the step's
	// pty (#129): a terminal for output, never a controlling one. Had the
	// step's child taken that pty as its controlling terminal, tty_nr
	// would name it and /dev/tty would open, and either check refuses.
	// (While the slave was exclusive, TIOCEXCL, /dev/tty failed with EBUSY
	// even then and only tty_nr caught it. Now that the slave is
	// write-only, Setctty on it fails the child's start with EPERM, so the
	// run doesn't complete.)
	sudo := `#!/bin/sh
printf '%s\n' "$*" >> ` + q(dir+"/sudo.log") + `
ttynr=$(p=') '; read -r s </proc/$$/stat; set -- ${s##*"$p"}; echo "$5")
if [ -t 0 ] || [ "$ttynr" != 0 ] || sh -c ': </dev/tty' 2>/dev/null; then
	echo "sudo: would prompt on the terminal" >&2
	echo tty >> ` + q(dir+"/sudo.tty") + `
	exit 1
fi
# The ticket drop (the Driver runs sudo -k once a run has ended) needs no
# password, as with the real sudo; it must still have no terminal (above).
[ "$1" = -k ] && exit 0
[ -n "$SUDO_ASKPASS" ] || { echo "sudo: a password is required" >&2; exit 1; }
if pw=$("$SUDO_ASKPASS" "[sudo] password for shim: "); then
	printf '%s\n' "$pw" >> ` + q(dir+"/sudo.got") + `
	echo "sudo shim ran: $*"
else
	echo "sudo: no password was provided" >&2
	exit 1
fi
`
	su := "#!/bin/sh\nread pw\n[ \"$pw\" = " + shimPw + " ]\n"
	// The update step runs `yay -Syu ...`: the yay shim's -Syu branch is
	// what the topgrade shim was (topgrade.pid and topgrade.bg keep their
	// names), and it exits by itself; any other call is the cache clean.
	topgrade := "echo $$ > " + q(dir+"/topgrade.pid") + "\necho 'yay shim: updating'\n"
	switch o.topgrade {
	case "sudo":
		topgrade += "sudo pacman -Syu || exit 1\n"
	case "sudo2": // two sudo processes, as topgrade's own and yay's
		topgrade += "sudo pacman -Syu || exit 1\nsudo pacman -S --needed base || exit 1\n"
	case "hang":
		// It leaves a sleep behind that ignores SIGINT, as a tool's
		// background helper might: stopping the step must take it too.
		topgrade += "(trap '' INT; exec sleep 30) >/dev/null 2>&1 &\necho $! > " + q(dir+"/topgrade.bg") + "\nexec sleep 30\n"
	case "slow":
		topgrade += "sleep 1\n"
	case "fail": // as a failing git pull: its remote, credentials and all
		topgrade += "echo \"fatal: unable to access 'https://user:s3cret@aur.example/pkg.git/'\" >&2\nexit 1\n"
	}
	yay := "#!/bin/sh\necho $$ > " + q(dir+"/yay.pid") + "\nprintf '%s\\n' \"$*\" >> " + q(dir+"/yay.log") + "\n"
	if o.yay == "sudo" {
		yay += "case \" $* \" in *' --aur '*) ;; *) sudo pacman -Sc || exit 1 ;; esac\n"
	}
	if o.colour {
		topgrade += colourTopgrade
		yay += colourYay
	}
	yay = "#!/bin/sh\necho $$ > " + q(dir+"/yay.pid") + "\nprintf '%s\\n' \"$*\" >> " + q(dir+"/yay.log") + "\n" +
		"case \" $* \" in *' -Syu '*)\n" + topgrade + "exit 0 ;;\nesac\n" + strings.SplitN(yay, "\n", 4)[3]
	yay += "echo 'yay shim: cache cleaned'\n"
	shims := map[string]string{"pkexec": pkexec, "sudo": sudo, "su": su, "yay": yay, "pkttyagent": agenttest.Shim}
	if o.systemctl != "" {
		shims["systemctl"] = systemctlShim(t, o.systemctl, q(dir+"/systemctl.log"))
	}
	for name, body := range shims {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, helperStandIn), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	return dir, []string{envShims + "=" + dir, "PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"AGENT_DIR=" + dir, "AGENT_USER=" + me.Username, "AGENT_WANT=" + shimPw,
		"NO_COLOR="} // the colour switches on (actions/colour.go), whatever the shell says
}

// systemctlShim is the systemctl shim for shimOpts.systemctl (kind),
// logging its argv to log (shell-quoted).
func systemctlShim(t *testing.T, kind, log string) string {
	t.Helper()
	sh := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + log + "\n"
	switch kind {
	case "none":
		return sh + "exit 0\n"
	case "fail":
		return sh + "echo 'Failed to connect to bus: No such file or directory' >&2\nexit 1\n"
	case "units":
	default:
		t.Fatalf("systemctl shim %q", kind)
	}
	fix, err := filepath.Abs("../../../internal/actions/testdata")
	if err != nil {
		t.Fatal(err)
	}
	units, files := filepath.Join(fix, "systemctl_list_units.txt"), filepath.Join(fix, "systemctl_list_unit_files.txt")
	// is-enabled prints one state per unit with a unit file, an error on
	// stderr (and no line) for one without, and exits 1 unless every unit
	// is enabled: real systemctl's shape, which takes the discovery's
	// per-unit fallback.
	return sh + `case "$1" in
list-units) cat '` + units + `' ;;
is-enabled)
	shift; [ "$1" = -- ] && shift
	for u; do
		awk -v u="$u" '$1==u {print $2; f=1} END {exit !f}' '` + files + `' ||
			echo "Failed to get unit file state for $u: No such file or directory" >&2
	done
	exit 1 ;;
*) exit 1 ;;
esac
`
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func hasRow(subs []string, want string) bool {
	return slices.ContainsFunc(subs, func(s string) bool { return strings.Contains(s, want) })
}

// TestGUIRealDriver runs the real Driver under the harness:
//
//   - real-dry: Full Cleanup as a dry run (the Settings page's, from
//     gui.json): completed, nothing started, no pkexec;
//   - real-refused: Full Cleanup's ONE polkit dialog (the root steps'
//     full-cleanup call) is refused (pkexec 127) after "Waiting for
//     authorisation…" (with the warning: one more failure locks the
//     account): every root row reads "Not authorised" and the run goes on
//     with yay -Sc; real-runs has the granted call;
//   - real-locked: a locked account: no helper step starts (no pkexec at
//     all), each reads "Not authorised · account locked until …";
//   - real-askpass, real-askpass-cancel: topgrade's sudo asks through the
//     relay; the right password reaches the sudo shim, a cancel doesn't;
//   - real-close: the window closed mid-topgrade: the child is stopped and
//     nothing outlives the window (goleak, the topgrade shim's pid);
//   - close-topgrade: Run topgrade, then the window closed mid-topgrade
//     with Stop and Quit: last-run.json says topgrade was aborted, and the
//     run's folder holds what it logged (the audit).
func TestGUIRealDriver(t *testing.T) {
	needDisplay(t)

	t.Run("dry", func(t *testing.T) {
		dir, env := installShims(t, shimOpts{})
		cfg := t.TempDir()
		if err := settings.Save(filepath.Join(cfg, "archmaid", "gui.json"), settings.Settings{DryRun: true}); err != nil {
			t.Fatal(err)
		}
		rep, _ := child(t, "real-dry", append(env, "XDG_CONFIG_HOME="+cfg)...)
		if rep.Outcome != "completed" || !slices.Equal(rep.Sent, []string{"confirm 1 true", "confirm 2 true"}) {
			t.Errorf("outcome %q sent %q", rep.Outcome, rep.Sent)
		}
		for _, r := range rep.Rows {
			if !strings.HasSuffix(r, "=ok") {
				t.Errorf("row %s", r)
			}
		}
		if rep.Banner != "" || rep.Title != "archmaid" || strings.Contains(rep.FirstStatus, "STUB") {
			t.Errorf("the real Driver's window reads as the stub: banner %q title %q status %q", rep.Banner, rep.Title, rep.FirstStatus)
		}
		// The real status (sysstat) has byte counts: the disk and RAM
		// meters have bars, within [0, 1].
		for i, prefix := range []string{"disk ", "ram "} {
			var v string
			var f float64
			if i < len(rep.Meters) {
				_, _ = fmt.Sscanf(rep.Meters[i], prefix+"%s %g", &v, &f)
			}
			if f <= 0 || f > 1 {
				t.Errorf("meters %q: the %sbar is %g, want a share of the total", rep.Meters, prefix, f)
			}
		}
		if !slices.Contains(rep.Rows, steps.IDOrphansRemove+"=ok") || !slices.Equal(rep.DriverOpts, []string{`dry=true downloads=""`, `dry=true downloads=""`}) {
			t.Errorf("rows %q drivers %q", rep.Rows, rep.DriverOpts)
		}
		for _, f := range []string{"pkexec.log", "sudo.log", "topgrade.pid"} {
			if l := readLines(t, filepath.Join(dir, f)); l != nil {
				t.Errorf("a dry run left %s: %q", f, l)
			}
		}
		// The Settings page's dry run: every confirm says so up front.
		if len(rep.Confirms) != 2 {
			t.Errorf("confirms %q, want 2", rep.Confirms)
		}
		for _, c := range rep.Confirms {
			if _, rest, _ := strings.Cut(c, "\n"); !strings.HasPrefix(rest+"\n", dryBannerText+"\n") {
				t.Errorf("a dry run's confirm doesn't open with %q:\n%s", dryBannerText, c)
			}
		}
	})

	t.Run("refused", func(t *testing.T) {
		dir, env := installShims(t, shimOpts{refuse: []string{steps.VerbFullCleanup}})
		rep, _ := child(t, "real-refused", append(env, envFaillock+"=last")...)
		if rep.Outcome != "completed" {
			t.Errorf("outcome %q rows %q", rep.Outcome, rep.Rows)
		}
		want := map[string]string{
			steps.IDAURAudit: "ok", steps.IDUpdate: "ok", steps.IDOrphansProbe: "ok",
			steps.IDOrphansRemove: "auth refused", steps.IDPaccache: "auth refused",
			steps.IDPkgCacheUninstalled: "auth refused", steps.IDTmpfiles: "auth refused", steps.IDJournal: "auth refused", steps.IDIntegrity: "auth refused",
			steps.IDYayCache: "ok",
		}
		for id, st := range want {
			if !slices.Contains(rep.Rows, id+"="+st) {
				t.Errorf("rows %q: want %s=%s", rep.Rows, id, st)
			}
		}
		// A refused step is "not authorised" on the chip, not a skip.
		if !slices.Equal(rep.Chips, []string{"4 done", "0 failed", "0 skipped", "6 not authorised"}) {
			t.Errorf("chips %q, want 4 done, 0 failed, 0 skipped, 6 not authorised", rep.Chips)
		}
		if !hasRow(rep.Subtitles, "Cleaning package cache…: Not authorised") {
			t.Errorf("the refused row never read Not authorised: %q", rep.Subtitles)
		}
		if !hasRow(rep.Subtitles, ": Waiting for authorisation… · one more failure locks your account") {
			t.Errorf("no row waited for authorisation with the warning: %q", rep.Subtitles)
		}
		if !slices.Contains(rep.Toasts, "One more failed authorisation locks your account") {
			t.Errorf("toasts %q", rep.Toasts)
		}
		calls := readLines(t, filepath.Join(dir, "pkexec.log"))
		var verbs []string
		for _, c := range calls {
			if f := strings.Fields(c); len(f) >= 3 {
				verbs = append(verbs, f[2])
			}
		}
		if wantVerbs := []string{steps.VerbFullCleanup}; !slices.Equal(verbs, wantVerbs) {
			t.Errorf("pkexec ran %q, want one dialog: %q", calls, wantVerbs)
		}
	})

	t.Run("locked", func(t *testing.T) {
		dir, env := installShims(t, shimOpts{})
		rep, _ := child(t, "real-locked", append(env, envFaillock+"=locked")...)
		if rep.Outcome != "completed" || !slices.Contains(rep.Rows, steps.IDPaccache+"=auth refused") || !slices.Contains(rep.Rows, steps.IDIntegrity+"=auth refused") {
			t.Errorf("outcome %q rows %q", rep.Outcome, rep.Rows)
		}
		// One faillock read for the one call: the first root row carries
		// the lock's detail, the rest read Not authorised.
		if !hasRow(rep.Subtitles, "Removing orphaned packages…: Not authorised · account locked until ") ||
			!hasRow(rep.Subtitles, "Cleaning package cache…: Not authorised") {
			t.Errorf("subtitles %q", rep.Subtitles)
		}
		if hasRow(rep.Subtitles, "Waiting for authorisation") {
			t.Errorf("a locked account still waited for a dialog: %q", rep.Subtitles)
		}
		if l := readLines(t, filepath.Join(dir, "pkexec.log")); l != nil {
			t.Errorf("pkexec ran on a locked account: %q", l)
		}
	})

	t.Run("askpass", func(t *testing.T) {
		dir, env := installShims(t, shimOpts{topgrade: "sudo"})
		rep, _ := child(t, "real-askpass", env...)
		// Run topgrade's gate ("Run a system update with topgrade?",
		// P8's Q13) is answered first, then topgrade's sudo asks.
		if rep.Outcome != "completed" || len(rep.Sent) != 2 || rep.Sent[0] != "confirm 1 true" ||
			!strings.HasSuffix(rep.Sent[1], fmt.Sprintf("len %d", len(shimPw))) {
			t.Errorf("outcome %q sent %q rows %q", rep.Outcome, rep.Sent, rep.Rows)
		}
		pid := readLines(t, filepath.Join(dir, "topgrade.pid"))
		if len(rep.PwBodies) != 1 || len(pid) != 1 || !strings.Contains(rep.PwBodies[0], "(pid "+pid[0]+")") || !strings.Contains(rep.PwBodies[0], `sudo says: "[sudo] password for shim:"`) {
			t.Errorf("askpass dialog said %q; want the topgrade shim (pid %q) and sudo's prompt", rep.PwBodies, pid)
		}
		if got := readLines(t, filepath.Join(dir, "sudo.got")); !slices.Equal(got, []string{shimPw}) {
			t.Errorf("sudo got %q", got)
		}
	})

	t.Run("askpass-cancel", func(t *testing.T) {
		dir, env := installShims(t, shimOpts{topgrade: "sudo"})
		rep, _ := child(t, "real-askpass-cancel", env...)
		if len(rep.Sent) != 2 || rep.Sent[0] != "confirm 1 true" || !strings.HasPrefix(rep.Sent[1], "cancel ") ||
			!slices.Contains(rep.Rows, steps.IDUpdate+"=failed") {
			t.Errorf("outcome %q sent %q rows %q", rep.Outcome, rep.Sent, rep.Rows)
		}
		if got := readLines(t, filepath.Join(dir, "sudo.got")); got != nil {
			t.Errorf("sudo got %q after a cancel", got)
		}
		// topgrade failed: the run reads as failed, as last-run.json says,
		// not as the queue's "completed".
		if !strings.HasPrefix(rep.EndStatus, "Finished: failed (1 step)") || !slices.Contains(rep.Toasts, "Run finished with 1 failed step") {
			t.Errorf("status %q toasts %q; want the failed run said so", rep.EndStatus, rep.Toasts)
		}
	})

	t.Run("failed", func(t *testing.T) {
		dir, env := installShims(t, shimOpts{topgrade: "fail"})
		state := t.TempDir()
		rep, _ := child(t, "real-failed", append(env, "ARCHMAID_GUI_STATE="+state)...)
		if len(rep.Outcomes) != 2 || !slices.Contains(rep.Rows, steps.IDUpdate+"=failed") {
			t.Fatalf("outcomes %q rows %q: want topgrade failed, twice", rep.Outcomes, rep.Rows)
		}
		if want := []string{"Update system again [primary]", "Open update.log", "Copy error"}; !slices.Equal(rep.FailedActs, want) {
			t.Errorf("failed step's actions %q, want %q", rep.FailedActs, want)
		}
		if rep.FailedBusy != nil {
			t.Errorf("steps %q offered the failed actions while the next run went", rep.FailedBusy)
		}
		// Copy error: the step, its error and its lines, the URL's
		// credentials gone.
		if strings.Contains(rep.Copied, "s3cret") || strings.Contains(rep.Copied, "user:") ||
			!strings.Contains(rep.Copied, "https://***@aur.example/pkg.git/") || !strings.Contains(rep.Copied, "Error: ") {
			t.Errorf("copied %q", rep.Copied)
		}
		// Open log: the Logs page at this run's folder (the first run's:
		// the second run's own folder is made after the click) and
		// topgrade's log.
		ents, err := os.ReadDir(state)
		if err != nil {
			t.Fatal(err)
		}
		var runs []string
		for _, e := range ents {
			if e.IsDir() {
				runs = append(runs, e.Name())
			}
		}
		if len(runs) == 0 || rep.FailedLog != "logs "+runs[0]+" update" {
			t.Errorf("Open log showed %q; run folders %q", rep.FailedLog, runs)
		}
		// Run topgrade started the action again, as a click on it does: a
		// fresh Driver, its gate asked and answered again, topgrade run
		// again (the shim's pid file is the second run's).
		if !slices.Equal(rep.Sent, []string{"confirm 1 true", "confirm 1 true"}) || len(rep.DriverOpts) != 3 {
			t.Errorf("sent %q, %d Drivers; want the gate answered in each of 2 runs", rep.Sent, len(rep.DriverOpts))
		}
		if pids := readLines(t, filepath.Join(dir, "topgrade.pid")); len(pids) != 1 || pids[0] == "" {
			t.Errorf("topgrade shim pid %q: it never ran", pids)
		}
	})

	t.Run("failed-decline", func(t *testing.T) {
		// A Full Cleanup whose topgrade fails, then the step's Run topgrade
		// again with the gate declined (Dev 5): the failed run stays on the
		// page, its header and elapsed time too (not the gate's), tagged
		// "previous run" under its own title (not Run topgrade's), and its
		// step offers the actions again.
		_, env := installShims(t, shimOpts{topgrade: "fail"})
		rep, _ := child(t, "real-failed-decline", append(env, "ARCHMAID_GUI_STATE="+t.TempDir())...)
		if !slices.Equal(rep.Outcomes, []string{"completed", "cancelled"}) || len(rep.Pages) != 2 {
			t.Fatalf("outcomes %q pages %q", rep.Outcomes, rep.Pages)
		}
		if rep.Pages[1] != rep.Pages[0] || !strings.Contains(rep.Pages[0], `kicker="Finished: failed (1 step)"`) || strings.Contains(rep.Pages[0], " lines=0") {
			t.Errorf("the declined gate changed the failed run's page:\n%s\n%s", rep.Pages[0], rep.Pages[1])
		}
		if want := []string{`prev=false title="Full Cleanup (Recommended)"`, `prev=true title="Full Cleanup (Recommended)"`}; !slices.Equal(rep.Heads, want) {
			t.Errorf("the page's tag and title %q, want %q", rep.Heads, want)
		}
		if !slices.Equal(rep.FailedActs, []string{"Update system again"}) {
			t.Errorf("after the declined gate the failed step offers %q, want Update system again", rep.FailedActs)
		}
		if !slices.Contains(rep.Toasts, "Run cancelled, nothing ran") {
			t.Errorf("toasts %q: the declined attempt isn't told", rep.Toasts)
		}
		// The status line says the declined attempt, as its toast does,
		// not the failed run's end and lines as if it had just finished
		// (Dev 5's VM round b6: "Finished: completed · 14 lines").
		if len(rep.EndStatuses) != 2 || !strings.HasPrefix(rep.EndStatuses[0], "Finished: failed (1 step)") {
			t.Fatalf("status lines at each end %q", rep.EndStatuses)
		}
		if got := rep.EndStatuses[1]; !strings.HasPrefix(got, "Run cancelled, nothing ran") || strings.Contains(got, "Finished") || strings.Contains(got, " line") {
			t.Errorf("after the declined gate the status line reads %q; want this attempt's end, \"Run cancelled, nothing ran\", without the failed run's end or its %d lines", got, rep.EndLines[0])
		}
	})

	t.Run("runs", func(t *testing.T) {
		dir, env := installShims(t, shimOpts{})
		state, cfg := t.TempDir(), t.TempDir()
		rep, _ := child(t, "real-runs", append(env, "ARCHMAID_GUI_STATE="+state, "XDG_CONFIG_HOME="+cfg)...)
		if len(rep.Outcomes) != realRuns+1 || slices.ContainsFunc(rep.Outcomes, func(o string) bool { return o != "completed" }) {
			t.Fatalf("outcomes %q, want %d completed runs", rep.Outcomes, realRuns+1)
		}
		// The clock's reads: wiring.Options, the window's first Driver,
		// then a fresh Driver per Start: realRuns real ones, the dry one.
		if len(rep.DriverOpts) != realRuns+2 || rep.DriverOpts[realRuns] != `dry=false downloads=""` || rep.DriverOpts[realRuns+1] != `dry=true downloads=""` {
			t.Errorf("drivers %q: want a fresh one per Start, the last dry", rep.DriverOpts)
		}
		if n := int(rep.DriverCloses); n != len(rep.DriverOpts) {
			t.Errorf("%d Drivers made, %d closed", len(rep.DriverOpts), n)
		}
		var want []string
		for i := 2; i <= realRuns; i++ { // the oldest real run is rotated out
			want = append(want, runsStart.Add(time.Duration(i+2)*time.Minute).Format("20060102-1504"))
		}
		want = append(want, "dryrun")
		var got []string
		ents, err := os.ReadDir(state)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range ents {
			if e.IsDir() {
				got = append(got, e.Name())
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("run dirs %q, want %q: one per real run, the %d newest kept, and the dryrun slot", got, want, logstore.KeepRuns)
		}
		for _, d := range want {
			if _, err := os.Stat(filepath.Join(state, d, "update.log")); err != nil {
				t.Errorf("run dir %s: %v", d, err)
			}
		}
		r, err := logstore.New(logstore.Options{Dir: state}).ReadLastRun()
		if err != nil || r.Action != actions.IDUpdate || r.DryRun {
			t.Errorf("the root's last-run.json: %+v, %v; want the last real run's", r, err)
		}
		if l := readLines(t, filepath.Join(dir, "pkexec.log")); l != nil {
			t.Errorf("pkexec ran: %q", l)
		}
	})

	t.Run("close", func(t *testing.T) {
		dir, env := installShims(t, shimOpts{topgrade: "hang"})
		rep, _ := child(t, "real-close", env...)
		if rep.Outcome != "" {
			t.Errorf("the run finished (%q) before the window closed", rep.Outcome)
		}
		pid := readLines(t, filepath.Join(dir, "topgrade.pid"))
		if len(pid) != 1 {
			t.Fatalf("topgrade shim pid %q: it never started", pid)
		}
		n, _ := strconv.Atoi(pid[0])
		if err := syscall.Kill(n, 0); !errors.Is(err, syscall.ESRCH) {
			t.Errorf("the topgrade shim (pid %d) outlived the window: %v", n, err)
		}
	})

	t.Run("tty", func(t *testing.T) {
		// The GUI started from a shell: its process has a controlling
		// terminal. topgrade's sudo must still ask through the GUI's
		// askpass dialog, never on that terminal (the sudo shim fails if it
		// has one). And it is the only password asked for besides the one
		// polkit dialog: yay -Sc's sudo pacman -Sc is the helper's
		// clean-uninstalled part, and yay runs -Sc --aur, without sudo.
		dir, env := installShims(t, shimOpts{topgrade: "sudo", yay: "sudo"})
		rep, _ := childCmd(t, "real-tty", withTerminal(t), env...)
		if tty := readLines(t, filepath.Join(dir, "sudo.tty")); tty != nil {
			t.Errorf("sudo ran with a controlling terminal %d times: it would have prompted there", len(tty))
		}
		if rep.Outcome != "completed" || !slices.Contains(rep.Rows, steps.IDUpdate+"=ok") ||
			!slices.Contains(rep.Rows, steps.IDYayCache+"=ok") || !slices.Contains(rep.Rows, steps.IDPkgCacheUninstalled+"=ok") {
			t.Errorf("outcome %q rows %q", rep.Outcome, rep.Rows)
		}
		tg := readLines(t, filepath.Join(dir, "topgrade.pid"))
		if len(rep.PwBodies) != 1 || len(tg) != 1 || !strings.Contains(rep.PwBodies[0], "(pid "+tg[0]+")") {
			t.Errorf("askpass dialogs %q; want exactly one, for the topgrade shim (pid %q)", rep.PwBodies, tg)
		}
		if got := readLines(t, filepath.Join(dir, "sudo.got")); !slices.Equal(got, []string{shimPw}) {
			t.Errorf("sudo got %q, want the password once (topgrade's)", got)
		}
		if got := readLines(t, filepath.Join(dir, "yay.log")); len(got) != 2 || got[1] != "-Sc --aur --noconfirm --color always" {
			t.Errorf("yay ran %q, want once with -Sc --aur --noconfirm --color always", got)
		}
		calls := readLines(t, filepath.Join(dir, "pkexec.log"))
		if len(calls) != 1 || !strings.Contains(calls[0], " full-cleanup ") || !strings.Contains(calls[0], " --uninstalled") {
			t.Errorf("pkexec ran %q, want one full-cleanup call with --uninstalled", calls)
		}
	})

	// Run topgrade, then end the GUI mid-topgrade: with Stop and Quit, or
	// with SIGINT (ctrl+c in the terminal it was started from) or SIGHUP
	// (that terminal closing), which are Stop and Quit too. Each time
	// last-run.json says topgrade was aborted, the run's folder holds what
	// it logged (the audit), and neither the topgrade shim nor what it left
	// running (a sleep that ignores SIGINT) outlives the GUI.
	for _, tc := range []struct{ name, scenario string }{
		{"close-topgrade", "real-close-topgrade"},
		{"sigint", "real-sigint"},
		{"sighup", "real-sighup"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, env := installShims(t, shimOpts{topgrade: "hang"})
			state := t.TempDir()
			rep, _ := child(t, tc.scenario, append(env, "ARCHMAID_GUI_STATE="+state)...)
			if rep.Outcome != "" {
				t.Errorf("the run finished (%q) before the GUI was ended", rep.Outcome)
			}
			pids := append(readLines(t, filepath.Join(dir, "topgrade.pid")), readLines(t, filepath.Join(dir, "topgrade.bg"))...)
			if len(pids) != 2 {
				t.Fatalf("topgrade shim and leftover pids %q: they never started", pids)
			}
			for _, p := range pids {
				if n, _ := strconv.Atoi(p); !ended(n) {
					t.Errorf("pid %d (topgrade shim or its leftover) outlived the GUI", n)
				}
			}
			r, err := logstore.New(logstore.Options{Dir: state}).ReadLastRun()
			if err != nil || r.Action != actions.IDUpdate || r.Outcome != "aborted" || r.DryRun {
				t.Errorf("last-run.json: %+v, %v; want topgrade aborted", r, err)
			}
			var runs []string
			ents, err := os.ReadDir(state)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range ents {
				if e.IsDir() {
					runs = append(runs, e.Name())
				}
			}
			if len(runs) != 1 {
				t.Errorf("run folders %q, want the aborted run's", runs)
			}
			t.Logf("last-run.json: %+v; run folders %q", r, runs)
		})
	}
}

// A second SIGINT while the first one's Stop and Quit is still stopping
// topgrade exits at once (130, no report: the window never finished
// closing), but only after the aborted record is written, and with the
// step's whole process group SIGKILLed: nothing it started outlives the
// GUI.
func TestGUISignalTwice(t *testing.T) {
	needDisplay(t)
	dir, env := installShims(t, shimOpts{topgrade: "hang"})
	state := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(append(os.Environ(), "ARCHMAID_GUI_CHILD=real-sigint-twice",
		"ARCHMAID_GUI_REPORT="+filepath.Join(t.TempDir(), "report.json"), "ARCHMAID_GUI_STATE="+state), env...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-time.After(60 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("child still running after 60s")
	}
	// The GUI exited long before Stop's grace (30 s here) ran out: the
	// topgrade shim and its leftover (it ignores SIGINT) must be gone all
	// the same, SIGKILLed before the exit. (Should one still run, it is
	// killed once checked, not to help the check.)
	pids := append(readLines(t, filepath.Join(dir, "topgrade.pid")), readLines(t, filepath.Join(dir, "topgrade.bg"))...)
	if len(pids) != 2 {
		t.Fatalf("topgrade shim and leftover pids %q: they never started", pids)
	}
	deadline := time.Now().Add(time.Second) // SIGKILL sent: only its delivery may lag
	for _, p := range pids {
		n, _ := strconv.Atoi(p)
		for !ended(n) && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if !ended(n) {
			t.Errorf("pid %d (topgrade shim or its leftover) outlived the GUI", n)
			_ = syscall.Kill(n, syscall.SIGKILL)
		}
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 128+int(syscall.SIGINT) {
		t.Fatalf("child: %v; want exit status %d (the second SIGINT's, at once)", err, 128+int(syscall.SIGINT))
	}
	r, err := logstore.New(logstore.Options{Dir: state}).ReadLastRun()
	if err != nil || r.Action != actions.IDUpdate || r.Outcome != "aborted" {
		t.Errorf("last-run.json: %+v, %v; want topgrade aborted, written before the exit", r, err)
	}
}

// Stop and Quit, clicked as a user clicks it (libadwaita closes the dialog
// before it emits the response), and the X that needs none:
//
//   - close-polkit: the X while Full Cleanup's helper step waits for the
//     polkit dialog (pkexec started, no start line yet). Polkit's agent
//     covers our window, so the question would open under it: the X is
//     Stop and Quit at once. The GUI exits, the run is recorded aborted,
//     and the waiting pkexec is killed;
//   - close-finished: the question was asked mid-topgrade, and topgrade
//     ended before it was answered: the GUI still quits, and the run's own
//     record stays.
//
// Before, the window took the dialog's close for a "Keep Running" (the
// response came after it) and stayed up: no record, pkexec kept waiting.
func TestGUIStopAndQuit(t *testing.T) {
	needDisplay(t)

	t.Run("close-polkit", func(t *testing.T) {
		dir, env := installShims(t, shimOpts{pkexecWait: true})
		state := t.TempDir()
		rep, _ := child(t, "real-close-polkit", append(env, "ARCHMAID_GUI_STATE="+state)...)
		if rep.Outcome != "" {
			t.Errorf("the run finished (%q) before the GUI quit", rep.Outcome)
		}
		pid := readLines(t, filepath.Join(dir, "pkexec.pid"))
		if len(pid) != 1 {
			t.Fatalf("pkexec shim pid %q: it never waited", pid)
		}
		n, _ := strconv.Atoi(pid[0])
		deadline := time.Now().Add(time.Second)
		for !ended(n) && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if !ended(n) {
			t.Errorf("the waiting pkexec (pid %d) outlived the GUI", n)
			_ = syscall.Kill(n, syscall.SIGKILL)
		}
		if calls := readLines(t, filepath.Join(dir, "pkexec.log")); len(calls) != 1 {
			t.Errorf("pkexec calls %q, want the one that waited", calls)
		}
		r, err := logstore.New(logstore.Options{Dir: state}).ReadLastRun()
		if err != nil || r.Action != actions.IDFullCleanup || r.Outcome != logstore.OutcomeAborted {
			t.Errorf("last-run.json: %+v, %v; want full-cleanup aborted", r, err)
		}
	})

	t.Run("close-finished", func(t *testing.T) {
		_, env := installShims(t, shimOpts{topgrade: "slow"})
		state := t.TempDir()
		rep, _ := child(t, "real-close-finished", append(env, "ARCHMAID_GUI_STATE="+state)...)
		if rep.Outcome != "completed" {
			t.Errorf("outcome %q, want the run to complete under the question", rep.Outcome)
		}
		r, err := logstore.New(logstore.Options{Dir: state}).ReadLastRun()
		if err != nil || r.Action != actions.IDUpdate || r.Outcome != logstore.OutcomeOK {
			t.Errorf("last-run.json: %+v, %v; want the finished topgrade's own record", r, err)
		}
	})
}

// TestGUIOnePassword: the GUI asks for the password once per run.
//
//   - one-password: a whole Full Cleanup whose topgrade runs sudo twice
//     (two sudo processes, each its own askpass request) and whose root
//     steps make the one pkexec call: polkit asks the pkttyagent shim
//     registered for archmaid-gui, never the desktop's agent. The user is
//     asked once (topgrade's first sudo; the dialog says the password is
//     kept for this run only); topgrade's second sudo and polkit get the
//     kept password.
//   - agent-missing: no pkttyagent of ours (its path doesn't exist): polkit
//     asks through the desktop's agent, as before, and the status line and
//     the step's output say so; the run completes.
func TestGUIOnePassword(t *testing.T) {
	needDisplay(t)

	t.Run("one-password", func(t *testing.T) {
		dir, env := installShims(t, shimOpts{topgrade: "sudo2"})
		rep, _ := child(t, "real-one-password", env...)
		if rep.Outcome != "completed" || !slices.Contains(rep.Rows, steps.IDUpdate+"=ok") {
			t.Errorf("outcome %q rows %q", rep.Outcome, rep.Rows)
		}
		if len(rep.PwBodies) != 1 || !strings.Contains(rep.PwBodies[0], KeptNote) {
			t.Errorf("password dialogs %q: want exactly one, saying the password is kept for this run", rep.PwBodies)
		}
		if got := readLines(t, filepath.Join(dir, "sudo.got")); !slices.Equal(got, []string{shimPw, shimPw}) {
			t.Errorf("sudo got %q, want the password at both prompts", got)
		}
		if got := readLines(t, filepath.Join(dir, "agent.got")); !slices.Equal(got, []string{shimPw}) {
			t.Errorf("polkit's agent got %q, want the kept password", got)
		}
		if calls := readLines(t, filepath.Join(dir, "pkexec.log")); len(calls) != 1 {
			t.Errorf("pkexec calls %q, want one", calls)
		}
		if g := readLines(t, filepath.Join(dir, "gnome.log")); g != nil {
			t.Errorf("the desktop's polkit agent asked for %q", g)
		}
		// The GUI stays dumpable (xdg-desktop-portal opens its
		// /proc/<pid>/root) and writes no core (RLIMIT_CORE 1). The relay
		// is made non-dumpable before it gets the password: privilege's
		// TestAskpassEndToEnd.
		if rep.Dumpable != 1 || rep.CoreLimit != 1 {
			t.Errorf("dumpable %d, RLIMIT_CORE %d; want 1 (the portal needs it) and 1 (no core)", rep.Dumpable, rep.CoreLimit)
		}
	})

	// foreign-first: before our pkexec's request, something else asks
	// polkit with archmaid-gui as its subject. The agent cancels it with an
	// end of file, which spends the listener (its stdio EOF is sticky); a
	// new agent is registered while the helper call waits, and it gets our
	// request: the user is asked once, polkit-gnome never.
	// foreign-first-slow-stop: the spent agent takes 0.6 s to go after
	// Stop's SIGTERM (on CI it took up to Stop's SIGKILL a second later,
	// when the shim's trap lost the SIGTERM): our request still reaches
	// the new agent, never the spent one.
	for _, tc := range []struct{ name, mode string }{{"foreign-first", ""}, {"foreign-first-slow-stop", "slowstop"}} {
		t.Run(tc.name, func(t *testing.T) {
			dir, env := installShims(t, shimOpts{})
			rep, _ := child(t, "real-foreign-first", append(env, "PKEXEC_FOREIGN=1", "AGENT_MODE="+tc.mode)...)
			if got := readLines(t, filepath.Join(dir, "foreign.log")); !slices.Equal(got, []string{"cancel"}) {
				t.Errorf("the foreign request ended %q, want cancelled", got)
			}
			if rep.Outcome != "completed" || hasRow(rep.Rows, "=auth refused") {
				t.Errorf("outcome %q rows %q: our request after the foreign one must be served", rep.Outcome, rep.Rows)
			}
			if len(rep.PwBodies) != 1 || !strings.Contains(rep.PwBodies[0], PolkitTitle) || !strings.Contains(rep.PwBodies[0], "org.archmaid.helper.full-cleanup") {
				t.Errorf("password dialogs %q, want one for polkit", rep.PwBodies)
			}
			if got := readLines(t, filepath.Join(dir, "agent.got")); !slices.Equal(got, []string{shimPw}) {
				t.Errorf("the agents got %q", got)
			}
			if g := readLines(t, filepath.Join(dir, "gnome.log")); g != nil {
				t.Errorf("the desktop's polkit agent asked for %q", g)
			}
		})
	}

	t.Run("agent-missing", func(t *testing.T) {
		dir, env := installShims(t, shimOpts{})
		rep, _ := child(t, "real-agent-missing", append(env, "ARCHMAID_GUI_TTYAGENT="+filepath.Join(dir, "no-such-pkttyagent"))...)
		if rep.Outcome != "completed" {
			t.Errorf("outcome %q rows %q", rep.Outcome, rep.Rows)
		}
		if g := readLines(t, filepath.Join(dir, "gnome.log")); len(g) != 1 {
			t.Errorf("the desktop's agent asked for %q, want the one call", g)
		}
		if !hasRow(rep.Statuses, "Waiting for authorisation (") {
			t.Errorf("the status line never said why archmaid has no agent: %q", rep.Statuses)
		}
		if hasRow(rep.Statuses, "own dialog asks") || !hasRow(rep.Statuses, "so the desktop's polkit agent has to ask)") {
			t.Errorf("the status line promised a dialog, or never named the desktop agent: %q", rep.Statuses)
		}
		if g := readLines(t, filepath.Join(dir, "agent.got")); g != nil {
			t.Errorf("an agent was answered: %q", g)
		}
	})
}

// TestGUIRealServices: "Disable unused services" from its Overview cell on
// the real Driver, its discovery run against a systemctl shim. The owner
// clicked it and saw nothing: the discovery ended in a notice, which the
// window never showed (the Run page kept the last run and the toast said
// only "Run finished").
//
//   - services: enabled-but-inactive units are the pick list, as shown;
//     the two ticked are disabled through the helper's one disable-unit
//     call, and systemctl itself is only asked to list;
//   - services-none: nothing found is said, in a toast and on the status
//     line, and nothing runs;
//   - services-error: a systemctl that can't list the units is said with
//     its error, the same way, never as "nothing found".
func TestGUIRealServices(t *testing.T) {
	needDisplay(t)

	t.Run("found", func(t *testing.T) {
		dir, env := installShims(t, shimOpts{systemctl: "units"})
		rep, _ := child(t, "real-services", append(env, "ARCHMAID_GUI_STATE="+t.TempDir())...)
		want := "Enabled but not running — select services to disable\n" +
			"avahi-daemon.service\nbluetooth.service\ncups.service\ndocker.service\n4 boxes"
		if !slices.Equal(rep.Picks, []string{want}) {
			t.Errorf("pick lists shown %q, want %q", rep.Picks, want)
		}
		if rep.Page != "run" || rep.Outcome != "completed" || len(rep.Sent) == 0 || rep.Sent[0] != "select 1 [avahi-daemon.service bluetooth.service]" ||
			!slices.Equal(rep.Rows, []string{steps.IDDisableUnits + "=ok"}) {
			t.Errorf("page %q outcome %q sent %q rows %q", rep.Page, rep.Outcome, rep.Sent, rep.Rows)
		}
		calls := readLines(t, filepath.Join(dir, "pkexec.log"))
		if len(calls) != 1 || !strings.HasSuffix(calls[0], " "+steps.VerbDisableUnit+" avahi-daemon.service bluetooth.service") {
			t.Errorf("pkexec ran %q, want one disable-unit call for the two picked", calls)
		}
		for _, c := range readLines(t, filepath.Join(dir, "systemctl.log")) {
			if !strings.HasPrefix(c, "list-units ") && !strings.HasPrefix(c, "is-enabled ") {
				t.Errorf("systemctl ran %q: the discovery only lists", c)
			}
		}
	})

	// The discovery is the action's own result (owner's decision): the Run
	// page switches to this action and shows one Discovery step, the engine's
	// summary as its line and the details under it, ok for nothing found,
	// failed for a look that failed; no "previous run"; the record's log is
	// on the Logs page and the Overview's last run cell reads it.
	for _, tc := range []struct{ name, systemctl, scenario, says, state, kicker, tag, tone string }{
		{"none", "none", "real-services-none", "No enabled-but-inactive services found. No stopped services to check.", "am-state-ok", "Nothing found", "NOTHING FOUND", "am-tag-ok"},
		{"error", "fail", "real-services-error", "Couldn't list services: Failed to connect to bus: No such file or directory", "am-state-failed", "Failed: the check didn't finish", "FAILED", "am-tag-danger"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, env := installShims(t, shimOpts{systemctl: tc.systemctl})
			rep, _ := child(t, tc.scenario, append(env, "ARCHMAID_GUI_STATE="+t.TempDir())...)
			if rep.Page != "run" || rep.Outcome != "notice" || rep.Picks != nil || rep.Disc == nil {
				t.Fatalf("page %q outcome %q picks %q disc %+v", rep.Page, rep.Outcome, rep.Picks, rep.Disc)
			}
			d := rep.Disc
			wantRows := []string{runview.DiscoveryStepID + "=" + map[string]string{"am-state-ok": "ok", "am-state-failed": "failed"}[tc.state]}
			if !slices.Equal(rep.Rows, wantRows) || !slices.Equal(d.Steps, []string{runview.DiscoveryStepID}) || d.State != tc.state {
				t.Errorf("rows %q steps %q state %q, want %q, the Discovery step alone, %s", rep.Rows, d.Steps, d.State, wantRows, tc.state)
			}
			if d.Title != "Disable unused services" || d.Prev || d.Kicker != tc.kicker || !slices.Equal(d.Headers, []string{"Discovery"}) {
				t.Errorf("title %q prev %v kicker %q headers %q: the page isn't this action's own result", d.Title, d.Prev, d.Kicker, d.Headers)
			}
			if !strings.HasPrefix(d.Summary, tc.says) {
				t.Errorf("the step's line %q, want it to start with %q", d.Summary, tc.says)
			}
			if len(d.LogRows) != 1 || !strings.HasSuffix(d.LogRows[0], "/services") {
				t.Errorf("Logs page rows %q, want the services check's log", d.LogRows)
			}
			if d.LastTag != tc.tag || d.LastTone != tc.tone || !strings.HasPrefix(d.LastTitle[0], "Disable unused services · ") {
				t.Errorf("last run cell %q tag %q tone %q, want %q %q", d.LastTitle, d.LastTag, d.LastTone, tc.tag, tc.tone)
			}
			if !slices.ContainsFunc(rep.Toasts, func(s string) bool { return strings.HasPrefix(s, tc.says) }) {
				t.Errorf("toasts %q: the discovery's result %q isn't shown", rep.Toasts, tc.says)
			}
			if !strings.HasPrefix(rep.EndStatus, tc.says) {
				t.Errorf("status line %q, want it to start with %q", rep.EndStatus, tc.says)
			}
			if l := readLines(t, filepath.Join(dir, "pkexec.log")); l != nil {
				t.Errorf("pkexec ran %q", l)
			}
			if l := readLines(t, filepath.Join(dir, "systemctl.log")); len(l) == 0 || !strings.HasPrefix(l[0], "list-units ") {
				t.Errorf("systemctl ran %q, want the listing first", l)
			}
		})
	}
}

// TestGUISmallWindow: in a window of 630x372 (half a 1280x800 screen,
// split), Full Cleanup's orphan dialog for 15 orphans and 44 packages
// keeps its title in view: the lists scroll, the title stays at the top
// of the dialog, inside the window.
func TestGUISmallWindow(t *testing.T) {
	needDisplay(t)
	_, env := installShims(t, shimOpts{})
	rep, _ := child(t, "real-small", env...)
	t.Logf("orphan dialog: %s", rep.Geometry)
	var y, h, scrolled, winH float64
	if _, err := fmt.Sscanf(rep.Geometry, "heading y=%g h=%g scrolled=%g window=%g", &y, &h, &scrolled, &winH); err != nil {
		t.Fatalf("geometry %q: %v", rep.Geometry, err)
	}
	// The orphans dialog is a wide one (task #95): its heading is in a
	// top bar, in no scrolled window at all (scrolled=-1), so only the
	// middle can scroll under it.
	if scrolled > 0 || y < 0 || y+h > winH {
		t.Errorf("the orphan dialog's title is out of view (%s): the dialog's content must scroll under it", rep.Geometry)
	}
	if rep.Outcome != "completed" {
		t.Errorf("outcome %q", rep.Outcome)
	}
	// The shell's narrow form (spec 1.8): the sidebar collapsed into an
	// overlay, the page title and Stop in view mid-run.
	t.Logf("shell: %s", rep.Shell)
	if rep.Shell != "collapsed=true title=in-view stop=in-view meters=hidden" {
		t.Errorf("at 630x372 the shell is %q, want the sidebar collapsed, the title and Stop in view, the meters hidden", rep.Shell)
	}

	// The password dialog at 630x372 (Dev 5's finding; spec 1.4): its title
	// in view with the entry focused, and the caller line shown whole, as
	// plain text, wrapped, never ellipsized or dimmed, for a 120-character
	// requester whose path says "polkit" (still sudo's dialog); polkit's
	// own dialog with its title and the action id, without PAM's raw
	// "Password:" line.
	for _, sc := range []string{"small-askpass", "small-polkit"} {
		rep, _ := child(t, sc)
		t.Logf("%s: %s; caller %s; entry %s", sc, rep.Geometry, rep.Caller, rep.Focus)
		if _, err := fmt.Sscanf(rep.Geometry, "heading y=%g h=%g scrolled=%g window=%g", &y, &h, &scrolled, &winH); err != nil {
			t.Fatalf("%s: geometry %q: %v", sc, rep.Geometry, err)
		}
		if scrolled != 0 || y < 0 || y+h > winH {
			t.Errorf("%s: the password dialog's title is out of view (%s)", sc, rep.Geometry)
		}
		if rep.Focus != "focus=true in-view=true" {
			t.Errorf("%s: the password entry: %s; want it focused and in view", sc, rep.Focus)
		}
		want := "Asked by " + longRequester + "."
		heading := "sudo Asks for Your Password"
		if sc == "small-polkit" {
			want, heading = polkitMessages["org.archmaid.helper.full-cleanup"]+" (polkit action org.archmaid.helper.full-cleanup).", PolkitTitle
		}
		if wantCaller := fmt.Sprintf("text=%q in-view=true ellipsized=false dim=false wrap=true markup=false visible=true", want); rep.Caller != wantCaller {
			t.Errorf("%s: the caller line is\n%s\nwant\n%s", sc, rep.Caller, wantCaller)
		}
		if len(rep.PwBodies) != 1 || !strings.HasPrefix(rep.PwBodies[0], heading+"\n") || !strings.Contains(rep.PwBodies[0], KeptNote) {
			t.Errorf("%s: password dialog %q, want the %q dialog with the kept-password note", sc, rep.PwBodies, heading)
		}
		if sc == "small-polkit" && strings.Contains(rep.PwBodies[0], "Password:") {
			t.Errorf("polkit's dialog shows PAM's raw prompt: %q", rep.PwBodies)
		}
	}
}

// longRequester is small-askpass's caller: 120 characters, as a build
// script's sudo might name itself, with "polkit" in its path: the dialog
// is still sudo's (its kind comes from NeedsPassword.Polkit).
var longRequester = func() string {
	head, tail := "/home/user/.cache/yay/polkit-helper-git/src/build/", "/run-sudo.sh (pid 4242)"
	return head + strings.Repeat("d", 120-len(head)-len(tail)) + tail
}()

// smallPassword rewrites the stub's askpass prompt for the small-*
// scenarios: sudo's with longRequester, or polkit's agent asking for
// archmaid's helper (with PAM's raw "Password:" prompt, which the dialog
// must not show).
func smallPassword(scenario string) func(engine.NeedsPassword) engine.NeedsPassword {
	return func(p engine.NeedsPassword) engine.NeedsPassword {
		if scenario == "small-polkit" {
			p.Polkit, p.Action, p.Requester, p.Prompt = true, "org.archmaid.helper.full-cleanup", "polkit's agent (pkttyagent)", "Password: "
		} else {
			p.Requester = longRequester
		}
		p.Keeps = true // the kept-password note too: the tallest dialog
		return p
	}
}

// retouchDriver passes a Driver's events on with its askpass prompts
// rewritten.
type retouchDriver struct {
	engine.Driver
	out chan engine.Event
}

func newRetouchDriver(d engine.Driver, f func(engine.NeedsPassword) engine.NeedsPassword) *retouchDriver {
	x := &retouchDriver{Driver: d, out: make(chan engine.Event, 64)}
	go func() {
		defer close(x.out)
		for ev := range d.Events() {
			if p, ok := ev.(engine.NeedsPassword); ok && p.Kind == engine.PasswordAskpass {
				ev = f(p)
			}
			x.out <- ev
		}
	}()
	return x
}

func (x *retouchDriver) Events() <-chan engine.Event { return x.out }

// callerGeometry is the password dialog's caller label as shown: its text,
// where it is in the window, whether Pango ellipsized it, whether it is
// dimmed, and whether it wraps.
func callerGeometry(w *Window) string {
	l := w.pwCaller
	if l == nil {
		return "no caller label"
	}
	b, ok := l.ComputeBounds(w.win)
	if !ok {
		return "caller not placed"
	}
	inView := b.Y() >= 0 && b.Y()+b.Height() <= float32(w.win.Height()) && b.X() >= 0 && b.X()+b.Width() <= float32(w.win.Width())
	return fmt.Sprintf("text=%q in-view=%v ellipsized=%v dim=%v wrap=%v markup=%v visible=%v",
		l.Label(), inView, l.Layout().IsEllipsized() || l.Ellipsize() != pango.EllipsizeNone,
		l.HasCSSClass("dim-label") || l.HasCSSClass("dimmed") || l.HasCSSClass("caption") || l.Opacity() < 1,
		l.Wrap(), l.UseMarkup(), l.IsDrawable())
}

// focusIn says whether the window's focus is in wd, and whether wd is
// inside the window.
func focusIn(w *Window, wd gtk.Widgetter) string {
	if wd == nil {
		return "no entry"
	}
	f := w.win.Focus()
	in := false
	for p := f; p != nil; p = gtk.BaseWidget(p).Parent() {
		if glib.InternObject(p).Native() == glib.InternObject(wd).Native() {
			in = true
			break
		}
	}
	b, ok := gtk.BaseWidget(wd).ComputeBounds(w.win)
	inView := ok && b.Y() >= 0 && b.Y()+b.Height() <= float32(w.win.Height())
	return fmt.Sprintf("focus=%v in-view=%v", in, inView)
}

// shellGeometry says whether the sidebar is collapsed, and whether the
// header's title and Stop are shown inside the window.
func shellGeometry(w *Window) string {
	inView := func(wd gtk.Widgetter) string {
		b := gtk.BaseWidget(wd)
		if !b.IsDrawable() {
			return "hidden"
		}
		r, ok := b.ComputeBounds(w.win)
		if !ok || r.X() < 0 || r.Y() < 0 || r.X()+r.Width() > float32(w.win.Width()) || r.Y()+r.Height() > float32(w.win.Height()) || r.Width() == 0 {
			return "out-of-view"
		}
		return "in-view"
	}
	meters := "shown"
	if !w.shell.meters.box.Visible() {
		meters = "hidden"
	}
	return fmt.Sprintf("collapsed=%v title=%s stop=%s meters=%s", w.shell.split.Collapsed(), inView(w.shell.title), inView(w.stopBtn), meters)
}

// headingGeometry is where d's heading is: its top and height in the
// window, how far the dialog's message area is scrolled down, and the
// window's height.
func headingGeometry(w *Window, d *amDialog) string {
	var heading *gtk.Label
	var walk func(gtk.Widgetter)
	walk = func(p gtk.Widgetter) {
		for c := gtk.BaseWidget(p).FirstChild(); c != nil && heading == nil; c = gtk.BaseWidget(c).NextSibling() {
			if l, ok := c.(*gtk.Label); ok && l.Label() == d.Heading() && l.Mapped() {
				heading = l
				return
			}
			walk(c)
		}
	}
	walk(d)
	if heading == nil {
		return "no heading"
	}
	b, ok := heading.ComputeBounds(w.win)
	if !ok {
		return "heading not placed"
	}
	scrolled := -1.0
	for p := heading.Parent(); p != nil; p = gtk.BaseWidget(p).Parent() {
		if sw, ok := p.(*gtk.ScrolledWindow); ok {
			scrolled = sw.VAdjustment().Value()
			break
		}
	}
	return fmt.Sprintf("heading y=%g h=%d scrolled=%g window=%d", b.Y(), heading.Height(), scrolled, w.win.Height())
}

// ended: pid is gone, or a zombie (its parent, the test binary as
// subreaper, hasn't reaped it).
func ended(pid int) bool {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return true
	}
	s := string(b)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	return len(f) > 0 && f[0] == "Z"
}

// withTerminal gives the child a controlling terminal, as archmaid-gui
// started from a shell has: a session of its own whose terminal is a fresh
// pty's (its stdin), the other end drained and closed when t ends.
func withTerminal(t *testing.T) func(*exec.Cmd) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("open a pty: %v", err)
	}
	ioctl := func(req uintptr, arg unsafe.Pointer) {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), req, uintptr(arg)); errno != 0 {
			t.Fatalf("pty ioctl %#x: %v", req, errno)
		}
	}
	var unlock int32
	ioctl(syscall.TIOCSPTLCK, unsafe.Pointer(&unlock))
	var n uint32
	ioctl(syscall.TIOCGPTN, unsafe.Pointer(&n))
	slave, err := os.OpenFile("/dev/pts/"+strconv.Itoa(int(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("open the pty's terminal: %v", err)
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		_, _ = io.Copy(io.Discard, master) // ends with EIO once the child is gone
	}()
	t.Cleanup(func() {
		slave.Close()
		master.Close()
		<-drained
	})
	return func(cmd *exec.Cmd) {
		cmd.Stdin = slave
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	}
}
