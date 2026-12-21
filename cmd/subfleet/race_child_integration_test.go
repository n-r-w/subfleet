//go:build integration

package main

import "os"

const (
	// raceEnv selects race detector settings for an individual child process.
	raceEnv = "GORACE"
	// raceExitOption removes the race detector's default delay after the child exits.
	raceExitOption = "atexit_sleep_ms=0"
	// raceChildShell sets the option in peer scripts without dropping inherited race settings.
	raceChildShell = `export GORACE="${GORACE:+$GORACE }` + raceExitOption + `"` + "\n"
)

// raceChildEnv preserves inherited settings and disables the exit sleep for a race-instrumented CLI child.
func raceChildEnv() string {
	return raceEnv + "=" + os.Getenv(raceEnv) + " " + raceExitOption
}
