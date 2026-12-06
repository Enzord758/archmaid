package actions

import (
	"context"
	"os/exec"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/Enzord758/archmaid/internal/sysbin"
)

// The flag that makes topgrade end a failed step instead of asking
// "Retry? (y)es/(N)o/(s)hell/(q)uit" on a stdin nobody feeds.
//
// topgrade 16 and older only know --no-retry. 17.0.0 added --no-ask-retry
// (keeping --no-retry as a hidden legacy flag), and 18.0.0 removed --no-retry
// (and the no_retry config key): passing it there is a usage error that ends
// the run at once. So --no-ask-retry is right for 17 and every later version,
// and --no-retry only for 16 and older. A config key cannot stand in:
// ask_retry exists from 17, and topgrade 16 rejects unknown keys.
const (
	flagNoAskRetry = "--no-ask-retry"
	flagNoRetry    = "--no-retry"
)

// noRetryFlag is the flag for a `topgrade --version` output. An output it
// cannot read (no topgrade, a changed format) gets the current flag: the
// versions that lack it are 16 and older, the ones that reject --no-retry are
// every release from now on.
func noRetryFlag(versionOutput string) string {
	if m := topgradeVersionRE.FindStringSubmatch(versionOutput); m != nil {
		if major, err := strconv.Atoi(m[1]); err == nil && major < 17 {
			return flagNoRetry
		}
	}
	return flagNoAskRetry
}

var topgradeVersionRE = regexp.MustCompile(`(?m)^\s*topgrade\s+v?(\d+)\.\d+`)

// noRetry is Env's flag: TopgradeVersion's output through noRetryFlag. A nil
// TopgradeVersion (tests, the stub) is the current flag, with nothing run.
func (e Env) noRetry() string {
	if e.TopgradeVersion == nil {
		return flagNoAskRetry
	}
	return noRetryFlag(e.TopgradeVersion())
}

// NewTopgradeVersion returns Env.TopgradeVersion for a front end: it asks the
// installed topgrade its version once (the first queue it builds) and keeps
// the answer. `topgrade --version` only prints; it runs as the user, from
// internal/sysbin's path, with a 3 s limit. A failure is an empty answer.
func NewTopgradeVersion() func() string {
	var (
		once sync.Once
		out  string
	)
	return func() string {
		once.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			b, err := exec.CommandContext(ctx, sysbin.Topgrade, "--version").Output()
			if err == nil {
				out = string(b)
			}
		})
		return out
	}
}
