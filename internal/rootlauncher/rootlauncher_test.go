package rootlauncher_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Enzord758/archmaid/internal/rootlauncher"
	"github.com/Enzord758/archmaid/internal/testenv"
)

func TestMain(m *testing.M) { os.Exit(testenv.Run(m)) }

// The table of spellings lives with its users (privilege's TestRootLauncher
// and TestRootLauncherBypasses, updaters' TestConfigRefusals); this pins the
// package itself.
func TestFind(t *testing.T) {
	for argv, want := range map[string]string{
		"sudo -n true":             "sudo",
		"env -S doas id":           "doas",
		"timeout 5 env sh -c su":   "su",
		"flatpak update --user -y": "",
		"git commit -m sudoku":     "",
	} {
		if got := rootlauncher.Find(strings.Fields(argv)); got != want {
			t.Errorf("Find(%q) = %q, want %q", argv, got, want)
		}
	}
	if rootlauncher.Find(nil) != "" {
		t.Error("Find(nil)")
	}
}
