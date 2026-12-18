package settings

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/Enzord758/archmaid/internal/updaters"
)

// The Updaters card's model (task #328): what the list shows, and how a
// switch or a repository changes updaters.json. Pure data: the page owns
// the widgets, the file and the discovery.

// UpdaterRow is one updater in the list.
type UpdaterRow struct {
	ID, Title, Category string
	Risk                string // "low", "medium", "high"
	Detected, Enabled   bool
	Default             bool   // on when detected, unless switched off
	Polkit              bool   // Root Polkit: the tool asks polkit itself
	Custom              bool   // from updaters.json: shown read-only
	Replaces            bool   // a custom entry that stands in for the built-in of its id
	Reason              string // why it is not installed ("" when it is)
}

// UpdaterGroup is one category's rows.
type UpdaterGroup struct {
	Category string
	Rows     []UpdaterRow
}

// UpdaterList is the discovered updaters as the page shows them: the
// detected ones by category (registry order), and the not installed ones in
// their own group, never dropped.
type UpdaterList struct {
	Groups []UpdaterGroup
	Absent []UpdaterRow
}

// BuildUpdaterList groups found.
func BuildUpdaterList(found []updaters.Found) UpdaterList {
	var l UpdaterList
	for _, f := range found {
		r := UpdaterRow{
			ID: f.Spec.ID, Title: f.Spec.Title, Category: f.Spec.Category, Risk: string(f.Spec.Risk),
			Detected: f.Detected, Enabled: f.Enabled, Default: f.Spec.Default, Polkit: f.Spec.Root == updaters.RootPolkit,
			Custom: f.Spec.Custom, Replaces: f.Spec.Replaces, Reason: f.Reason,
		}
		if !f.Detected {
			l.Absent = append(l.Absent, r)
			continue
		}
		i := slices.IndexFunc(l.Groups, func(g UpdaterGroup) bool { return g.Category == r.Category })
		if i < 0 {
			l.Groups = append(l.Groups, UpdaterGroup{Category: r.Category})
			i = len(l.Groups) - 1
		}
		l.Groups[i].Rows = append(l.Groups[i].Rows, r)
	}
	return l
}

// WithToggle is cfg with updater id switched on or off. defaultOn is the
// updater's own default: a default-on one is switched off by listing it in
// Disabled, an opt-in one is switched on by listing it in Enabled. The other
// list never keeps the id.
func WithToggle(cfg updaters.Config, id string, defaultOn, on bool) updaters.Config {
	out := cfg
	out.Disabled = without(cfg.Disabled, id)
	out.Enabled = without(cfg.Enabled, id)
	switch {
	case defaultOn && !on:
		out.Disabled = append(out.Disabled, id)
	case !defaultOn && on:
		out.Enabled = append(out.Enabled, id)
	}
	return out
}

func without(ids []string, id string) []string {
	var out []string
	for _, x := range ids {
		if x != id {
			out = append(out, x)
		}
	}
	return out
}

// WithRepo is cfg with the repository dir added (false when it already is
// there). dir must be absolute.
func WithRepo(cfg updaters.Config, dir string) (updaters.Config, bool) {
	dir = filepath.Clean(dir)
	if slices.Contains(cfg.GitRepos, dir) {
		return cfg, false
	}
	out := cfg
	out.GitRepos = append(slices.Clone(cfg.GitRepos), dir)
	return out, true
}

// WithoutRepo is cfg without the repository dir.
func WithoutRepo(cfg updaters.Config, dir string) updaters.Config {
	out := cfg
	out.GitRepos = without(cfg.GitRepos, dir)
	return out
}

// RiskText is a risk tag's text.
func RiskText(risk string) string {
	if risk == "" {
		return ""
	}
	return strings.ToLower(risk) + " risk"
}

// RowTags is a detected row's tags as one line: "custom", "asks polkit" for
// a tool that asks polkit itself, and the risk.
func RowTags(r UpdaterRow) string {
	var t []string
	if r.Custom {
		t = append(t, "custom")
		if r.Replaces {
			t = append(t, "replaces built-in")
		}
	}
	if r.Polkit {
		t = append(t, "asks polkit")
	}
	if r.Risk != "" {
		t = append(t, RiskText(r.Risk))
	}
	return strings.Join(t, " · ")
}
