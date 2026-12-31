//go:build integration

package tests

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/n-r-w/itestkit/v2"
	"github.com/n-r-w/itestkit/v2/httpkit"
	"github.com/n-r-w/itestkit/v2/sqlcheck"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/testutil/sqliteseed"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/acp"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/antigravity"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/catalog"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/codex"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/pi"
	quotafixture "github.com/n-r-w/subfleet/tests/internal/fixtures/quota"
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

// caseParallelism caps local concurrency for long-lived SSE cases; CI can lower it with -parallel.
const caseParallelism = 8

// builtDaemonLabel marks cases that require a separate daemon process.
const builtDaemonLabel = "requires-built-daemon"

// defaultAwaitRetry bounds state observations by elapsed time, not by a competing attempt count.
var defaultAwaitRetry = itestkit.WithDefaultAwaitRetry(itestkit.AwaitRetry{
	TimeoutMS:   int(harness.Timeout / time.Millisecond),
	IntervalMS:  20,
	MaxAttempts: 0,
})

// clientBinary keeps a single lazy build alive for all test consumers.
var clientBinary func(context.Context) (harness.ClientExecutable, error)

// memoryStateSeed avoids migrating the same empty databases in parallel daemon cases.
var memoryStateSeed sqliteseed.Shared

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
	code := memoryStateSeed.Run(m)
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

// operatorHTTPOptions configures both suites to observe the live daemon with the same HTTP budget.
func operatorHTTPOptions() []httpkit.Option {
	return []httpkit.Option{
		httpkit.WithLiveTransport(),
		httpkit.WithCaptureMediaType(),
		httpkit.WithRequestTimeout(harness.Timeout),
	}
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
	quotaFixture := func(h *runtimeCase) *quotafixture.Fixture { return h.quota }
	binary := func() (harness.ClientExecutable, error) { return clientBinary(t.Context()) }
	httpOptions := operatorHTTPOptions()
	registry, err := httpkit.NewRegistry(map[string]itestkit.Handler[*runtimeCase]{
		"Prepare":                 itestkit.JSONHandler(prepare),
		"RewriteReloadConfig":     itestkit.JSONHandler(rewriteReloadConfig),
		"WriteReloadFile":         itestkit.JSONHandler(writeReloadFile),
		"CreateCompletionFolders": itestkit.JSONHandler(createCompletionFolders),
		"RenameReloadPath":        itestkit.JSONHandler(renameReloadPath),
		"ReadReloadFiles":         itestkit.JSONHandler(readReloadFiles),
		"MutateReloadDefinitions": itestkit.JSONHandler(mutateReloadDefinitions),
		"LinkReloadDirectory":     itestkit.JSONHandler(linkReloadDirectory),
		"Start":                   itestkit.JSONHandler(start),
		"RestartSameAddress":      itestkit.JSONHandler(restartSameAddress),
		"Stop":                    itestkit.JSONHandler(stop),
		"CrashDaemon":             itestkit.BindComponent(daemon, (*harness.Daemon).Crash),
		"ExpectStartFailure":      itestkit.BindComponent(daemon, (*harness.Daemon).ExpectStartFailure),
		"TerminalDirectory":       itestkit.JSONHandler(terminalDirectory),
		"CheckSocketDecoy":        itestkit.BindComponent(agyFixture, (*antigravity.Fixture).CheckSocketDecoy),
		"ConnectStdioMCP":         itestkit.JSONHandler(stdioConnector(binary, false)),
		"ConnectManagedCodexMCP":  itestkit.JSONHandler(stdioConnector(binary, true)),
		"PrepareGitOperationCLIs": itestkit.JSONHandler(prepareGitOperationCLIs(binary)),
		"PrepareGitCheckout":      itestkit.JSONHandler(prepareGitCheckout),
		"WorktreeGit":             itestkit.JSONHandler(worktreeGit),
		"WorktreeFile":            itestkit.JSONHandler(worktreeFile),
		"WorktreeAlias":           itestkit.JSONHandler(worktreeAlias),
		"AddGitWorktree":          itestkit.JSONHandler(addGitWorktree),
		"StageGitFile":            itestkit.JSONHandler(stageGitFile),
		"RemoveGitWorktree":       itestkit.JSONHandler(removeGitWorktree),
		"CloseMCP":                itestkit.BindComponent(clients, (*mcp.Clients).CloseClient),
		"DisconnectStdioMCP":      itestkit.BindComponent(clients, (*mcp.Clients).DisconnectStdio),
		"CancelMCP":               itestkit.BindComponent(clients, (*mcp.Clients).CancelCall),
		"Prompt":                  itestkit.BindComponent(clients, (*mcp.Clients).Prompt),
		"ListTools":               itestkit.BindComponent(clients, (*mcp.Clients).List),
		"ListToolAnnotations":     itestkit.BindComponent(clients, (*mcp.Clients).ListToolAnnotations),
		"CallMCP":                 itestkit.BindComponent(clients, (*mcp.Clients).Call),
		"BeginMCP":                itestkit.BindComponent(clients, (*mcp.Clients).Begin),
		"JoinMCP":                 itestkit.JSONHandler(joinMCP),
		"CallImageHTTP":           operator.ImageHandler[*runtimeCase](httpOptions...),
		"ProbeWebWire":            itestkit.JSONHandler(probeWebWire),
		"LinkWorkspace":           itestkit.BindComponent(daemon, (*harness.Daemon).LinkWorkspace),
		"OpenRawSSE":              itestkit.JSONHandler(openRawSSE),
		"ReadRawSSE":              itestkit.BindComponent(history, (*operator.Streams).Read),
		"ProbeMarkers":            itestkit.BindComponent(catalogFixture, (*catalog.Fixture).Markers),
		"ProbeSignal":             itestkit.JSONHandler(probeSignal),
		"ReadSQLite":              itestkit.BindComponent(daemon, (*harness.Daemon).ReadSQLite),
		"ObserveCredential":       itestkit.BindComponent(daemon, (*harness.Daemon).ObserveCredential),
		"Verify":                  itestkit.JSONHandler(verify),

		"PrepareAntigravity":         itestkit.JSONHandler(prepareAntigravity),
		"AntigravityProject":         itestkit.BindComponent(agyFixture, (*antigravity.Fixture).Project),
		"AntigravityEvidence":        itestkit.BindComponent(agyFixture, (*antigravity.Fixture).Evidence),
		"AntigravityNative":          itestkit.BindComponent(agyFixture, (*antigravity.Fixture).Native),
		"AntigravityRelease":         itestkit.BindComponent(agyFixture, (*antigravity.Fixture).Release),
		"AntigravityLayout":          itestkit.BindComponent(agyFixture, (*antigravity.Fixture).Layout),
		"AntigravityStartupExit":     itestkit.BindComponent(agyFixture, (*antigravity.Fixture).StartupExit),
		"AntigravityTerminalFault":   itestkit.BindComponent(agyFixture, (*antigravity.Fixture).TerminalFault),
		"AntigravityLaunchAudit":     itestkit.BindComponent(agyFixture, (*antigravity.Fixture).LaunchAudit),
		"AntigravityArtifacts":       itestkit.BindComponent(agyFixture, (*antigravity.Fixture).Artifacts),
		"AntigravityRetargetProject": itestkit.BindComponent(agyFixture, (*antigravity.Fixture).RetargetProject),
		"AntigravityWorkspaces":      itestkit.BindComponent(agyFixture, (*antigravity.Fixture).Workspaces),
		"PrepareCodex":               itestkit.BindComponent(codexFixture, (*codex.Fixture).Install),
		"CodexWorkdir":               itestkit.BindComponent(codexFixture, (*codex.Fixture).Workdir),
		"CodexCaseWorkdirs":          itestkit.BindComponent(codexFixture, (*codex.Fixture).CaseWorkdirs),
		"CodexVersion":               itestkit.BindComponent(codexFixture, (*codex.Fixture).Version),
		"SetCodexInstructions":       itestkit.BindComponent(codexFixture, (*codex.Fixture).SetInstructions),
		"ReadCodexInstructions":      itestkit.BindComponent(codexFixture, (*codex.Fixture).ReadInstructions),
		"ObserveCodex":               itestkit.BindComponent(codexFixture, (*codex.Fixture).Observe),
		"ObserveCodexProbes":         itestkit.BindComponent(codexFixture, (*codex.Fixture).ObserveProbes),
		"PreparePi":                  itestkit.JSONHandler(preparePi),
		"PrepareManagedCodex":        itestkit.JSONHandler(prepareManagedCodex(binary)),
		"ReleaseManagedCodexCatalog": itestkit.BindComponent(codexFixture, (*codex.Fixture).ReleaseCatalog),
		"ObserveManagedProcess":      itestkit.BindComponent(codexFixture, (*codex.Fixture).ObserveManagedProcess),
		"ObserveManagedCodexWire":    itestkit.BindComponent(codexFixture, (*codex.Fixture).ObserveManagedWire),
		"ObserveQueueWriter":         itestkit.JSONHandler(observeQueueWriter),
		"PrepareQueuePeer":           itestkit.JSONHandler(prepareQueuePeer(binary)),
		"PrepareChatTitleFixture":    itestkit.JSONHandler(prepareChatTitleFixture(binary)),
		"ObserveChatTitleCLI":        itestkit.JSONHandler(observeChatTitleCLI),
		"PrepareManagedACPBridge":    itestkit.JSONHandler(prepareManagedACPBridge(binary)),
		"QueueExtensions":            itestkit.JSONHandler(queueExtensions),
		"QueueTools":                 itestkit.JSONHandler(queueTools),
		"QueueWrites":                itestkit.JSONHandler(queueWrites),
		"PreparePiIntent":            itestkit.BindComponent(piFixture, (*pi.Fixture).PrepareIntent),
		"AwaitWorkflowRead":          itestkit.BindComponent(piFixture, (*pi.Fixture).AwaitWorkflowRead),
		"AwaitMCPProgress":           itestkit.BindComponent(clients, (*mcp.Clients).AwaitProgress),
		"FinishMCP":                  itestkit.BindComponent(clients, (*mcp.Clients).Finish),
		"PiGate":                     itestkit.BindComponent(piFixture, (*pi.Fixture).Gate),
		"ReleasePi":                  itestkit.BindComponent(piFixture, (*pi.Fixture).Release),
		"ObserveDelivery":            itestkit.JSONHandler(observeDelivery),
		"ObservePi":                  itestkit.BindComponent(piFixture, (*pi.Fixture).Observe),
		"PrepareACP":                 itestkit.BindComponent(acpFixture, (*acp.Fixture).Install),
		"PrepareAntigravityACP":      itestkit.BindComponent(acpFixture, (*acp.Fixture).InstallAntigravity),
		"ACPWorkdir":                 itestkit.BindComponent(acpFixture, (*acp.Fixture).Workdir),
		"ObserveACP":                 itestkit.BindComponent(acpFixture, (*acp.Fixture).Observe),
		"PublishACPCommands":         itestkit.BindComponent(acpFixture, (*acp.Fixture).PublishCommands),
		"ObserveAntigravityACP":      itestkit.BindComponent(acpFixture, (*acp.Fixture).ObserveAntigravity),
		"SeedACPStaleLog":            itestkit.BindComponent(acpFixture, (*acp.Fixture).SeedStaleLog),
		"CheckACPLogsDir":            itestkit.BindComponent(acpFixture, (*acp.Fixture).CheckLogsDir),
		"PrepareQuotaFixtures":       itestkit.BindComponent(quotaFixture, (*quotafixture.Fixture).Install),
		"ConfigureQuotaFixture":      itestkit.BindComponent(quotaFixture, (*quotafixture.Fixture).Configure),
		"ReleaseQuotaGate":           itestkit.BindComponent(quotaFixture, (*quotafixture.Fixture).ReleaseGate),
		"ObserveQuotaFixture":        itestkit.BindComponent(quotaFixture, (*quotafixture.Fixture).Observe),
		"StartUnowned":               itestkit.BindComponent(daemon, (*harness.Daemon).StartUnowned),
		"CheckUnowned":               itestkit.BindComponent(daemon, (*harness.Daemon).CheckUnowned),
	}, httpOptions...)
	require.NoError(t, err)
	combined, err := itestkit.ComposeRegistries(registry, sqlcheck.NewRegistry[*runtimeCase]())
	require.NoError(t, err)
	status := operator.DeadlineStatus{}
	loaded, err := itestkit.LoadCasesFromSources(combined, []itestkit.SourceRoot{
		{Name: "runtime", Source: cases, RootDir: "cases"},
		{Name: "assignment", Source: assignmentCases(), RootDir: "."},
		{Name: "cold resume", Source: coldResumeCases(), RootDir: "."},
	}, defaultAwaitRetry, itestkit.WithStatusCodec(status))
	require.NoError(t, err)

	// Act and assert each ordered scenario using its JSONC expectations.
	itestkit.RunCases(
		t,
		loaded,
		suite{},
		suite{},
		itestkit.WithErrorInspector(status),
		itestkit.WithContinueOnFailure(),
		itestkit.WithParallelismLimit(caseParallelism),
		itestkit.WithCaseSkip(func(info itestkit.CaseInfo) (bool, string) {
			const reason = "abrupt restart requires -subfleet-binary"
			return *harness.BuiltDaemon == "" && slices.Contains(info.Labels, builtDaemonLabel), reason
		}),
	)
}
