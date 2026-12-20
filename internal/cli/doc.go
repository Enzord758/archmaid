// Package cli is archmaid's line-based front end: one menu action run
// straight in the terminal on an engine.Driver, with no TUI. It prints the
// plan, asks each question on one line ([y/N], a numbered pick list, a
// password read without echo), streams the steps' output and ends with the
// run summary and an exit code (0 ok, 1 a step failed, 130 aborted).
//
// Run starts no process itself (the Driver does) and reads only the run logs,
// to name the run's folder. Log (--log) only reads them. Update (--update)
// runs the widget's update check script as the user and prints its result.
// The package must not import internal/tui or charmbracelet
// (scripts/check.sh, layering): the TUI and this package are two front ends
// of the same engine.
package cli
