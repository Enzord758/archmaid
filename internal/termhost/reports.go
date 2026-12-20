package termhost

import (
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/Enzord758/archmaid/internal/sanitize"
)

// Reports collects errors from any goroutine, up to MaxReports; past that it
// only counts them. The zero value is ready. Add only appends: it runs on the
// Driver's loop and must never call Close.
type Reports struct {
	mu      sync.Mutex
	errs    []error
	dropped int
}

// MaxReports bounds what a Reports keeps.
const MaxReports = 20

// Add records err (nil is ignored).
func (r *Reports) Add(err error) {
	if err == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.errs) >= MaxReports {
		r.dropped++
		return
	}
	r.errs = append(r.errs, err)
}

// Flush writes what was reported to w, one "archmaid: " line each (a panic's
// stack keeps its own lines), and forgets it.
func (r *Reports) Flush(w io.Writer) {
	r.mu.Lock()
	errs, dropped := r.errs, r.dropped
	r.errs, r.dropped = nil, 0
	r.mu.Unlock()
	for _, err := range errs {
		fmt.Fprintln(w, "archmaid:", err)
	}
	if dropped > 0 {
		s := "s"
		if dropped == 1 {
			s = ""
		}
		fmt.Fprintf(w, "archmaid: %d more error%s not shown\n", dropped, s)
	}
}

// Summary is one line on what went wrong, for the notice a front end shows
// when the Driver stops on its own: the first line of the newest report (the
// Driver reports a Session panic just before it closes), or a plain "no error
// was reported". Unlike Flush it forgets nothing: Finish still prints every
// report once the front end has ended.
func (r *Reports) Summary() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.errs) == 0 {
		return "no error was reported"
	}
	first, _, _ := strings.Cut(r.errs[len(r.errs)-1].Error(), "\n") // a panic's stack follows
	return sanitize.Clip(sanitize.OneLine(first), 60)
}
