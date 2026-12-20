package termhost

import (
	"time"

	"github.com/Enzord758/archmaid/internal/driver"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/report"
)

// NewDriver builds the Driver the binary runs on: internal/driver around s,
// on the sudo path. Call it on main's goroutine before the front end starts,
// after StartAskpass (Privileged reads its wrapper) and the settings.
// askpass is the askpass Server's requests, nil when it isn't wired up; the
// Driver verifies each against the running step's child and gives the
// prompt its Requester.
func (h *Host) NewDriver(s *engine.Session, askpass <-chan *privilege.Request) engine.Driver {
	return driver.New(s, h.DriverDeps(askpass))
}

// DriverDeps is driver.Deps as a terminal front end wires them: sudo with the
// askpass Server's wrapper (Privileged; SUDO_ASKPASS only on NeedsPriv
// steps), the log store, the kill grace and pipe wait, the Server's requests,
// the audit prefetch, the Host's Reports as the error log, the widget's
// update count refresh and the run report's config. Same goroutine rules as
// NewDriver.
func (h *Host) DriverDeps(askpass <-chan *privilege.Request) driver.Deps {
	s := h.Settings()
	grace, wait := s.KillGrace, s.WaitDelay
	if grace == 0 {
		grace = 5 * time.Second
	}
	if wait == 0 {
		wait = 2 * time.Second
	}
	refresh := h.opts.RefreshUpdates
	if refresh == nil {
		refresh = driver.RefreshUpdates
	}
	rr := h.opts.RunReport
	if rr == nil {
		rr = report.DefaultConfig
	}
	return driver.Deps{
		Priv: h.Privileged(), Log: h.Logs(),
		KillGrace: grace, WaitDelay: wait,
		Askpass:  askpass,
		Prefetch: h.Prefetch,
		Report:   h.reports.Add,
		// The widget's update count, refreshed after a system update run.
		RefreshUpdates: refresh,
		// The run report: package changes, space freed, what needs the
		// user (internal/report), for the summary and last-run.json.
		RunReport: rr(),
	}
}

// Reports is the Host's error log: what the Driver reports that no Event
// carries (a log write that failed, a hook's error, a recovered panic), and
// what HoldTerminal could not do. Finish prints it once the front end has
// ended.
func (h *Host) Reports() *Reports { return &h.reports }
