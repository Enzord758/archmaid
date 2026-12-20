package logstore

import (
	"os"
	"path/filepath"
	"testing"
)

// NewestRun is the last run folder by name (-NN repeats sort after the bare
// stamp), whatever else is in the state folder.
func TestNewestRun(t *testing.T) {
	dir := t.TempDir()
	s := New(Options{Dir: dir})
	if got := s.NewestRun(); got != "" {
		t.Errorf("no state folder content: NewestRun = %q", got)
	}
	for _, d := range []string{"20260101-1200", "20260101-1200-02", "20251231-2359", "dryrun", "notes", "20260101-12"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.NewestRun(); got != "20260101-1200-02" {
		t.Errorf("NewestRun = %q, want 20260101-1200-02", got)
	}
}
