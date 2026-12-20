package termhost

import (
	"os"
	"testing"

	"github.com/Enzord758/archmaid/internal/testenv"
)

// TestMain keeps these tests off the real home, the real sudo and pacman, and
// fails if one touched the real state directory or left a process behind.
func TestMain(m *testing.M) { os.Exit(testenv.Run(m)) }
