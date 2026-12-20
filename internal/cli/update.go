package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Enzord758/archmaid/internal/installed"
	"github.com/Enzord758/archmaid/internal/logstore"
	"github.com/Enzord758/archmaid/internal/sanitize"
)

// UpdateTimeout is how long --update waits for the check.
const UpdateTimeout = 120 * time.Second

// UpdateOptions configure Update. The zero value is the real thing.
type UpdateOptions struct {
	// Script is the update check; "" is installed.UpdatesScript.
	Script string
	// StateDir is the folder of updates-cache.json ("" is archmaid's).
	StateDir string
	// Timeout is how long to wait for the script; 0 is UpdateTimeout.
	Timeout time.Duration
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

var (
	updNameRE = regexp.MustCompile(`^[A-Za-z0-9@._+-]{1,64}$`)
	updVerRE  = regexp.MustCompile(`^[A-Za-z0-9._+:~-]{1,48}$`)
)

// maxUpdatesCache caps what is read of the cache (it holds at most 200
// entries).
const maxUpdatesCache = 1 << 20

// Update is --update, like apt update + apt list --upgradable: it runs the
// widget's update check (a script that runs as the user: checkupdates syncs
// a temporary database of its own, and the AUR helper only queries) and
// prints what it found. It installs nothing and never syncs the system's
// package database (a sync without an upgrade is Arch's partial-upgrade
// trap, and needs root). It needs no terminal. The exit code is 0 when the
// check worked, with or without updates, and 1 when it did not.
func Update(w, errw io.Writer, o UpdateOptions) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(errw, "archmaid: --update: "+format+"\n", a...)
		return ExitFailed
	}
	script := cmp.Or(o.Script, installed.UpdatesScript)
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = UpdateTimeout
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	root := logstore.New(logstore.Options{Dir: o.StateDir}).Root()
	if root == "" {
		return fail("no state folder to read the result from")
	}
	if fi, err := os.Stat(script); err != nil || fi.IsDir() {
		return fail("the update check isn't installed (%s)", script)
	}
	started := now()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, script)
	// The script shares archmaid's session like every child (TestNoSetsid):
	// on a timeout only it is killed, and WaitDelay lets go of the pipes a
	// straggling child (checkupdates) still holds.
	cmd.WaitDelay = 2 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &limitBuf{b: &stderr, max: 4096}
	fmt.Fprintln(w, "Checking for updates (repositories and AUR)…")
	err := cmd.Run()
	if ctx.Err() != nil {
		// Only the script was killed: what it started (checkupdates, which
		// syncs a temporary database of its own, or the AUR helper's query)
		// may run on until it ends by itself. It changes nothing on the
		// system and, with the script gone, writes no result.
		return fail("the check took longer than %s and was stopped; a checkupdates or AUR query it started "+
			"may still be running and ends on its own (it changes nothing on the system)", timeout)
	}
	if err != nil {
		reason := lastLine(stderr.String())
		if reason == "" {
			reason = err.Error()
		}
		return fail("the check failed: %s", reason)
	}

	b, err := readCapped(filepath.Join(root, "updates-cache.json"))
	if err != nil {
		return fail("the check ran but its result can't be read: %v", err)
	}
	var raw struct {
		Count   *int   `json:"count"`
		Repo    *int   `json:"repo"`
		AUR     *int   `json:"aur"`
		Held    *int   `json:"aur_held"`
		Checked string `json:"checked"`
		Pkgs    []struct {
			Name string `json:"name"`
			From string `json:"from"`
			To   string `json:"to"`
			Src  string `json:"src"`
			Held bool   `json:"held"`
			Age  string `json:"age"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return fail("the check ran but its result is not valid: %v", err)
	}
	checked, err := time.Parse(time.RFC3339, raw.Checked)
	if err != nil || checked.Before(started.Truncate(time.Second)) {
		return fail("the check ran but did not write a fresh result (it is from %s); not showing it", orUnknown(raw.Checked))
	}

	var repo, aur [][3]string
	var heldMark []string
	shown := 0
	for _, p := range raw.Pkgs {
		if !updNameRE.MatchString(p.Name) || !updVerRE.MatchString(p.From) || !updVerRE.MatchString(p.To) {
			continue
		}
		shown++
		e := [3]string{p.Name, p.From, p.To}
		switch p.Src {
		case "repo":
			repo = append(repo, e)
		case "aur":
			aur = append(aur, e)
			mark := ""
			if p.Held {
				mark = "held: younger than yay's cooldown"
				if updAgeRE.MatchString(p.Age) {
					mark += " (" + p.Age + " old)"
				} else {
					mark += " (age unknown)"
				}
			}
			heldMark = append(heldMark, mark)
		}
	}
	if len(repo) > 0 {
		fmt.Fprintf(w, "\nRepository updates (%d):\n", len(repo))
		for _, e := range repo {
			fmt.Fprintf(w, "  %s %s -> %s\n", e[0], e[1], e[2])
		}
	}
	if len(aur) > 0 {
		fmt.Fprintf(w, "\nAUR updates (%d):\n", len(aur))
		for i, e := range aur {
			line := fmt.Sprintf("  %s %s -> %s", e[0], e[1], e[2])
			if heldMark[i] != "" {
				line += "  [" + heldMark[i] + "]"
			}
			fmt.Fprintln(w, line)
		}
	}
	fmt.Fprintln(w)
	nRepo, nAUR, nHeld := intOr(raw.Repo, len(repo)), intOr(raw.AUR, countHeld(heldMark, false)), intOr(raw.Held, countHeld(heldMark, true))
	total := intOr(raw.Count, nRepo+nAUR)
	switch {
	case total == 0 && nHeld == 0:
		fmt.Fprintln(w, "No updates available.")
	case total == 0:
		fmt.Fprintf(w, "No updates to install now; %d AUR update(s) held back.\n", nHeld)
	default:
		held := ""
		if nHeld > 0 {
			held = fmt.Sprintf("; %d more AUR held back", nHeld)
		}
		fmt.Fprintf(w, "%d update(s) available: %d repository, %d AUR%s.\n", total, nRepo, nAUR, held)
	}
	if raw.AUR == nil {
		fmt.Fprintln(w, "The AUR was not checked (no AUR helper, or its check failed).")
	}
	if n := nRepo + nAUR + nHeld - shown; n > 0 && shown < nRepo+nAUR+nHeld {
		fmt.Fprintf(w, "(%d more not listed.)\n", n)
	}
	fmt.Fprintln(w, "Nothing was installed. \"archmaid --upgrade\" updates the system. Flatpak, npm and the other updaters are not checked.")
	return ExitOK
}

var updAgeRE = regexp.MustCompile(`^[0-9]+[dhms]([0-9]+[dhms])*$`)

func countHeld(marks []string, held bool) int {
	n := 0
	for _, m := range marks {
		if (m != "") == held {
			n++
		}
	}
	return n
}

func intOr(p *int, d int) int {
	if p == nil {
		return d
	}
	return *p
}

func orUnknown(s string) string {
	if s == "" {
		return "an unknown time"
	}
	return sanitize.String(s, sanitize.Plain)
}

func lastLine(s string) string {
	s = sanitize.String(strings.TrimSpace(s), sanitize.Plain)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}

func readCapped(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxUpdatesCache))
}

// limitBuf keeps the first max bytes written.
type limitBuf struct {
	b   *bytes.Buffer
	max int
}

func (l *limitBuf) Write(p []byte) (int, error) {
	if room := l.max - l.b.Len(); room > 0 {
		l.b.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
