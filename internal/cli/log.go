package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/Enzord758/archmaid/internal/logstore"
)

// CategoryIDs are the valid arguments of --log, in logstore.Categories
// order.
func CategoryIDs() []string {
	ids := make([]string, len(logstore.Categories))
	for i, c := range logstore.Categories {
		ids[i] = string(c.ID)
	}
	return ids
}

// ParseCategory is the logstore.Category named id, or an error that lists
// the valid ids.
func ParseCategory(id string) (logstore.Category, error) {
	for _, c := range logstore.Categories {
		if string(c.ID) == id {
			return c.ID, nil
		}
	}
	return "", fmt.Errorf("unknown log category %q (valid: %s)", id, strings.Join(CategoryIDs(), ", "))
}

// runDirName matches a run folder's name, as logstore names them.
var runDirName = regexp.MustCompile(`^\d{8}-\d{4}(-\d{2})?$`)

// newestRun is the name of the newest run folder under root ("" if none).
func newestRun(root string) string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	var runs []string
	for _, e := range entries {
		if e.IsDir() && runDirName.MatchString(e.Name()) {
			runs = append(runs, e.Name())
		}
	}
	sort.Strings(runs)
	if len(runs) == 0 {
		return ""
	}
	return runs[len(runs)-1]
}

// RunFolder is the folder of the newest run under stateDir ("" is archmaid's
// state folder), or the dry-run slot when dry. "" when there is none.
func RunFolder(stateDir string, dry bool) string {
	st := logstore.New(logstore.Options{Dir: stateDir, DryRun: dry})
	if dry {
		if _, err := os.Stat(st.RunDir()); err != nil {
			return ""
		}
		return st.RunDir()
	}
	name := newestRun(st.Root())
	if name == "" {
		return ""
	}
	return logstore.New(logstore.Options{Dir: stateDir, Run: name}).RunDir()
}

// Log is --log: it prints the newest run's logs to w, every category in
// logstore.Categories order under a header, or just cat when it is not "".
// With dry it reads the dry-run slot instead. It only reads (no state
// folder is created) and needs no terminal. The exit code is 0, or 1 when
// there is no run to read or a log can't be read.
func Log(w, errw io.Writer, stateDir string, dry bool, cat logstore.Category) int {
	var st *logstore.Store
	if dry {
		st = logstore.New(logstore.Options{Dir: stateDir, DryRun: true})
	} else {
		base := logstore.New(logstore.Options{Dir: stateDir})
		name := newestRun(base.Root())
		if name == "" {
			fmt.Fprintln(errw, "archmaid: no run logs yet")
			return 1
		}
		st = logstore.New(logstore.Options{Dir: stateDir, Run: name})
	}
	cats := logstore.Categories
	if cat != "" {
		if !cat.Valid() {
			fmt.Fprintln(errw, "archmaid:", fmt.Errorf("unknown log category %q (valid: %s)", cat, strings.Join(CategoryIDs(), ", ")))
			return 2
		}
		cats = []logstore.CategoryInfo{{ID: cat, Label: cat.Label()}}
	}
	fmt.Fprintf(w, "Logs in %s\n\n", st.RunDir())
	code := 0
	for i, ci := range cats {
		if i > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, "==> %s (%s)\n", ci.Label, ci.ID)
		text, err := st.Read(ci.ID)
		switch {
		case errors.Is(err, logstore.ErrEmpty):
			fmt.Fprintln(w, "(no log in this run)")
		case err != nil:
			fmt.Fprintf(errw, "archmaid: reading the %s log: %v\n", ci.ID, err)
			code = 1
		default:
			fmt.Fprint(w, text) // logstore's entries end in a newline
		}
	}
	return code
}
