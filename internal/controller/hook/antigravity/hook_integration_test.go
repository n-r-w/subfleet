//go:build integration

package antigravity

//go:generate go tool mockgen -destination=catalog_mock_test.go -package=antigravity -build_constraint=integration github.com/n-r-w/subfleet/internal/usecase/catalog AvailabilityChecker

import (
	"bytes"
	"encoding/json/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/repository/inspection"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/hook"
	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	domaincat "github.com/n-r-w/subfleet/internal/domain/catalog"
	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/infra/antigravity/checkpoint"
	"github.com/n-r-w/subfleet/internal/infra/hookclient"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	executionrepo "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/hookstate"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	runstore "github.com/n-r-w/subfleet/internal/repository/workflow"
	cataloguc "github.com/n-r-w/subfleet/internal/usecase/catalog"
	"github.com/n-r-w/subfleet/internal/usecase/clienthook"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	hookuc "github.com/n-r-w/subfleet/internal/usecase/hook"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	mcpuc "github.com/n-r-w/subfleet/internal/usecase/mcp"
	operatoruc "github.com/n-r-w/subfleet/internal/usecase/operator"
	orchestratoruc "github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	statusuc "github.com/n-r-w/subfleet/internal/usecase/status"
	workflowuc "github.com/n-r-w/subfleet/internal/usecase/workflow"
)

type hookHarness struct {
	server        *httptest.Server
	requests      *atomic.Int64
	store         *hookstate.Store
	daemon        *hookclient.Client
	orchestrators *orchestratoruc.Service
	sessions      *executionuc.Service
	workflows     *workflowuc.Service
	repo          *executionrepo.Service
	queries       *inspection.Service
	catalog       *cataloguc.Service
	workDir       string
}

func newHookHarness(t *testing.T) *hookHarness {
	t.Helper()

	stateDir := t.TempDir()
	workDir := t.TempDir()

	wfFeature := workflow.Definition{
		ID:          "feature",
		Description: "Feature implementation workflow",
		Prompt:      mo.Some("Shared feature prompt."),
		Initial:     "plan",
		Order:       []string{"plan", "done"},
		Stages: map[string]workflow.Stage{
			"plan": {
				ID:          "plan",
				Description: mo.Some("Planning stage"),
				Goal:        "Design the change",
				Prompt:      "Write a concise design plan.",
				Initial:     true,
				Final:       false,
				Outgoing:    nil,
			},
			"done": {
				ID:          "done",
				Description: mo.Some("Final stage"),
				Goal:        "Wrap up",
				Prompt:      "Finish and exit.",
				Initial:     false,
				Final:       true,
				Outgoing:    nil,
			},
		},
		Transitions: []workflow.Transition{
			{
				From: "plan",
				To:   "done",
				Type: "advance",
				Grounds: []workflow.Ground{
					{ID: "plan_ready", When: "Design is approved"},
				},
			},
		},
	}
	wfAnalysis := workflow.Definition{
		ID:          "analysis",
		Description: "Analyst initial workflow",
		Prompt:      mo.Some("Shared analysis prompt."),
		Initial:     "inspect",
		Order:       []string{"inspect"},
		Stages: map[string]workflow.Stage{
			"inspect": {
				ID:          "inspect",
				Description: mo.Some("Inspect stage"),
				Goal:        "Analyze the problem",
				Prompt:      "Inspect code and produce findings.",
				Initial:     true,
				Final:       true,
				Outgoing:    nil,
			},
		},
		Transitions: nil,
	}
	wfExtra := workflow.Definition{
		ID:          "extra-wf",
		Description: "Extra permitted workflow",
		Prompt:      mo.None[string](),
		Initial:     "start",
		Order:       []string{"start"},
		Stages: map[string]workflow.Stage{
			"start": {
				ID:          "start",
				Description: mo.None[string](),
				Goal:        "Run extra flow",
				Prompt:      "Execute extra flow.",
				Initial:     true,
				Final:       true,
				Outgoing:    nil,
			},
		},
		Transitions: nil,
	}

	piBackend := config.Backend{
		Driver:    driver.PiRPC,
		Profile:   "",
		Bin:       "pi",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	}
	cfg := config.Config{
		Memory:                    config.MemoryConfig{},
		Port:                      7337,
		Web:                       config.WebConfig{},
		StateDir:                  stateDir,
		MaxDepth:                  2,
		IdleTTLSeconds:            0,
		LogLevel:                  "",
		LogMaxSizeMiB:             0,
		LogMaxArchives:            0,
		AutoArchiveAfterDays:      0,
		WorktreesDir:              "",
		WorktreeBranchPrefix:      "",
		ManagedOrchestrators:      nil,
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: nil,
		Orchestrator: config.Permissions{
			Agents: config.Grants{
				All:   true,
				Names: nil,
			},
			Workflows: config.Grants{
				All:   true,
				Names: nil,
			},
		},
		Backends: map[string]config.Backend{
			"pi": piBackend,
		},
		Agents: map[string]config.Agent{
			"analyst": {
				MemoryScope:    memory.ScopeNone,
				MaxWaitSeconds: mo.None[int](),
				Permissions: config.Permissions{
					Agents: config.Grants{
						All:   false,
						Names: map[string]struct{}{"extractor": {}},
					},
					Workflows: config.Grants{
						All:   false,
						Names: map[string]struct{}{"analysis": {}, "extra-wf": {}},
					},
				},
				InitialWorkflow:  mo.Some("analysis"),
				Backend:          "pi",
				Description:      "Analyzes architecture",
				Model:            "",
				Thinking:         "",
				Instructions:     "",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				Settings:         nil,
			},
			"extractor": {
				MemoryScope:    memory.ScopeNone,
				MaxWaitSeconds: mo.None[int](),
				Permissions: config.Permissions{
					Agents:    config.Grants{},
					Workflows: config.Grants{},
				},
				InitialWorkflow:  mo.None[string](),
				Backend:          "pi",
				Description:      "Extracts facts",
				Model:            "",
				Thinking:         "",
				Instructions:     "",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				Settings:         nil,
			},
		},
		Workflows: map[string]workflow.Definition{
			"feature":  wfFeature,
			"analysis": wfAnalysis,
			"extra-wf": wfExtra,
		},
		OrchestratorInstructions: "",
		ServerDriverSettings:     nil,
	}

	db, err := sqlite.New(t.Context(), stateDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	ctrl := gomock.NewController(t)
	checker := NewMockAvailabilityChecker(ctrl)
	checker.EXPECT().CheckAvailability(gomock.Any(), gomock.Any()).Return(domaincat.Availability{
		Version:   "1.0.0",
		HandlerID: "test",
		Failure:   nil,
		Warning:   "",
	}).AnyTimes()

	agents := cataloguc.New(cfg, map[driver.Kind]cataloguc.AvailabilityChecker{
		driver.PiRPC: checker,
	})
	dirs := projectdir.New(hostfile.New())
	runs := runstore.New(db)
	repo := executionrepo.New(db, runs)
	queries := inspection.New(db.Reader)
	observations := live.New()
	workflows := workflowuc.New(runs, observations, dirs, agents, workflowuc.ActivationText{
		Activation: mcpcontroller.FormatActivation,
		FollowUp:   mcpcontroller.FormatFollowUp,
	})

	sessions := executionuc.New(
		repo,
		queries,
		dirs,
		agents,
		workflows,
		observations,
		map[driver.Kind]executionuc.Driver{},
	)
	orchestrators := orchestratoruc.New(registration.New(db), dirs, observations, time.Now)
	statusSvc := statusuc.New(queries, repo, observations, sessions.Shutdown(), time.Now)
	hooks := hookuc.New(agents, orchestrators, statusSvc, workflows)

	var reqCount atomic.Int64
	srv := httptest.NewUnstartedServer(nil)
	port := strconv.Itoa(srv.Listener.Addr().(*net.TCPAddr).Port)
	httpSvc := httpcontroller.New(port, mcpwire.Path, http.NotFoundHandler(), agents, nil, nil, hooks, nil)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		httpSvc.ServeHTTP(w, r)
	})
	srv.Start()
	t.Cleanup(srv.Close)

	return &hookHarness{
		server:        srv,
		requests:      &reqCount,
		store:         hookstate.New(filepath.Join(stateDir, "client-hooks")),
		daemon:        hookclient.New(srv.URL, 10*time.Second),
		orchestrators: orchestrators,
		sessions:      sessions,
		workflows:     workflows,
		repo:          repo,
		queries:       queries,
		catalog:       agents,
		workDir:       workDir,
	}
}

func (h *hookHarness) runHook(
	t *testing.T,
	event, stdinJSON string,
	boundSession mo.Option[string],
	daemon *hookclient.Client,
) string {
	t.Helper()
	var out bytes.Buffer
	runner := clienthook.New(daemon, h.store, checkpoint.New())
	err := hook.New(runner, New()).RunHook(t.Context(), client.Antigravity, event, hook.Env{
		Stdin:           strings.NewReader(stdinJSON),
		BoundSession:    boundSession,
		BoundSessionErr: nil,
		ManagedByHooks:  true,
	}, &out)
	require.NoError(t, err)
	return out.String()
}

func (h *hookHarness) createStartingSession(t *testing.T, owner, agent, desc string) delegation.View {
	t.Helper()
	view, err := h.repo.CreateSession(t.Context(), executionuc.NewSession{
		CallID:       mo.None[string](),
		Reservation:  "",
		Assignment:   mo.None[workflow.Run](),
		Owner:        owner,
		CWD:          h.workDir,
		PhysicalCWD:  h.workDir,
		GitCommonDir: mo.None[string](),
		Description:  desc,
		Settings: executionuc.LaunchSettings{
			Initiator:      config.Orchestrator,
			Agent:          agent,
			Depth:          1,
			IdleTTLSeconds: 0,
			Role:           config.Agent{},
			Backend: config.Backend{
				Driver:    driver.PiRPC,
				Profile:   "",
				Bin:       "pi",
				ExtraArgs: nil,
				Env:       nil,
				Settings:  nil,
			},
			ServerSettings: nil,
			ManagedAgent:   "",
		},
		Prepared: executionuc.PreparedLaunch{
			Driver:           driver.PiRPC,
			HandlerID:        "test",
			InstalledVersion: "1.0.0",
			Snapshot:         nil,
			ManagedAgent:     "",
		},
		CreatedAt: time.Now(),
	})
	require.NoError(t, err)
	return view
}

func decodeInjectedMessage(t *testing.T, raw string) string {
	t.Helper()
	var reply injectReply
	require.NoError(t, json.Unmarshal([]byte(raw), &reply))
	require.Len(t, reply.InjectSteps, 1)
	return reply.InjectSteps[0].SystemMessage.SystemMessage
}

// TestAntigravityHookSessionStartPostToolAndCompactionRestore exercises all Antigravity hooks end-to-end.
func TestAntigravityHookSessionStartPostToolAndCompactionRestore(t *testing.T) {
	t.Parallel()

	h := newHookHarness(t)

	// --- 1. SessionStart for main chat ---
	// Act: trigger session-start for a main conversation.
	mainReply := h.runHook(
		t,
		client.EventSessionStart,
		`{"conversationId":"conv-main"}`,
		mo.None[string](),
		h.daemon,
	)

	// Assert injected message has orchestrator token, workflows, and subagents, and state was persisted.
	mainMsg := decodeInjectedMessage(t, mainReply)
	mainState, err := h.store.Load("conv-main")
	require.NoError(t, err)
	require.NotEmpty(t, mainState.OrchestratorToken)
	require.Equal(t, clienthook.NoCheckpoint, mainState.LastCheckpointStep)
	require.Contains(t, mainMsg, "<subfleet>")
	require.Contains(t, mainMsg, "<orchestrator_token>"+mainState.OrchestratorToken+"</orchestrator_token>")
	require.Contains(t, mainMsg, `<workflow id="feature"`)
	require.Contains(t, mainMsg, `<subagent name="analyst"`)
	require.Contains(t, mainMsg, `<subagent name="extractor"`)
	require.Contains(t, mainMsg, "</subfleet>")

	// Resolve main orchestrator identity to create a standalone workflow run and child sessions.
	mainActor, err := h.orchestrators.VerifyOrchestrator(t.Context(), delegation.Credentials{
		SessionID: mo.None[string](),
		Token:     mainState.OrchestratorToken,
	})
	require.NoError(t, err)

	// --- 2. SessionStart for delegated analyst in `starting` status (before first-turn acceptance) ---
	// Arrange a delegated analyst session created in starting state (not yet TurnAccepted).
	analystView := h.createStartingSession(t, mainActor.OrchestratorID.MustGet(), "analyst", "analyze design")
	require.Equal(t, execution.Starting, analystView.Status)

	// Act: trigger session-start for starting delegated analyst.
	analystReply := h.runHook(
		t,
		client.EventSessionStart,
		`{"conversationId":"conv-analyst"}`,
		mo.Some(analystView.ID),
		h.daemon,
	)

	// Assert analyst receives orchestrator token, extractor subagent, extra-wf, and does NOT duplicate initial_workflow.
	analystMsg := decodeInjectedMessage(t, analystReply)
	analystState, err := h.store.Load("conv-analyst")
	require.NoError(t, err)
	require.NotEmpty(t, analystState.OrchestratorToken)
	require.Contains(t, analystMsg, "<orchestrator_token>"+analystState.OrchestratorToken+"</orchestrator_token>")
	require.Contains(t, analystMsg, `<subagent name="extractor"`)
	require.Contains(t, analystMsg, `<workflow id="extra-wf"`)
	require.NotContains(t, analystMsg, `<workflow id="analysis"`)

	// --- 3. SessionStart for delegated extractor -> {} ---
	// Arrange a delegated extractor session in starting state (no permitted agents, no extra workflows).
	extractorView := h.createStartingSession(t, mainActor.OrchestratorID.MustGet(), "extractor", "extract details")

	// Act & Assert extractor gets empty fail-open reply "{}\n" with zero extra tokens.
	extractorReply := h.runHook(
		t,
		client.EventSessionStart,
		`{"conversationId":"conv-extractor"}`,
		mo.Some(extractorView.ID),
		h.daemon,
	)
	require.Equal(t, hook.EmptyHookReply, extractorReply)

	// --- 4. SessionStart for unknown delegated session -> fail-open {} ---
	unknownReply := h.runHook(
		t,
		client.EventSessionStart,
		`{"conversationId":"conv-unknown"}`,
		mo.Some("sf-aaaaaaaaaaaaaaaaaaaaaaaaaa"),
		h.daemon,
	)
	require.Equal(t, hook.EmptyHookReply, unknownReply)

	// --- 5. PostToolUse fallback for eager and lazy calls ---
	// Act: eager init result captures token into state and returns {}.
	eagerPayload := `{"conversationId":"conv-fallback-eager","toolCall":` +
		`{"name":"mcp_subfleet_init","args":{},"result":{"orchestrator_token":"sfo_captured_eager"}}}`
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, client.EventPostTool, eagerPayload, mo.None[string](), h.daemon),
	)
	eagerSt, err := h.store.Load("conv-fallback-eager")
	require.NoError(t, err)
	require.Equal(t, "sfo_captured_eager", eagerSt.OrchestratorToken)

	// Act: lazy call_mcp_tool args capture token into state and return {}.
	lazyPayload := `{"conversationId":"conv-fallback-lazy","toolCall":` +
		`{"name":"call_mcp_tool","args":{"ServerName":"subfleet","ToolName":"workflow_find",` +
		`"Arguments":{"orchestrator_token":"sfo_captured_lazy"}}}}`
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, client.EventPostTool, lazyPayload, mo.None[string](), h.daemon),
	)
	lazySt, err := h.store.Load("conv-fallback-lazy")
	require.NoError(t, err)
	require.Equal(t, "sfo_captured_lazy", lazySt.OrchestratorToken)

	// --- 6. PreInvocation compaction recovery ---
	// --- 6a. Main chat compaction without active workflow or child sessions ---
	// Arrange a second main conversation with no active workflow or child sessions.
	_ = h.runHook(
		t,
		client.EventSessionStart,
		`{"conversationId":"conv-main-idle"}`,
		mo.None[string](),
		h.daemon,
	)
	idleState, err := h.store.Load("conv-main-idle")
	require.NoError(t, err)
	require.NotEmpty(t, idleState.OrchestratorToken)

	idleTranscript := filepath.Join(t.TempDir(), "main-idle.jsonl")
	require.NoError(t, os.WriteFile(
		idleTranscript,
		[]byte("{\"type\":\"USER\"}\n{\"type\":\"CHECKPOINT\",\"step_index\":3}\n"),
		0o600,
	))
	idlePrePayload := `{"conversationId":"conv-main-idle","transcriptPath":` + strconv.Quote(idleTranscript) + `}`

	// Act: trigger pre-invocation for idle main chat.
	restoreIdleReply := h.runHook(t, client.EventPreInvocation, idlePrePayload, mo.None[string](), h.daemon)
	restoreIdleMsg := decodeInjectedMessage(t, restoreIdleReply)

	// Assert token and catalogs are restored without <active_workflow> or <sessions>.
	require.Contains(t, restoreIdleMsg, `<subfleet_restored reason="compaction">`)
	require.Contains(t, restoreIdleMsg, "<orchestrator_token>"+idleState.OrchestratorToken+"</orchestrator_token>")
	require.Contains(t, restoreIdleMsg, `<workflow id="feature"`)
	require.Contains(t, restoreIdleMsg, `<subagent name="analyst"`)
	require.Contains(t, restoreIdleMsg, `<subagent name="extractor"`)
	require.NotContains(t, restoreIdleMsg, "<active_workflow")
	require.NotContains(t, restoreIdleMsg, "<sessions>")
	require.Contains(t, restoreIdleMsg, "</subfleet_restored>")

	// --- 6b. Main chat compaction with active workflow and child sessions ---
	// Arrange an active standalone workflow run for main chat.
	caller := mcpuc.WorkflowCaller{
		CallID:   mo.None[string](),
		Identity: mainActor,
		Resident: false,
	}
	mainRun, err := h.workflows.Activate(t.Context(), caller, mcpuc.Activation{
		Catalog:     h.catalog.WorkflowCatalog(),
		WorkflowID:  "feature",
		CWD:         mo.Some(h.workDir),
		Description: mo.Some("implement hooks"),
		Replace:     mo.None[mcpuc.Selection](),
	})
	require.NoError(t, err)

	// Arrange transcript without CHECKPOINT.
	mainTranscript := filepath.Join(t.TempDir(), "main.jsonl")
	require.NoError(t, os.WriteFile(mainTranscript, []byte("{\"type\":\"USER\",\"text\":\"hi\"}\n"), 0o600))

	// Act & Assert pre-invocation with no CHECKPOINT returns {} without contacting the daemon.
	beforeReqs := h.requests.Load()
	noCpPayload := `{"conversationId":"conv-main","transcriptPath":` + strconv.Quote(mainTranscript) + `}`
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, client.EventPreInvocation, noCpPayload, mo.None[string](), h.daemon),
	)
	require.Equal(t, beforeReqs, h.requests.Load())

	// Arrange a new CHECKPOINT with step_index=7 in main transcript.
	f, err := os.OpenFile(mainTranscript, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString("{\"type\":\"CHECKPOINT\",\"step_index\":7}\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())

	// Act: trigger pre-invocation for main chat.
	restoreMainReply := h.runHook(t, client.EventPreInvocation, noCpPayload, mo.None[string](), h.daemon)
	restoreMainMsg := decodeInjectedMessage(t, restoreMainReply)

	// Assert restored message contains pseudo-XML token, catalogs, workflow state, and live child sessions.
	require.Contains(t, restoreMainMsg, `<subfleet_restored reason="compaction">`)
	require.Contains(t, restoreMainMsg, "<orchestrator_token>"+mainState.OrchestratorToken+"</orchestrator_token>")
	require.Contains(t, restoreMainMsg, `<workflow id="feature"`)
	require.Contains(t, restoreMainMsg, `<subagent name="analyst"`)
	require.Contains(t, restoreMainMsg, `<subagent name="extractor"`)
	require.Contains(t, restoreMainMsg, `<active_workflow run_id="`+mainRun.ID+`"`)
	require.Contains(t, restoreMainMsg, "<shared_prompt>\nShared feature prompt.\n</shared_prompt>")
	require.Contains(t, restoreMainMsg, "Write a concise design plan.")
	require.Contains(t, restoreMainMsg, `<ground id="plan_ready">`)
	require.Contains(t, restoreMainMsg, "<sessions>")
	require.Contains(t, restoreMainMsg, `<session id="`+analystView.LocalID+`" agent="analyst"`)
	require.Contains(t, restoreMainMsg, "</sessions>")
	require.Contains(t, restoreMainMsg, "</subfleet_restored>")

	// Act & Assert repeated pre-invocation on the same CHECKPOINT returns {} without hitting the daemon.
	beforeReqs = h.requests.Load()
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, client.EventPreInvocation, noCpPayload, mo.None[string](), h.daemon),
	)
	require.Equal(t, beforeReqs, h.requests.Load())

	// --- 7. PreInvocation compaction recovery for delegated analyst (line-number fallback) ---
	// Arrange first-turn acceptance and an active delegated workflow run for analyst.
	acceptedView := analystView
	acceptedView.Status = execution.Running
	acceptedView.Version.Revision++
	_, err = h.repo.CommitTurn(t.Context(), executionuc.TurnUpdate{
		ConsumeDelivery:   false,
		FailedAssignment:  mo.None[string](),
		View:              acceptedView,
		Event:             execution.TurnAccepted,
		BackendID:         "",
		Prompt:            "",
		Assignment:        executionuc.AssignmentDeferPending,
		Progress:          execution.Progress{},
		Detail:            nil,
		SubmissionFailure: mo.None[execution.FailureError](),
		Binding:           executionuc.PreparedLaunch{},
		DriverState:       executionuc.DriverState{},
		PaneScreen:        "",
		PromptNumber:      0,
		EventPromptNumber: 0,
		At:                time.Now(),
		StartedAt:         time.Time{},
	})
	require.NoError(t, err)
	analystActor, err := h.orchestrators.Identify(t.Context(), mo.Some(analystView.ID))
	require.NoError(t, err)
	delegatedCaller := mcpuc.WorkflowCaller{
		CallID:   mo.None[string](),
		Identity: analystActor,
		Resident: false,
	}
	delegatedRun, err := h.workflows.Activate(t.Context(), delegatedCaller, mcpuc.Activation{
		Catalog:     h.catalog.WorkflowCatalog(),
		WorkflowID:  "analysis",
		CWD:         mo.None[string](),
		Description: mo.None[string](),
		Replace:     mo.None[mcpuc.Selection](),
	})
	require.NoError(t, err)

	// Arrange transcript with CHECKPOINT lacking step_index (falls back to line number 2).
	analystTranscript := filepath.Join(t.TempDir(), "analyst.jsonl")
	require.NoError(t, os.WriteFile(
		analystTranscript,
		[]byte("{\"type\":\"USER\"}\n{\"type\":\"CHECKPOINT\"}\n"),
		0o600,
	))
	analystPrePayload := `{"conversationId":"conv-analyst","transcriptPath":` + strconv.Quote(analystTranscript) + `}`

	// Act: trigger pre-invocation for delegated analyst.
	restoreAnalystReply := h.runHook(
		t,
		client.EventPreInvocation,
		analystPrePayload,
		mo.Some(analystView.ID),
		h.daemon,
	)
	restoreAnalystMsg := decodeInjectedMessage(t, restoreAnalystReply)

	// Assert delegated restore contains token, catalogs (without duplicating initial_workflow), and active run state.
	require.Contains(t, restoreAnalystMsg, `<subfleet_restored reason="compaction">`)
	require.Contains(
		t,
		restoreAnalystMsg,
		"<orchestrator_token>"+analystState.OrchestratorToken+"</orchestrator_token>",
	)
	require.Contains(t, restoreAnalystMsg, `<workflow id="extra-wf"`)
	require.NotContains(t, restoreAnalystMsg, `<workflow id="analysis"`)
	require.Contains(t, restoreAnalystMsg, `<subagent name="extractor"`)
	require.Contains(t, restoreAnalystMsg, `<active_workflow run_id="`+delegatedRun.ID+`"`)
	require.Contains(t, restoreAnalystMsg, "<shared_prompt>\nShared analysis prompt.\n</shared_prompt>")
	require.Contains(t, restoreAnalystMsg, "Inspect code and produce findings.")
	require.Contains(t, restoreAnalystMsg, "</subfleet_restored>")

	// --- 7b. PreInvocation compaction for leaf extractor -> {} ---
	// Arrange transcript with a CHECKPOINT for leaf extractor (no token, no catalogs, no active run).
	extractorTranscript := filepath.Join(t.TempDir(), "extractor.jsonl")
	require.NoError(t, os.WriteFile(
		extractorTranscript,
		[]byte("{\"type\":\"USER\"}\n{\"type\":\"CHECKPOINT\",\"step_index\":2}\n"),
		0o600,
	))
	extractorPrePayload := `{"conversationId":"conv-extractor","transcriptPath":` + strconv.Quote(
		extractorTranscript,
	) + `}`

	// Act & Assert leaf extractor compaction returns empty fail-open reply "{}".
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, client.EventPreInvocation, extractorPrePayload, mo.Some(extractorView.ID), h.daemon),
	)

	// --- 8. Unavailable daemon -> fail-open {} and checkpoint cursor does not advance ---
	// Arrange a new CHECKPOINT (step_index=15) and an unreachable daemon hook.
	f, err = os.OpenFile(mainTranscript, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString("{\"type\":\"CHECKPOINT\",\"step_index\":15}\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())

	deadDaemon := hookclient.New("http://127.0.0.1:1", 200*time.Millisecond)
	deadReply := h.runHook(t, client.EventPreInvocation, noCpPayload, mo.None[string](), deadDaemon)
	require.Equal(t, hook.EmptyHookReply, deadReply)

	// Assert checkpoint step remained at 7 so recovery can retry once daemon returns.
	stAfterFail, err := h.store.Load("conv-main")
	require.NoError(t, err)
	require.Equal(t, int64(7), stAfterFail.LastCheckpointStep)
}

// TestAntigravityHookSessionStartRecordsOriginForCrossRepoVisibility verifies end-to-end that SessionStart
// forwards stdin cwd to the daemon so cross-repository child sessions appear in the origin repository scope.
func TestAntigravityHookSessionStartRecordsOriginForCrossRepoVisibility(t *testing.T) {
	t.Parallel()

	// Arrange a hook harness and three distinct workspace directories.
	h := newHookHarness(t)
	repoA := t.TempDir()
	repoB := t.TempDir()
	repoC := t.TempDir()

	// Act: trigger Antigravity SessionStart with cwd=repoA.
	payload := `{"conversationId":"conv-cross","cwd":` + strconv.Quote(repoA) + `}`
	reply := h.runHook(t, client.EventSessionStart, payload, mo.None[string](), h.daemon)
	require.NotEqual(t, hook.EmptyHookReply, reply)

	savedState, err := h.store.Load("conv-cross")
	require.NoError(t, err)
	mainActor, err := h.orchestrators.VerifyOrchestrator(t.Context(), delegation.Credentials{
		SessionID: mo.None[string](),
		Token:     savedState.OrchestratorToken,
	})
	require.NoError(t, err)

	// Arrange a child session launched by that root orchestrator in repoB.
	resolvedA, err := projectdir.New(hostfile.New()).ResolveWorkingDirectory(repoA)
	require.NoError(t, err)
	resolvedB, err := projectdir.New(hostfile.New()).ResolveWorkingDirectory(repoB)
	require.NoError(t, err)
	resolvedC, err := projectdir.New(hostfile.New()).ResolveWorkingDirectory(repoC)
	require.NoError(t, err)

	child, err := h.repo.CreateSession(t.Context(), executionuc.NewSession{
		CallID:       mo.None[string](),
		Reservation:  "",
		Assignment:   mo.None[workflow.Run](),
		Owner:        mainActor.OrchestratorID.MustGet(),
		CWD:          repoB,
		PhysicalCWD:  resolvedB,
		GitCommonDir: mo.None[string](),
		Description:  "cross-repo investigation",
		Settings: executionuc.LaunchSettings{
			Initiator:      config.Orchestrator,
			Agent:          "analyst",
			Depth:          1,
			IdleTTLSeconds: 0,
			Role:           config.Agent{},
			Backend: config.Backend{
				Driver:    driver.PiRPC,
				Profile:   "",
				Bin:       "pi",
				ExtraArgs: nil,
				Env:       nil,
				Settings:  nil,
			},
			ServerSettings: nil,
			ManagedAgent:   "",
		},
		Prepared: executionuc.PreparedLaunch{
			Driver:           driver.PiRPC,
			HandlerID:        "h",
			InstalledVersion: "1.0",
			Snapshot:         []byte(`{}`),
			ManagedAgent:     "",
		},
		CreatedAt: time.Now().UTC(),
	})
	require.NoError(t, err)

	// Act & Assert repoA and repoB both see the child session, while unrelated repoC does not.

	inA, err := h.queries.ListOperatorSessions(t.Context(), operatoruc.ListQuery{
		Scope: operatoruc.Scope{
			Root:         mo.Some(resolvedA),
			GitCommonDir: mo.None[string](),
			Initiator:    mo.None[string](),
		},
		InactiveSince: time.Time{},
		InactiveLimit: 0,
		Faults:        nil,
	})
	require.NoError(t, err)
	require.Len(t, inA, 1)
	require.Equal(t, child.ID, inA[0].View.ID)

	inB, err := h.queries.ListOperatorSessions(t.Context(), operatoruc.ListQuery{
		Scope: operatoruc.Scope{
			Root:         mo.Some(resolvedB),
			GitCommonDir: mo.None[string](),
			Initiator:    mo.None[string](),
		},
		InactiveSince: time.Time{},
		InactiveLimit: 0,
		Faults:        nil,
	})
	require.NoError(t, err)
	require.Len(t, inB, 1)
	require.Equal(t, child.ID, inB[0].View.ID)

	inC, err := h.queries.ListOperatorSessions(t.Context(), operatoruc.ListQuery{
		Scope: operatoruc.Scope{
			Root:         mo.Some(resolvedC),
			GitCommonDir: mo.None[string](),
			Initiator:    mo.None[string](),
		},
		InactiveSince: time.Time{},
		InactiveLimit: 0,
		Faults:        nil,
	})
	require.NoError(t, err)
	require.Empty(t, inC)
}
