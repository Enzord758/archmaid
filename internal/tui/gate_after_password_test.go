package tui

import (
	"context"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/actions"
	"github.com/Enzord758/archmaid/internal/driver"
	"github.com/Enzord758/archmaid/internal/engine"
	"github.com/Enzord758/archmaid/internal/privilege"
	"github.com/Enzord758/archmaid/internal/proc"
	"github.com/Enzord758/archmaid/internal/steps"
)

// noTicketOK has no cached sudo ticket and takes any password.
type noTicketOK struct{}

func (noTicketOK) Probe(context.Context) bool { return false }
func (noTicketOK) Authenticate(context.Context, string) (string, error) {
	return "", nil
}
func (noTicketOK) Refresh(context.Context) {}
func (noTicketOK) Command(argv []string, needsPriv bool) proc.Spec {
	return privilege.Sudo{}.Command(argv, needsPriv)
}

// #332: with no sudo ticket the TUI went from the password straight into the
// run: its popup does not show the gate's question, so "Update the system?"
// was never asked. The confirm now follows the password, as with a ticket.
func TestGateIsAskedAfterThePasswordWithoutATicket(t *testing.T) {
	driverReports.Flush(io.Discard)
	defer driverReports.Flush(io.Discard)
	gated := actions.Action{ID: "gated", Label: "Gated", Gate: "Do the gated thing?",
		Steps: func(actions.Env) []steps.Step {
			return []steps.Step{{ID: "p", Title: "Rooting…", LogLabel: "p", Argv: []string{"true"}, NeedsPriv: true}}
		}}
	old := actions.Menu
	actions.Menu = append(slices.Clone(old), gated)
	t.Cleanup(func() { actions.Menu = old })

	d := driver.New(engine.New(EngineOptions(false, actionEnv())), driver.Deps{
		Priv: noTicketOK{}, Log: logs(), Report: driverReports.Add,
		Faillock: func() engine.FaillockRead { return engine.FaillockRead{} },
	})
	defer d.Close()
	m := fixedModel()
	m.eng = newEngineState(d)
	pump := func(what string, done func(model) bool) {
		t.Helper()
		timeout := time.After(3 * time.Second)
		for !done(m) {
			select {
			case ev := <-d.Events():
				m = update(m, engineEventsMsg{evs: []engine.Event{ev}})
			case <-timeout:
				t.Fatalf("waiting for %s: screen %d", what, m.screen)
			}
		}
	}
	d.Send(engine.Start{Action: gated.ID})
	pump("the password prompt", func(m model) bool { return m.screen == screenPassword })
	m = update(m, key("pw"))
	m = update(m, key("enter"))
	pump("the confirm", func(m model) bool {
		return m.screen == screenConfirm || m.screen == screenRunning || m.screen == screenSummary
	})
	if m.screen != screenConfirm || m.confirmMsg != "Do the gated thing?" || !m.gateActive {
		t.Fatalf("after the password: screen %d, confirm %q; want the gate's confirm", m.screen, m.confirmMsg)
	}
	m = update(m, key("n"))
	m = update(m, key("enter"))
	pump("the menu", func(m model) bool { return m.screen == screenMenu })
}
