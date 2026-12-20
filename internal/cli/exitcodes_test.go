package cli

import (
	"strings"
	"testing"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/engine/stub"
)

// TestExitCodesOnTheStub: the exit code and the summary's first line for
// each way a run ends, on the stub Driver's scripts (#350, point 8): no path
// says success after a failed or refused root step.
func TestExitCodesOnTheStub(t *testing.T) {
	scripts := stub.CatalogUncached(t0)
	for k, v := range stub.PackagesCatalog(t0) {
		scripts[k] = v
	}
	for _, tc := range []struct {
		name, action string
		play         func(s *sess)
		code         int
		want, refuse string
	}{
		{"declined gate", actions.IDFullCleanup, func(s *sess) {
			s.waitFor("Proceed with full cleanup? [y/N]")
			s.send("n")
		}, ExitOK, "Nothing was run.", "Summary"},
		{"run to the end, orphans kept", actions.IDFullCleanup, func(s *sess) {
			s.waitFor("Proceed with full cleanup? [y/N]")
			s.send("y")
			s.waitFor("Password for sudo")
			s.send("hunter2")
			s.waitFor("Remove 2 orphaned package(s)")
			s.send("n")
		}, ExitOK, "Finished in", "problems"},
		{"password given up: root steps refused", actions.IDFullCleanup, func(s *sess) {
			s.waitFor("Proceed with full cleanup? [y/N]")
			s.send("y")
			for i := 0; i < 3; i++ {
				s.waitForN("Password for sudo", i+1)
				s.send(stub.WrongPassword)
			}
		}, ExitFailed, "Authentication failed.", "Finished in"},
		{"stopped at the password", actions.IDFullCleanup, func(s *sess) {
			s.waitFor("Proceed with full cleanup? [y/N]")
			s.send("y")
			s.waitFor("Password for sudo")
			s.ctrlC()
			s.waitFor("Stop the run?")
			s.ctrlC()
		}, ExitAborted, "", "Finished in"},
		{"failed root step", "packages:stale", func(s *sess) {
			s.waitFor("[y/N]")
			s.send("y")
		}, ExitFailed, "Finished with problems", "Finished in"},
		{"failed discovery", "packages:plain-error", func(*sess) {}, ExitFailed, "Failed.", "Done."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := start(t, stubDriver(t, scripts), tc.action, nil)
			tc.play(s)
			code := s.wait()
			out := s.out.String()
			if code != tc.code || !strings.Contains(out, tc.want) || strings.Contains(out, tc.refuse) {
				t.Errorf("exit %d, want %d; want %q and no %q in:\n%s", code, tc.code, tc.want, tc.refuse, out)
			}
		})
	}
}
