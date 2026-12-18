// Package updaters is archmaid's registry of the updaters that replace
// topgrade's steps (docs/design/topgrade-catalog.md, Part 2): what each tool
// is, how to see it is installed, the argv to run and the exit codes that
// count as success, plus discovery (which of them this machine has) and the
// user's config (updaters.json).
//
// It is a leaf: stdlib only, no UI, no import of internal/steps, so that the
// step queue, the Settings pages and internal/testenv can all build on one
// list. It never starts a process. Discovery only stats; a Gate (the run-time
// probe that replaces topgrade's --help checks) is data here, and the engine
// runs it when the updater is about to run.
package updaters

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// Root says how an updater gets the privilege it needs.
type Root int

const (
	// RootNone: runs as the user; no password reaches it.
	RootNone Root = iota
	// RootPolkit: the tool asks polkit itself (flatpak --system); archmaid
	// starts it as the user.
	RootPolkit
	// RootSudo: needs the sudo path. No v1.1.0 entry uses it.
	RootSudo
)

func (r Root) String() string {
	switch r {
	case RootPolkit:
		return "polkit"
	case RootSudo:
		return "sudo"
	}
	return "none"
}

// Risk is shown in the list.
type Risk string

const (
	RiskLow    Risk = "low"
	RiskMedium Risk = "medium"
	RiskHigh   Risk = "high"
)

// DefaultTimeout is every Cmd's timeout unless its entry says otherwise.
const DefaultTimeout = 10 * time.Minute

// Cmd is one process to run.
type Cmd struct {
	Argv []string
	// Env is extra "KEY=VALUE" entries on top of the inherited environment
	// (the tool's own no-prompt switch, e.g. GIT_TERMINAL_PROMPT=0).
	Env []string
	// InHome runs the command in the user's home folder, not in the folder
	// archmaid was started from (a tool that treats the current directory's
	// git root as a project to rewrite: gh skill update).
	InHome bool
	// OKExit lists the exit codes that count as success. Empty means {0}.
	OKExit  []int
	Timeout time.Duration
	// Label tells the Cmds of one Spec apart in the checklist (git-repos:
	// the repository's path). Empty for a Spec with one Cmd.
	Label string
	// Skip, set on a Cmd with no Argv, is a row that shows a reason and runs
	// nothing (a DMS plugin that is not a git checkout). It never fails.
	Skip string
}

// OK reports whether exit code c counts as success.
func (c Cmd) OK(code int) bool {
	if len(c.OKExit) == 0 {
		return code == 0
	}
	for _, o := range c.OKExit {
		if o == code {
			return true
		}
	}
	return false
}

// Spec is one updater.
type Spec struct {
	ID       string // stable kebab-case, never reused; keys config, logs, tests
	Title    string
	Category string

	// Detect: every rule must hold. Rules only stat, never start a process.
	Detect []Rule
	// Gate is an optional run-time check, run only when the updater is about
	// to run (never during discovery).
	Gate *Gate
	// Cmds is the fixed argv list. Build, when set, computes it from the
	// environment and config instead (Oh My Zsh's directory, git's repos).
	Cmds  []Cmd
	Build func(env DetectEnv, cfg Config) []Cmd

	Root       Root
	SudoByName bool // the tool may start sudo by name (Step.SudoByName)
	Net        bool // needs the network
	Default    bool // on when detected; false = opt-in
	Risk       Risk
	// Verified is the source the argv came from and the date it was checked.
	Verified string
	// Custom marks an entry from the user's updaters.json.
	Custom bool
	// Replaces marks a custom entry whose id is a built-in's: it runs
	// instead of that built-in, in its place (Discover).
	Replaces bool
}

// Commands returns the processes to run for s: Build's result if set, else
// Cmds. It is empty when there is nothing to do (git-repos with no repos).
func (s Spec) Commands(env DetectEnv, cfg Config) []Cmd {
	if s.Build != nil {
		return s.Build(env, cfg)
	}
	return s.Cmds
}

// Pred is a Gate's predicate. Every condition that is set must hold.
type Pred struct {
	ExitOK    bool   // the probe must exit 0
	StdoutHas string // the probe's stdout must contain this ("" = no check)
}

// Gate is a probe run just before an updater: an argv plus a predicate.
type Gate struct {
	Argv    []string
	Pred    Pred
	Timeout time.Duration // 0 means 30 s
	// Check, when set, judges the probe's stdout once Pred holds: what a
	// predicate on text cannot say (npm's global directory is the user's, a
	// version is new enough). It may stat but starts nothing.
	Check func(stdout string) (run bool, reason string)
}

// GateTimeout is the Gate probe's timeout when the Gate sets none.
const GateTimeout = 30 * time.Second

// Eval decides from the probe's exit code and stdout: run, or skip with the
// reason to show. It starts nothing (Check may stat); the engine runs the
// probe and calls it.
func (g Gate) Eval(exit int, stdout string) (run bool, reason string) {
	return g.EvalErr(exit, stdout, "")
}

// reasonLineMax is the most runes of the probe's own message a reason carries.
const reasonLineMax = 160

// EvalErr is Eval with the probe's stderr: when the probe fails (ExitOK), the
// reason gains its first non-empty line (stderr, else stdout), so that the
// tool's own words ("run pnpm setup") reach the row and the log.
func (g Gate) EvalErr(exit int, stdout, stderr string) (run bool, reason string) {
	name := strings.Join(g.Argv, " ")
	if g.Pred.ExitOK && exit != 0 {
		why := fmt.Sprintf("%q failed (exit %d)", name, exit)
		if line := firstLine(stderr); line != "" {
			return false, why + ": " + line
		}
		if line := firstLine(stdout); line != "" {
			return false, why + ": " + line
		}
		return false, why
	}
	if g.Pred.StdoutHas != "" && !strings.Contains(stdout, g.Pred.StdoutHas) {
		return false, fmt.Sprintf("%q does not mention %s", name, g.Pred.StdoutHas)
	}
	if g.Check != nil {
		return g.Check(stdout)
	}
	return true, ""
}

// ansiRe is a terminal escape: a CSI sequence, an OSC one (to BEL or ST) or a
// two-byte ESC sequence.
var ansiRe = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)?|[@-Z\\-_])`)

// firstLine is the first line of s that has text once terminal escapes and
// control characters are gone: trimmed, runs of blanks folded, capped at
// reasonLineMax runes. A program's output is untrusted: nothing that moves a
// cursor or sets a title reaches the TUI or the GUI through it.
func firstLine(s string) string {
	s = ansiRe.ReplaceAllString(s, "")
	for _, l := range strings.Split(s, "\n") {
		l = strings.Map(func(r rune) rune {
			if r == '\t' {
				return ' '
			}
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
				return -1
			}
			return r
		}, l)
		l = strings.Join(strings.Fields(l), " ")
		if l == "" {
			continue
		}
		if r := []rune(l); len(r) > reasonLineMax {
			l = string(r[:reasonLineMax-1]) + "…"
		}
		return l
	}
	return ""
}
