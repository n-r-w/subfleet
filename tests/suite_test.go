//go:build integration

package tests

import (
	"context"
	"embed"
	"fmt"
	"testing"
	"time"

	"github.com/n-r-w/itestkit"
	"github.com/stretchr/testify/require"
)

// cases contains the public API scenarios for the runtime suite.
//
//go:embed cases
var cases embed.FS

// suite owns no shared resources; every case gets its own daemon and state.
type suite struct{}

// SetupSuite returns the empty shared context.
func (suite) SetupSuite(*testing.T) (struct{}, error) { return struct{}{}, nil }

// TeardownSuite has no shared resources to close.
func (suite) TeardownSuite(*testing.T, struct{}) error { return nil }

// NewCaseHarness prepares isolated paths and fallback cleanup for a case.
func (suite) NewCaseHarness(t *testing.T, _ struct{}) *harness {
	h := &harness{
		dir: t.TempDir(), baseURL: "", cancel: nil, force: nil, served: nil, clients: nil, progress: nil, pending: nil,
		t: t, probe: nil, unowned: nil, shutdownAt: time.Time{},
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), fixtureTimeout)
		defer cancel()
		defer h.closeClients()
		require.NoError(t, h.drain(ctx))
	})
	return h
}

// caseOK identifies successful harness execution, including a verified public error response.
const caseOK = "OK"

// caseParallelism limits the number of isolated daemon fixtures running together.
const caseParallelism = 4

// status checks runner execution; HTTP and MCP errors are response values, not runner errors.
type status struct{}

// Parse accepts OK because even negative API scenarios must execute successfully.
func (status) Parse(code string) (string, error) {
	if code != caseOK {
		return "", fmt.Errorf("unsupported case status %q", code)
	}
	return code, nil
}

// Success returns the runner status for a completed case.
func (status) Success() string { return caseOK }

// FromError does not reinterpret harness errors as expected API outcomes.
func (status) FromError(error) (string, string, bool) { return "", "", false }

// TestRuntimeCases exercises the runtime through its public APIs and test-owned external fixtures.
func TestRuntimeCases(t *testing.T) {
	t.Parallel()

	// Arrange the embedded cases and the reusable operations they can call.
	if *builtDaemon == "" {
		require.NoError(t, registerPiIntentCheck())
	}
	registry := itestkit.NewMapRegistry(map[string]itestkit.Handler[*harness]{
		"Prepare":           bind(prepare),
		"Start":             bind(start),
		"Stop":              bind(stop),
		"ConnectMCP":        bind(connectMCP),
		"ListTools":         bind(listTools),
		"CallMCP":           bind(callMCP),
		"CheckMCP":          bind(checkMCP),
		"BeginMCP":          bind(beginMCP),
		"JoinMCP":           bind(joinMCP),
		"HTTP":              bind(callHTTP),
		"ProbeMarkers":      bind(probeMarkers),
		"ProbeSignal":       bind(probeSignal),
		"ExecSQLite":        bind(execSQLite),
		"ReadSQLite":        bind(readSQLite),
		"CheckSQLite":       bind(checkSQLite),
		"ObserveCredential": bind(observeCredential),
		"Verify":            bind(verify),

		"PrepareAntigravity":         bind(prepareAntigravity),
		"AntigravityProject":         bind(antigravityProject),
		"AntigravityEvidence":        bind(antigravityEvidence),
		"AntigravityNative":          bind(antigravityNative),
		"AntigravityRelease":         bind(antigravityRelease),
		"AntigravityLayout":          bind(antigravityLayout),
		"AntigravityStartupExit":     bind(antigravityStartupExit),
		"AntigravityTerminalFault":   bind(antigravityTerminalFault),
		"AntigravityLaunchAudit":     bind(antigravityLaunchAudit),
		"AntigravityArtifacts":       bind(antigravityArtifacts),
		"AntigravityRetargetProject": bind(antigravityRetargetProject),
		"AntigravityWorkspaces":      bind(antigravityWorkspaces),
		"PrepareCodex":               bind(prepareCodex),
		"CodexWorkdir":               bind(codexWorkdir),
		"CodexVersion":               bind(codexVersion),
		"SetCodexInstructions":       bind(setCodexInstructions),
		"ReadCodexInstructions":      bind(readCodexInstructions),
		"ObserveCodex":               bind(observeCodex),
		"PreparePi":                  bind(preparePi),
		"PreparePiIntent":            bind(preparePiIntent),
		"AwaitMCPProgress":           bind(awaitMCPProgress),
		"FinishMCP":                  bind(finishMCP),
		"PiGate":                     bind(makePiGate),
		"ReleasePi":                  bind(releasePi),
		"ObservePi":                  bind(observePi),
		"StartUnowned":               bind(startUnowned),
		"CheckUnowned":               bind(checkUnowned),
	})
	codec := status{}
	loaded, err := itestkit.LoadCases(cases, "cases", registry, codec)
	require.NoError(t, err)

	// Act and assert each ordered scenario using its JSONC expectations.
	itestkit.RunCases(t, loaded, suite{}, suite{}, codec, codec,
		itestkit.WithContinueOnFailure(), itestkit.WithParallelCases(), itestkit.WithParallelismLimit(caseParallelism))
}
