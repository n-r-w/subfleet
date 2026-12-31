//go:build integration

package codex

//go:generate go tool mockgen -destination=catalog_mock_test.go -package=codex -build_constraint=integration github.com/n-r-w/subfleet/internal/usecase/catalog AvailabilityChecker

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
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
	orchestratoruc "github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	statusuc "github.com/n-r-w/subfleet/internal/usecase/status"
	workflowuc "github.com/n-r-w/subfleet/internal/usecase/workflow"
)

type hookHarness struct {
	cfg           config.Config
	server        *httptest.Server
	requests      *atomic.Int64
	store         *hookstate.Store
	daemon        *hookclient.Client
	orchestrators *orchestratoruc.Service
	workflows     *workflowuc.Service
	repo          *executionrepo.Service
	catalog       *cataloguc.Service
	workDir       string
}

func testInstructions() string { return strings.Repeat("α<&>\n", 3000) + "END" }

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
		OrchestratorInstructions: testInstructions(),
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
		cfg:           cfg,
		server:        srv,
		requests:      &reqCount,
		store:         hookstate.New(filepath.Join(stateDir, "client-hooks")),
		daemon:        hookclient.New(srv.URL, 10*time.Second),
		orchestrators: orchestrators,
		workflows:     workflows,
		repo:          repo,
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
	runner := clienthook.New(daemon, h.store, nil)
	err := hook.New(runner, New()).RunHook(t.Context(), client.Codex, event, hook.Env{
		Stdin:           strings.NewReader(stdinJSON),
		BoundSession:    boundSession,
		BoundSessionErr: nil,
		ManagedByHooks:  true,
	}, &out)
	require.NoError(t, err)
	return out.String()
}

func (h *hookHarness) createStartingSession(
	t *testing.T,
	owner, agent, desc string,
	assignment mo.Option[workflow.Run],
) delegation.View {
	t.Helper()
	view, err := h.repo.CreateSession(t.Context(), executionuc.NewSession{
		CallID:       mo.None[string](),
		Reservation:  "",
		Assignment:   assignment,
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

func decodeAdditionalContext(t *testing.T, raw string) string {
	t.Helper()
	var reply sessionStartReply
	require.NoError(t, json.Unmarshal([]byte(raw), &reply))
	require.Equal(t, hookEventSessionStart, reply.HookSpecificOutput.HookEventName)
	require.NotEmpty(t, reply.HookSpecificOutput.AdditionalContext)
	return reply.HookSpecificOutput.AdditionalContext
}

// TestCodexHookSessionStartClearForkAndRestore verifies startup, clear, fork, compact, resume, and top-level fallback.
func TestCodexHookSessionStartClearForkAndRestore(t *testing.T) {
	t.Parallel()

	// Arrange in-process daemon HTTP server and real StateStore.
	h := newHookHarness(t)

	// Act: trigger startup for a top-level Codex session.
	startupPayload := fmt.Sprintf(`{"session_id":"codex-main","cwd":%q,"source":"startup"}`, h.workDir)
	startupReply := h.runHook(t, client.EventSessionStart, startupPayload, mo.None[string](), h.daemon)

	// Assert startup context and persisted orchestrator token.
	startupMsg := decodeAdditionalContext(t, startupReply)
	saved, err := h.store.Load("codex-main")
	require.NoError(t, err)
	require.NotEmpty(t, saved.OrchestratorToken)
	require.Equal(t, 1, strings.Count(startupMsg, testInstructions()))
	require.Contains(t, startupMsg, "<subfleet>")
	require.Contains(t, startupMsg, "<orchestrator_token>"+saved.OrchestratorToken+"</orchestrator_token>")
	require.Contains(t, startupMsg, `<workflow id="feature"`)
	require.Contains(t, startupMsg, `<subagent name="analyst"`)

	// Act & Assert clear and fork sources each initialize a fresh orchestrator token.
	for _, src := range []string{"clear", "fork"} {
		sessID := "codex-" + src
		payload := fmt.Sprintf(`{"session_id":%q,"cwd":%q,"source":%q}`, sessID, h.workDir, src)
		reply := h.runHook(t, client.EventSessionStart, payload, mo.None[string](), h.daemon)
		msg := decodeAdditionalContext(t, reply)
		st, loadErr := h.store.Load(sessID)
		require.NoError(t, loadErr)
		require.NotEmpty(t, st.OrchestratorToken)
		require.NotEqual(t, saved.OrchestratorToken, st.OrchestratorToken)
		require.Contains(t, msg, `<workflow id="feature"`)
		require.Contains(t, msg, `<subagent name="analyst"`)
		if src == "fork" {
			require.NotContains(t, msg, testInstructions())
		} else {
			require.Equal(t, 1, strings.Count(msg, testInstructions()))
		}
		require.Contains(t, msg, "<orchestrator_token>"+st.OrchestratorToken+"</orchestrator_token>")
	}

	// Act resume the fork with the same configured instructions.
	forkResume := h.runHook(
		t,
		client.EventSessionStart,
		`{"session_id":"codex-fork","source":"resume"}`,
		mo.None[string](),
		h.daemon,
	)
	forkMsg := decodeAdditionalContext(t, forkResume)

	// Assert the fork retains its inherited instructions without another copy.
	require.Contains(t, forkMsg, "<subfleet_restored")
	require.NotContains(t, forkMsg, testInstructions())

	// Arrange active workflow and child session under codex-main orchestrator.
	mainActor, err := h.orchestrators.VerifyOrchestrator(t.Context(), delegation.Credentials{
		SessionID: mo.None[string](),
		Token:     saved.OrchestratorToken,
	})
	require.NoError(t, err)
	caller := mcpuc.WorkflowCaller{
		CallID:   mo.None[string](),
		Identity: mainActor,
		Resident: false,
	}
	runState, err := h.workflows.Activate(t.Context(), caller, mcpuc.Activation{
		Catalog:     h.catalog.WorkflowCatalog(),
		WorkflowID:  "feature",
		CWD:         mo.Some(h.workDir),
		Description: mo.Some("Implement Codex hooks"),
		Replace:     mo.None[mcpuc.Selection](),
	})
	require.NoError(t, err)
	child := h.createStartingSession(
		t,
		mainActor.OrchestratorID.MustGet(),
		"extractor",
		"Collect facts",
		mo.None[workflow.Run](),
	)

	// Act & Assert compact and resume restore active workflow and child sessions via Daemon.Restore.
	for _, src := range []string{"compact", "resume"} {
		payload := fmt.Sprintf(`{"session_id":"codex-main","cwd":%q,"source":%q}`, h.workDir, src)
		reply := h.runHook(t, client.EventSessionStart, payload, mo.None[string](), h.daemon)
		msg := decodeAdditionalContext(t, reply)
		// Codex retains the previous developer message on resume.
		require.Equal(t, src == "compact", strings.Contains(msg, testInstructions()))
		require.Contains(t, msg, "<subfleet_restored")
		require.Contains(t, msg, "<orchestrator_token>"+saved.OrchestratorToken+"</orchestrator_token>")
		require.Contains(t, msg, `<active_workflow run_id="`+runState.ID+`"`)
		require.Contains(t, msg, `<session id="`+child.LocalID+`" agent="extractor"`)
	}

	// Act & Assert top-level resume with no saved token falls back to Daemon.SessionStart and persists the new token.
	missingPayload := fmt.Sprintf(`{"session_id":"codex-untracked","cwd":%q,"source":"resume"}`, h.workDir)
	missingReply := h.runHook(t, client.EventSessionStart, missingPayload, mo.None[string](), h.daemon)
	missingMsg := decodeAdditionalContext(t, missingReply)
	missingState, err := h.store.Load("codex-untracked")
	require.NoError(t, err)
	require.NotEmpty(t, missingState.OrchestratorToken)
	require.Equal(t, 1, strings.Count(missingMsg, testInstructions()))
	require.Contains(t, missingMsg, "<subfleet>")
	require.Contains(t, missingMsg, "<orchestrator_token>"+missingState.OrchestratorToken+"</orchestrator_token>")

	// Act & Assert top-level compact with stale token falls back to Daemon.SessionStart and replaces saved token.
	require.NoError(t, h.store.SaveSessionStart("codex-stale", "sfo_stale_unknown_token", ""))
	stalePayload := fmt.Sprintf(`{"session_id":"codex-stale","cwd":%q,"source":"compact"}`, h.workDir)
	staleReply := h.runHook(t, client.EventSessionStart, stalePayload, mo.None[string](), h.daemon)
	staleMsg := decodeAdditionalContext(t, staleReply)
	staleState, err := h.store.Load("codex-stale")
	require.NoError(t, err)
	require.NotEmpty(t, staleState.OrchestratorToken)
	require.NotEqual(t, "sfo_stale_unknown_token", staleState.OrchestratorToken)
	require.Equal(t, 1, strings.Count(staleMsg, testInstructions()))
	require.Contains(t, staleMsg, "<subfleet>")
	require.Contains(t, staleMsg, "<orchestrator_token>"+staleState.OrchestratorToken+"</orchestrator_token>")

	// Act & Assert unknown source fails open with "{}\n" and makes no daemon HTTP request.
	beforeReqs := h.requests.Load()
	unknownReply := h.runHook(
		t,
		client.EventSessionStart,
		`{"session_id":"codex-main","cwd":"/tmp","source":"unexpected"}`,
		mo.None[string](),
		h.daemon,
	)
	require.Equal(t, hook.EmptyHookReply, unknownReply)
	require.Equal(t, beforeReqs, h.requests.Load())
}

// TestCodexHookPostToolTokenCapture verifies PostToolUse token capture and init-only response scanning.
func TestCodexHookPostToolTokenCapture(t *testing.T) {
	t.Parallel()

	// Arrange in-process daemon and two real orchestrator tokens issued by the daemon.
	h := newHookHarness(t)
	_ = h.runHook(
		t,
		client.EventSessionStart,
		fmt.Sprintf(`{"session_id":"seed-1","cwd":%q,"source":"startup"}`, h.workDir),
		mo.None[string](),
		h.daemon,
	)
	seed1, err := h.store.Load("seed-1")
	require.NoError(t, err)
	token := seed1.OrchestratorToken
	require.NotEmpty(t, token)

	_ = h.runHook(
		t,
		client.EventSessionStart,
		fmt.Sprintf(`{"session_id":"seed-2","cwd":%q,"source":"startup"}`, h.workDir),
		mo.None[string](),
		h.daemon,
	)
	seed2, err := h.store.Load("seed-2")
	require.NoError(t, err)
	token2 := seed2.OrchestratorToken
	require.NotEmpty(t, token2)
	require.NotEqual(t, token, token2)

	// Act: capture token from mcp__subfleet__init live CallToolResult tool_response shape.
	initPostTool := fmt.Sprintf(
		`{"session_id":"codex-post","tool_name":"mcp__subfleet__init","tool_input":{},`+
			`"tool_response":{"content":[{"type":"text","text":"{\"orchestrator_token\": \"%s\"}"}]}}`,
		token,
	)
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, client.EventPostTool, initPostTool, mo.None[string](), h.daemon),
	)

	// Assert StateStore recorded the token.
	st, err := h.store.Load("codex-post")
	require.NoError(t, err)
	require.Equal(t, token, st.OrchestratorToken)

	// Act: non-init Subfleet tool with token only in tool_response must NOT overwrite StateStore.
	wfPostTool := `{"session_id":"codex-post","tool_name":"mcp__subfleet__workflow_transition",` +
		`"tool_input":{"run_id":"r1","revision":1,"to":"done","basis":"ok"},` +
		`"tool_response":{"content":[{"type":"text","text":"{\"orchestrator_token\":\"sfo_should_not_overwrite\"}"}]}}`
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, client.EventPostTool, wfPostTool, mo.None[string](), h.daemon),
	)
	st, err = h.store.Load("codex-post")
	require.NoError(t, err)
	require.Equal(t, token, st.OrchestratorToken)

	// Act: non-Subfleet tool must NOT overwrite StateStore.
	bashPostTool := `{"session_id":"codex-post","tool_name":"Bash","tool_input":{"command":"echo hi"},` +
		`"tool_response":"{\"orchestrator_token\":\"sfo_bash\"}"}`
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, client.EventPostTool, bashPostTool, mo.None[string](), h.daemon),
	)
	st, err = h.store.Load("codex-post")
	require.NoError(t, err)
	require.Equal(t, token, st.OrchestratorToken)

	// Act: Subfleet tool with orchestrator_token in tool_input updates StateStore.
	statusPostTool := fmt.Sprintf(
		`{"session_id":"codex-post","tool_name":"mcp__subfleet__subagent_status",`+
			`"tool_input":{"orchestrator_token":%q},"tool_response":{}}`,
		token2,
	)
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, client.EventPostTool, statusPostTool, mo.None[string](), h.daemon),
	)
	st, err = h.store.Load("codex-post")
	require.NoError(t, err)
	require.Equal(t, token2, st.OrchestratorToken)

	// Assert compact now restores using the updated token from StateStore.
	compactPayload := fmt.Sprintf(`{"session_id":"codex-post","cwd":%q,"source":"compact"}`, h.workDir)
	compactReply := h.runHook(t, client.EventSessionStart, compactPayload, mo.None[string](), h.daemon)
	compactMsg := decodeAdditionalContext(t, compactReply)
	require.Contains(t, compactMsg, "<subfleet_restored")
	require.Contains(t, compactMsg, "<orchestrator_token>"+token2+"</orchestrator_token>")
}

// TestCodexHookDelegatedSessionsAndFailOpen verifies delegated leaf/orchestrating roles and daemon-down fail-open.
func TestCodexHookDelegatedSessionsAndFailOpen(t *testing.T) {
	t.Parallel()

	// Arrange parent orchestrator, leaf session (extractor), and orchestrating session (analyst).
	h := newHookHarness(t)
	_ = h.runHook(
		t,
		client.EventSessionStart,
		fmt.Sprintf(`{"session_id":"parent","cwd":%q,"source":"startup"}`, h.workDir),
		mo.None[string](),
		h.daemon,
	)
	parentState, err := h.store.Load("parent")
	require.NoError(t, err)
	parentActor, err := h.orchestrators.VerifyOrchestrator(t.Context(), delegation.Credentials{
		SessionID: mo.None[string](),
		Token:     parentState.OrchestratorToken,
	})
	require.NoError(t, err)

	leaf := h.createStartingSession(
		t,
		parentActor.OrchestratorID.MustGet(),
		"extractor",
		"Leaf task",
		mo.None[workflow.Run](),
	)
	analyst := h.createStartingSession(
		t,
		parentActor.OrchestratorID.MustGet(),
		"analyst",
		"Analyst task",
		mo.None[workflow.Run](),
	)

	// Act & Assert leaf subagent receives "{}\n" on startup, compact, and resume (never falls back to top-level).
	for _, src := range []string{"startup", "compact", "resume"} {
		payload := fmt.Sprintf(`{"session_id":"leaf-sess","cwd":%q,"source":%q}`, h.workDir, src)
		reply := h.runHook(t, client.EventSessionStart, payload, mo.Some(leaf.ID), h.daemon)
		require.Equal(t, hook.EmptyHookReply, reply)
	}

	// Act & Assert orchestrating subagent startup returns permitted catalogs and child token without initial_workflow.
	analystStart := fmt.Sprintf(`{"session_id":"analyst-sess","cwd":%q,"source":"startup"}`, h.workDir)
	analystReply := h.runHook(t, client.EventSessionStart, analystStart, mo.Some(analyst.ID), h.daemon)
	analystMsg := decodeAdditionalContext(t, analystReply)
	analystState, err := h.store.Load("analyst-sess")
	require.NoError(t, err)
	require.NotEmpty(t, analystState.OrchestratorToken)
	require.Equal(t, 0, strings.Count(analystMsg, testInstructions()))
	require.Contains(t, analystMsg, "<subfleet>")
	require.Contains(t, analystMsg, `<subagent name="extractor"`)
	require.Contains(t, analystMsg, `<workflow id="extra-wf"`)
	require.NotContains(t, analystMsg, `<workflow id="analysis"`)
	require.Contains(t, analystMsg, "<orchestrator_token>"+analystState.OrchestratorToken+"</orchestrator_token>")

	// Arrange first-turn acceptance and active delegated workflow run for analyst.
	acceptedView := analyst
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
	analystActor, err := h.orchestrators.Identify(t.Context(), mo.Some(analyst.ID))
	require.NoError(t, err)
	caller := mcpuc.WorkflowCaller{
		CallID:   mo.None[string](),
		Identity: analystActor,
		Resident: false,
	}
	delegatedRun, err := h.workflows.Activate(t.Context(), caller, mcpuc.Activation{
		Catalog:     h.catalog.WorkflowCatalog(),
		WorkflowID:  "analysis",
		CWD:         mo.None[string](),
		Description: mo.None[string](),
		Replace:     mo.None[mcpuc.Selection](),
	})
	require.NoError(t, err)

	// Act & Assert orchestrating subagent compact restores its active initial workflow and child token.
	analystCompact := fmt.Sprintf(`{"session_id":"analyst-sess","cwd":%q,"source":"compact"}`, h.workDir)
	analystCompactReply := h.runHook(t, client.EventSessionStart, analystCompact, mo.Some(analyst.ID), h.daemon)
	analystCompactMsg := decodeAdditionalContext(t, analystCompactReply)
	require.Equal(t, 0, strings.Count(analystCompactMsg, testInstructions()))
	require.Contains(t, analystCompactMsg, "<subfleet_restored")
	require.Contains(t, analystCompactMsg, `<active_workflow run_id="`+delegatedRun.ID+`"`)
	require.Contains(
		t,
		analystCompactMsg,
		"<orchestrator_token>"+analystState.OrchestratorToken+"</orchestrator_token>",
	)

	// Act & Assert unreachable daemon fails open with "{}\n" cleanly.
	downDaemon := hookclient.New("http://127.0.0.1:1", 200*time.Millisecond)
	for _, src := range []string{"startup", "compact"} {
		payload := fmt.Sprintf(`{"session_id":"down-sess","cwd":%q,"source":%q}`, h.workDir, src)
		reply := h.runHook(t, client.EventSessionStart, payload, mo.None[string](), downDaemon)
		require.Equal(t, hook.EmptyHookReply, reply)
	}

	// Act & Assert PreToolUse denies async user-messaging tools for delegated leaf and orchestrating sessions
	// without needing daemon reachability, while allowing top-level sessions and other tools.
	for _, toolName := range []string{"send_message_to_user_async", "request_user_input_async"} {
		payload := fmt.Sprintf(`{"session_id":"delegated","tool_name":%q,"tool_input":{}}`, toolName)

		topLevelReply := h.runHook(t, client.EventPreTool, payload, mo.None[string](), downDaemon)
		require.Equal(t, hook.EmptyHookReply, topLevelReply)

		for _, sessID := range []string{leaf.ID, analyst.ID} {
			reply := h.runHook(t, client.EventPreTool, payload, mo.Some(sessID), downDaemon)
			var decoded struct {
				HookSpecificOutput struct {
					HookEventName            string `json:"hookEventName"`
					PermissionDecision       string `json:"permissionDecision"`
					PermissionDecisionReason string `json:"permissionDecisionReason"`
				} `json:"hookSpecificOutput"`
			}
			require.NoError(t, json.Unmarshal([]byte(reply), &decoded))
			require.Equal(t, "PreToolUse", decoded.HookSpecificOutput.HookEventName)
			require.Equal(t, "deny", decoded.HookSpecificOutput.PermissionDecision)
			require.NotEmpty(t, decoded.HookSpecificOutput.PermissionDecisionReason)
		}
	}
	otherToolReply := h.runHook(
		t,
		client.EventPreTool,
		`{"session_id":"delegated","tool_name":"exec_command","tool_input":{"cmd":"pwd"}}`,
		mo.Some(leaf.ID),
		downDaemon,
	)
	require.Equal(t, hook.EmptyHookReply, otherToolReply)
}

// TestResumeReload verifies instruction delivery without any tool grants or orchestrator token.
func TestResumeReload(t *testing.T) {
	t.Parallel()

	// Arrange a top-level conversation with instructions as its only context.
	h := newHookHarness(t)
	cfg := h.cfg
	cfg.Orchestrator = config.Permissions{}
	cfg.OrchestratorInstructions = "first-payload"
	h.catalog.Publish(cfg)
	const resume = `{"session_id":"no-tools","source":"resume"}`
	run := func() string {
		return h.runHook(t, client.EventSessionStart, resume, mo.None[string](), h.daemon)
	}

	// Act and assert the initial fallback supplies instructions only once.
	require.Equal(t, cfg.OrchestratorInstructions, decodeAdditionalContext(t, run()))
	require.Equal(t, hook.EmptyHookReply, run())

	// Act publish a replacement before the next resume.
	cfg.OrchestratorInstructions = "updated-payload"
	h.catalog.Publish(cfg)

	// Assert the changed payload reaches the conversation exactly once.
	require.Equal(t, cfg.OrchestratorInstructions, decodeAdditionalContext(t, run()))
	require.Equal(t, hook.EmptyHookReply, run())

	// Act compact while the instructions are removed, then restore the previous text.
	cfg.OrchestratorInstructions = ""
	h.catalog.Publish(cfg)
	compact := h.runHook(
		t,
		client.EventSessionStart,
		`{"session_id":"no-tools","source":"compact"}`,
		mo.None[string](),
		h.daemon,
	)
	require.Equal(t, hook.EmptyHookReply, compact)
	cfg.OrchestratorInstructions = "updated-payload"
	h.catalog.Publish(cfg)

	// Assert the old digest cannot suppress the restored text.
	require.Equal(t, cfg.OrchestratorInstructions, decodeAdditionalContext(t, run()))
}

// TestResumeAfterFailedCompact verifies that recovery preserves the token and replaces lost instructions.
func TestResumeAfterFailedCompact(t *testing.T) {
	t.Parallel()
	// Arrange a conversation that received instructions before the daemon became unavailable.
	h := newHookHarness(t)
	run := func(source string, daemon *hookclient.Client) string {
		payload := fmt.Sprintf(`{"session_id":"recover","source":%q}`, source)
		return h.runHook(t, client.EventSessionStart, payload, mo.None[string](), daemon)
	}
	require.Contains(t, decodeAdditionalContext(t, run("startup", h.daemon)), testInstructions())
	saved, err := h.store.Load("recover")
	require.NoError(t, err)
	require.NotEmpty(t, saved.OrchestratorToken)

	// Act and assert compaction fails open while the daemon is unavailable.
	require.Equal(t, hook.EmptyHookReply, run("compact", hookclient.New("http://127.0.0.1:1", 200*time.Millisecond)))

	// Act resume after the daemon recovers.
	msg := decodeAdditionalContext(t, run("resume", h.daemon))

	// Assert the original binding survives and instructions are delivered again.
	require.Contains(t, msg, saved.OrchestratorToken)
	require.Contains(t, msg, testInstructions())
	require.NotContains(t, decodeAdditionalContext(t, run("resume", h.daemon)), testInstructions())
}
