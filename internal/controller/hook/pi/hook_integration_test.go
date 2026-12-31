//go:build integration

package pi

//go:generate go tool mockgen -destination=catalog_mock_test.go -package=pi -build_constraint=integration github.com/n-r-w/subfleet/internal/usecase/catalog AvailabilityChecker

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
	domainclient "github.com/n-r-w/subfleet/internal/domain/client"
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
	err := hook.New(runner, New()).RunHook(t.Context(), domainclient.Pi, event, hook.Env{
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

func decodeHookContent(t *testing.T, raw string) string {
	t.Helper()
	var reply hookReply
	require.NoError(t, json.Unmarshal([]byte(raw), &reply))
	require.NotEmpty(t, reply.Content)
	return reply.Content
}

// TestPiHookSessionStartCompactResumeReloadAndFallback verifies startup, new, fork, compact, resume, and reload.
func TestPiHookSessionStartCompactResumeReloadAndFallback(t *testing.T) {
	t.Parallel()

	// Arrange in-process daemon HTTP server and real StateStore.
	h := newHookHarness(t)

	// Act: trigger startup for a top-level Pi session.
	startupPayload := fmt.Sprintf(`{"session_id":"pi-main","cwd":%q,"reason":"startup"}`, h.workDir)
	startupReply := h.runHook(t, domainclient.EventSessionStart, startupPayload, mo.None[string](), h.daemon)

	// Assert startup context and persisted orchestrator token.
	startupMsg := decodeHookContent(t, startupReply)
	saved, err := h.store.Load("pi-main")
	require.NoError(t, err)
	require.NotEmpty(t, saved.OrchestratorToken)
	require.Contains(t, startupMsg, "<subfleet>")
	require.Contains(t, startupMsg, "<orchestrator_token>"+saved.OrchestratorToken+"</orchestrator_token>")
	require.Contains(t, startupMsg, `<workflow id="feature"`)
	require.Contains(t, startupMsg, `<subagent name="analyst"`)

	// Act & Assert new and fork reasons each initialize a fresh orchestrator token.
	for _, reason := range []string{"new", "fork"} {
		sessID := "pi-" + reason
		payload := fmt.Sprintf(`{"session_id":%q,"cwd":%q,"reason":%q}`, sessID, h.workDir, reason)
		reply := h.runHook(t, domainclient.EventSessionStart, payload, mo.None[string](), h.daemon)
		msg := decodeHookContent(t, reply)
		st, loadErr := h.store.Load(sessID)
		require.NoError(t, loadErr)
		require.NotEmpty(t, st.OrchestratorToken)
		require.NotEqual(t, saved.OrchestratorToken, st.OrchestratorToken)
		require.Contains(t, msg, "<orchestrator_token>"+st.OrchestratorToken+"</orchestrator_token>")
	}

	// Arrange active workflow and child session under pi-main orchestrator.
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
		Description: mo.Some("Implement Pi hooks"),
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

	// Act & Assert compact restores active workflow and child sessions via Daemon.Restore.
	compactPayload := fmt.Sprintf(`{"session_id":"pi-main","cwd":%q}`, h.workDir)
	compactReply := h.runHook(t, domainclient.EventCompact, compactPayload, mo.None[string](), h.daemon)
	compactMsg := decodeHookContent(t, compactReply)
	require.Contains(t, compactMsg, "<subfleet_restored")
	require.Contains(t, compactMsg, "<orchestrator_token>"+saved.OrchestratorToken+"</orchestrator_token>")
	require.Contains(t, compactMsg, `<active_workflow run_id="`+runState.ID+`"`)
	require.Contains(t, compactMsg, `<session id="`+child.LocalID+`" agent="extractor"`)

	// Act & Assert resume restores active workflow and child sessions via Daemon.Restore.
	resumePayload := fmt.Sprintf(`{"session_id":"pi-main","cwd":%q,"reason":"resume"}`, h.workDir)
	resumeReply := h.runHook(t, domainclient.EventSessionStart, resumePayload, mo.None[string](), h.daemon)
	resumeMsg := decodeHookContent(t, resumeReply)
	require.Contains(t, resumeMsg, "<subfleet_restored")
	require.Contains(t, resumeMsg, "<orchestrator_token>"+saved.OrchestratorToken+"</orchestrator_token>")
	require.Contains(t, resumeMsg, `<active_workflow run_id="`+runState.ID+`"`)
	require.Contains(t, resumeMsg, `<session id="`+child.LocalID+`" agent="extractor"`)

	// Act & Assert reload fails open with "{}\n" and makes no daemon HTTP request.
	beforeReloadReqs := h.requests.Load()
	reloadReply := h.runHook(
		t,
		domainclient.EventSessionStart,
		fmt.Sprintf(`{"session_id":"pi-main","cwd":%q,"reason":"reload"}`, h.workDir),
		mo.None[string](),
		h.daemon,
	)
	require.Equal(t, hook.EmptyHookReply, reloadReply)
	require.Equal(t, beforeReloadReqs, h.requests.Load())

	// Act & Assert top-level resume with no saved token falls back to Daemon.SessionStart and persists the new token.
	missingPayload := fmt.Sprintf(`{"session_id":"pi-untracked","cwd":%q,"reason":"resume"}`, h.workDir)
	missingReply := h.runHook(t, domainclient.EventSessionStart, missingPayload, mo.None[string](), h.daemon)
	missingMsg := decodeHookContent(t, missingReply)
	missingState, err := h.store.Load("pi-untracked")
	require.NoError(t, err)
	require.NotEmpty(t, missingState.OrchestratorToken)
	require.Contains(t, missingMsg, "<subfleet>")
	require.Contains(t, missingMsg, "<orchestrator_token>"+missingState.OrchestratorToken+"</orchestrator_token>")

	// Act & Assert top-level compact with stale token falls back to Daemon.SessionStart and replaces saved token.
	require.NoError(t, h.store.SaveSessionStart("pi-stale", "sfo_stale_unknown_token", ""))
	stalePayload := fmt.Sprintf(`{"session_id":"pi-stale","cwd":%q}`, h.workDir)
	staleReply := h.runHook(t, domainclient.EventCompact, stalePayload, mo.None[string](), h.daemon)
	staleMsg := decodeHookContent(t, staleReply)
	staleState, err := h.store.Load("pi-stale")
	require.NoError(t, err)
	require.NotEmpty(t, staleState.OrchestratorToken)
	require.NotEqual(t, "sfo_stale_unknown_token", staleState.OrchestratorToken)
	require.Contains(t, staleMsg, "<subfleet>")
	require.Contains(t, staleMsg, "<orchestrator_token>"+staleState.OrchestratorToken+"</orchestrator_token>")

	// Act & Assert unknown reason fails open with "{}\n" and makes no daemon HTTP request.
	beforeUnknownReqs := h.requests.Load()
	unknownReply := h.runHook(
		t,
		domainclient.EventSessionStart,
		`{"session_id":"pi-main","cwd":"/tmp","reason":"unexpected"}`,
		mo.None[string](),
		h.daemon,
	)
	require.Equal(t, hook.EmptyHookReply, unknownReply)
	require.Equal(t, beforeUnknownReqs, h.requests.Load())
}

// TestPiHookPostToolTokenCapture verifies post-tool token capture and init-only response scanning.
func TestPiHookPostToolTokenCapture(t *testing.T) {
	t.Parallel()

	// Arrange in-process daemon and two real orchestrator tokens issued by the daemon.
	h := newHookHarness(t)
	_ = h.runHook(
		t,
		domainclient.EventSessionStart,
		fmt.Sprintf(`{"session_id":"seed-1","cwd":%q,"reason":"startup"}`, h.workDir),
		mo.None[string](),
		h.daemon,
	)
	seed1, err := h.store.Load("seed-1")
	require.NoError(t, err)
	token := seed1.OrchestratorToken
	require.NotEmpty(t, token)

	_ = h.runHook(
		t,
		domainclient.EventSessionStart,
		fmt.Sprintf(`{"session_id":"seed-2","cwd":%q,"reason":"startup"}`, h.workDir),
		mo.None[string](),
		h.daemon,
	)
	seed2, err := h.store.Load("seed-2")
	require.NoError(t, err)
	token2 := seed2.OrchestratorToken
	require.NotEmpty(t, token2)
	require.NotEqual(t, token, token2)

	// Act: capture token from mcp__subfleet__init tool_response.
	initPostTool := fmt.Sprintf(
		`{"session_id":"pi-post","tool_name":"mcp__subfleet__init","tool_input":{},`+
			`"tool_response":{"content":[{"type":"text","text":"{\"orchestrator_token\": \"%s\"}"}]}}`,
		token,
	)
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, domainclient.EventPostTool, initPostTool, mo.None[string](), h.daemon),
	)

	// Assert StateStore recorded the token.
	st, err := h.store.Load("pi-post")
	require.NoError(t, err)
	require.Equal(t, token, st.OrchestratorToken)

	// Act: non-init Subfleet tool with token only in tool_response must NOT overwrite StateStore.
	wfPostTool := `{"session_id":"pi-post","tool_name":"mcp__subfleet__workflow_transition",` +
		`"tool_input":{"run_id":"r1","revision":1,"to":"done","basis":"ok"},` +
		`"tool_response":{"content":[{"type":"text","text":"{\"orchestrator_token\":\"sfo_should_not_overwrite\"}"}]}}`
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, domainclient.EventPostTool, wfPostTool, mo.None[string](), h.daemon),
	)
	st, err = h.store.Load("pi-post")
	require.NoError(t, err)
	require.Equal(t, token, st.OrchestratorToken)

	// Act: non-Subfleet tool must NOT overwrite StateStore.
	bashPostTool := `{"session_id":"pi-post","tool_name":"bash","tool_input":{"command":"echo hi"},` +
		`"tool_response":"{\"orchestrator_token\":\"sfo_bash\"}"}`
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, domainclient.EventPostTool, bashPostTool, mo.None[string](), h.daemon),
	)
	st, err = h.store.Load("pi-post")
	require.NoError(t, err)
	require.Equal(t, token, st.OrchestratorToken)

	// Act: Subfleet tool with orchestrator_token in tool_input updates StateStore.
	statusPostTool := fmt.Sprintf(
		`{"session_id":"pi-post","tool_name":"mcp__subfleet__subagent_status",`+
			`"tool_input":{"orchestrator_token":%q},"tool_response":{}}`,
		token2,
	)
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, domainclient.EventPostTool, statusPostTool, mo.None[string](), h.daemon),
	)
	st, err = h.store.Load("pi-post")
	require.NoError(t, err)
	require.Equal(t, token2, st.OrchestratorToken)

	// Assert compact now restores using the updated token from StateStore.
	compactPayload := fmt.Sprintf(`{"session_id":"pi-post","cwd":%q}`, h.workDir)
	compactReply := h.runHook(t, domainclient.EventCompact, compactPayload, mo.None[string](), h.daemon)
	compactMsg := decodeHookContent(t, compactReply)
	require.Contains(t, compactMsg, "<subfleet_restored")
	require.Contains(t, compactMsg, "<orchestrator_token>"+token2+"</orchestrator_token>")
}

// TestPiHookDelegatedSessionsAndFailOpen verifies delegated leaf/orchestrating roles and daemon-down fail-open.
func TestPiHookDelegatedSessionsAndFailOpen(t *testing.T) {
	t.Parallel()

	// Arrange parent orchestrator, leaf session (extractor), and orchestrating session (analyst).
	h := newHookHarness(t)
	_ = h.runHook(
		t,
		domainclient.EventSessionStart,
		fmt.Sprintf(`{"session_id":"parent","cwd":%q,"reason":"startup"}`, h.workDir),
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

	// Act & Assert leaf subagent receives "{}\n" on startup, resume, and compact (never falls back to top-level).
	for _, reason := range []string{"startup", "resume"} {
		payload := fmt.Sprintf(`{"session_id":"leaf-sess","cwd":%q,"reason":%q}`, h.workDir, reason)
		reply := h.runHook(t, domainclient.EventSessionStart, payload, mo.Some(leaf.ID), h.daemon)
		require.Equal(t, hook.EmptyHookReply, reply)
	}
	leafCompactPayload := fmt.Sprintf(`{"session_id":"leaf-sess","cwd":%q}`, h.workDir)
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, domainclient.EventCompact, leafCompactPayload, mo.Some(leaf.ID), h.daemon),
	)

	// Act & Assert orchestrating subagent startup returns permitted catalogs and child token without initial_workflow.
	analystStart := fmt.Sprintf(`{"session_id":"analyst-sess","cwd":%q,"reason":"startup"}`, h.workDir)
	analystReply := h.runHook(t, domainclient.EventSessionStart, analystStart, mo.Some(analyst.ID), h.daemon)
	analystMsg := decodeHookContent(t, analystReply)
	analystState, err := h.store.Load("analyst-sess")
	require.NoError(t, err)
	require.NotEmpty(t, analystState.OrchestratorToken)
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
	analystCompact := fmt.Sprintf(`{"session_id":"analyst-sess","cwd":%q}`, h.workDir)
	analystCompactReply := h.runHook(t, domainclient.EventCompact, analystCompact, mo.Some(analyst.ID), h.daemon)
	analystCompactMsg := decodeHookContent(t, analystCompactReply)
	require.Contains(t, analystCompactMsg, "<subfleet_restored")
	require.Contains(t, analystCompactMsg, `<active_workflow run_id="`+delegatedRun.ID+`"`)
	require.Contains(
		t,
		analystCompactMsg,
		"<orchestrator_token>"+analystState.OrchestratorToken+"</orchestrator_token>",
	)

	// Act & Assert delegated nested orchestrator without saved token restores via bound session without fallback.
	delegatedUntrackedCompact := fmt.Sprintf(`{"session_id":"analyst-untracked","cwd":%q}`, h.workDir)
	delegatedUntrackedReply := h.runHook(
		t,
		domainclient.EventCompact,
		delegatedUntrackedCompact,
		mo.Some(analyst.ID),
		h.daemon,
	)
	delegatedUntrackedMsg := decodeHookContent(t, delegatedUntrackedReply)
	require.Contains(t, delegatedUntrackedMsg, "<subfleet_restored")
	require.NotContains(t, delegatedUntrackedMsg, "<subfleet>")
	require.Contains(t, delegatedUntrackedMsg, `<active_workflow run_id="`+delegatedRun.ID+`"`)
	untrackedState, err := h.store.Load("analyst-untracked")
	require.NoError(t, err)
	require.Empty(t, untrackedState.OrchestratorToken)

	// Act & Assert unreachable daemon fails open with "{}\n" cleanly.
	downDaemon := hookclient.New("http://127.0.0.1:1", 200*time.Millisecond)
	startupDownPayload := fmt.Sprintf(`{"session_id":"down-sess","cwd":%q,"reason":"startup"}`, h.workDir)
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, domainclient.EventSessionStart, startupDownPayload, mo.None[string](), downDaemon),
	)
	compactDownPayload := fmt.Sprintf(`{"session_id":"down-sess","cwd":%q}`, h.workDir)
	require.Equal(
		t,
		hook.EmptyHookReply,
		h.runHook(t, domainclient.EventCompact, compactDownPayload, mo.None[string](), downDaemon),
	)
}
