//go:build !integration

package web

import (
	"errors"
	"net/http"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestMemoryHTTPFailures checks that invalid, unavailable and missing requests keep distinct HTTP statuses.
func TestMemoryHTTPFailures(t *testing.T) {
	t.Parallel()
	// Arrange a controller with typed memory and workspace ports.
	ctrl := gomock.NewController(t)
	mem, projects := NewMockMemoryUsecase(ctrl), NewMockProjectUsecase(ctrl)
	svc := New(nil, nil, nil, nil, nil, nil, projects, nil, nil, mem, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ctx := gomock.Any()
	cause := errors.New("original diagnostic")
	mem.EXPECT().SearchHistory(ctx, SearchRequest{
		Query:            "needle",
		Scope:            memory.ScopeAll,
		TaskID:           mo.None[string](),
		SessionID:        mo.None[string](),
		ProjectKey:       mo.None[string](),
		GroupFilter:      projectgroup.Filter{},
		IncludeArchived:  mo.Some(false),
		IncludeSubagents: mo.None[bool](),
		BlockKinds:       nil,
		Period:           "",
		Exact:            false,
		Limit:            0,
	}).Return(SearchResponse{}, memory.ErrMemoryDisabled)
	mem.EXPECT().SearchHistory(ctx, SearchRequest{
		Query:            "needle",
		Scope:            memory.ScopeAll,
		TaskID:           mo.None[string](),
		SessionID:        mo.None[string](),
		ProjectKey:       mo.None[string](),
		GroupFilter:      projectgroup.Filter{},
		IncludeArchived:  mo.None[bool](),
		IncludeSubagents: mo.None[bool](),
		BlockKinds:       []memory.BlockFilter{memory.BlockFilterConversation, memory.BlockFilterToolOutput},
		Period:           "1d",
		Exact:            false,
		Limit:            0,
	}).Return(SearchResponse{
		Mode:                    memory.ModeHybrid,
		DegradedReason:          mo.None[string](),
		ExcludedProjectsOmitted: false,
		Hits:                    nil,
	}, nil)
	mem.EXPECT().SearchHistory(ctx, SearchRequest{
		Query:      "needle",
		Scope:      memory.ScopeAll,
		TaskID:     mo.None[string](),
		SessionID:  mo.None[string](),
		ProjectKey: mo.None[string](),
		GroupFilter: projectgroup.Filter{
			GroupIDs:         []string{"grp_a"},
			IncludeUngrouped: true,
		},
		IncludeArchived:  mo.None[bool](),
		IncludeSubagents: mo.None[bool](),
		BlockKinds:       nil,
		Period:           "",
		Exact:            false,
		Limit:            0,
	}).Return(SearchResponse{
		Mode:                    memory.ModeHybrid,
		DegradedReason:          mo.None[string](),
		ExcludedProjectsOmitted: false,
		Hits:                    nil,
	}, nil)
	mem.EXPECT().SearchHistory(ctx, gomock.Any()).Return(SearchResponse{}, memory.ErrTargetNotFound)
	mem.EXPECT().SearchHistory(ctx, gomock.Any()).Return(SearchResponse{}, cause)
	mem.EXPECT().FindInConversation(ctx, gomock.Any()).Return(FindResponse{}, memory.ErrInvalidQuery)
	mem.EXPECT().FindInConversation(ctx, gomock.Any()).Return(FindResponse{}, memory.ErrTargetNotFound)
	mem.EXPECT().FindInConversation(ctx, gomock.Any()).Return(FindResponse{}, cause)
	mem.EXPECT().Status(ctx, true, mo.None[string]()).Return(StatusSnapshot{
		Enabled:         true,
		InteractiveMode: "",
		Embeddings:      ProviderStatus{},
		Reranker:        ProviderStatus{},
		Index:           IndexStatus{},
		Project:         mo.None[ProjectStatus](),
	}, nil)
	mem.EXPECT().Status(ctx, false, mo.None[string]()).Return(StatusSnapshot{}, cause)
	mem.EXPECT().Rebuild(ctx).Return(memory.ErrRebuildInProgress)
	mem.EXPECT().Rebuild(ctx).Return(cause)
	projects.EXPECT().
		UpdateProjectMemory(ctx, "missing", false).
		Return(ProjectMemoryReceipt{}, workspace.ErrProjectNotFound)
	projects.EXPECT().UpdateProjectMemory(ctx, "broken", true).Return(ProjectMemoryReceipt{}, cause)

	// Act and assert each route translates the application outcome without losing operator diagnostics.
	const base = "/api/v1/web/memory/"
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodGet, base + "search?q=needle&scope=unknown", "", 400},
		{http.MethodGet, base + "search?q=needle&scope=groups", "", 400},
		{http.MethodGet, base + "search?q=needle&scope=groups&group=%20", "", 400},
		{http.MethodGet, base + "search?q=needle&scope=all&group=grp_a", "", 400},
		{http.MethodGet, base + "search?q=needle&scope=project&project_key=p&group=grp_a", "", 400},
		{http.MethodGet, base + "search?q=needle&scope=all&limit=0", "", 400},
		{http.MethodGet, base + "search?q=needle&scope=all&include_archived=false", "", 409},
		{
			http.MethodGet,
			base + "search?q=needle&scope=all&block_kind=conversation&block_kind=tool_output&period=1d",
			"",
			200,
		},
		{http.MethodGet, base + "search?q=needle&scope=groups&group=ungrouped&group=grp_a", "", 200},
		{http.MethodGet, base + "search?q=needle&scope=current&session_id=missing", "", 400},
		{http.MethodGet, base + "search?q=needle&scope=project&project_key=broken", "", 500},
		{http.MethodGet, base + "find?limit=201&q=x", "", 400},
		{http.MethodGet, base + "find?q=x", "", 400},
		{http.MethodGet, base + "find?session_id=missing&q=x", "", 404},
		{http.MethodGet, base + "find?task_id=broken&q=x", "", 500},
		{http.MethodGet, base + "status", "", 500},
		{http.MethodPost, base + "rebuild", "", 409},
		{http.MethodPost, base + "rebuild", "", 500},
		{http.MethodPut, "/api/v1/web/projects/missing/memory", `{}`, 400},
		{http.MethodPut, "/api/v1/web/projects/missing/memory", `{"excluded":false}`, 404},
		{http.MethodPut, "/api/v1/web/projects/broken/memory", `{"excluded":true}`, 500},
	} {
		response := workspaceHTTP(t, svc, tc.method, tc.path, tc.body)
		require.Equal(t, tc.status, response.Code, "%s %s: %s", tc.method, tc.path, response.Body)
		if tc.status == 500 {
			require.JSONEq(t, `{"error":"original diagnostic"}`, response.Body.String())
		}
	}
	// Assert the summary response does not expose a full diagnostic snapshot.
	summary := workspaceHTTP(t, svc, http.MethodGet, base+"status?summary=true", "")
	require.Equal(t, http.StatusOK, summary.Code)
	require.JSONEq(t, `{"enabled":true}`, summary.Body.String())
}

// TestMemoryStatusETA verifies rebuild and embedding ETA fields respect phase separation on the wire.
func TestMemoryStatusETA(t *testing.T) {
	t.Parallel()
	// Arrange a status response during rebuild and a follow-up response during embedding catch-up.
	ctrl := gomock.NewController(t)
	mem := NewMockMemoryUsecase(ctrl)
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, mem, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ctx := gomock.Any()
	snapshot := func(index IndexStatus) StatusSnapshot {
		return StatusSnapshot{
			Enabled:         true,
			InteractiveMode: memory.ModeHybrid,
			Embeddings: ProviderStatus{
				Status: memory.ProviderHealthy,
				Model:  mo.Some("bge-m3"),
				Error:  mo.None[string](),
			},
			Reranker: ProviderStatus{
				Status: memory.ProviderDisabled,
				Model:  mo.None[string](),
				Error:  mo.None[string](),
			},
			Index:   index,
			Project: mo.None[ProjectStatus](),
		}
	}
	gomock.InOrder(
		mem.EXPECT().Status(ctx, false, mo.None[string]()).Return(snapshot(IndexStatus{
			ChunksTotal:          1200,
			EmbeddingsPending:    300,
			Rebuilding:           true,
			RebuildDone:          40,
			RebuildTotal:         100,
			RebuildETASeconds:    mo.Some(int64(25)),
			EmbeddingsETASeconds: mo.None[int64](),
			StorageError:         mo.None[string](),
		}), nil),
		mem.EXPECT().Status(ctx, false, mo.None[string]()).Return(snapshot(IndexStatus{
			ChunksTotal:          2000,
			EmbeddingsPending:    500,
			Rebuilding:           false,
			RebuildDone:          100,
			RebuildTotal:         100,
			RebuildETASeconds:    mo.None[int64](),
			EmbeddingsETASeconds: mo.Some(int64(180)),
			StorageError:         mo.None[string](),
		}), nil),
	)

	// Act by fetching status while rebuilding.
	rebuilding := workspaceHTTP(t, svc, http.MethodGet, "/api/v1/web/memory/status", "")
	// Assert rebuild_eta_seconds is exposed and embeddings_eta_seconds is omitted during rebuild.
	require.Equal(t, http.StatusOK, rebuilding.Code)
	require.JSONEq(t, `{
		"enabled": true,
		"interactive_mode": "hybrid",
		"embeddings": {"status": "healthy", "model": "bge-m3"},
		"reranker": {"status": "disabled"},
		"index": {
			"chunks_total": 1200,
			"embeddings_pending": 300,
			"rebuilding": true,
			"rebuild_done": 40,
			"rebuild_total": 100,
			"rebuild_eta_seconds": 25
		}
	}`, rebuilding.Body.String())

	// Act by fetching status once rebuild finishes and embeddings drain.
	embedding := workspaceHTTP(t, svc, http.MethodGet, "/api/v1/web/memory/status", "")
	// Assert embeddings_eta_seconds is exposed and rebuild progress/ETA are omitted.
	require.Equal(t, http.StatusOK, embedding.Code)
	require.JSONEq(t, `{
		"enabled": true,
		"interactive_mode": "hybrid",
		"embeddings": {"status": "healthy", "model": "bge-m3"},
		"reranker": {"status": "disabled"},
		"index": {
			"chunks_total": 2000,
			"embeddings_pending": 500,
			"rebuilding": false,
			"embeddings_eta_seconds": 180
		}
	}`, embedding.Body.String())
}
