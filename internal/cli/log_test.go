package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/logstore"
)

// logState makes a state folder with two runs; the older one has a log the
// newest lacks.
func logState(t *testing.T) string {
	t.Helper()
	state := t.TempDir()
	at := func(s string) func() time.Time {
		return func() time.Time { tm, _ := time.Parse("200601021504", s); return tm }
	}
	old := logstore.New(logstore.Options{Dir: state, Now: at("202612190900")})
	if err := old.Append(logstore.Orphans, "OK", "Orphans removed", "old-orphan\n"); err != nil {
		t.Fatal(err)
	}
	cur := logstore.New(logstore.Options{Dir: state, Now: at("202612200801")})
	cur.Append(logstore.Update, "OK", "System updated", "upgrading linux\n")
	cur.Append(logstore.Cleanup, "FAIL", "Old logs removed", "no line end")
	dry := logstore.New(logstore.Options{Dir: state, DryRun: true})
	dry.Append(logstore.Cleanup, "DRYRUN", "would clean", "")
	return state
}

func runLog(state string, dry bool, cat logstore.Category) (int, string, string) {
	var w, e bytes.Buffer
	code := Log(&w, &e, state, dry, cat)
	return code, w.String(), e.String()
}

func TestLogAllCategoriesInOrderOfTheNewestRun(t *testing.T) {
	code, out, errOut := runLog(logState(t), false, "")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	last := -1
	for _, ci := range logstore.Categories {
		h := "==> " + ci.Label + " (" + string(ci.ID) + ")\n"
		i := strings.Index(out, h)
		if i < 0 {
			t.Fatalf("no header %q:\n%s", h, out)
		}
		if i < last {
			t.Errorf("%q out of order", h)
		}
		last = i
	}
	for _, want := range []string{"Logs in ", "20261220-0801", "upgrading linux", "no line end", "(no log in this run)"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "old-orphan") {
		t.Errorf("the older run's log is shown:\n%s", out)
	}
}

func TestLogOneCategory(t *testing.T) {
	code, out, _ := runLog(logState(t), false, logstore.Update)
	if code != 0 || !strings.Contains(out, "==> Update (update)") || !strings.Contains(out, "upgrading linux") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if strings.Contains(out, "Cleanup") {
		t.Errorf("another category is shown:\n%s", out)
	}
	if _, out, _ = runLog(logState(t), false, logstore.Orphans); !strings.Contains(out, "(no log in this run)") {
		t.Errorf("an empty category:\n%s", out)
	}
}

func TestLogDryRunSlotNoRunsAndBadCategory(t *testing.T) {
	code, out, _ := runLog(logState(t), true, logstore.Cleanup)
	if code != 0 || !strings.Contains(out, "dryrun") || !strings.Contains(out, "would clean") {
		t.Errorf("dry run: exit %d\n%s", code, out)
	}
	empty := t.TempDir()
	code, out, errOut := runLog(empty, false, "")
	if code != 1 || out != "" || !strings.Contains(errOut, "no run logs yet") {
		t.Errorf("no runs: exit %d %q %q", code, out, errOut)
	}
	if code, _, errOut = runLog(logState(t), false, "nope"); code != 2 || !strings.Contains(errOut, "valid: update, topgrade") {
		t.Errorf("bad category: exit %d %s", code, errOut)
	}
}

func TestLogReadFailureExits1(t *testing.T) {
	state := logState(t)
	// A directory where a log should be: reading it fails, the rest still shows.
	mustMkdir(t, RunFolder(state, false)+"/audit.log")
	code, out, errOut := runLog(state, false, "")
	if code != 1 || !strings.Contains(errOut, "reading the audit log") || !strings.Contains(out, "upgrading linux") {
		t.Errorf("exit %d\nerr %s\nout %s", code, errOut, out)
	}
}

func TestParseCategory(t *testing.T) {
	for _, id := range CategoryIDs() {
		if c, err := ParseCategory(id); err != nil || string(c) != id {
			t.Errorf("%s: %v %v", id, c, err)
		}
	}
	_, err := ParseCategory("topgrad")
	if err == nil || !strings.Contains(err.Error(), `"topgrad"`) || !strings.Contains(err.Error(), "pkgcache") {
		t.Errorf("error %v", err)
	}
}

func TestRunFolderOfAnEmptyOrMissingState(t *testing.T) {
	if got := RunFolder(t.TempDir(), false); got != "" {
		t.Errorf("no runs: %q", got)
	}
	if got := RunFolder(t.TempDir(), true); got != "" {
		t.Errorf("no dry-run slot: %q", got)
	}
}

func TestLogStateFolderIsAFile(t *testing.T) {
	f := t.TempDir() + "/state"
	mustWrite(t, f, "not a folder")
	if code, _, errOut := runLog(f, false, ""); code != 1 || !strings.Contains(errOut, "no run logs yet") {
		t.Errorf("exit %d %s", code, errOut)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
