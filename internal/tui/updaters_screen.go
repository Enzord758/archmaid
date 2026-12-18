package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Enzord758/archmaid/internal/sanitize"
	"github.com/Enzord758/archmaid/internal/updaters"
)

// The Updaters screen (#327): which of the updaters that run after the system
// update (internal/updaters) are on. One row per detected updater, grouped by
// category, each with its on/off state, a risk tag, "asks polkit" for the ones
// whose tool asks polkit itself and "custom" for the user's own entries (those
// are read only here: they are edited in updaters.json). Updaters whose tool
// isn't installed sit in a collapsed "Not installed (N)" group, with the
// reason. The Git repositories updater's list is edited here (add by typed
// path, remove). "r" rescans the machine, "s" saves with updaters.Save; a
// config that can't be read is shown as the error it is and nothing is
// written over it.

// idUpdaters is the menu entry's ID (the TUI's own, like idHeld).
const idUpdaters = "updaters"

// Seams: tests give their own config path and machine.
var (
	updatersPath   = updaters.DefaultConfigPath
	updatersDetect = updaters.NewDetectEnv
)

type upKind int

const (
	upUpdater  upKind = iota // a detected updater: space toggles it
	upRepoHdr                // the Git repositories heading: enter adds one
	upRepo                   // a git repository: x removes it
	upMissing                // the "Not installed (N)" header: enter folds it
	upNotFound               // one not installed updater (shown when unfolded)
)

type upRow struct {
	kind  upKind
	found updaters.Found // upUpdater, upNotFound
	repo  string         // upRepo
}

type updatersState struct {
	cfg     updaters.Config
	err     error // the config could not be read: nothing is editable or saved
	found   []updaters.Found
	rows    []upRow
	cursor  int
	open    bool   // "Not installed" unfolded
	adding  bool   // typing a repository path
	input   string // the path typed so far
	notice  string // the last save or refusal
	dirty   bool   // cfg differs from the file
	scanned bool
}

// openUpdaters loads the config and scans the machine.
func (m model) openUpdaters() (tea.Model, tea.Cmd) {
	u := updatersState{}
	u.cfg, u.err = updaters.Load(updatersPath())
	u.rescan()
	m.updaters = u
	m.screen = screenUpdaters
	return m, nil
}

// rescan runs discovery again (a tool installed a minute ago shows up) and
// rebuilds the rows, keeping the cursor on the same place when it can.
func (u *updatersState) rescan() {
	u.found = nil
	if u.err == nil {
		u.found = updaters.Discover(updatersDetect(), u.cfg)
	}
	u.scanned = true
	u.rebuild()
}

func (u *updatersState) rebuild() {
	u.rows = u.rows[:0]
	var missing []updaters.Found
	for _, f := range u.found {
		if !f.Detected {
			if f.Spec.ID == "git-repos" {
				continue // its rows are the repositories section
			}
			missing = append(missing, f)
			continue
		}
		u.rows = append(u.rows, upRow{kind: upUpdater, found: f})
	}
	u.sortByCategory()
	// The repositories git-repos pulls: always there, so the first one can be
	// added (the git-repos updater itself is only found once one is listed).
	u.rows = append(u.rows, upRow{kind: upRepoHdr})
	for _, r := range u.cfg.GitRepos {
		u.rows = append(u.rows, upRow{kind: upRepo, repo: r})
	}
	if len(missing) > 0 {
		u.rows = append(u.rows, upRow{kind: upMissing})
		if u.open {
			for _, f := range missing {
				u.rows = append(u.rows, upRow{kind: upNotFound, found: f})
			}
		}
	}
	u.cursor = max(min(u.cursor, len(u.rows)-1), 0)
}

// sortByCategory groups the detected rows by category, in the order the
// categories first appear, keeping the registry's order inside a group.
func (u *updatersState) sortByCategory() {
	var order []string
	groups := map[string][]upRow{}
	for _, r := range u.rows {
		c := r.found.Spec.Category
		if _, ok := groups[c]; !ok {
			order = append(order, c)
		}
		groups[c] = append(groups[c], r)
	}
	u.rows = u.rows[:0:0]
	for _, c := range order {
		u.rows = append(u.rows, groups[c]...)
	}
}

func (u *updatersState) cur() (upRow, bool) {
	if u.cursor < 0 || u.cursor >= len(u.rows) {
		return upRow{}, false
	}
	return u.rows[u.cursor], true
}

// toggle flips the updater under the cursor in the config: the opt-out list
// for one that is on by default, the opt-in list for one that is not. Custom
// updaters are read only.
func (u *updatersState) toggle(f updaters.Found) {
	if f.Spec.Custom {
		u.notice = "Custom updaters are edited in updaters.json."
		return
	}
	on := !f.Enabled
	id := f.Spec.ID
	if f.Spec.Default {
		u.cfg.Disabled = without(u.cfg.Disabled, id)
		if !on {
			u.cfg.Disabled = append(u.cfg.Disabled, id)
		}
	} else {
		u.cfg.Enabled = without(u.cfg.Enabled, id)
		if on {
			u.cfg.Enabled = append(u.cfg.Enabled, id)
		}
	}
	u.dirty, u.notice = true, ""
	u.rescan()
}

func without(l []string, id string) []string {
	var out []string
	for _, s := range l {
		if s != id {
			out = append(out, s)
		}
	}
	return out
}

// addRepo adds the typed path to the git-repos list when the config stays
// valid with it (absolute or ~/..., no duplicate).
func (u *updatersState) addRepo(p string) {
	p = strings.TrimSpace(p)
	if p == "" {
		return
	}
	for _, r := range u.cfg.GitRepos {
		if r == p {
			u.notice = p + " is already listed."
			return
		}
	}
	next := u.cfg
	next.GitRepos = append(append([]string(nil), u.cfg.GitRepos...), p)
	if err := next.Validate(); err != nil {
		u.notice = "Not added: " + sanitize.Field(err.Error(), 120)
		return
	}
	u.cfg, u.dirty, u.notice = next, true, ""
	u.rescan()
}

func (u *updatersState) removeRepo(p string) {
	next := u.cfg
	next.GitRepos = without(u.cfg.GitRepos, p)
	u.cfg, u.dirty, u.notice = next, true, ""
	u.rescan()
}

func (u *updatersState) save() {
	if u.err != nil {
		u.notice = "Nothing saved: fix updaters.json first."
		return
	}
	if err := updaters.Save(updatersPath(), u.cfg); err != nil {
		u.notice = "Not saved: " + sanitize.Field(err.Error(), 160)
		return
	}
	u.dirty, u.notice = false, "Saved."
}

func (m model) updatersKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	u := m.updaters
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}
	if u.adding {
		switch msg.Type {
		case tea.KeyEsc:
			u.adding, u.input = false, ""
		case tea.KeyEnter:
			u.adding = false
			u.addRepo(u.input)
			u.input = ""
		case tea.KeyBackspace:
			if r := []rune(u.input); len(r) > 0 {
				u.input = string(r[:len(r)-1])
			}
		case tea.KeySpace:
			u.input += " "
		case tea.KeyRunes:
			u.input += sanitize.Field(string(msg.Runes), 256)
		}
		m.updaters = u
		return m, nil
	}
	switch msg.String() {
	case "esc", "q":
		m.screen = screenMenu
		return m, nil
	case "up", "k":
		if u.cursor > 0 {
			u.cursor--
		}
	case "down", "j":
		if u.cursor < len(u.rows)-1 {
			u.cursor++
		}
	case "r":
		u.notice = ""
		if u.err != nil {
			u.cfg, u.err = updaters.Load(updatersPath())
		}
		u.rescan()
		if u.err == nil {
			u.notice = "Scanned again."
		}
	case "s":
		u.save()
	case "a":
		if u.err == nil {
			u.adding, u.input, u.notice = true, "", ""
		}
	case "x", "d", "delete":
		if r, ok := u.cur(); ok && r.kind == upRepo {
			u.removeRepo(r.repo)
		}
	case " ", "enter":
		if r, ok := u.cur(); ok {
			switch r.kind {
			case upUpdater:
				u.toggle(r.found)
			case upRepoHdr:
				u.adding, u.input, u.notice = true, "", ""
			case upMissing:
				u.open = !u.open
				u.rebuild()
			}
		}
	}
	m.updaters = u
	return m, nil
}

func (m model) viewUpdaters() string {
	u := m.updaters
	w := m.healthWidth()
	var b strings.Builder
	b.WriteString(m.header() + "\n")
	title := "Updaters"
	if u.dirty {
		title += "  (unsaved)"
	}
	b.WriteString(titleStyle.Render(title) + statusStyle.Render("  run after Update system and Full Cleanup") + "\n\n")
	if u.err != nil {
		b.WriteString(stepFailStyle.Width(w).Render("updaters.json is invalid: "+sanitize.Field(strings.ReplaceAll(u.err.Error(), updatersPath(), "updaters.json"), 300)) + "\n\n")
		b.WriteString(statusStyle.Width(w).Render("The updaters are skipped until it is fixed, and nothing here is written over it. Fix the file, then press r.") + "\n")
		b.WriteString("\n" + hintStyle.Render("r reload · esc back"))
		return b.String()
	}
	cat := ""
	for i, r := range u.rows {
		cursor, style := "  ", itemStyle
		if i == u.cursor {
			cursor, style = cursorStyle.Render("➤ "), selectedStyle
		}
		switch r.kind {
		case upUpdater:
			s := r.found.Spec
			if s.Category != cat {
				cat = s.Category
				b.WriteString(titleStyle.Render(cat) + "\n")
			}
			box := "[ ]"
			if r.found.Enabled {
				box = "[x]"
			}
			b.WriteString(cursor + style.Render(box+" "+s.Title) + tags(r.found) + "\n")
		case upRepoHdr:
			note := "  none yet"
			if len(u.cfg.GitRepos) > 0 {
				note = ""
			}
			b.WriteString("\n" + cursor + style.Render("Repositories to pull") + statusStyle.Render(note+"  a add · x remove") + "\n")
		case upRepo:
			b.WriteString(cursor + style.Render("    "+sanitize.Field(r.repo, 80)) + "\n")
		case upMissing:
			n := 0
			for _, f := range u.found {
				if !f.Detected {
					n++
				}
			}
			fold := "▸"
			if u.open {
				fold = "▾"
			}
			b.WriteString("\n" + cursor + style.Render(fmt.Sprintf("%s Not installed (%d)", fold, n)) + "\n")
		case upNotFound:
			b.WriteString(cursor + stepSkipStyle.Render("    "+r.found.Spec.Title) + statusStyle.Render("  "+sanitize.Field(r.found.Reason, 80)) + "\n")
		}
	}
	if len(u.rows) == 0 {
		b.WriteString(statusStyle.Render("Nothing found.") + "\n")
	}
	if u.adding {
		b.WriteString("\n" + lipgloss.NewStyle().Render("Repository path: "+u.input+"▏") + "\n")
		b.WriteString(hintStyle.Render("enter add · esc cancel (absolute, or ~/...)"))
		return b.String()
	}
	if u.notice != "" {
		b.WriteString("\n" + noteStyle.Width(w).Render(u.notice) + "\n")
	}
	b.WriteString("\n" + hintStyle.Render("↑/↓ move · space on/off · a add repo · x remove repo · r rescan · s save · esc back"))
	return b.String()
}

// tags are the row's risk tag and its notes.
func tags(f updaters.Found) string {
	s := f.Spec
	out := "  " + riskStyle(s.Risk).Render("["+string(s.Risk)+"]")
	if s.Root == updaters.RootPolkit {
		out += stepSkipStyle.Render(" asks polkit")
	}
	if s.Custom {
		out += stepSkipStyle.Render(" custom")
		if s.Replaces {
			out += stepSkipStyle.Render(" replaces built-in")
		}
	}
	return out
}

func riskStyle(r updaters.Risk) lipgloss.Style {
	switch r {
	case updaters.RiskHigh:
		return stepFailStyle
	case updaters.RiskMedium:
		return noteStyle
	}
	return stepOKStyle
}
