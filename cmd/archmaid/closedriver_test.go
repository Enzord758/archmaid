package main

import (
	"strings"
	"testing"
	"time"
)

// slowClose is a Driver whose Close takes d: a stopped step winding down.
type slowClose struct{ d time.Duration }

func (s slowClose) Close() { time.Sleep(s.d) }

// TestCloseDriverSaysWhyItWaits (#354): a Close that takes longer than the
// notice delay (a stopped step's sudo still winding down, up to ~22 s since
// #352) is announced once on the terminal; a quick one prints nothing.
func TestCloseDriverSaysWhyItWaits(t *testing.T) {
	var slow safeBuf
	closeDriver(slowClose{300 * time.Millisecond}, &slow, 20*time.Millisecond)
	if got := slow.String(); strings.Count(got, "waiting for the stopped step to end") != 1 {
		t.Fatalf("a slow Close printed %q, want the one waiting line", got)
	}
	if strings.Contains(slow.String(), "pacman") {
		t.Fatalf("the notice %q names pacman: a stop at a password prompt has none involved", slow.String())
	}
	var quick safeBuf
	closeDriver(slowClose{0}, &quick, time.Minute)
	if got := quick.String(); got != "" {
		t.Fatalf("a quick Close printed %q, want nothing", got)
	}
}
