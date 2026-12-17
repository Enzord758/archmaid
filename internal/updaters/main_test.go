package updaters_test

import (
	"os"
	"testing"

	"github.com/Enzord758/archmaid/internal/testenv"
)

// External test package: testenv imports updaters, so internal tests would
// cycle.
func TestMain(m *testing.M) { os.Exit(testenv.Run(m)) }
