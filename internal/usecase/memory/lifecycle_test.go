//go:build !integration

package memory

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/n-r-w/subfleet/internal/controller/web"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// TestDocumentFingerprintReload checks that query changes retain compatible vectors and model changes fence them.
func TestDocumentFingerprintReload(t *testing.T) {
	t.Parallel()
	// Arrange an active embedding configuration and a stored diagnostic.
	cfg := enabledMemory()
	provider := testEmbedding("first")
	cfg.Embeddings = mo.Some(provider)
	service := New(nil, nil, nil, nil, nil, cfg)
	before := service.snapshot()
	providerErr := errors.New("old failure")
	service.recordProvider(t.Context(), before, true, providerErr)
	// Act by changing query and key settings, without changing document compatibility.
	provider.QueryPrefix = "new query"
	provider.APIKeyEnv = mo.Some("PROVIDER_KEY")
	cfg.Embeddings = mo.Some(provider)
	applied := service.ApplyConfig(cfg)
	same := service.snapshot()
	// Assert the new configuration was applied without invalidating compatible embeddings.
	require.True(t, applied)
	require.Equal(t, before.fingerprint, same.fingerprint)
	require.Equal(t, before.epoch, same.epoch)
	require.NoError(t, before.ctx.Err())
	require.NoError(t, service.diagnostics.embeddingErr)
	service.recordProvider(t.Context(), before, true, providerErr)
	require.NoError(t, service.diagnostics.embeddingErr)
	// Act by reapplying the identical configuration.
	applied = service.ApplyConfig(cfg)
	// Assert it did not replace the active configuration.
	require.False(t, applied)

	// Act and assert that document model changes and disabling each fence older generations.
	provider.Model = "second"
	cfg.Embeddings = mo.Some(provider)
	service.ApplyConfig(cfg)
	changed := service.snapshot()
	require.NotEqual(t, same.fingerprint, changed.fingerprint)
	require.ErrorIs(t, same.ctx.Err(), context.Canceled)
	cfg.Enabled = false
	service.ApplyConfig(cfg)
	require.Empty(t, service.snapshot().fingerprint)
	require.ErrorIs(t, changed.ctx.Err(), context.Canceled)
	require.NoError(t, service.Close(t.Context()))
}

// TestPurgeFencesBlockedEmbedding proves cancellation prevents a late successful provider response from writing.
func TestPurgeFencesBlockedEmbedding(t *testing.T) {
	t.Parallel()
	// Arrange a provider that observes cancellation but races by returning a completed response anyway.
	control := gomock.NewController(t)
	store, history, provider := NewMockIndexStore(control), NewMockHistorySource(control), NewMockEmbedder(control)
	cfg := enabledMemory()
	cfg.Embeddings = mo.Some(testEmbedding("model"))
	service := New(store, history, nil, provider, nil, cfg)
	g := service.snapshot()
	root := testRoot("orch-1", "work")
	history.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil)
	called := make(chan struct{})
	provider.EXPECT().
		Embed(gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, _ EmbedRequest) ([][]float32, error) {
			close(called)
			<-ctx.Done()
			return [][]float32{{1, 0}}, nil
		})
	store.EXPECT().DeleteByProject(gomock.Any(), root.ProjectKey).Return(nil)
	ctx, cancel := generationContext(t.Context(), g)
	defer cancel()
	result := make(chan error, 1)
	// Act by purging the project after the provider has received the admitted request.
	go func() { result <- service.embedBatch(ctx, g, []Chunk{rankChunk(1, 1, memory.BlockAssistant, "text")}) }()
	awaitSignal(t, called)
	service.PurgeProject(t.Context(), root.ProjectKey)
	// Assert the index never receives the late vector and stale health is not published.
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("embedding did not finish")
	}
	require.NoError(t, service.diagnostics.embeddingErr)
	require.NoError(t, service.Close(t.Context()))
}

// TestRebuildSingleFlight checks pre-start admission, contention, and shutdown of an active rebuild.
func TestRebuildSingleFlight(t *testing.T) {
	t.Parallel()
	// Arrange a real service lifecycle whose storage recreation can only finish on cancellation.
	store := NewMockIndexStore(gomock.NewController(t))
	service := New(store, nil, nil, nil, nil, enabledMemory())
	entered := make(chan struct{})
	store.EXPECT().Recreate(gomock.Any()).DoAndReturn(func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	})
	// Act by starting rebuild before Start and trying to admit another.
	require.NoError(t, service.Rebuild(t.Context()))
	awaitSignal(t, entered)
	// Assert one rebuild is active; Close joins it and prevents further admission.
	require.ErrorIs(t, service.Rebuild(t.Context()), memory.ErrRebuildInProgress)
	require.NoError(t, service.Close(t.Context()))
	require.ErrorIs(t, service.Rebuild(t.Context()), context.Canceled)
	inactive := New(nil, nil, nil, nil, nil, config.MemoryConfig{})
	require.ErrorIs(t, inactive.Rebuild(t.Context()), memory.ErrMemoryDisabled)
	require.NoError(t, inactive.Close(t.Context()))
}

// TestStatusReportsIndependentDiagnostics preserves full provider and storage errors and queued project state.
func TestStatusReportsIndependentDiagnostics(t *testing.T) {
	t.Parallel()
	// Arrange independent provider, index and project diagnostics without starting workers.
	control := gomock.NewController(t)
	store, history := NewMockIndexStore(control), NewMockHistorySource(control)
	cfg := enabledMemory()
	cfg.Embeddings = mo.Some(testEmbedding("vectors"))
	cfg.Reranker = mo.Some(config.MemoryRerankerConfig{
		BaseURL:   "http://example.test",
		Model:     "reranker",
		APIKeyEnv: mo.None[string](),
		Timeout:   time.Second,
		MinScore:  mo.None[float64](),
	})
	service := New(store, history, nil, nil, nil, cfg)
	g := service.snapshot()
	service.recordProvider(t.Context(), g, true, errors.New("provider detail"))
	service.recordProvider(t.Context(), g, false, nil)
	service.recordStorage(t.Context(), errors.New("storage detail"))
	require.True(t, service.EnqueueProject(t.Context(), "work"))
	store.EXPECT().StatusCounts(gomock.Any(), mo.None[string](), g.fingerprint).Return(IndexCounts{
		Chunks:            11,
		EmbeddingsPending: 4,
	}, nil)
	store.EXPECT().StorageError().Return(nil)
	history.EXPECT().ResolveProjectCounts(gomock.Any(), "work").Return(ProjectMemoryCounts{
		Excluded:           false,
		ChatsCount:         7,
		ArchivedChatsCount: 2,
	}, nil)
	store.EXPECT().StatusCounts(gomock.Any(), mo.Some("work"), g.fingerprint).Return(IndexCounts{
		Chunks:            8,
		EmbeddingsPending: 3,
	}, nil)
	// Act by reading full project diagnostics.
	status, err := service.Status(t.Context(), false, mo.Some("work"))
	// Assert independent availability and durable/index counts.
	require.NoError(t, err)
	require.Equal(t, memory.ModeFullTextFallback, status.InteractiveMode)
	require.Equal(t, memory.ProviderUnavailable, status.Embeddings.Status)
	require.Equal(t, mo.Some("provider detail"), status.Embeddings.Error)
	require.Equal(t, memory.ProviderHealthy, status.Reranker.Status)
	require.Equal(t, mo.Some("storage detail"), status.Index.StorageError)
	require.Equal(t, web.ProjectStatus{
		Excluded:           false,
		IndexingQueued:     true,
		ChunksCount:        8,
		ChatsCount:         7,
		ArchivedChatsCount: 2,
	}, status.Project.OrEmpty())
	require.NoError(t, service.Close(t.Context()))
}

// TestEmbeddingPoisonDoesNotStarveBacklog verifies bounded retries under virtual time.
func TestEmbeddingPoisonDoesNotStarveBacklog(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange one failing payload and a later independent chunk from the same eligible root.
		control := gomock.NewController(t)
		store, history, provider := NewMockIndexStore(control), NewMockHistorySource(control), NewMockEmbedder(control)
		cfg := enabledMemory()
		model := testEmbedding("model")
		cfg.Embeddings = mo.Some(model)
		service := New(store, history, nil, provider, nil, cfg)
		g := service.snapshot()
		root := testRoot("orch-1", "work")
		poison, healthy := rankChunk(
			1,
			1,
			memory.BlockAssistant,
			"poison",
		), rankChunk(
			2,
			2,
			memory.BlockAssistant,
			"healthy",
		)
		failure := errors.New("bad payload")
		store.EXPECT().ActiveEmbeddingFingerprint(gomock.Any()).Return(g.fingerprint, nil)
		history.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).Times(4)
		gomock.InOrder(
			store.EXPECT().
				NextUnembeddedBatch(gomock.Any(), g.fingerprint, []int64(nil), embeddingBatch).
				Return([]Chunk{poison}, nil).
				Times(3),
			store.EXPECT().
				NextUnembeddedBatch(gomock.Any(), g.fingerprint, []int64{poison.ID}, embeddingBatch).
				Return([]Chunk{healthy}, nil),
			store.EXPECT().SaveEmbeddings(gomock.Any(), g.fingerprint, []ChunkEmbedding{
				{ChunkID: healthy.ID, ContentHash: healthy.ContentHash, Vector: []float32{.6, .8}},
			}).Return(nil),
			store.EXPECT().
				NextUnembeddedBatch(gomock.Any(), g.fingerprint, []int64{poison.ID}, embeddingBatch).
				Return(nil, nil),
		)
		provider.EXPECT().Embed(gomock.Any(), EmbedRequest{
			Provider: model,
			Texts:    []string{"document: poison"},
		}).Return(nil, failure).Times(3)
		provider.EXPECT().Embed(gomock.Any(), EmbedRequest{
			Provider: model,
			Texts:    []string{"document: healthy"},
		}).
			Return([][]float32{{.6, .8}}, nil)
		// Act by draining the provider backlog with the standard clock-controlled backoff.
		service.drainEmbeddings(t.Context(), g)
		// Assert successful subsequent work restores provider health, and the old payload never produced a vector.
		require.NoError(t, service.diagnostics.embeddingErr)
		require.NoError(t, service.Close(t.Context()))
	})
}

// TestStartupReconcilesOrphans checks offline vector compatibility and durable root eligibility.
func TestStartupReconcilesOrphans(t *testing.T) {
	t.Parallel()
	// Arrange two stale index records and a queued project without any eligible durable candidates.
	control := gomock.NewController(t)
	store, source := NewMockIndexStore(control), NewMockHistorySource(control)
	cfg := enabledMemory()
	cfg.Embeddings = mo.Some(testEmbedding("new"))
	service := New(store, source, nil, nil, nil, cfg)
	service.EnqueueProject(t.Context(), "work")
	g := service.snapshot()
	deleted := testConversation("orch-1", "deleted")
	excluded := testConversation("orch-2", "excluded")
	private := testRoot(excluded.RootID, excluded.ProjectKey)
	private.MemoryExcluded = true
	gomock.InOrder(
		store.EXPECT().ActiveEmbeddingFingerprint(gomock.Any()).Return("offline-old", nil),
		store.EXPECT().ClearMismatchedEmbeddings(gomock.Any(), g.fingerprint).Return(nil),
		store.EXPECT().SetActiveEmbeddingFingerprint(gomock.Any(), g.fingerprint).Return(nil),
		store.EXPECT().ListIndexedConversations(gomock.Any()).Return([]IndexedConversation{
			{Conversation: deleted, Watermark: Watermark{}, UpdatedAt: time.Time{}},
			{Conversation: excluded, Watermark: Watermark{}, UpdatedAt: time.Time{}},
		}, nil),
		source.EXPECT().ResolveRootEligibility(gomock.Any(), deleted.RootID).Return(mo.None[RootEligibility](), nil),
		source.EXPECT().ResolveRootEligibility(gomock.Any(), excluded.RootID).Return(mo.Some(private), nil),
		store.EXPECT().DeleteByRoots(gomock.Any(), []string{deleted.RootID, excluded.RootID}).Return(nil),
		source.EXPECT().ListDirtyCandidates(gomock.Any(), []string{}, true).Return(nil, nil),
	)
	// Act by running the same reconciliation pass used by the startup worker.
	var progress indexProgress
	err := service.indexPass(t.Context(), g, nil, &progress)
	// Assert the queued project is no longer waiting and reconciliation is not repeated on a clean pass.
	require.NoError(t, err)
	require.Empty(t, service.projects)
	require.False(t, service.fullScan)
	require.NoError(t, service.indexPass(t.Context(), g, nil, &progress))
	require.NoError(t, service.Close(t.Context()))
}

// TestPurgeTasksKeepsOriginalFailure uses a non-canceled post-commit context and retains storage diagnostics.
func TestPurgeTasksKeepsOriginalFailure(t *testing.T) {
	t.Parallel()
	// Arrange an already-canceled request and derived store deletion failure.
	store := NewMockIndexStore(gomock.NewController(t))
	service := New(store, nil, nil, nil, nil, enabledMemory())
	storageErr := errors.New("original delete error")
	store.EXPECT().DeleteByRoots(gomock.Any(), []string{"orch-1"}).DoAndReturn(
		func(ctx context.Context, _ []string) error {
			require.NoError(t, ctx.Err())
			return storageErr
		})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	// Act after the caller's commit.
	service.PurgeTasks(ctx, []string{"orch-1"})
	// Assert the original error remains available through operational diagnostics.
	require.ErrorIs(t, service.diagnostics.storageErr, storageErr)
	require.NoError(t, service.Close(t.Context()))
}

// TestIndexRetriesTransientWrite checks that a failed write preserves its dirty ID and prior watermark.
func TestIndexRetriesTransientWrite(t *testing.T) {
	t.Parallel()
	// Arrange an already reconciled worker, a previous watermark and a later settled attempt.
	control := gomock.NewController(t)
	store, source := NewMockIndexStore(control), NewMockHistorySource(control)
	service := New(store, source, nil, nil, nil, enabledMemory())
	service.fullScan = false
	g := service.snapshot()
	root := testRoot("orch-1", "work")
	identity := testConversation(root.RootID, root.ProjectKey)
	older, newer := Watermark{
		SourceCursor: 10,
		EventSeq:     0,
	}, Watermark{
		SourceCursor: 20,
		EventSeq:     0,
	}
	progress := indexProgress{
		epoch:     g.epoch,
		positions: map[string]Watermark{identity.Key: older},
	}
	dirty := map[string]struct{}{identity.Key: {}}
	batch := ManagedConversation{
		Conversation:     identity,
		Watermark:        newer,
		ChildSettlements: nil,
		Attempts: []ManagedAttempt{
			testAttempt(2, testItem(20, execution.EventKind(execution.Text), "answer", "latest")),
		},
	}
	source.EXPECT().
		ListDirtyCandidates(gomock.Any(), []string{identity.Key}, false).
		Return([]Conversation{identity}, nil).
		Times(2)
	source.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         identity.Key,
		After:       older,
		SettledOnly: true,
	}).Return(batch, nil).Times(2)
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).Times(2)
	writeErr := errors.New("temporary derived-store error")
	store.EXPECT().UpsertConversationChunks(gomock.Any(), gomock.Any()).Return(writeErr)
	store.EXPECT().UpsertConversationChunks(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, batch ConversationChunks) error {
			require.EqualValues(t, 2, batch.FirstTurn)
			require.Equal(t, newer, batch.Conversation.Watermark)
			require.Len(t, batch.Chunks, 1)
			return nil
		})
	// Act and assert the dirty ID and original watermark remain pending after the failed mutation.
	require.ErrorIs(t, service.indexPass(t.Context(), g, dirty, &progress), writeErr)
	require.Contains(t, dirty, identity.Key)
	require.Equal(t, older, progress.positions[identity.Key])
	// Act and assert the same durable suffix is retried and acknowledged only after the successful write.
	require.NoError(t, service.indexPass(t.Context(), g, dirty, &progress))
	require.Empty(t, dirty)
	require.Equal(t, newer, progress.positions[identity.Key])
	require.NoError(t, service.Close(t.Context()))
}

// TestEmbeddingSkipsExcludedRoots checks backlog progress without dispatching newly excluded text.
func TestEmbeddingSkipsExcludedRoots(t *testing.T) {
	t.Parallel()
	// Arrange an indexed payload that became ineligible after candidate selection.
	control := gomock.NewController(t)
	store, source, provider := NewMockIndexStore(control), NewMockHistorySource(control), NewMockEmbedder(control)
	cfg := enabledMemory()
	cfg.Embeddings = mo.Some(testEmbedding("model"))
	service := New(store, source, nil, provider, nil, cfg)
	g := service.snapshot()
	root := testRoot("orch-1", "work")
	root.MemoryExcluded = true
	chunk := rankChunk(1, 1, memory.BlockAssistant, "private")
	store.EXPECT().ActiveEmbeddingFingerprint(gomock.Any()).Return(g.fingerprint, nil)
	gomock.InOrder(
		store.EXPECT().
			NextUnembeddedBatch(gomock.Any(), g.fingerprint, []int64(nil), embeddingBatch).
			Return([]Chunk{chunk}, nil),
		source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil),
		store.EXPECT().
			NextUnembeddedBatch(gomock.Any(), g.fingerprint, []int64{chunk.ID}, embeddingBatch).
			Return(nil, nil),
	)
	// Act by draining embedding work.
	service.drainEmbeddings(t.Context(), g)
	// Assert the safe skip does not mark the provider unavailable or write any external request.
	require.NoError(t, service.diagnostics.embeddingErr)
	require.NoError(t, service.Close(t.Context()))
}

// TestEmbedBatchReusesCachedAndDeduplicatesWithinBatch skips provider work for identical hashes.
func TestEmbedBatchReusesCachedAndDeduplicatesWithinBatch(t *testing.T) {
	t.Parallel()
	// Arrange one cached chunk, two chunks sharing a new hash, and one distinct chunk, plus a fully cached batch.
	control := gomock.NewController(t)
	store, history, provider := NewMockIndexStore(control), NewMockHistorySource(control), NewMockEmbedder(control)
	cfg := enabledMemory()
	model := testEmbedding("model")
	cfg.Embeddings = mo.Some(model)
	service := New(store, history, nil, provider, nil, cfg)
	g := service.snapshot()
	root := testRoot("orch-1", "work")
	cachedChunk := rankChunk(1, 1, memory.BlockAssistant, "shared cached")
	cachedChunk.ContentHash = "hash-cached"
	dupA := rankChunk(2, 2, memory.BlockAssistant, "repeated new")
	dupA.ContentHash = "hash-dup"
	dupB := rankChunk(3, 3, memory.BlockAssistant, "repeated new")
	dupB.ContentHash = "hash-dup"
	unique := rankChunk(4, 4, memory.BlockUser, "distinct new")
	unique.ContentHash = "hash-unique"
	cachedVec := []float32{1, 0}
	dupVec := []float32{0, 1}
	uniqueVec := []float32{.6, .8}
	history.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).Times(2)
	store.EXPECT().
		LookupEmbeddingsByHash(
			gomock.Any(),
			g.fingerprint,
			[]string{cachedChunk.ContentHash, dupA.ContentHash, unique.ContentHash},
		).
		Return(map[string][]float32{cachedChunk.ContentHash: cachedVec}, nil)
	provider.EXPECT().Embed(gomock.Any(), EmbedRequest{
		Provider: model,
		Texts:    []string{"document: repeated new", "document: distinct new"},
	}).Return([][]float32{dupVec, uniqueVec}, nil)
	store.EXPECT().SaveEmbeddings(gomock.Any(), g.fingerprint, []ChunkEmbedding{
		{ChunkID: cachedChunk.ID, ContentHash: cachedChunk.ContentHash, Vector: cachedVec},
		{ChunkID: dupA.ID, ContentHash: dupA.ContentHash, Vector: dupVec},
		{ChunkID: dupB.ID, ContentHash: dupB.ContentHash, Vector: dupVec},
		{ChunkID: unique.ID, ContentHash: unique.ContentHash, Vector: uniqueVec},
	}).Return(nil)
	// Act by embedding the mixed batch.
	require.NoError(t, service.embedBatch(t.Context(), g, []Chunk{cachedChunk, dupA, dupB, unique}))

	// Arrange and act on a batch whose hashes are already cached; provider must not be called.
	store.EXPECT().
		LookupEmbeddingsByHash(gomock.Any(), g.fingerprint, []string{cachedChunk.ContentHash}).
		Return(map[string][]float32{cachedChunk.ContentHash: cachedVec}, nil)
	store.EXPECT().SaveEmbeddings(gomock.Any(), g.fingerprint, []ChunkEmbedding{
		{ChunkID: cachedChunk.ID, ContentHash: cachedChunk.ContentHash, Vector: cachedVec},
	}).Return(nil)
	require.NoError(t, service.embedBatch(t.Context(), g, []Chunk{cachedChunk}))
	// Assert no errors were recorded.
	require.NoError(t, service.diagnostics.embeddingErr)
	require.NoError(t, service.Close(t.Context()))
}

// TestWorkerStartsPausedAndCatchesUp separates admission cancellation from worker lifetime.
func TestWorkerStartsPausedAndCatchesUp(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange disabled memory and cancel the admission context immediately after spawning workers.
		control := gomock.NewController(t)
		store, source := NewMockIndexStore(control), NewMockHistorySource(control)
		service := New(store, source, nil, nil, nil, config.MemoryConfig{})
		admission, cancel := context.WithCancel(t.Context())
		service.Start(admission)
		service.Start(admission)
		cancel()
		synctest.Wait()
		// Arrange the store's catch-up expectations only after the paused worker has quiesced.
		caughtUp := make(chan struct{})
		store.EXPECT().ActiveEmbeddingFingerprint(gomock.Any()).Return("", nil)
		store.EXPECT().ListIndexedConversations(gomock.Any()).Return(nil, nil)
		source.EXPECT().ListDirtyCandidates(gomock.Any(), []string{}, true).DoAndReturn(
			func(_ context.Context, _ []string, _ bool) ([]Conversation, error) { close(caughtUp); return nil, nil })
		// Act by enabling without restarting.
		service.ApplyConfig(enabledMemory())
		awaitSignal(t, caughtUp)
		// Assert close can join both workers although admission was canceled earlier.
		require.NoError(t, service.Close(t.Context()))
	})
}

// TestWorkerRetriesUnsuccessfulCatchUp checks retry without a new live notification.
func TestWorkerRetriesUnsuccessfulCatchUp(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange transient storage failure during the first fingerprint reconciliation.
		ctl := gomock.NewController(t)
		store, source := NewMockIndexStore(ctl), NewMockHistorySource(ctl)
		service := New(store, source, nil, nil, nil, enabledMemory())
		complete := make(chan struct{})
		storageErr := errors.New("temporary fingerprint read failure")
		gomock.InOrder(
			store.EXPECT().ActiveEmbeddingFingerprint(gomock.Any()).Return("", storageErr),
			store.EXPECT().ActiveEmbeddingFingerprint(gomock.Any()).Return("", nil),
			store.EXPECT().ListIndexedConversations(gomock.Any()).Return(nil, nil),
			source.EXPECT().ListDirtyCandidates(gomock.Any(), []string{}, true).DoAndReturn(
				func(_ context.Context, _ []string, _ bool) ([]Conversation, error) { close(complete); return nil, nil }),
		)
		// Act by starting workers, then let the virtual clock drive the retry.
		service.Start(t.Context())
		awaitSignal(t, complete)
		// Assert successful retry is self-driven and the original diagnostic was recorded.
		require.NoError(t, service.Close(t.Context()))
		require.ErrorIs(t, service.diagnostics.storageErr, storageErr)
	})
}

// TestEmbedBatchRejectsCountMismatch guards against indexing out of bounds if an adapter returns too few vectors.
func TestEmbedBatchRejectsCountMismatch(t *testing.T) {
	t.Parallel()
	// Arrange an eligible root and an adapter response with fewer vectors than requested passages.
	ctl := gomock.NewController(t)
	store, source, provider := NewMockIndexStore(ctl), NewMockHistorySource(ctl), NewMockEmbedder(ctl)
	cfg := enabledMemory()
	model := testEmbedding("model")
	cfg.Embeddings = mo.Some(model)
	service := New(store, source, nil, provider, nil, cfg)
	g := service.snapshot()
	root := testRoot("orch-1", "work")
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil)
	batch := []Chunk{rankChunk(1, 1, memory.BlockAssistant, "one"), rankChunk(2, 2, memory.BlockAssistant, "two")}
	req := EmbedRequest{
		Provider: model,
		Texts:    []string{"document: one", "document: two"},
	}
	provider.EXPECT().Embed(gomock.Any(), req).Return([][]float32{{1, 0}}, nil)
	// Act by invoking embedBatch with the mismatched adapter response.
	err := service.embedBatch(t.Context(), g, batch)
	// Assert the mismatched response updates diagnostics and never reaches storage.
	require.Error(t, err)
	require.ErrorIs(t, service.diagnostics.embeddingErr, err)
}

// TestDrainEmbeddingsIgnoresCanceledGeneration verifies stale generation cancellation does not record storage errors.
func TestDrainEmbeddingsIgnoresCanceledGeneration(t *testing.T) {
	t.Parallel()
	// Arrange a generation canceled by a model switch before drainEmbeddings starts, and a live storage error.
	ctl := gomock.NewController(t)
	store := NewMockIndexStore(ctl)
	cfg := enabledMemory()
	cfg.Embeddings = mo.Some(testEmbedding("first"))
	service := New(store, nil, nil, nil, nil, cfg)
	stale := service.snapshot()
	cfg.Embeddings = mo.Some(testEmbedding("second"))
	service.ApplyConfig(cfg)
	live := service.snapshot()
	diskErr := errors.New("disk I/O error")
	store.EXPECT().ActiveEmbeddingFingerprint(gomock.Any()).DoAndReturn(func(ctx context.Context) (string, error) {
		if ctx.Err() != nil {
			return "", fmt.Errorf("get active embedding fingerprint: %w", ctx.Err())
		}
		return "", diskErr
	}).MaxTimes(2)
	// Act by draining the invalidated generation first, then draining the live generation on a real storage fault.
	require.False(t, service.drainEmbeddings(t.Context(), stale))
	// Assert cancellation never pollutes Settings with a storage alert.
	require.NoError(t, service.diagnostics.storageErr)
	// Act on the live generation where the store returns a real storage failure.
	require.False(t, service.drainEmbeddings(t.Context(), live))
	// Assert genuine storage failures are still recorded.
	require.ErrorIs(t, service.diagnostics.storageErr, diskErr)
	require.NoError(t, service.Close(t.Context()))
}

// awaitSignal fails if supervised test work does not reach its explicit barrier.
func awaitSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(3 * time.Second):
		t.Fatal("background operation did not signal")
	}
}

// TestStatusRebuildETA verifies rebuild ETA warmup, calculation, and phase separation from embedding ETA.
func TestStatusRebuildETA(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a 20-conversation rebuild where each conversation takes 400ms of virtual time.
		ctl := gomock.NewController(t)
		store, source := NewMockIndexStore(ctl), NewMockHistorySource(ctl)
		cfg := enabledMemory()
		cfg.Embeddings = mo.Some(testEmbedding("embed"))
		service := New(store, source, nil, nil, nil, cfg)
		conversations := make([]Conversation, 20)
		for i := range conversations {
			id := fmt.Sprintf("orch-%02d", i)
			conversations[i] = Conversation{
				Key:            id,
				RootID:         id,
				ParentID:       mo.None[string](),
				LocalSessionID: mo.None[string](),
				Role:           mo.None[string](),
				ProjectKey:     "work",
			}
		}
		atWarmup := make(chan struct{})
		resumeWarmup := make(chan struct{})
		atHalf := make(chan struct{})
		resumeHalf := make(chan struct{})
		allRead := make(chan struct{})
		t.Cleanup(func() {
			for _, ch := range []chan struct{}{resumeWarmup, resumeHalf} {
				select {
				case <-ch:
				default:
					close(ch)
				}
			}
		})
		store.EXPECT().Recreate(gomock.Any()).Return(nil)
		store.EXPECT().ActiveEmbeddingFingerprint(gomock.Any()).Return(service.snapshot().fingerprint, nil)
		source.EXPECT().ListDirtyCandidates(gomock.Any(), nil, true).Return(conversations, nil)
		processed := 0
		source.EXPECT().ReadManagedConversation(
			gomock.Any(), gomock.Any(),
		).DoAndReturn(func(_ context.Context, _ ConversationRead) (ManagedConversation, error) {
			switch processed {
			case 5:
				close(atWarmup)
				<-resumeWarmup
			case 10:
				close(atHalf)
				<-resumeHalf
			}
			time.Sleep(400 * time.Millisecond)
			processed++
			if processed == len(conversations) {
				close(allRead)
			}
			return ManagedConversation{}, nil
		}).Times(len(conversations))
		store.EXPECT().StatusCounts(gomock.Any(), mo.None[string](), service.snapshot().fingerprint).Return(
			IndexCounts{
				Chunks:            200,
				EmbeddingsPending: 150,
			},
			nil,
		).AnyTimes()
		store.EXPECT().StorageError().Return(nil).AnyTimes()

		// Act by admitting rebuild and pausing during warmup (5 done, 2s elapsed).
		require.NoError(t, service.Rebuild(t.Context()))
		<-atWarmup
		early, err := service.Status(t.Context(), false, mo.None[string]())
		// Assert rebuild ETA stays hidden before warmup thresholds are met.
		require.NoError(t, err)
		require.True(t, early.Index.Rebuilding)
		require.Equal(t, 5, early.Index.RebuildDone)
		require.True(t, early.Index.RebuildETASeconds.IsNone())
		require.True(t, early.Index.EmbeddingsETASeconds.IsNone())

		// Act by resuming until 10 completed conversations (4s elapsed, 10 remaining).
		close(resumeWarmup)
		<-atHalf
		mid, err := service.Status(t.Context(), false, mo.None[string]())
		// Assert rebuild ETA is exposed (~4s) while embeddings ETA stays suppressed during rebuild.
		require.NoError(t, err)
		require.True(t, mid.Index.Rebuilding)
		require.Equal(t, 10, mid.Index.RebuildDone)
		require.Equal(t, 20, mid.Index.RebuildTotal)
		require.Equal(t, mo.Some(int64(4)), mid.Index.RebuildETASeconds)
		require.True(t, mid.Index.EmbeddingsETASeconds.IsNone())

		// Act by resuming rebuild to completion and checking final status.
		close(resumeHalf)
		<-allRead
		synctest.Wait()
		done, err := service.Status(t.Context(), false, mo.None[string]())
		// Assert rebuild ETA disappears once rebuilding finishes.
		require.NoError(t, err)
		require.False(t, done.Index.Rebuilding)
		require.True(t, done.Index.RebuildETASeconds.IsNone())
		require.NoError(t, service.Close(t.Context()))
	})
}

// TestStatusEmbeddingsETA verifies EWMA throughput estimation, warmup suppression, and resets on error or reload.
func TestStatusEmbeddingsETA(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a service with two deterministic embedding batches (2s and 1s for 16 chunks each).
		ctl := gomock.NewController(t)
		store, source, provider := NewMockIndexStore(ctl), NewMockHistorySource(ctl), NewMockEmbedder(ctl)
		cfg := enabledMemory()
		cfg.Embeddings = mo.Some(testEmbedding("embed-a"))
		service := New(store, source, nil, provider, nil, cfg)
		g := service.snapshot()
		root := testRoot("orch-1", "work")
		batch := make([]Chunk, 16)
		vecs := make([][]float32, 16)
		for i := range batch {
			batch[i] = rankChunk(int64(i+1), int64(i+1), memory.BlockAssistant, fmt.Sprintf("passage-%d", i))
			vecs[i] = []float32{1, 0}
		}
		store.EXPECT().ActiveEmbeddingFingerprint(gomock.Any()).Return(g.fingerprint, nil)
		source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).Times(2)
		store.EXPECT().SaveEmbeddings(gomock.Any(), g.fingerprint, gomock.Any()).Return(nil).Times(2)
		store.EXPECT().StorageError().Return(nil).AnyTimes()
		afterFirst := make(chan struct{})
		resumeSecond := make(chan struct{})
		batchNum := 0
		gomock.InOrder(
			store.EXPECT().NextUnembeddedBatch(gomock.Any(), g.fingerprint, nil, embeddingBatch).Return(batch, nil),
			store.EXPECT().NextUnembeddedBatch(gomock.Any(), g.fingerprint, nil, embeddingBatch).DoAndReturn(
				func(_ context.Context, _ string, _ []int64, _ int) ([]Chunk, error) {
					close(afterFirst)
					<-resumeSecond
					return batch, nil
				},
			),
			store.EXPECT().NextUnembeddedBatch(gomock.Any(), g.fingerprint, nil, embeddingBatch).Return(nil, nil),
		)
		provider.EXPECT().Embed(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, _ EmbedRequest) ([][]float32, error) {
				batchNum++
				if batchNum == 1 {
					time.Sleep(2 * time.Second)
				} else {
					time.Sleep(1 * time.Second)
				}
				return vecs, nil
			},
		).Times(2)
		store.EXPECT().StatusCounts(gomock.Any(), mo.None[string](), gomock.Any()).Return(
			IndexCounts{
				Chunks:            200,
				EmbeddingsPending: 104,
			},
			nil,
		).AnyTimes()

		// Act by running drainEmbeddings and inspecting status after only 1 batch.
		drained := make(chan bool, 1)
		go func() { drained <- service.drainEmbeddings(t.Context(), g) }()
		<-afterFirst
		firstStatus, err := service.Status(t.Context(), false, mo.None[string]())
		// Assert a single batch is not enough to publish an ETA.
		require.NoError(t, err)
		require.True(t, firstStatus.Index.EmbeddingsETASeconds.IsNone())

		// Act by letting the second batch finish (EWMA = 0.3*16 + 0.7*8 = 10.4 chunks/s -> 104 / 10.4 = 10s).
		close(resumeSecond)
		require.False(t, <-drained)
		secondStatus, err := service.Status(t.Context(), false, mo.None[string]())
		// Assert the smoothed ETA is exposed.
		require.NoError(t, err)
		require.Equal(t, mo.Some(int64(10)), secondStatus.Index.EmbeddingsETASeconds)

		// Act by recording a provider error and inspecting status.
		service.recordProvider(t.Context(), g, true, errors.New("provider offline"))
		errStatus, err := service.Status(t.Context(), false, mo.None[string]())
		// Assert provider failure hides and resets embedding ETA.
		require.NoError(t, err)
		require.True(t, errStatus.Index.EmbeddingsETASeconds.IsNone())

		// Act by clearing the provider error without recording new batches.
		service.recordProvider(t.Context(), g, true, nil)
		clearedStatus, err := service.Status(t.Context(), false, mo.None[string]())
		// Assert prior throughput samples were cleared on failure rather than merely hidden.
		require.NoError(t, err)
		require.True(t, clearedStatus.Index.EmbeddingsETASeconds.IsNone())

		// Act by recording two fresh embedding batches after recovery.
		service.recordEmbeddingBatch(g, 16, time.Second)
		service.recordEmbeddingBatch(g, 16, time.Second)
		recovered, err := service.Status(t.Context(), false, mo.None[string]())
		// Assert throughput estimation resumes once two fresh samples accrue (104 / 16 = 6.5 -> 7s).
		require.NoError(t, err)
		require.Equal(t, mo.Some(int64(7)), recovered.Index.EmbeddingsETASeconds)

		// Act by hot-reloading a different min_score floor while keeping the same model and endpoint.
		tuned := cfg.Embeddings.MustGet()
		tuned.MinScore = 0.65
		cfg.Embeddings = mo.Some(tuned)
		require.True(t, service.ApplyConfig(cfg))
		afterMinScore, err := service.Status(t.Context(), false, mo.None[string]())
		// Assert query-only min_score reload preserves the active embedding ETA.
		require.NoError(t, err)
		require.Equal(t, recovered.Index.EmbeddingsETASeconds, afterMinScore.Index.EmbeddingsETASeconds)

		// Act by switching the configured embedding model via ApplyConfig.
		cfg.Embeddings = mo.Some(testEmbedding("embed-b"))
		require.True(t, service.ApplyConfig(cfg))
		reloaded, err := service.Status(t.Context(), false, mo.None[string]())
		// Assert changing the embedding model resets the previous model's throughput estimate.
		require.NoError(t, err)
		require.True(t, reloaded.Index.EmbeddingsETASeconds.IsNone())
		require.NoError(t, service.Close(t.Context()))
	})
}
