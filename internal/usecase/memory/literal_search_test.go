//go:build !integration

package memory

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
)

// literalFixture supplies a caught-up root without permitting durable replay by default.
func literalFixture(
	t *testing.T,
) (*Service, *MockHistorySource, *MockIndexStore, EligibleConversations, IndexedConversation) {
	t.Helper()
	ctl := gomock.NewController(t)
	source, store := NewMockHistorySource(ctl), NewMockIndexStore(ctl)
	root := testRoot("orch-1", "work")
	c := testConversation(root.RootID, root.ProjectKey)
	row := IndexedConversation{
		Conversation: c,
		Watermark: Watermark{
			SourceCursor: 21,
			EventSeq:     0,
		},
		UpdatedAt: time.Now(),
	}
	eligible := EligibleConversations{
		Conversations:           []Conversation{c},
		Roots:                   map[string]RootEligibility{root.RootID: root},
		Watermarks:              map[string]Watermark{c.Key: row.Watermark},
		ExcludedProjectsOmitted: false,
	}
	return New(store, source, nil, nil, nil, enabledMemory()), source, store, eligible, row
}

// TestExactFallbackRecency keeps the newest matches even when replay reaches them last.
func TestExactFallbackRecency(t *testing.T) {
	t.Parallel()
	// Arrange more matching conversations than fit on one page, with no usable index.
	svc, source, store, eligible, _ := literalFixture(t)
	store.EXPECT().StorageError().Return(errors.New("index unavailable"))
	for i := 2; i <= 50; i++ {
		c := testConversation("orch-"+strconv.Itoa(i), "work")
		eligible.Conversations = append(eligible.Conversations, c)
		eligible.Roots[c.Key] = testRoot(c.Key, c.ProjectKey)
	}
	for i, c := range eligible.Conversations {
		wm := Watermark{
			SourceCursor: int64(i + 1),
			EventSeq:     0,
		}
		eligible.Watermarks[c.Key] = wm
		item := testItem(wm.SourceCursor, execution.EventKind(execution.Text), "answer", "needle")
		source.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
			Key:         c.Key,
			After:       Watermark{},
			SettledOnly: true,
		}).Return(ManagedConversation{
			Conversation:     c,
			Watermark:        wm,
			ChildSettlements: nil,
			Attempts:         []ManagedAttempt{testAttempt(1, item)},
		}, nil)
	}
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(eligible, nil)
	req := operatorSearch("needle", memory.ScopeAll)
	req.Exact, req.Limit = true, 2

	// Act with a small page across all roots.
	out, err := svc.SearchHistory(t.Context(), req)

	// Assert later matches displace earlier hits in descending order.
	require.NoError(t, err)
	require.Len(t, out.Hits, 2)
	require.Equal(t, "orch-50", out.Hits[0].TaskID)
	require.Equal(t, "orch-49", out.Hits[1].TaskID)
}

// TestExactPartialIndex mixes reset, missing, empty and caught-up conversations.
func TestExactPartialIndex(t *testing.T) {
	t.Parallel()
	// Arrange one indexed root and three roots that require different replay decisions.
	svc, source, store, eligible, row := literalFixture(t)
	reset := testConversation("orch-2", "work")
	fresh := testConversation("orch-3", "work")
	empty := testConversation("orch-4", "work")
	for _, c := range []Conversation{reset, fresh, empty} {
		eligible.Conversations = append(eligible.Conversations, c)
		eligible.Roots[c.Key] = testRoot(c.Key, c.ProjectKey)
	}
	eligible.Watermarks[reset.Key] = Watermark{
		SourceCursor: 12,
		EventSeq:     0,
	}
	eligible.Watermarks[fresh.Key] = Watermark{
		SourceCursor: 20,
		EventSeq:     0,
	}
	eligible.Watermarks[empty.Key] = Watermark{}
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(eligible, nil)
	store.EXPECT().StorageError().Return(nil)
	store.EXPECT().ListIndexedConversations(gomock.Any()).Return([]IndexedConversation{
		row, {Conversation: reset, Watermark: Watermark{}, UpdatedAt: time.Now()},
	}, nil)
	for _, c := range []Conversation{reset, fresh} {
		wm := eligible.Watermarks[c.Key]
		item := testItem(wm.SourceCursor, execution.EventKind(execution.Text), "answer", "needle")
		source.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
			Key:         c.Key,
			After:       Watermark{},
			SettledOnly: true,
		}).Return(ManagedConversation{
			Conversation:     c,
			Watermark:        wm,
			ChildSettlements: nil,
			Attempts:         []ManagedAttempt{testAttempt(1, item)},
		}, nil)
	}
	store.EXPECT().ScanLiteralCandidates(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, q LiteralQuery, visit func(Chunk) bool) error {
			require.Equal(t, mo.Some(time.Unix(12, 0)), q.Since)
			old := rankChunk(2, 11, memory.BlockAssistant, "needle obsolete")
			old.ConversationKey, old.RootID, old.CreatedAt = reset.Key, reset.Key, time.Unix(24, 0)
			require.True(t, visit(old))
			ch := rankChunk(1, 15, memory.BlockAssistant, "needle indexed")
			ch.CreatedAt = time.Unix(15, 0)
			visit(ch)
			return nil
		})
	req := operatorSearch("needle", memory.ScopeAll)
	req.Exact = true
	req.Limit = 2
	// Act before background reconciliation.
	out, err := svc.SearchHistory(t.Context(), req)
	// Assert neither the stale row nor the oldest durable hit displaces newer evidence.
	require.NoError(t, err)
	require.Len(t, out.Hits, 2)
	require.Equal(t, fresh.Key, out.Hits[0].TaskID)
	require.Equal(t, row.Conversation.Key, out.Hits[1].TaskID)
}

// TestExactCutoff checks tie completion, overlapping passages and the first older timestamp.
func TestExactCutoff(t *testing.T) {
	t.Parallel()
	// Arrange a stream whose highest row ID is not the highest cursor at the cutoff.
	svc, source, store, eligible, row := literalFixture(t)
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(eligible, nil)
	store.EXPECT().StorageError().Return(nil)
	store.EXPECT().ListIndexedConversations(gomock.Any()).Return([]IndexedConversation{row}, nil)
	store.EXPECT().ScanLiteralCandidates(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, q LiteralQuery, visit func(Chunk) bool) error {
			require.Equal(t, "needle", q.Probe)
			for i, cursor := range []int64{1, 2, 2, 4, 3} {
				ch := rankChunk(int64(5-i), cursor, memory.BlockAssistant, "needle")
				ch.CreatedAt = time.Unix(2, 0)
				if i == 4 {
					ch.CreatedAt = time.Unix(1, 0)
				}
				more := visit(ch)
				require.Equal(t, i < 4, more)
			}
			return nil
		})
	req := operatorSearch("needle", memory.ScopeAll)
	req.Exact = true
	req.Limit = 2
	// Act with no durable reads allowed.
	out, err := svc.SearchHistory(t.Context(), req)
	// Assert two distinct blocks survive in cursor order.
	require.NoError(t, err)
	require.Len(t, out.Hits, 2)
	require.EqualValues(t, 4, out.Hits[0].AnchorCursor)
	require.EqualValues(t, 2, out.Hits[1].AnchorCursor)
}

// TestExactLongProbe skips blocks disappearing between keyset pages and verifies the entire query.
func TestExactLongProbe(t *testing.T) {
	t.Parallel()
	// Arrange a full page of prefix-only blocks followed by a matching block at the same timestamp.
	svc, source, store, eligible, row := literalFixture(t)
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(eligible, nil)
	store.EXPECT().StorageError().Return(nil)
	store.EXPECT().ListIndexedConversations(gomock.Any()).Return([]IndexedConversation{row}, nil)
	prefix := strings.Repeat("界", passageOverlap)
	req := operatorSearch(prefix+"end", memory.ScopeAll)
	req.Exact = true
	req.Limit = 1
	stamp := time.Unix(1, 0)
	var ids []int64
	blocks := make(map[int64][]string)
	scan := func(_ context.Context, q LiteralQuery, visit func(Chunk) bool) error {
		require.Equal(t, prefix, q.Probe)
		if cursor, ok := q.Before.Get(); ok {
			require.Equal(t, ChunkCursor{
				CreatedAt: stamp,
				ID:        ids[len(ids)-1],
			}, cursor)
			ch := rankChunk(1, 1, memory.BlockAssistant, prefix)
			ch.CreatedAt = stamp
			visit(ch)
			return nil
		}
		// Supply enough rows to fill a page, leaving the last block unavailable at hydration.
		for id := int64(10000); id > 1; id-- {
			ch := rankChunk(id, id, memory.BlockAssistant, prefix)
			ch.CreatedAt = stamp
			ids = append(ids, id)
			if !visit(ch) {
				return nil
			}
			blocks[id] = []string{prefix + "other"}
		}
		t.Fatal("visitor never stopped for hydration")
		return nil
	}
	gomock.InOrder(
		store.EXPECT().ScanLiteralCandidates(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(scan),
		store.EXPECT().LoadBlockPassages(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, page []int64) (map[int64][]string, error) {
				require.Equal(t, ids, page)
				return blocks, nil
			}),
		store.EXPECT().ScanLiteralCandidates(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(scan),
		store.EXPECT().LoadBlockPassages(gomock.Any(), []int64{1}).Return(map[int64][]string{1: {req.Query}}, nil),
	)
	// Act with an exclusive cursor inside the millisecond group.
	out, err := svc.SearchHistory(t.Context(), req)
	// Assert only the complete match appears.
	require.NoError(t, err)
	require.Len(t, out.Hits, 1)
	require.EqualValues(t, 1, out.Hits[0].AnchorCursor)
}

// TestExactStorageRecovery discards partial results and retries a healthy index despite retained diagnostics.
func TestExactStorageRecovery(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"list", "scan", "hydrate"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			// Arrange one failed read, a single durable replay and then a caught-up scan.
			svc, source, store, eligible, row := literalFixture(t)
			source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(eligible, nil).Times(2)
			item := testItem(1, execution.EventKind(execution.Text), "answer", "needle")
			source.EXPECT().
				ReadManagedConversation(gomock.Any(), ConversationRead{
					Key:         row.Conversation.Key,
					After:       Watermark{},
					SettledOnly: true,
				}).
				Return(ManagedConversation{
					Conversation:     row.Conversation,
					Attempts:         []ManagedAttempt{testAttempt(1, item)},
					Watermark:        row.Watermark,
					ChildSettlements: nil,
				}, nil)
			store.EXPECT().StorageError().Return(nil).Times(2)
			failure := errors.New("index unavailable")
			rows := []IndexedConversation{row}
			if stage == "list" {
				store.EXPECT().ListIndexedConversations(gomock.Any()).Return(nil, failure)
			} else {
				store.EXPECT().ListIndexedConversations(gomock.Any()).Return(rows, nil)
				store.EXPECT().
					ScanLiteralCandidates(gomock.Any(), gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, _ LiteralQuery, visit func(Chunk) bool) error {
						visit(
							rankChunk(2, 2, memory.BlockAssistant, "needle"+strings.Repeat("a", passageTarget)),
						)
						if stage == "scan" {
							return failure
						}
						return nil
					})
				if stage == "hydrate" {
					store.EXPECT().LoadBlockPassages(gomock.Any(), []int64{2}).Return(nil, failure)
				}
			}
			store.EXPECT().ListIndexedConversations(gomock.Any()).Return(rows, nil)
			store.EXPECT().
				ScanLiteralCandidates(gomock.Any(), gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, _ LiteralQuery, visit func(Chunk) bool) error {
					visit(rankChunk(1, 1, memory.BlockAssistant, "needle"))
					return nil
				})
			req := operatorSearch("needle", memory.ScopeAll)
			req.Exact = true
			for range 2 {
				// Act on failure and again after recovery.
				out, err := svc.SearchHistory(t.Context(), req)
				// Assert lossless results with the failure retained only for diagnostics.
				require.NoError(t, err)
				require.True(t, out.DegradedReason.IsNone())
				require.Len(t, out.Hits, 1)
				require.EqualValues(t, 1, out.Hits[0].AnchorCursor)
				require.ErrorIs(t, svc.diagnostics.storageErr, failure)
			}
		})
	}
}

// TestExactCancellation never treats request or generation cancellation as index damage.
func TestExactCancellation(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"request", "generation"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			// Arrange cancellation during a store operation with no replay permitted.
			svc, source, store, eligible, row := literalFixture(t)
			source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(eligible, nil)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			store.EXPECT().StorageError().Return(nil)
			if stage == "request" {
				store.EXPECT().
					ListIndexedConversations(gomock.Any()).
					DoAndReturn(func(context.Context) ([]IndexedConversation, error) { cancel(); return nil, context.Canceled })
			} else {
				store.EXPECT().ListIndexedConversations(gomock.Any()).Return([]IndexedConversation{row}, nil)
				store.EXPECT().
					ScanLiteralCandidates(gomock.Any(), gomock.Any(), gomock.Any()).
					DoAndReturn(func(context.Context, LiteralQuery, func(Chunk) bool) error {
						svc.genCancel()
						return context.Canceled
					})
			}
			req := operatorSearch("needle", memory.ScopeAll)
			req.Exact = true
			// Act while the query is invalidated.
			_, err := svc.SearchHistory(ctx, req)
			// Assert cancellation propagates without an index diagnostic.
			require.ErrorIs(t, err, context.Canceled)
			require.NoError(t, svc.diagnostics.storageErr)
		})
	}
}

// TestExactRebuild searches durable history without consulting a store busy replacing its pool.
func TestExactRebuild(t *testing.T) {
	t.Parallel()
	// Arrange an active recreation with no other store operations allowed.
	svc, source, store, eligible, row := literalFixture(t)
	entered := make(chan struct{})
	store.EXPECT().
		Recreate(gomock.Any()).
		DoAndReturn(func(ctx context.Context) error { close(entered); <-ctx.Done(); return ctx.Err() })
	require.NoError(t, svc.Rebuild(t.Context()))
	defer func() { require.NoError(t, svc.Close(t.Context())) }()
	awaitSignal(t, entered)
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(eligible, nil)
	source.EXPECT().
		ReadManagedConversation(gomock.Any(), ConversationRead{
			Key:         row.Conversation.Key,
			After:       Watermark{},
			SettledOnly: true,
		}).
		Return(ManagedConversation{}, nil)
	req := operatorSearch("needle", memory.ScopeAll)
	req.Exact = true
	// Act while Recreate is still blocked.
	out, err := svc.SearchHistory(t.Context(), req)
	// Assert a complete answer without degradation.
	require.NoError(t, err)
	require.True(t, out.DegradedReason.IsNone())
}

// TestExactDelegatedReplacement binds a late settlement to its prompt and suppresses superseded rows.
func TestExactDelegatedReplacement(t *testing.T) {
	t.Parallel()
	// Arrange an independent child point following an already indexed parent prompt.
	svc, source, store, eligible, row := literalFixture(t)
	child := testConversation("sf-1", "work")
	child.RootID, child.ParentID = row.Conversation.Key, mo.Some(row.Conversation.Key)
	after := Watermark{
		SourceCursor: 4,
		EventSeq:     1,
	}
	current := Watermark{
		SourceCursor: 22,
		EventSeq:     1,
	}
	eligible.Conversations = append(eligible.Conversations, child)
	eligible.Watermarks[child.Key] = current
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(eligible, nil)
	store.EXPECT().StorageError().Return(nil)
	store.EXPECT().
		ListIndexedConversations(gomock.Any()).
		Return([]IndexedConversation{row, {Conversation: child, Watermark: after, UpdatedAt: time.Now()}}, nil)
	point := transcript.SessionPoint{
		Cursor:    22,
		ID:        "sf-2",
		Seq:       2,
		CreatedAt: time.Unix(22, 0),
		Kind:      execution.TurnFinished,
	}
	suffix := DelegatedConversation{
		Conversation: child,
		Watermark:    current,
		Events:       nil,
		Actions:      nil,
		Positions:    nil,
		Points:       []transcript.SessionPoint{point},
		Settlements: map[ChildPointKey]ChildSettlement{
			{SessionID: point.ID, Seq: point.Seq}: {
				Prompt:    1,
				Outcome:   execution.Completed,
				StoppedBy: mo.None[string](),
				Response:  mo.Some("needle fresh"),
				Error:     mo.None[string](),
			},
		},
	}
	full := suffix
	full.Events = []execution.HistoryEvent{delegatedOutput(1, execution.Text, "", "parent")}
	full.Positions = map[int64]transcript.SessionPosition{1: {Cursor: 4, Settlement: mo.None[execution.Outcome]()}}
	source.EXPECT().
		ReadDelegatedConversation(gomock.Any(), ConversationRead{
			Key:         child.Key,
			After:       after,
			SettledOnly: true,
		}).
		Return(suffix, nil)
	source.EXPECT().
		ReadDelegatedConversation(gomock.Any(), ConversationRead{
			Key:         child.Key,
			After:       Watermark{},
			SettledOnly: true,
		}).
		Return(full, nil)
	store.EXPECT().
		ScanLiteralCandidates(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, q LiteralQuery, visit func(Chunk) bool) error {
			require.Equal(t, mo.Some(point.CreatedAt), q.Since)
			stale := rankChunk(2, 23, memory.BlockAssistant, "needle stale")
			stale.ConversationKey = child.Key
			stale.CreatedAt = point.CreatedAt
			visit(stale)
			return nil
		})
	req := operatorSearch("needle", memory.ScopeAll)
	req.Exact = true
	req.Limit = 1
	// Act before background catch-up.
	out, err := svc.SearchHistory(t.Context(), req)
	// Assert only the new child settlement remains in the correct parent turn.
	require.NoError(t, err)
	require.Len(t, out.Hits, 1)
	require.EqualValues(t, 1, out.Hits[0].TurnOrdinal)
	require.Contains(t, out.Hits[0].Snippet, "fresh")

	// Arrange catch-up to the settled parent watermark.
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(eligible, nil)
	store.EXPECT().StorageError().Return(nil)
	store.EXPECT().ListIndexedConversations(gomock.Any()).Return([]IndexedConversation{
		row, {Conversation: child, Watermark: current, UpdatedAt: time.Now()},
	}, nil)
	store.EXPECT().ScanLiteralCandidates(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ LiteralQuery, visit func(Chunk) bool) error {
			ch := rankChunk(3, point.Cursor, memory.BlockOutcome, out.Hits[0].Snippet)
			ch.ConversationKey, ch.CreatedAt = child.Key, point.CreatedAt
			visit(ch)
			return nil
		})

	// Act with neither parent nor root replay permitted.
	indexed, searchErr := svc.SearchHistory(t.Context(), req)
	// Assert the settled parent hit remains available.
	require.NoError(t, searchErr)
	require.Equal(t, out, indexed)
}
