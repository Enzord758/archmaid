package logstore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// LastRunFile is the name of the file WriteLastRun maintains.
const LastRunFile = "last-run.json"

// Outcomes a RunRecord can carry.
const (
	OutcomeOK     = "ok"     // every step ran, or was declined at its own confirm, and succeeded
	OutcomeFailed = "failed" // at least one step failed
	// OutcomeIncomplete: nothing failed, but some steps never ran because
	// privilege was refused (sudo gave up after wrong passwords, the root
	// helper was refused); StepsRefused says how many. Not a clean run.
	OutcomeIncomplete = "incomplete"
	OutcomeAborted    = "aborted"   // stopped part-way (abort, or a declined required step)
	OutcomeCancelled  = "cancelled" // nothing ran: declined gate, cancelled password, auth gave up (never stored: WriteLastRun skips it)
	// OutcomeNothingFound: the action ended at its discovery, which looked
	// and found nothing to do ("Checked 23 stopped services: none are
	// enabled."). A failed look is OutcomeFailed with StepsFailed 1.
	OutcomeNothingFound = "nothing-found"
)

// RunRecord summarises one finished queue, for readers that only want "how did
// the last run go" (the status line, the DMS widget).
type RunRecord struct {
	V            int       `json:"v"`      // schema version, 1
	Action       string    `json:"action"` // the menu action's id
	Started      time.Time `json:"started"`
	Finished     time.Time `json:"finished"`
	Outcome      string    `json:"outcome"` // ok | failed | incomplete | aborted | cancelled | nothing-found
	StepsFailed  int       `json:"steps_failed"`
	StepsSkipped int       `json:"steps_skipped"` // every step that didn't run, refused ones included
	// StepsRefused is the part of StepsSkipped that didn't run because
	// privilege was refused. Added within v1: a reader of an older record
	// sees 0.
	StepsRefused int  `json:"steps_refused"`
	DryRun       bool `json:"dry_run"`
	// Summary is what the run changed (the run report's headline numbers),
	// for the widget's popout. Added within v1, like StepsRefused: a reader
	// of an older record sees nil, an older reader ignores it. Nil for a run
	// with nothing to report (an action that changes no packages and freed
	// nothing measurable), and absent on a record written by a front end
	// that makes no run report.
	Summary *RunSummary `json:"summary,omitempty"`
}

// RunSummary is the run report reduced to what last-run.json keeps.
type RunSummary struct {
	Upgraded int `json:"upgraded"` // packages upgraded (pacman.log)
	AUR      int `json:"aur"`      // of them foreign (AUR)
	// Installed and Removed: a Packages page run's counts (absent otherwise).
	Installed  int    `json:"installed,omitempty"`
	Removed    int    `json:"removed,omitempty"`
	FreedBytes uint64 `json:"freed_bytes"` // the measured cleaning steps' total
	// Attention are short items that need the user ("Restart recommended",
	// "1 new .pacnew"); never nil in a written record.
	Attention []string `json:"attention"`
}

// lastRunPath is where the record lives: <root>/last-run.json, except that a
// dry run uses <root>/dryrun/last-run.json so it can never overwrite the record
// of the last real run.
func (s *Store) lastRunPath() string {
	if s.current() == "dryrun" {
		return filepath.Join(s.RunDir(), LastRunFile)
	}
	return filepath.Join(s.root, LastRunFile)
}

// NothingRan reports whether r is the record of a run in which nothing ran
// (OutcomeCancelled: a declined gate, a cancelled or refused authorisation,
// an Abort before the first step). Such a run is not a "last run".
func (r RunRecord) NothingRan() bool { return r.Outcome == OutcomeCancelled }

// WriteLastRun stores r atomically (temp file, fsync, rename: a reader sees the
// old or the new record, never a torn one), 0600 in a 0700 directory. V is set
// to 1. Times are encoded as RFC3339.
//
// A record for which NothingRan is true is not stored: the previous record,
// the last run that did something, stays exactly as it was (and with none, none
// appears). Aborted, failed, incomplete, ok and nothing-found records, a
// discovery's included, are stored as always. The same holds for the dry-run
// slot.
func (s *Store) WriteLastRun(r RunRecord) error {
	if s.err != nil {
		return s.err
	}
	if r.NothingRan() {
		return nil
	}
	r.V = 1
	if r.Summary != nil && r.Summary.Attention == nil {
		s := *r.Summary
		s.Attention = []string{}
		r.Summary = &s
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	path := s.lastRunPath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	os.Chmod(s.root, dirMode)
	os.Chmod(dir, dirMode)
	tmp, err := os.CreateTemp(dir, LastRunFile+".tmp*") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op after a successful rename
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(fileMode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ReadLastRun returns the stored record. The error wraps os.ErrNotExist when
// none has been written yet.
func (s *Store) ReadLastRun() (RunRecord, error) {
	var r RunRecord
	if s.err != nil {
		return r, s.err
	}
	b, err := os.ReadFile(s.lastRunPath())
	if err != nil {
		return r, err
	}
	err = json.Unmarshal(b, &r)
	return r, err
}
