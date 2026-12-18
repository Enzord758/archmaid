package ui

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/Enzord758/archmaid/gui/internal/runview"
	"github.com/Enzord758/archmaid/internal/engine"
)

// rootRunning: a root step (NeedsPriv: pacman, the cleanup steps) is
// running and has its root: not one still waiting for the password or for
// polkit's dialog, where nothing runs as root yet.
func (w *Window) rootRunning() bool {
	if !w.busy || w.model.Auth != nil {
		return false
	}
	for _, r := range w.model.Rows {
		if r.State == runview.RowRunning && r.NeedsPriv && !r.Waiting {
			return true
		}
	}
	return false
}

// askRootStop asks before a Stop (quit false) or a Stop and Quit (quit
// true: the window's X) that would end a root step: stopping pacman
// mid-transaction can leave the package database locked or a package
// half-installed, and a root child of a pacman hook outlives the stop (a
// user cannot signal it). "Keep running" is the default and Escape. The
// quit's question replaces the Stop button's if that is open. If the root
// step ends while it is open (syncRootDialog) the dialog closes as "Keep
// running": the user asked to stop a step that is gone, and the next one
// was never asked about.
func (w *Window) askRootStop(quit bool) {
	if d := w.rootDialog; d != nil {
		if w.rootQuits || !quit {
			return
		}
		d.ForceClose() // the Stop button's: its response clears rootDialog
	}
	d := alertDialog(adw.NewAlertDialog("Stop while pacman is working?",
		"pacman is still working. Stopping now can leave the package database locked or a package half-installed. Wait for it to finish?"))
	d.AddResponse("keep", "Keep running")
	d.AddResponse("stop", "Stop anyway")
	d.SetResponseAppearance("stop", adw.ResponseDestructive)
	d.SetDefaultResponse("keep")
	d.SetCloseResponse("keep")
	d.ConnectResponse(func(resp string) {
		if w.rootDialog == d {
			w.rootDialog = nil
		}
		if resp != "stop" || w.closed {
			return
		}
		if quit {
			w.quitting = true
			w.closeRequest()
		} else if w.busy {
			w.send(engine.Abort{})
		}
	})
	w.rootDialog, w.rootQuits = d, quit
	d.show(w)
}

// syncRootDialog closes the root-stop confirm once no root step runs.
func (w *Window) syncRootDialog() {
	if d := w.rootDialog; d != nil && !w.rootRunning() {
		w.rootDialog = nil
		d.ForceClose()
	}
}
