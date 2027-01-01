//go:build !integration

package memory

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// TestPickProjectStatusOnStoreError keeps authoritative project counts when the derived count fails.
func TestPickProjectStatusOnStoreError(t *testing.T) {
	t.Parallel()
	// Arrange one healthy global read, a durable project read, and a separate derived project failure.
	ctl := gomock.NewController(t)
	store, source := NewMockIndexStore(ctl), NewMockHistorySource(ctl)
	service := New(store, source, nil, nil, nil, enabledMemory())
	storeErr := errors.New("project index read failed")
	store.EXPECT().StatusCounts(gomock.Any(), mo.None[string](), "").Return(IndexCounts{}, nil)
	store.EXPECT().StorageError().Return(nil)
	source.EXPECT().ResolveProjectCounts(gomock.Any(), "work").Return(ProjectMemoryCounts{
		Excluded:           false,
		ChatsCount:         7,
		ArchivedChatsCount: 1,
	}, nil)
	store.EXPECT().StatusCounts(gomock.Any(), mo.Some("work"), "").Return(IndexCounts{}, storeErr)
	// Act by reading diagnostics for the selected project.
	snapshot, err := service.Status(t.Context(), false, mo.Some("work"))
	// Assert the operator still gets authoritative counts and the complete original derived-store error.
	require.NoError(t, err)
	require.Equal(t, mo.Some(storeErr.Error()), snapshot.Index.StorageError)
	require.Equal(t, 7, snapshot.Project.OrEmpty().ChatsCount)
}

// TestRebuildErrorReleasesAdmission ensures a failed recreation does not strand a rebuild in progress.
func TestRebuildErrorReleasesAdmission(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange two failed recreations with intact caller admission.
		store := NewMockIndexStore(gomock.NewController(t))
		service := New(store, nil, nil, nil, nil, enabledMemory())
		failure := errors.New("cannot recreate disposable database")
		store.EXPECT().Recreate(gomock.Any()).Return(failure).Times(2)
		// Act by admitting a rebuild and letting asynchronous work finish.
		require.NoError(t, service.Rebuild(t.Context()))
		synctest.Wait()
		// Assert the original error is retained and a retry is immediately admissible.
		require.ErrorIs(t, service.diagnostics.storageErr, failure)
		require.False(t, service.diagnostics.rebuilding)
		require.NoError(t, service.Rebuild(t.Context()))
		synctest.Wait()
		require.NoError(t, service.Close(t.Context()))
	})
}

// TestIndexConversationSkipsRemovedAndExcludedRows avoids derived writes for durable changes after enumeration.
func TestIndexConversationSkipsRemovedAndExcludedRows(t *testing.T) {
	t.Parallel()
	// Arrange a root that disappears during one read and is excluded before a later write.
	ctl := gomock.NewController(t)
	store, source := NewMockIndexStore(ctl), NewMockHistorySource(ctl)
	service := New(store, source, nil, nil, nil, enabledMemory())
	g := service.snapshot()
	root := testRoot("orch-1", "work")
	root.MemoryExcluded = true
	c := testConversation(root.RootID, root.ProjectKey)
	after := Watermark{
		SourceCursor: 1,
		EventSeq:     0,
	}
	req := ConversationRead{
		Key:         c.Key,
		After:       after,
		SettledOnly: true,
	}
	source.EXPECT().ReadManagedConversation(gomock.Any(), req).Return(ManagedConversation{}, memory.ErrTargetNotFound)
	source.EXPECT().ReadManagedConversation(gomock.Any(), req).Return(ManagedConversation{
		Conversation: c,
		Watermark: Watermark{
			SourceCursor: 2,
			EventSeq:     0,
		},
		ChildSettlements: nil,
		Attempts:         []ManagedAttempt{testAttempt(1)},
	}, nil)
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil)
	// Act and assert neither read advances an index position or produces a stale chunk write.
	for range 2 {
		watermark, err := service.indexConversation(t.Context(), g, c, after)
		require.NoError(t, err)
		require.Equal(t, after, watermark)
	}
	// Act and assert a fresh root check observes cancellation without consulting an already stale source.
	require.NoError(t, service.Close(t.Context()))
	require.ErrorIs(t, service.checkRoot(t.Context(), g, root.RootID), context.Canceled)
}

// TestRecallPreservesDurableReadFailures distinguishes an unavailable history source from an empty search result.
func TestRecallPreservesDurableReadFailures(t *testing.T) {
	t.Parallel()
	// Arrange failures at eligibility and during exact fallback over a previously eligible conversation.
	source := NewMockHistorySource(gomock.NewController(t))
	service := New(nil, source, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	identity := testConversation(root.RootID, root.ProjectKey)
	eligible := EligibleConversations{
		Watermarks:              nil,
		Conversations:           []Conversation{identity},
		Roots:                   map[string]RootEligibility{root.RootID: root},
		ExcludedProjectsOmitted: false,
	}
	unavailable := errors.New("history unavailable")
	source.EXPECT().
		ResolveEligibleConversations(gomock.Any(), gomock.Any()).
		Return(EligibleConversations{}, unavailable)
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(eligible, nil)
	source.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         identity.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).Return(
		ManagedConversation{}, unavailable)
	caller := testCaller(root, memory.ScopeCurrent)
	var request mcp.RecallRequest
	request.Query = "[.*]"
	// Act and assert neither type of durable failure is converted into an apparently complete empty result.
	for range 2 {
		out, err := service.Recall(t.Context(), caller, request)
		require.Empty(t, out.Hits)
		require.ErrorIs(t, err, unavailable)
	}
}

// TestAgentQueriesRejectInvertedDates validates two public date filters before durable reads or provider dispatch.
func TestAgentQueriesRejectInvertedDates(t *testing.T) {
	t.Parallel()
	// Arrange an authorized caller and an inverted inclusive date interval.
	service := New(nil, nil, nil, nil, nil, enabledMemory())
	caller := testCaller(testRoot("orch-1", "work"), memory.ScopeCurrent)
	since, until := mo.Some(time.Unix(2, 0)), mo.Some(time.Unix(1, 0))
	var recall mcp.RecallRequest
	recall.Query, recall.Since, recall.Until = "term", since, until
	var sessions mcp.SessionsRequest
	sessions.Since, sessions.Until = since, until
	// Act and assert neither operation accepts the inverted interval.
	_, err := service.Recall(t.Context(), caller, recall)
	var invalid memory.QueryError
	require.ErrorIs(t, err, memory.ErrInvalidQuery)
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, "until must not be earlier than since.", invalid.Hint)
	_, err = service.Sessions(t.Context(), caller, sessions)
	require.ErrorIs(t, err, memory.ErrInvalidQuery)
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, "until must not be earlier than since.", invalid.Hint)
}

// TestGetContinuationCannotChangeItsBlockFilter checks a real issued cursor remains bound to the original selection.
func TestGetContinuationCannotChangeItsBlockFilter(t *testing.T) {
	t.Parallel()
	// Arrange an assistant block longer than the initial page and issue the cursor through normal pagination.
	var initial mcp.GetRequest
	initial.BlockType = memory.BlockFilterConversation
	position, err := getPosition(initial, "orch-1", 1)
	require.NoError(t, err)
	stamp := time.Unix(1, 0)
	turn := historyTurn{
		number: 1,
		blocks: []historyBlock{makeBlock(memory.BlockAssistant, "long", 1, 0, stamp)},
	}
	first, err := getPage([]historyTurn{turn}, position, 1, mcp.GetResponse{})
	require.NoError(t, err)
	require.True(t, first.NextCursor.IsSome())
	// Act and assert changing categories cannot broaden or otherwise alter the continued read.
	var continued mcp.GetRequest
	continued.Cursor, continued.BlockType = first.NextCursor, memory.BlockFilterToolOutput
	_, err = getPosition(continued, "orch-1", 1)
	var invalid memory.QueryError
	require.ErrorIs(t, err, memory.ErrInvalidQuery)
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, "block_type must be omitted or match the original cursor filter.", invalid.Hint)
	// Act and assert that confirming the original selection still permits the next rune.
	continued.BlockType = initial.BlockType
	next, err := getPosition(continued, "orch-1", 1)
	require.NoError(t, err)
	require.Equal(t, 1, next.Offset)
}

// TestQueryRejectsEmptyVectors prevents missing query vectors from entering cosine ranking.
func TestQueryRejectsEmptyVectors(t *testing.T) {
	t.Parallel()
	// Arrange an empty query response and a provider with the standard capped deadline.
	embedder := NewMockEmbedder(gomock.NewController(t))
	cfg := enabledMemory()
	provider := testEmbedding("model")
	cfg.Embeddings = mo.Some(provider)
	provider.Timeout = queryDeadline
	service := New(nil, nil, nil, embedder, nil, cfg)
	req := EmbedRequest{
		Provider: provider,
		Texts:    []string{"query: query"},
	}
	embedder.EXPECT().Embed(gomock.Any(), req).Return(nil, nil)
	embedder.EXPECT().Embed(gomock.Any(), req).Return([][]float32{{}}, nil)
	for range 2 {
		// Act by requesting a query vector against the empty adapter response.
		vector, err := service.queryVector(t.Context(), service.snapshot(), "query")
		// Assert both empty response shapes degrade without returning a query vector.
		require.Empty(t, vector)
		require.Error(t, err)
		require.ErrorIs(t, service.diagnostics.embeddingErr, err)
	}
}
