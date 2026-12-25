//go:build integration

package tests

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/n-r-w/itestkit"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/testutil/sqliteseed"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/acp"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/antigravity"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/catalog"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/codex"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/pi"
	"github.com/n-r-w/subfleet/tests/internal/harness"
	"github.com/n-r-w/subfleet/tests/internal/mcp"
	"github.com/n-r-w/subfleet/tests/internal/operator"
)

// cases contains the public API scenarios for the runtime suite.
//
//go:embed cases
var cases embed.FS

// assignment exercises the same public behavior with each controlled backend.
//
//go:embed fixtures/assignment.jsonc
var assignment string

// coldResume exercises both commit orders with the same SQLite and Pi gates.
//
//go:embed fixtures/cold_resume.jsonc
var coldResume string

// suite shares a closed database seed; every case gets its own daemon and copy of state.
type suite struct{}

// SetupSuite migrates one state directory for the suite's lifetime.
func (suite) SetupSuite(t *testing.T) (string, error) {
	seed := t.TempDir()
	return seed, sqliteseed.Create(t.Context(), seed)
}

// TeardownSuite leaves removal of the seed directory to testing.T.
func (suite) TeardownSuite(*testing.T, string) error { return nil }

// NewCaseHarness seeds private state once, before the case can start or restart the daemon.
func (suite) NewCaseHarness(t *testing.T, seed string) *runtimeCase {
	h := newRuntimeCase(t, *harness.BuiltDaemon)
	require.NoError(t, sqliteseed.Copy(h.daemon.StateDir(), seed))
	return h
}

// caseOK identifies successful harness execution, including a verified public error response.
const caseOK = "OK"

// caseParallelism bounds concurrency so long-lived SSE scenarios stay within their race-test deadlines.
const caseParallelism = 8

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

// clientBinary keeps a single lazy build alive for all test consumers.
var clientBinary func(context.Context) (harness.ClientExecutable, error)

// TestMain owns the shared client directory and registers fixture dependencies before tests run.
func TestMain(m *testing.M) {
	flag.Parse()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	if *harness.BuiltDaemon == "" {
		if err := pi.RegisterChecks(); err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "register Pi SQLite functions: %v\n", err)
			os.Exit(1)
		}
	}
	dir, err := os.MkdirTemp("", "subfleet-client-*")
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "create client fixture directory: %v\n", err)
		os.Exit(1)
	}
	clientBinary = harness.ClientBinary(dir, *harness.BuiltDaemon)
	code := m.Run()
	if err := os.RemoveAll(dir); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "remove client fixture directory: %v\n", err)
		code = 1
	}
	os.Exit(code)
}

// assignmentCases binds the shared assignment scenario to each native peer.
func assignmentCases() fstest.MapFS {
	variants := fstest.MapFS{}
	for _, peer := range []struct{ fixture, install, workspace, request string }{
		{"pi", "PreparePi", "PiGate", `{"before_ack":"control"}`},
		{"acp_generic", "PrepareACP", "ACPWorkdir", `{"scenario":"standard"}`},
		{"codex", "PrepareCodex", "CodexWorkdir", `{"scenario":"workspace"}`},
		{"antigravity", "PrepareAntigravity", "AntigravityProject", "{}"},
	} {
		const prepare = `{"id":"base","kind":"prepare","handler":"Prepare","request":{"fixture":"%s"}},`
		base := fmt.Sprintf(prepare, peer.fixture)
		role, expanded := "  worker:", "  worker:"
		command := "/fixture native turn"
		commandRun, commandGuidance := `{"$absent":true}`, `{"$absent":true}`
		activation, other := "fresh-input", "fresh-command"
		otherRun := commandRun
		switch peer.fixture {
		case "codex":
			commandRun, commandGuidance = `"{{steps.input-one.response.activation.run_id}}"`, `{"$not_empty":true}`
			activation, other = other, activation
			otherRun = `"{{steps.fresh-command.response.activation.run_id}}"`
		case "antigravity":
			command = "/help native turn"
			base = "" // PrepareAntigravity writes the configuration with its private socket.
		case "pi":
			role = "  worker: {backend: fixture, description: Test role}"
			expanded += `\n    backend: fixture\n    description: Test role`
		}
		data := strings.NewReplacer(
			"$fixture", peer.fixture, `"$base",`, base, "$install", peer.install,
			"$workspace", peer.workspace, `"$request"`, peer.request, "$role", role, "$expanded", expanded,
			`"$commandRun"`, commandRun, `"$commandGuidance"`, commandGuidance, "$command", command,
			"$activation", activation, `"$otherRun"`, otherRun, "$other", other,
		).Replace(assignment)
		variants[peer.fixture+".jsonc"] = &fstest.MapFile{
			Data:    []byte(data),
			Mode:    0,
			ModTime: time.Time{},
			Sys:     nil,
		}
	}
	return variants
}

// coldResumeCases places the workflow commit on either side of the first execution write.
func coldResumeCases() fstest.MapFS {
	variants := fstest.MapFS{}
	for _, order := range []struct{ gate, first, second, index string }{
		{"workflow-first", "workflow", "launch_bound", "0"},
		{"binding-first", "launch_bound", "workflow", "1"},
	} {
		data := strings.NewReplacer(
			"$order", order.gate, "$first", order.first, "$second", order.second, "$index", order.index,
		).Replace(coldResume)
		variants[order.gate+".jsonc"] = &fstest.MapFile{
			Data:    []byte(data),
			Mode:    0,
			ModTime: time.Time{},
			Sys:     nil,
		}
	}
	return variants
}

// TestRuntimeCases exercises the runtime through its public APIs and test-owned external fixtures.
func TestRuntimeCases(t *testing.T) {
	t.Parallel()

	// Arrange the embedded cases and the reusable operations they can call.
	daemon := func(h *runtimeCase) *harness.Daemon { return h.daemon }
	clients := func(h *runtimeCase) *mcp.Clients { return h.clients }
	history := func(h *runtimeCase) *operator.Streams { return h.streams }
	catalogFixture := func(h *runtimeCase) *catalog.Fixture { return h.catalog }
	piFixture := func(h *runtimeCase) *pi.Fixture { return h.pi }
	codexFixture := func(h *runtimeCase) *codex.Fixture { return h.codex }
	agyFixture := func(h *runtimeCase) *antigravity.Fixture { return h.antigravity }
	acpFixture := func(h *runtimeCase) *acp.Fixture { return h.acp }
	binary := func() (harness.ClientExecutable, error) { return clientBinary(t.Context()) }
	registry := itestkit.NewMapRegistry(map[string]itestkit.Handler[*runtimeCase]{
		"Prepare":                 bind(prepare),
		"RewriteReloadConfig":     bind(rewriteReloadConfig),
		"WriteReloadFile":         bind(writeReloadFile),
		"RenameReloadPath":        bind(renameReloadPath),
		"ReadReloadFiles":         bind(readReloadFiles),
		"MutateReloadDefinitions": bind(mutateReloadDefinitions),
		"LinkReloadDirectory":     bind(linkReloadDirectory),
		"Start":                   bind(start),
		"RestartSameAddress":      bind(restartSameAddress),
		"Stop":                    bind(stop),
		"RequireBuiltDaemon":      bindTo(daemon, (*harness.Daemon).RequireBuilt),
		"CrashDaemon":             bindTo(daemon, (*harness.Daemon).Crash),
		"ExpectStartFailure":      bindTo(daemon, (*harness.Daemon).ExpectStartFailure),
		"TerminalDirectory":       bind(terminalDirectory),
		"CheckSocketDecoy":        bindTo(agyFixture, (*antigravity.Fixture).CheckSocketDecoy),
		"ConnectStdioMCP":         bind(stdioConnector(binary, false)),
		"ConnectManagedCodexMCP":  bind(stdioConnector(binary, true)),
		"PrepareGitCheckout":      bind(prepareGitCheckout),
		"WorktreeGit":             bind(worktreeGit),
		"WorktreeFile":            bind(worktreeFile),
		"WorktreeAlias":           bind(worktreeAlias),
		"AwaitWorktree":           bind(awaitWorktree),
		"AddGitWorktree":          bind(addGitWorktree),
		"StageGitFile":            bind(stageGitFile),
		"RemoveGitWorktree":       bind(removeGitWorktree),
		"CloseMCP":                bindTo(clients, (*mcp.Clients).CloseClient),
		"DisconnectStdioMCP":      bindTo(clients, (*mcp.Clients).DisconnectStdio),
		"CancelMCP":               bindTo(clients, (*mcp.Clients).CancelCall),
		"Prompt":                  bindTo(clients, (*mcp.Clients).Prompt),
		"ListTools":               bindTo(clients, (*mcp.Clients).List),
		"ListToolAnnotations":     bindTo(clients, (*mcp.Clients).ListToolAnnotations),
		"CallMCP":                 bindTo(clients, (*mcp.Clients).Call),
		"CheckMCP":                bindTo(clients, (*mcp.Clients).Check),
		"BeginMCP":                bindTo(clients, (*mcp.Clients).Begin),
		"JoinMCP":                 bind(joinMCP),
		"HTTP":                    bind(callHTTP),
		"ProbeWebWire":            bind(probeWebWire),
		"LinkWorkspace":           bindTo(daemon, (*harness.Daemon).LinkWorkspace),
		"OpenHistory":             bind(openHistory),
		"ReadHistory":             bindTo(history, (*operator.Streams).Read),
		"WaitForWebState":         bind(waitForWebState),
		"DisconnectHistory":       bindTo(history, (*operator.Streams).Disconnect),
		"ProbeMarkers":            bindTo(catalogFixture, (*catalog.Fixture).Markers),
		"ProbeSignal":             bind(probeSignal),
		"ExecSQLite":              bindTo(daemon, (*harness.Daemon).ExecSQLite),
		"ReadSQLite":              bindTo(daemon, (*harness.Daemon).ReadSQLite),
		"CheckSQLite":             bindTo(daemon, (*harness.Daemon).CheckSQLite),
		"ObserveCredential":       bindTo(daemon, (*harness.Daemon).ObserveCredential),
		"Verify":                  bind(verify),

		"PrepareAntigravity":         bind(prepareAntigravity),
		"AntigravityProject":         bindTo(agyFixture, (*antigravity.Fixture).Project),
		"AntigravityEvidence":        bindTo(agyFixture, (*antigravity.Fixture).Evidence),
		"AntigravityNative":          bindTo(agyFixture, (*antigravity.Fixture).Native),
		"AntigravityRelease":         bindTo(agyFixture, (*antigravity.Fixture).Release),
		"AntigravityLayout":          bindTo(agyFixture, (*antigravity.Fixture).Layout),
		"AntigravityStartupExit":     bindTo(agyFixture, (*antigravity.Fixture).StartupExit),
		"AntigravityTerminalFault":   bindTo(agyFixture, (*antigravity.Fixture).TerminalFault),
		"AntigravityLaunchAudit":     bindTo(agyFixture, (*antigravity.Fixture).LaunchAudit),
		"AntigravityArtifacts":       bindTo(agyFixture, (*antigravity.Fixture).Artifacts),
		"AntigravityRetargetProject": bindTo(agyFixture, (*antigravity.Fixture).RetargetProject),
		"AntigravityWorkspaces":      bindTo(agyFixture, (*antigravity.Fixture).Workspaces),
		"PrepareCodex":               bindTo(codexFixture, (*codex.Fixture).Install),
		"CodexWorkdir":               bindTo(codexFixture, (*codex.Fixture).Workdir),
		"CodexCaseWorkdirs":          bindTo(codexFixture, (*codex.Fixture).CaseWorkdirs),
		"CodexVersion":               bindTo(codexFixture, (*codex.Fixture).Version),
		"SetCodexInstructions":       bindTo(codexFixture, (*codex.Fixture).SetInstructions),
		"ReadCodexInstructions":      bindTo(codexFixture, (*codex.Fixture).ReadInstructions),
		"ObserveCodex":               bindTo(codexFixture, (*codex.Fixture).Observe),
		"ObserveCodexProbes":         bindTo(codexFixture, (*codex.Fixture).ObserveProbes),
		"PreparePi":                  bind(preparePi),
		"PrepareManagedCodex":        bind(prepareManagedCodex(binary)),
		"ReleaseManagedCodexCatalog": bindTo(codexFixture, (*codex.Fixture).ReleaseCatalog),
		"ObserveManagedProcess":      bindTo(codexFixture, (*codex.Fixture).ObserveManagedProcess),
		"ObserveManagedCodexWire":    bindTo(codexFixture, (*codex.Fixture).ObserveManagedWire),
		"ObserveQueueWriter":         bind(observeQueueWriter),
		"PrepareQueuePeer":           bind(prepareQueuePeer(binary)),
		"PrepareManagedACPBridge":    bind(prepareManagedACPBridge(binary)),
		"QueueExtensions":            bind(queueExtensions),
		"QueueWrites":                bind(queueWrites),
		"PreparePiIntent":            bindTo(piFixture, (*pi.Fixture).PrepareIntent),
		"AwaitWorkflowRead":          bindTo(piFixture, (*pi.Fixture).AwaitWorkflowRead),
		"AwaitMCPProgress":           bindTo(clients, (*mcp.Clients).AwaitProgress),
		"FinishMCP":                  bindTo(clients, (*mcp.Clients).Finish),
		"PiGate":                     bindTo(piFixture, (*pi.Fixture).Gate),
		"ReleasePi":                  bindTo(piFixture, (*pi.Fixture).Release),
		"ObserveDelivery":            bind(observeDelivery),
		"ObservePi":                  bindTo(piFixture, (*pi.Fixture).Observe),
		"PrepareACP":                 bindTo(acpFixture, (*acp.Fixture).Install),
		"PrepareAntigravityACP":      bindTo(acpFixture, (*acp.Fixture).InstallAntigravity),
		"ACPWorkdir":                 bindTo(acpFixture, (*acp.Fixture).Workdir),
		"ObserveACP":                 bindTo(acpFixture, (*acp.Fixture).Observe),
		"ObserveAntigravityACP":      bindTo(acpFixture, (*acp.Fixture).ObserveAntigravity),
		"SeedACPStaleLog":            bindTo(acpFixture, (*acp.Fixture).SeedStaleLog),
		"CheckACPLogsDir":            bindTo(acpFixture, (*acp.Fixture).CheckLogsDir),
		"StartUnowned":               bindTo(daemon, (*harness.Daemon).StartUnowned),
		"CheckUnowned":               bindTo(daemon, (*harness.Daemon).CheckUnowned),
	})
	codec := status{}
	loaded, err := itestkit.LoadCases(cases, "cases", registry, codec)
	require.NoError(t, err)

	// Run the same assignment contract with each driver's setup and native workspace.
	variants := assignmentCases()
	assigned, err := itestkit.LoadCases(variants, ".", registry, codec)
	require.NoError(t, err)
	loaded = append(loaded, assigned...)

	resumes, err := itestkit.LoadCases(coldResumeCases(), ".", registry, codec)
	require.NoError(t, err)
	loaded = append(loaded, resumes...)

	// Act and assert each ordered scenario using its JSONC expectations.
	itestkit.RunCases(t, loaded, suite{}, suite{}, codec, codec,
		itestkit.WithContinueOnFailure(), itestkit.WithParallelCases(), itestkit.WithParallelismLimit(caseParallelism))
}
