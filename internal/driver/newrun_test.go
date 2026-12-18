package driver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/logstore"
)

// TestEachRunOfOneDriverHasItsOwnFolder (#340): the TUI keeps one Driver and
// one log store for the whole process, so two actions run from its menu in
// one minute used to write into one folder, one update.log. A Driver now
// moves its Log to a new run directory whenever its Session accepts a
// Start. Fake clock: both runs start in the same minute.
func TestEachRunOfOneDriverHasItsOwnFolder(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 12, 18, 15, 50, 10, 0, time.Local)
	log := logstore.New(logstore.Options{Dir: root, Fresh: true, Now: func() time.Time { return at }})
	r := newRig(t, engine.Options{}, Deps{Log: log},
		action("one", shStep("a", "echo first")),
		action("two", shStep("b", "echo second")))
	r.run("one", yes)
	// An ignored Start (an unknown id) must not move the folder: View log
	// still reads the run that just ended.
	r.d.Send(engine.Start{Action: "no-such-action"})
	r.run("two", yes)

	dirs := runDirNames(t, root)
	want := []string{"20261218-1550", "20261218-1550-02"}
	if strings.Join(dirs, " ") != strings.Join(want, " ") {
		t.Fatalf("run folders %q, want %q", dirs, want)
	}
	for i, c := range []string{"first", "second"} {
		b, err := os.ReadFile(filepath.Join(root, want[i], "cleanup.log"))
		if err != nil || !strings.Contains(string(b), c) || strings.Contains(string(b), []string{"second", "first"}[i]) {
			t.Fatalf("%s/cleanup.log = %q (%v), want only %q", want[i], b, err, c)
		}
	}
	if got := filepath.Base(log.RunDir()); got != "20261218-1550-02" {
		t.Fatalf("the store's run is %q after the second run", got)
	}
}

func runDirNames(t *testing.T, root string) []string {
	t.Helper()
	es, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}
