package logstore

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func freshAt(root string, at time.Time) *Store {
	return New(Options{Dir: root, KeepRuns: KeepRuns, Fresh: true, Now: func() time.Time { return at }})
}

// TestFreshRunsInOneMinuteAreDistinct: two actions started in the same
// minute each get their own run folder (the VM round: LAST RUN listed
// both logs of one folder). The first is the stamp, the next <stamp>-02,
// <stamp>-03; a later minute is a plain stamp again; a store without Fresh
// (a reader's, or a store re-made for one run) still shares the stamp.
func TestFreshRunsInOneMinuteAreDistinct(t *testing.T) {
	root := t.TempDir()
	at := day(11)
	var dirs []string
	for range 3 {
		s := freshAt(root, at)
		if err := s.Append(Cleanup, "OK", "x", ""); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, filepath.Base(s.RunDir()))
	}
	st := stampOf(at)
	if want := []string{st, st + "-02", st + "-03"}; !slices.Equal(dirs, want) {
		t.Fatalf("run dirs %q, want %q", dirs, want)
	}
	if got := filepath.Base(storeAt(root, at).RunDir()); got != st {
		t.Errorf("a store without Fresh is %q, want the stamp %q", got, st)
	}
	if got := filepath.Base(freshAt(root, at.Add(time.Minute)).RunDir()); got != stampOf(at.Add(time.Minute)) {
		t.Errorf("the next minute's run is %q, want its own stamp", got)
	}
	if got := filepath.Base(New(Options{Dir: root, Fresh: true, DryRun: true, Now: func() time.Time { return at }}).RunDir()); got != "dryrun" {
		t.Errorf("a dry run is %q, want dryrun", got)
	}
	// A reader's handle for a suffixed run reads that run's directory.
	if got := New(Options{Dir: root, Run: st + "-02"}).RunDir(); got != filepath.Join(root, st+"-02") {
		t.Errorf("Run option: %q", got)
	}
	if got := New(Options{Dir: root, Run: "../x", Now: func() time.Time { return at }}).RunDir(); got != filepath.Join(root, st) {
		t.Errorf("a Run that isn't a run directory's name changed the dir: %q", got)
	}
}

// TestFreshRunsKeepTheHistoryRule: same-minute runs are ordinary run
// directories to the rotation: seven real runs in one minute keep the
// KeepRuns newest, and a discovery-only run in that minute is its own
// directory, kept as its action's newest record, without taking a slot.
func TestFreshRunsKeepTheHistoryRule(t *testing.T) {
	root := t.TempDir()
	at := day(11)
	d := freshAt(root, at)
	if err := d.Append(Services, "OK", "checked", ""); err != nil {
		t.Fatal(err)
	}
	for range 7 {
		if err := freshAt(root, at).Append(Cleanup, "OK", "x", ""); err != nil {
			t.Fatal(err)
		}
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range ents {
		got = append(got, e.Name())
	}
	st := stampOf(at)
	// The discovery-only run (the stamp) stays; real runs -02..-08 keep
	// the five newest: -04..-08.
	if want := []string{st, st + "-04", st + "-05", st + "-06", st + "-07", st + "-08"}; !slices.Equal(got, want) {
		t.Errorf("run dirs %q, want %q", got, want)
	}
}

// TestNewRunGivesAFreshStoreItsNextFolder (#340): one Fresh store used for
// several runs (the TUI's, one per process) moves to <stamp>-02, -03 as
// each run starts, so each run's update.log is its own; the sort order, the
// rotation and last-run.json follow the new names. A store that isn't Fresh,
// a dry run and a reader's handle for a named run never move.
func TestNewRunGivesAFreshStoreItsNextFolder(t *testing.T) {
	root := t.TempDir()
	at := day(11)
	st := stampOf(at)
	s := New(Options{Dir: root, KeepRuns: 3, Fresh: true, Now: func() time.Time { return at }})
	var names []string
	for i := range 5 {
		s.NewRun()
		if err := s.Append(Update, "OK", "run "+string(rune('a'+i)), ""); err != nil {
			t.Fatal(err)
		}
		names = append(names, filepath.Base(s.RunDir()))
	}
	if want := []string{st, st + "-02", st + "-03", st + "-04", st + "-05"}; !slices.Equal(names, want) {
		t.Fatalf("runs %q, want %q", names, want)
	}
	// KeepRuns 3: the -NN names sort as the runs came and the oldest went.
	if got := s.runDirs(); !slices.Equal(got, []string{st + "-03", st + "-04", st + "-05"}) {
		t.Fatalf("after rotation: %q", got)
	}
	b, err := os.ReadFile(filepath.Join(root, st+"-04", "update.log"))
	if err != nil || strings.Count(string(b), "OK: run") != 1 || !strings.Contains(string(b), "run d") {
		t.Fatalf("-04/update.log = %q (%v): one run's entries only", b, err)
	}
	if err := s.WriteLastRun(RunRecord{Action: "update", Outcome: OutcomeOK}); err != nil {
		t.Fatal(err)
	}
	if rec, err := New(Options{Dir: root}).ReadLastRun(); err != nil || rec.Action != "update" {
		t.Fatalf("last run %+v (%v)", rec, err)
	}

	moves := func(o Options, want string) {
		t.Helper()
		o.Dir, o.Now = root, func() time.Time { return at }
		st := New(o)
		before := st.RunDir()
		st.NewRun()
		if st.RunDir() != before || filepath.Base(before) != want {
			t.Errorf("NewRun moved %v from %q to %q", o, before, st.RunDir())
		}
	}
	moves(Options{}, st)
	moves(Options{DryRun: true, Fresh: true}, "dryrun")
	moves(Options{Run: st + "-03", Fresh: true}, st+"-03")
	New(Options{}).NewRun() // no state directory: nothing, no panic
}

// TestNewRunReadsTheStampClockOnceSomethingWasWritten: a store that wrote
// nothing keeps its stamp (its first run is the minute it was made in, as a
// GUI Driver made at Start); after a write, NewRun names the next run from
// Options.Stamp's clock, the new minute's plain stamp, then -02 within it.
func TestNewRunReadsTheStampClockOnceSomethingWasWritten(t *testing.T) {
	root := t.TempDir()
	at := day(11)
	s := New(Options{Dir: root, Fresh: true, Stamp: func() time.Time { return at }, Now: func() time.Time { return at.Add(time.Hour) }})
	s.NewRun() // nothing written yet: the same stamp
	if got := filepath.Base(s.RunDir()); got != stampOf(at) {
		t.Fatalf("unwritten store moved to %q", got)
	}
	var got []string
	for _, step := range []time.Duration{0, 0, time.Minute} {
		at = at.Add(step)
		s.NewRun()
		if err := s.Append(Update, "OK", "x", ""); err != nil {
			t.Fatal(err)
		}
		got = append(got, filepath.Base(s.RunDir()))
	}
	a, b := stampOf(day(11)), stampOf(day(11).Add(time.Minute))
	if want := []string{a, a + "-02", b}; !slices.Equal(got, want) {
		t.Fatalf("runs %q, want %q", got, want)
	}
}
