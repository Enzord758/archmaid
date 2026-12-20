package termhost

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// The error log keeps MaxReports errors, counts the rest and empties on
// flush.
func TestReportLogFlush(t *testing.T) {
	var r Reports
	r.Add(nil)
	for i := range MaxReports + 2 {
		r.Add(fmt.Errorf("e%d", i))
	}
	var b strings.Builder
	r.Flush(&b)
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	if len(lines) != MaxReports+1 || lines[0] != "archmaid: e0" ||
		lines[MaxReports] != "archmaid: 2 more errors not shown" {
		t.Fatalf("flush wrote:\n%s", b.String())
	}
	b.Reset()
	r.Flush(&b)
	if b.Len() != 0 {
		t.Fatalf("a second flush wrote %q", b.String())
	}
}

// Summary is the newest report's first line, clipped, and forgets nothing.
func TestReportSummary(t *testing.T) {
	var r Reports
	if got := r.Summary(); got != "no error was reported" {
		t.Errorf("empty: %q", got)
	}
	r.Add(errors.New("first"))
	r.Add(errors.New("second\nstack"))
	if got := r.Summary(); got != "second" {
		t.Errorf("summary %q, want the newest report's first line", got)
	}
	r.Add(errors.New(strings.Repeat("x", 100)))
	if got := r.Summary(); len([]rune(got)) > 60 {
		t.Errorf("not clipped: %q", got)
	}
	var b bytes.Buffer
	r.Flush(&b)
	if strings.Count(b.String(), "archmaid: ") != 3 {
		t.Errorf("summary forgot reports: %q", b.String())
	}
}

// One lost error is "1 more error" without an s.
func TestReportLogSingular(t *testing.T) {
	var r Reports
	for i := range MaxReports + 1 {
		r.Add(fmt.Errorf("e%d", i))
	}
	var b strings.Builder
	r.Flush(&b)
	if !strings.Contains(b.String(), "archmaid: 1 more error not shown\n") {
		t.Fatalf("flush wrote:\n%s", b.String())
	}
}
