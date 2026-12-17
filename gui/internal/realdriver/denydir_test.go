package realdriver

import (
	"os"
	"testing"
)

// TestDenyDirPerSession: the refusing sudo directory of the updater steps
// exists for the whole session, askpass on or off, and goes with Close and
// with a forced exit's CloseAskpass.
func TestDenyDirPerSession(t *testing.T) {
	for _, noAskpass := range []bool{true, false} {
		for _, forced := range []bool{false, true} {
			rt := t.TempDir()
			w := Start(Config{RuntimeDir: rt, NoAskpass: noAskpass, Exe: "/bin/true"})
			dir := w.deny.Path()
			if dir == "" {
				t.Fatalf("noAskpass=%v: no deny dir", noAskpass)
			}
			if _, err := os.Stat(dir); err != nil {
				t.Fatal(err)
			}
			if forced {
				w.CloseAskpass()
			} else {
				w.Close()
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Errorf("noAskpass=%v forced=%v: deny dir left behind (%v)", noAskpass, forced, err)
			}
		}
	}
}
