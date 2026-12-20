package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/cli"
	"github.com/Enzord758/archmaid/internal/logstore"
)

// TestParseArgsTable: every flag, the combinations and the errors.
func TestParseArgsTable(t *testing.T) {
	act := func(flag, id string) flags { return flags{action: id, flagName: flag} }
	with := func(f flags, mod func(*flags)) flags { mod(&f); return f }
	for _, tc := range []struct {
		args []string
		want flags
		err  string // "" = none; else a substring of the error
	}{
		// No flag: the TUI.
		{args: nil, want: flags{}},
		{args: []string{"--dryrun"}, want: flags{dryRun: true}},
		{args: []string{"--downloads", "/d"}, want: flags{downloads: "/d"}},
		// Every action, long and short.
		{args: []string{"-fc"}, want: act("-fc", actions.IDFullCleanup)},
		{args: []string{"--full-cleanup"}, want: act("--full-cleanup", actions.IDFullCleanup)},
		{args: []string{"-u"}, want: act("-u", actionUpdateCheck)},
		{args: []string{"--update"}, want: act("--update", actionUpdateCheck)},
		{args: []string{"-ug"}, want: act("-ug", actions.IDUpdate)},
		{args: []string{"--upgrade"}, want: act("--upgrade", actions.IDUpdate)},
		{args: []string{"-cc"}, want: act("-cc", actions.IDClearCaches)},
		{args: []string{"--clear-caches"}, want: act("--clear-caches", actions.IDClearCaches)},
		{args: []string{"-rp"}, want: act("-rp", actions.IDRepair)},
		{args: []string{"--repair"}, want: act("--repair", actions.IDRepair)},
		{args: []string{"-dd"}, want: act("-dd", actions.IDDownloads)},
		{args: []string{"--delete-downloads"}, want: act("--delete-downloads", actions.IDDownloads)},
		{args: []string{"-ds"}, want: act("-ds", actions.IDServices)},
		{args: []string{"--disable-services"}, want: act("--disable-services", actions.IDServices)},
		{args: []string{"-aa"}, want: act("-aa", actions.IDAURAudit)},
		{args: []string{"--aur-audit"}, want: act("--aur-audit", actions.IDAURAudit)},
		// -l: all categories, one (separate or with =), and what follows.
		{args: []string{"-l"}, want: act("-l", actionLog)},
		{args: []string{"--log"}, want: act("--log", actionLog)},
		{args: []string{"-l", "update"}, want: with(act("-l", actionLog), func(f *flags) { f.logCat = logstore.Update })},
		{args: []string{"--log", "pkgcache"}, want: with(act("--log", actionLog), func(f *flags) { f.logCat = logstore.PkgCache })},
		{args: []string{"--log=orphans"}, want: with(act("--log", actionLog), func(f *flags) { f.logCat = logstore.Orphans })},
		{args: []string{"-l", "--dryrun"}, want: with(act("-l", actionLog), func(f *flags) { f.dryRun = true })},
		{args: []string{"-l", "audit", "-p"}, want: with(act("-l", actionLog), func(f *flags) { f.logCat, f.pause = logstore.Audit, true })},
		{args: []string{"-l", "nope"}, err: `unknown log category "nope" (valid: update, topgrade, orphans, cleanup, packages, audit, services, repair, downloads, auraudit, pkgcache)`},
		{args: []string{"--log="}, err: "unknown log category"},
		{args: []string{"-l", "Update"}, err: "unknown log category"},
		// Combinations that go together.
		{args: []string{"-fc", "--dryrun"}, want: with(act("-fc", actions.IDFullCleanup), func(f *flags) { f.dryRun = true })},
		{args: []string{"--dryrun", "--upgrade", "-p"}, want: with(act("--upgrade", actions.IDUpdate), func(f *flags) { f.dryRun, f.pause = true, true })},
		{args: []string{"-dd", "--downloads", "/d"}, want: with(act("-dd", actions.IDDownloads), func(f *flags) { f.downloads = "/d" })},
		{args: []string{"--downloads=/d", "--delete-downloads", "--pause"}, want: with(act("--delete-downloads", actions.IDDownloads), func(f *flags) { f.downloads, f.pause = "/d", true })},
		{args: []string{"-u", "--dryrun", "--pause"}, want: with(act("-u", actionUpdateCheck), func(f *flags) { f.dryRun, f.pause = true, true })},
		{args: []string{"-fc", "--full-cleanup", "-fc"}, want: act("-fc", actions.IDFullCleanup)},
		{args: []string{"-u", "--update"}, want: act("-u", actionUpdateCheck)},
		{args: []string{"--health-report"}, want: flags{healthReport: true}},
		// Two actions are an error, whichever they are.
		{args: []string{"-fc", "-u"}, err: "-fc and -u are two actions"},
		{args: []string{"-u", "-ug"}, err: "-u and -ug are two actions"},
		{args: []string{"--upgrade", "--clear-caches"}, err: "--upgrade and --clear-caches are two actions"},
		{args: []string{"-l", "-fc"}, err: "-l and -fc are two actions"},
		{args: []string{"-fc", "--log=update"}, err: "-fc and --log are two actions"},
		{args: []string{"-aa", "-ds"}, err: "two actions"},
		// Other errors.
		{args: []string{"--downloads", "/d", "-fc"}, err: "--downloads goes with -dd (or the TUI), not with -fc"},
		{args: []string{"-l", "--downloads=/d"}, err: "--downloads goes with -dd"},
		{args: []string{"--pause"}, err: "--pause needs an action"},
		{args: []string{"-p", "--dryrun"}, err: "--pause needs an action"},
		{args: []string{"--health-report", "-p"}, err: "--health-report takes no other option"},
		{args: []string{"--health-report", "-u"}, err: "--health-report takes no other option"},
		{args: []string{"-f"}, err: `unknown option "-f"`},
		{args: []string{"-c"}, err: `unknown option "-c"`},
		{args: []string{"-cf"}, err: "unknown option"},
		{args: []string{"-fcu"}, err: "unknown option"},
		{args: []string{"--full"}, err: "unknown option"},
		{args: []string{"--update=1"}, err: "unknown option"},
		{args: []string{"--full-cleanup=1"}, err: "unknown option"},
		{args: []string{"-U"}, err: "unknown option"},
		{args: []string{"clean"}, err: `unexpected argument "clean"`},
		{args: []string{"-fc", "clean"}, err: `unexpected argument "clean"`},
		{args: []string{"--downloads"}, err: "--downloads needs a folder"},
		{args: []string{"--downloads", "--dryrun"}, err: `not the option "--dryrun"`},
		{args: []string{"--downloads="}, err: "--downloads needs a folder"},
	} {
		f, err := parseArgs(tc.args)
		switch {
		case tc.err == "" && err != nil:
			t.Errorf("parseArgs(%q): unexpected error %v", tc.args, err)
		case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
			t.Errorf("parseArgs(%q) error %v, want it to contain %q", tc.args, err, tc.err)
		case tc.err != "" && f != (flags{}):
			t.Errorf("parseArgs(%q) = %+v despite failing", tc.args, f)
		case tc.err == "" && f != tc.want:
			t.Errorf("parseArgs(%q) = %+v, want %+v", tc.args, f, tc.want)
		}
	}
	for _, a := range []string{"--help", "-h"} {
		if _, err := parseArgs([]string{"-fc", "--dryrun", a}); !errors.Is(err, errHelp) {
			t.Errorf("%s: %v", a, err)
		}
	}
	if _, err := parseArgs([]string{"-fc", "--version"}); !errors.Is(err, errVersion) {
		t.Errorf("--version: %v", err)
	}
}

// TestEveryFlagIsInTheHelp: the help names every flag parseArgs knows, says
// that no flag means the TUI, which flags combine, and that --update only
// looks.
func TestEveryFlagIsInTheHelp(t *testing.T) {
	help := usageText()
	for _, af := range actionFlags {
		for _, name := range []string{af.short, af.long} {
			if !strings.Contains(help, name) {
				t.Errorf("--help does not list %s", name)
			}
		}
	}
	for _, name := range []string{"--dryrun", "--downloads", "--pause", "-p,", "--health-report", "--help", "-h,", "--version"} {
		if !strings.Contains(help, name) {
			t.Errorf("--help does not list %s", name)
		}
	}
	for _, id := range cli.CategoryIDs() {
		if !strings.Contains(help, id) {
			t.Errorf("--help does not list the log category %s", id)
		}
	}
	for _, want := range []string{
		"With no action flag it opens the\nTUI", "Only one action per call", "installs nothing",
		"like apt update", "like apt upgrade", "flatpak, npm and the other updaters have no\n                            read-only check yet",
		"refreshes the\n                            widget's count", "refuses to start unless stdin is a terminal",
		"goes with every action", "Press Enter to close", "Exit codes:",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("--help lacks %q", want)
		}
	}
	for i, l := range strings.Split(help, "\n") {
		if len(l) > 80 {
			t.Errorf("--help line %d is %d columns: %q", i+1, len(l), l)
		}
	}
	if !strings.Contains(help, "topgrade (old runs, before 1.1),") {
		t.Errorf("--help does not mark the old topgrade category:\n%s", help)
	}
	if strings.Contains(help, "%s") || strings.Contains(help, "%!") {
		t.Errorf("--help has a bad format verb:\n%s", help)
	}
	// The tokens the help lists are the ones parseArgs takes.
	for _, af := range actionFlags {
		for _, name := range []string{af.short, af.long} {
			if _, err := parseArgs([]string{name}); err != nil {
				t.Errorf("%s is listed but parseArgs refuses it: %v", name, err)
			}
		}
	}
}

// TestStartupActions: no terminal refuses a changing action with exit 2 and
// explains; -u and -l run in startup without one; with one an action starts.
func TestStartupActions(t *testing.T) {
	oldTTY, oldState, oldScript := stdinIsTerminal, logStateDir, updateScript
	t.Cleanup(func() { stdinIsTerminal, logStateDir, updateScript = oldTTY, oldState, oldScript })
	state := t.TempDir()
	logStateDir = state
	run := func(tty bool, stdin string, args ...string) (flags, int, bool, string, string) {
		stdinIsTerminal = func() bool { return tty }
		var out, errb bytes.Buffer
		f, code, start := startup(args, strings.NewReader(stdin), &out, &errb)
		return f, code, start, out.String(), errb.String()
	}

	for _, flag := range []string{"-fc", "-ug", "-cc", "-rp", "-dd", "-ds", "-aa", "--upgrade"} {
		_, code, start, _, errs := run(false, "", flag, "--dryrun")
		if code != 2 || start || !strings.Contains(errs, "needs a terminal") || !strings.Contains(errs, flag) || !strings.Contains(errs, "-u (look for updates) and -l") {
			t.Errorf("%s without a terminal: code %d start %v\n%s", flag, code, start, errs)
		}
		f, code, start, out, errs := run(true, "", flag)
		if code != 0 || !start || f.action == "" || out != "" || errs != "" {
			t.Errorf("%s with a terminal: %+v code %d start %v %q %q", flag, f, code, start, out, errs)
		}
	}
	// -p after a refusal waits for Enter.
	if _, _, _, out, _ := run(false, "\n", "-fc", "-p"); !strings.Contains(out, "Press Enter to close") {
		t.Errorf("-p after a refusal:\n%s", out)
	}
	// The TUI needs no flag and no checks here.
	if f, code, start, _, _ := run(false, ""); f != (flags{}) || code != 0 || !start {
		t.Errorf("TUI start: %+v %d %v", f, code, start)
	}

	// -l reads, with no terminal, from the state folder.
	mustWrite(t, filepath.Join(state, "20261220-0801", "update.log"), "[t] OK: System updated\n")
	_, code, start, out, errs := run(false, "", "-l", "update")
	if code != 0 || start || errs != "" || !strings.Contains(out, "==> Update (update)\n[t] OK: System updated") {
		t.Errorf("-l: code %d start %v\n%s\n%s", code, start, out, errs)
	}
	// -u runs the check script, with no terminal.
	script := filepath.Join(t.TempDir(), "check")
	mustWrite(t, script, "#!/bin/sh\nnow=$(date -u +%Y-%m-%dT%H:%M:%S+00:00)\n"+
		`printf '{"v":3,"count":1,"repo":1,"aur":0,"aur_held":0,"checked":"%s","packages":[{"name":"linux","from":"1-1","to":"2-1","src":"repo"}]}' "$now" > '`+
		filepath.Join(state, "updates-cache.json")+"'\n")
	if err := os.Chmod(script, 0o700); err != nil {
		t.Fatal(err)
	}
	updateScript = script
	_, code, start, out, errs = run(false, "", "-u")
	if code != 0 || start || errs != "" || !strings.Contains(out, "linux 1-1 -> 2-1") || !strings.Contains(out, "1 update(s) available") {
		t.Errorf("-u: code %d start %v\n%s\n%s", code, start, out, errs)
	}
	if _, _, _, out, _ := run(false, "\n", "-u", "-p"); !strings.Contains(out, "Press Enter to close") {
		t.Errorf("-u -p:\n%s", out)
	}
	// A failing check exits 1.
	updateScript = filepath.Join(t.TempDir(), "missing")
	if _, code, start, _, errs = run(false, "", "-u"); code != 1 || start || !strings.Contains(errs, "isn't installed") {
		t.Errorf("-u without the script: code %d\n%s", code, errs)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
