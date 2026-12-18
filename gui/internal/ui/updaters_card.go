package ui

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/Enzord758/archmaid/gui/internal/settings"
	"github.com/Enzord758/archmaid/internal/updaters"
)

// The Settings page's Updaters card (#328): the user-level updaters Update
// system runs after the system packages, from internal/updaters. The list is
// the registry's discovery (stat only, on a goroutine); a switch saves
// updaters.json at once; a malformed file is shown and never written over.

type updatersCard struct {
	path string
	env  func() updaters.DetectEnv

	banner *gtk.Label // the file's error; hidden when it is fine
	rescan *gtk.Button
	body   *gtk.Box // the list, rebuilt by render

	cfg    updaters.Config
	cfgErr error
	found  []updaters.Found
	list   settings.UpdaterList

	gen    int // scans started; a result of an older one is dropped
	drawn  int // lists drawn (the harness waits on it)
	scans  int // discoveries run
	build  bool
	open   bool // "Not installed" expanded
	sw     map[string]*adw.SwitchRow
	repoRm map[string]*gtk.Button
	add    *gtk.Button
}

func (w *Window) updatersCard() gtk.Widgetter {
	u := &updatersCard{path: w.opts.UpdatersPath, env: w.opts.UpdatersEnv}
	if u.path == "" {
		u.path = updaters.DefaultConfigPath()
	}
	if u.env == nil {
		u.env = updaters.NewDetectEnv
	}
	w.set.upd = u
	u.banner = errorLabel()
	u.rescan = gtk.NewButtonWithLabel("Rescan")
	u.rescan.SetHAlign(gtk.AlignStart)
	u.rescan.SetTooltipText("Look for the tools again and re-read updaters.json")
	u.rescan.ConnectClicked(w.scanUpdaters)
	u.body = gtk.NewBox(gtk.OrientationVertical, 12)
	return card("Update system", "Updaters",
		"What Update system also updates, after the system packages. A switch saves at once. "+
			"Tools that aren't installed stay listed.",
		u.banner, u.rescan, u.body)
}

// scanUpdaters re-reads updaters.json and runs discovery, off the main loop;
// the list is drawn when it is done.
func (w *Window) scanUpdaters() {
	u := w.set.upd
	if u == nil || w.closed {
		return
	}
	u.gen++
	gen, path, env := u.gen, u.path, u.env
	u.rescan.SetSensitive(false)
	go func() {
		cfg, err := updaters.Load(path)
		found := updaters.Discover(env(), cfg)
		post(func() {
			if w.closed || gen != u.gen {
				return
			}
			u.cfg, u.cfgErr, u.found = cfg, err, found
			u.scans++
			u.list = settings.BuildUpdaterList(found)
			u.rescan.SetSensitive(true)
			w.renderUpdaters()
			w.refreshHeroPlan()
		})
	}()
}

// renderUpdaters draws the list from u.list. Every switch is insensitive
// while the file is malformed.
func (w *Window) renderUpdaters() {
	u := w.set.upd
	u.build = true
	defer func() { u.build = false }()
	for c := u.body.FirstChild(); c != nil; c = u.body.FirstChild() {
		u.body.Remove(c)
	}
	u.sw, u.repoRm, u.add = map[string]*adw.SwitchRow{}, map[string]*gtk.Button{}, nil
	locked := u.cfgErr != nil
	if locked {
		showError(u.banner, "updaters.json can't be used, so nothing here changes it: "+u.cfgErr.Error())
	} else {
		showError(u.banner, "")
	}
	for _, g := range u.list.Groups {
		h := gtk.NewLabel(g.Category)
		h.AddCSSClass("heading")
		h.SetXAlign(0)
		lb := gtk.NewListBox()
		lb.AddCSSClass("boxed-list")
		lb.SetSelectionMode(gtk.SelectionNone)
		for _, r := range g.Rows {
			lb.Append(w.updaterRow(r, locked))
		}
		u.body.Append(h)
		u.body.Append(lb)
	}
	// Always shown: git-repos counts as detected only once a repository is
	// listed, so this is where the first one is added.
	u.body.Append(w.reposBox(locked))
	if n := len(u.list.Absent); n > 0 {
		ex := adw.NewExpanderRow()
		ex.SetTitle(fmt.Sprintf("Not installed (%d)", n))
		ex.SetExpanded(u.open)
		ex.NotifyProperty("expanded", func() { u.open = ex.Expanded() })
		for _, r := range u.list.Absent {
			ar := adw.NewActionRow()
			ar.SetTitle(r.Title)
			sub := "Not installed"
			if r.ID == "git-repos" && u.cfg.GitRepos == nil {
				sub = "No repositories yet: add one below" // not "not installed": git itself may be there
			} else if r.Reason != "" {
				sub += ": " + r.Reason
			}
			ar.SetSubtitle(sub)
			ar.AddCSSClass("dim-label")
			ex.AddRow(ar)
		}
		lb := gtk.NewListBox()
		lb.AddCSSClass("boxed-list")
		lb.SetSelectionMode(gtk.SelectionNone)
		lb.Append(ex)
		u.body.Append(lb)
	}
	u.drawn++
}

func (w *Window) updaterRow(r settings.UpdaterRow, locked bool) gtk.Widgetter {
	u := w.set.upd
	row := adw.NewSwitchRow()
	row.SetTitle(r.Title)
	row.SetActive(r.Enabled)
	// The tags are the subtitle's words, not suffix labels: three tags in
	// a row are wider than a 340 px window (the Settings page's minimum).
	row.SetSubtitle(settings.RowTags(r))
	row.SetSensitive(!locked && !r.Custom)
	u.sw[r.ID] = row
	row.NotifyProperty("active", func() {
		if u.build {
			return
		}
		w.toggleUpdater(r, row)
	})
	return row
}

// toggleUpdater saves the switch. A failed save puts the switch back and
// says so; a malformed file is never written.
func (w *Window) toggleUpdater(r settings.UpdaterRow, row *adw.SwitchRow) {
	u := w.set.upd
	on := row.Active()
	// Put back from an idle, not from inside the property's own notify:
	// the row's switch is bound to it, and setting it again there loops.
	revert := func() {
		post(func() {
			u.build = true
			row.SetActive(!on)
			u.build = false
		})
	}
	if u.cfgErr != nil {
		revert()
		return
	}
	next := settings.WithToggle(u.cfg, r.ID, r.Default, on)
	if err := updaters.Save(u.path, next); err != nil {
		w.toast("Couldn't save updaters.json: " + err.Error())
		revert()
		return
	}
	u.cfg = next
	w.refreshHeroPlan()
}

// reposBox is the git-repos updater's repositories, each with Remove, and
// Add repository….
func (w *Window) reposBox(locked bool) gtk.Widgetter {
	u := w.set.upd
	box := gtk.NewBox(gtk.OrientationVertical, 8)
	h := gtk.NewLabel("Git repositories")
	h.AddCSSClass("heading")
	h.SetXAlign(0)
	box.Append(h)
	if len(u.cfg.GitRepos) > 0 {
		lb := gtk.NewListBox()
		lb.AddCSSClass("boxed-list")
		lb.SetSelectionMode(gtk.SelectionNone)
		for _, dir := range u.cfg.GitRepos {
			ar := adw.NewActionRow()
			ar.SetTitle(dir)
			ar.SetUseMarkup(false)
			rm := gtk.NewButtonFromIconName("user-trash-symbolic")
			rm.SetVAlign(gtk.AlignCenter)
			rm.SetTooltipText("Remove " + dir)
			rm.AddCSSClass("flat")
			rm.SetSensitive(!locked)
			rm.ConnectClicked(func() { w.changeRepos(settings.WithoutRepo(u.cfg, dir)) })
			u.repoRm[dir] = rm
			ar.AddSuffix(rm)
			lb.Append(ar)
		}
		box.Append(lb)
	}
	u.add = gtk.NewButtonWithLabel("Add repository…")
	u.add.SetHAlign(gtk.AlignStart)
	u.add.SetSensitive(!locked)
	u.add.ConnectClicked(w.addRepo)
	box.Append(u.add)
	return box
}

func (w *Window) addRepo() {
	start, _ := os.UserHomeDir()
	w.launcher.ChooseFolder(start, func(path string, err error) {
		u := w.set.upd
		if err != nil || path == "" || w.closed || u.cfgErr != nil {
			return
		}
		next, added := settings.WithRepo(u.cfg, filepath.Clean(path))
		if !added {
			w.toast("That repository is already in the list")
			return
		}
		w.changeRepos(next)
	})
}

// changeRepos saves next and runs discovery again, as Rescan does (the
// git-repos updater is detected only while a repository is listed, so its
// switch comes or goes with the list); a failed save leaves the list as it
// was and says why.
func (w *Window) changeRepos(next updaters.Config) {
	u := w.set.upd
	if u.cfgErr != nil {
		return
	}
	if err := updaters.Save(u.path, next); err != nil {
		w.toast("Couldn't save updaters.json: " + err.Error())
		return
	}
	u.cfg = next
	w.renderUpdaters()
	w.scanUpdaters()
}
