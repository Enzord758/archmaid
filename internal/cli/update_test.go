package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const cacheV3 = `{"v":3,"count":2,"repo":1,"aur":1,"aur_held":1,"checked":"@NOW@",
"packages":[{"name":"linux","from":"7.3.1-1","to":"7.3.2-1","src":"repo"},
{"name":"zen-browser-bin","from":"1.17.2-1","to":"1.17.3-1","src":"aur","held":false,"age":"3d4h"},
{"name":"spotify","from":"1.2.74-1","to":"1.2.76-1","src":"aur","held":true,"age":"2d4h"},
{"name":"mystery","from":"1-1","to":"2-1","src":"aur","held":true},
{"name":"evil;rm -rf","from":"1","to":"2","src":"repo"}]}`

// updEnv is a state folder and a shim for the update check: a script that
// writes cache (with @NOW@ replaced by the time it runs) and exits rc.
func updEnv(t *testing.T, cache string, rc int, extra string) UpdateOptions {
	t.Helper()
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	mustMkdir(t, state)
	src := filepath.Join(dir, "cache.in")
	if err := os.WriteFile(src, []byte(cache), 0o600); err != nil {
		t.Fatal(err)
	}
	sh := "#!/bin/sh\n" + extra
	if cache != "" {
		sh += "now=$(date -u +%Y-%m-%dT%H:%M:%S+00:00)\nsed \"s/@NOW@/$now/\" '" + src + "' > '" + filepath.Join(state, "updates-cache.json") + "'\n"
	}
	sh += "exit " + string(rune('0'+rc)) + "\n"
	script := filepath.Join(dir, "check")
	if err := os.WriteFile(script, []byte(sh), 0o700); err != nil {
		t.Fatal(err)
	}
	return UpdateOptions{Script: script, StateDir: state}
}

func runUpdate(o UpdateOptions) (code int, out, errOut string) {
	var w, e bytes.Buffer
	code = Update(&w, &e, o)
	return code, w.String(), e.String()
}

func TestUpdateListsRepoAndAURWithHeldMarks(t *testing.T) {
	code, out, errOut := runUpdate(updEnv(t, cacheV3, 0, ""))
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	i := strings.Index
	for _, want := range []string{
		"Repository updates (1):", "  linux 7.3.1-1 -> 7.3.2-1",
		"AUR updates (3):", "  zen-browser-bin 1.17.2-1 -> 1.17.3-1\n",
		"  spotify 1.2.74-1 -> 1.2.76-1  [held: younger than yay's cooldown (2d4h old)]",
		"  mystery 1-1 -> 2-1  [held: younger than yay's cooldown (age unknown)]",
		"2 update(s) available: 1 repository, 1 AUR; 1 more AUR held back.",
		"Nothing was installed.", "archmaid --upgrade", "Flatpak, npm",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q:\n%s", want, out)
		}
	}
	if i(out, "Repository updates") > i(out, "AUR updates") {
		t.Error("the AUR comes before the repository")
	}
	if strings.Contains(out, "evil") {
		t.Errorf("a name outside the allow-list was printed:\n%s", out)
	}
}

func TestUpdateNoUpdates(t *testing.T) {
	code, out, _ := runUpdate(updEnv(t, `{"v":3,"count":0,"repo":0,"aur":0,"aur_held":0,"checked":"@NOW@","packages":[]}`, 0, ""))
	if code != ExitOK || !strings.Contains(out, "No updates available.") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	code, out, _ = runUpdate(updEnv(t, `{"v":3,"count":0,"repo":0,"aur":0,"aur_held":2,"checked":"@NOW@"}`, 0, ""))
	if code != ExitOK || !strings.Contains(out, "No updates to install now; 2 AUR update(s) held back.") || !strings.Contains(out, "(2 more not listed.)") {
		t.Errorf("only held: exit %d\n%s", code, out)
	}
	_, out, _ = runUpdate(updEnv(t, `{"v":3,"count":1,"repo":1,"aur":null,"aur_held":null,"checked":"@NOW@"}`, 0, ""))
	if !strings.Contains(out, "The AUR was not checked") {
		t.Errorf("no AUR note:\n%s", out)
	}
}

func TestUpdateScriptFailureExits1(t *testing.T) {
	code, out, errOut := runUpdate(updEnv(t, cacheV3, 1, "echo 'checkupdates failed (exit 1), keeping the old file' >&2\n"))
	if code != ExitFailed || !strings.Contains(errOut, "the check failed: checkupdates failed (exit 1), keeping the old file") {
		t.Errorf("exit %d\nstderr %s", code, errOut)
	}
	if strings.Contains(out, "update(s) available") {
		t.Errorf("a result was printed after a failure:\n%s", out)
	}
}

func TestUpdateStaleCacheIsNotShown(t *testing.T) {
	// The script "succeeds" but leaves the old file: its checked is days old.
	o := updEnv(t, strings.Replace(cacheV3, "@NOW@", "2020-01-01T00:00:00+00:00", 1), 0, "")
	code, out, errOut := runUpdate(o)
	if code != ExitFailed || !strings.Contains(errOut, "did not write a fresh result (it is from 2020-01-01T00:00:00+00:00)") {
		t.Errorf("exit %d\nstderr %s", code, errOut)
	}
	if strings.Contains(out, "linux") {
		t.Errorf("a stale cache was printed:\n%s", out)
	}
	// A fresh check, judged by the injected clock.
	o = updEnv(t, cacheV3, 0, "")
	o.Now = func() time.Time { return time.Now().Add(-time.Minute) }
	if code, _, e := runUpdate(o); code != ExitOK {
		t.Errorf("fresh: exit %d %s", code, e)
	}
	o.Now = func() time.Time { return time.Now().Add(time.Hour) }
	if code, _, _ := runUpdate(o); code != ExitFailed {
		t.Errorf("a check from before the start: exit %d", code)
	}
}

func TestUpdateMissingScriptAndBadCache(t *testing.T) {
	o := updEnv(t, cacheV3, 0, "")
	o.Script += "-missing"
	if code, _, e := runUpdate(o); code != ExitFailed || !strings.Contains(e, "isn't installed") {
		t.Errorf("missing: exit %d %s", code, e)
	}
	o = updEnv(t, cacheV3, 0, "")
	o.Script = filepath.Dir(o.Script)
	if code, _, _ := runUpdate(o); code != ExitFailed {
		t.Errorf("a folder: exit %d", code)
	}
	for name, cache := range map[string]string{"no file": "", "not json": "{nope", "no time": `{"count":0}`} {
		o = updEnv(t, cache, 0, "")
		if cache == "" {
			os.Remove(filepath.Join(o.StateDir, "updates-cache.json"))
		}
		code, _, e := runUpdate(o)
		if code != ExitFailed || !strings.Contains(e, "--update:") {
			t.Errorf("%s: exit %d %s", name, code, e)
		}
	}
	o = updEnv(t, cacheV3, 0, "")
	o.StateDir = "relative"
	if code, _, e := runUpdate(o); code != ExitFailed || !strings.Contains(e, "no state folder") {
		t.Errorf("relative state dir: exit %d %s", code, e)
	}
}

func TestUpdateTimesOutAndKillsTheScript(t *testing.T) {
	o := updEnv(t, cacheV3, 0, "exec sleep 30\n")
	o.Timeout = 300 * time.Millisecond
	t0 := time.Now()
	code, _, e := runUpdate(o)
	if code != ExitFailed || !strings.Contains(e, "took longer than 300ms") {
		t.Errorf("exit %d %s", code, e)
	}
	// Only the script is killed (no process group: TestNoSetsid); the
	// message says what may still be running and that it changes nothing.
	if !strings.Contains(e, "checkupdates or AUR query it started may still be running") || !strings.Contains(e, "nothing on the system") {
		t.Errorf("the timeout doesn't say a straggler may finish on its own: %s", e)
	}
	if d := time.Since(t0); d > 10*time.Second {
		t.Errorf("took %v to give up", d)
	}
}

func TestUpdateFailureWithoutStderr(t *testing.T) {
	code, _, e := runUpdate(updEnv(t, cacheV3, 3, ""))
	if code != ExitFailed || !strings.Contains(e, "exit status 3") {
		t.Errorf("exit %d %s", code, e)
	}
}
