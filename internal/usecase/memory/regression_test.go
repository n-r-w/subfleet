//go:build !integration

package memory

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// TestWrappedArgumentsStayOutOfProviders verifies the indexed marker and both outbound inputs.
func TestWrappedArgumentsStayOutOfProviders(t *testing.T) {
	t.Parallel()
	for _, delegated := range []bool{false, true} {
		name := "managed short tail"
		if delegated {
			name = "delegated nested edits"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			verifyWrappedArgumentsStayOutOfProviders(t, delegated)
		})
	}
}

// verifyWrappedArgumentsStayOutOfProviders runs the same outbound checks for both replay paths.
func verifyWrappedArgumentsStayOutOfProviders(t *testing.T, delegated bool) {
	t.Helper()
	// Arrange nested tool edits containing wrapped binary followed by readable text.
	repeats := 93 // 465 bytes leave a 12-character line at width 76.
	if delegated {
		repeats = 90 // Isolate the delegated formatting defect from short-tail removal.
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("\x00\x01\x02\xfe\xf0", repeats)))
	var lines []string
	for len(encoded) > 0 {
		n := min(76, len(encoded))
		lines = append(lines, encoded[:n])
		encoded = encoded[n:]
	}
	command := "base64 -d <<'EOF'\n" + strings.Join(lines, "\n") + "\nEOF\nprintf 'readable suffix'"
	nested := []any{map[string]any{"command": command}}
	args := map[string]any{"edits": nested}
	chunk := rankChunk(1, 1, memory.BlockToolCall, wrappedArgumentMarker(t, delegated, args))
	ctl := gomock.NewController(t)
	store, source := NewMockIndexStore(ctl), NewMockHistorySource(ctl)
	embedder, reranker := NewMockEmbedder(ctl), NewMockReranker(ctl)
	cfg := enabledMemory()
	cfg.Embeddings = mo.Some(testEmbedding("model"))
	cfg.Reranker = mo.Some(config.MemoryRerankerConfig{
		BaseURL:   "http://example.test",
		Model:     "reranker",
		APIKeyEnv: mo.None[string](),
		Timeout:   rerankTimeout,
	})
	svc := New(store, source, nil, embedder, reranker, cfg)
	g := svc.snapshot()
	root := testRoot(chunk.RootID, chunk.ProjectKey)
	source.EXPECT().ResolveRootEligibility(gomock.Any(), chunk.RootID).Return(mo.Some(root), nil).Times(2)
	var document, passage string
	embedder.EXPECT().
		Embed(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, req EmbedRequest) ([][]float32, error) {
			document = req.Texts[0]
			return [][]float32{{1, 0}}, nil
		})
	store.EXPECT().SaveEmbeddings(gomock.Any(), g.fingerprint, gomock.Any()).Return(nil)
	reranker.EXPECT().
		Rerank(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, req RerankRequest) ([]RerankScore, error) {
			passage = req.Passages[0]
			return []RerankScore{{Index: 0, Score: 1}}, nil
		})
	// Act by embedding and reranking the projected tool marker.
	require.NoError(t, svc.embedBatch(t.Context(), g, []Chunk{chunk}))
	svc.rerank(
		t.Context(),
		g,
		"readable",
		[]rankedMatch{{chunk: chunk, score: 0, best: 0, lexical: true, vector: false}},
	)
	// Assert the payload is omitted in all three views without changing durable arguments.
	for _, text := range []string{chunk.Text, document, passage} {
		require.Contains(t, text, binaryOmitted)
		require.NotContains(t, text, lines[0])
		require.NotContains(t, text, lines[len(lines)-1])
		require.Contains(t, text, "EOF")
		require.Contains(t, text, "readable suffix")
	}
	require.Equal(t, map[string]any{"edits": []any{map[string]any{"command": command}}}, args)
}

// wrappedArgumentMarker replays a tool invocation as a real history row.
func wrappedArgumentMarker(t *testing.T, delegated bool, args map[string]any) string {
	t.Helper()
	if delegated {
		call := delegatedOutput(1, execution.ToolCall, "edit", "")
		call.Facts.ToolArgs = args
		history := DelegatedConversation{
			Conversation: testConversation("sf-1", "work"),
			Watermark:    Watermark{},
			Events:       []execution.HistoryEvent{call},
			Positions: map[int64]transcript.SessionPosition{
				1: {Cursor: 1, Settlement: mo.None[execution.Outcome]()},
			},
			Points:      nil,
			Actions:     nil,
			Settlements: nil,
		}
		turns := assembleDelegated(history, true).turns
		require.Len(t, turns, 1)
		return blockWithText(t, turns[0].blocks, "readable suffix").text
	}
	item := testItem(1, execution.EventKind(execution.ToolCall), "command", "")
	item.Item.Tool, item.Item.ToolArgs = "shell", args
	attempt := testAttempt(1, item)
	blocks := managedBlocks(&attempt, true)
	require.Len(t, blocks, 1)
	return blocks[0].text
}

// TestRecallRejectsAnInvalidatedGeneration distinguishes exclusion from ordinary reranker failure.
func TestRecallRejectsAnInvalidatedGeneration(t *testing.T) {
	t.Parallel()
	// Arrange two all-scope recalls, one timing out and one losing authorization during reranking.
	ctl := gomock.NewController(t)
	store, source, provider := NewMockIndexStore(ctl), NewMockHistorySource(ctl), NewMockReranker(ctl)
	cfg := enabledMemory()
	cfg.Reranker = mo.Some(config.MemoryRerankerConfig{
		BaseURL:   "http://example.test",
		Model:     "reranker",
		APIKeyEnv: mo.None[string](),
		Timeout:   rerankTimeout,
	})
	svc := New(store, source, nil, nil, provider, cfg)
	root := testRoot("orch-1", "private")
	c := testConversation(root.RootID, root.ProjectKey)
	caller := testCaller(testRoot("orch-2", "caller"), memory.ScopeAll)
	eligible := EligibleConversations{
		Conversations:           []Conversation{c},
		Roots:                   map[string]RootEligibility{root.RootID: root},
		ExcludedProjectsOmitted: false,
	}
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(eligible, nil).Times(2)
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).Times(2)
	chunk := rankChunk(1, 1, memory.BlockAssistant, "private canary")
	chunk.ProjectKey = root.ProjectKey
	store.EXPECT().
		SearchFTS(gomock.Any(), gomock.Any()).
		Return([]LexicalMatch{{Chunk: chunk, MatchedTerms: 1}}, nil).
		Times(2)
	history := ManagedConversation{
		Conversation:     c,
		Watermark:        Watermark{},
		ChildSettlements: nil,
		Attempts: []ManagedAttempt{
			testAttempt(1, testItem(1, execution.EventKind(execution.Text), "answer", chunk.Text)),
			testAttempt(2, testItem(2, execution.EventKind(execution.Text), "next", "private context")),
		},
	}
	source.EXPECT().ReadManagedConversation(gomock.Any(), gomock.Any()).Return(history, nil).MinTimes(1).MaxTimes(2)
	provider.EXPECT().Rerank(gomock.Any(), gomock.Any()).Return(nil, context.DeadlineExceeded)
	entered := make(chan struct{})
	provider.EXPECT().
		Rerank(gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, _ RerankRequest) ([]RerankScore, error) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		})
	store.EXPECT().DeleteByProject(gomock.Any(), root.ProjectKey).Return(nil)
	var req mcp.RecallRequest
	req.Query, req.Scope = "canary", mo.Some(memory.ScopeAll)
	// Act and assert: an ordinary provider timeout keeps fused lexical results.
	out, err := svc.Recall(t.Context(), caller, req)
	require.NoError(t, err)
	require.Len(t, out.Hits, 1)
	require.Equal(t, mo.Some("private context"), out.Hits[0].ContextAfter)
	// Act and assert: exclusion invalidates the concurrent recall before it can return any private context.
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		out, err = svc.Recall(t.Context(), caller, req)
	}()
	<-entered
	svc.PurgeProject(t.Context(), root.ProjectKey)
	<-finished
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, out.Hits)
}

// TestAgentTitleHygiene verifies agent metadata is filtered without rewriting operator readbacks.
func TestAgentTitleHygiene(t *testing.T) {
	t.Parallel()
	// Arrange the first authored line as both the opening prompt and durable auto-title.
	ctl := gomock.NewController(t)
	source, store := NewMockHistorySource(ctl), NewMockIndexStore(ctl)
	svc := New(store, source, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	root.Title = "auth sfo_title_canary note"
	c := testConversation(root.RootID, root.ProjectKey)
	caller := testCaller(root, memory.ScopeCurrent)
	eligible := EligibleConversations{
		Conversations:           []Conversation{c},
		Roots:                   map[string]RootEligibility{root.RootID: root},
		ExcludedProjectsOmitted: false,
	}
	source.EXPECT().ListSessionsPage(gomock.Any(), gomock.Any()).Return(SessionsPage{
		Sessions: []SessionSummary{{Root: root, OpeningPrompt: root.Title, Turns: 1, Children: nil}},
		Total:    1,
		HasMore:  false,
	}, nil)
	source.EXPECT().ResolveConversationIdentity(gomock.Any(), root.RootID).Return(mo.Some(c), nil).Times(2)
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).Times(2)
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(eligible, nil).Times(2)
	source.EXPECT().ReadManagedConversation(gomock.Any(), gomock.Any()).Return(ManagedConversation{
		Conversation:     c,
		Watermark:        Watermark{},
		ChildSettlements: nil,
		Attempts:         []ManagedAttempt{testAttempt(1, testItem(1, execution.InputSent, "first", root.Title))},
	}, nil).Times(4)
	chunk := rankChunk(1, 1, memory.BlockUser, "auth note")
	store.EXPECT().SearchFTS(gomock.Any(), gomock.Any()).Return([]LexicalMatch{{Chunk: chunk, MatchedTerms: 1}}, nil)
	// Act through the four agent metadata paths and the Operator history search.
	list, listErr := svc.Sessions(t.Context(), caller, mcp.SessionsRequest{})
	get, getErr := svc.Get(t.Context(), caller, mcp.GetRequest{})
	sketch, sketchErr := svc.Sketch(t.Context(), caller, mcp.SketchRequest{})
	var recallReq mcp.RecallRequest
	recallReq.Query = "note"
	recall, recallErr := svc.Recall(t.Context(), caller, recallReq)
	var searchReq web.SearchRequest
	searchReq.Query, searchReq.Exact, searchReq.Scope = "note", true, memory.ScopeAll
	operator, searchErr := svc.SearchHistory(t.Context(), searchReq)
	// Assert only the operator retains the original durable title.
	require.NoError(t, errors.Join(listErr, getErr, sketchErr, recallErr, searchErr))
	require.Len(t, list.Sessions, 1)
	require.Len(t, recall.Hits, 1)
	require.Len(t, operator.Hits, 1)
	titles := []string{
		list.Sessions[0].Title,
		list.Sessions[0].OpeningPrompt,
		get.Title,
		sketch.Title,
		recall.Hits[0].Title,
	}
	for _, title := range titles {
		require.Equal(t, "auth "+protocolOmitted+" note", title)
	}
	require.Equal(t, root.Title, operator.Hits[0].Title)
}

// TestEmbeddingBacklogRecovers checks both ways to restart a quiet backlog after the provider recovers.
func TestEmbeddingBacklogRecovers(t *testing.T) {
	t.Parallel()
	for _, trigger := range []string{"timer", "query"} {
		t.Run(trigger, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				// Arrange one pending document with no external wake after an outage.
				ctl := gomock.NewController(t)
				store, history, provider := NewMockIndexStore(ctl), NewMockHistorySource(ctl), NewMockEmbedder(ctl)
				cfg := enabledMemory()
				model := testEmbedding("model")
				cfg.Embeddings = mo.Some(model)
				svc := New(store, history, nil, provider, nil, cfg)
				g := svc.snapshot()
				chunk := rankChunk(1, 1, memory.BlockAssistant, "pending")
				root := testRoot(chunk.RootID, chunk.ProjectKey)
				saved := make(chan struct{})
				stalled := make(chan struct{})
				store.EXPECT().ActiveEmbeddingFingerprint(gomock.Any()).Return(g.fingerprint, nil).AnyTimes()
				history.EXPECT().
					ResolveRootEligibility(gomock.Any(), chunk.RootID).
					Return(mo.Some(root), nil).
					Times(embeddingFailures + 1)
				gomock.InOrder(
					store.EXPECT().NextUnembeddedBatch(gomock.Any(), g.fingerprint, []int64(nil), embeddingBatch).
						Return([]Chunk{chunk}, nil).Times(embeddingFailures),
					store.EXPECT().NextUnembeddedBatch(gomock.Any(), g.fingerprint, []int64{chunk.ID}, embeddingBatch).
						DoAndReturn(func(context.Context, string, []int64, int) ([]Chunk, error) {
							close(stalled)
							return nil, nil
						}),
					store.EXPECT().
						NextUnembeddedBatch(gomock.Any(), g.fingerprint, []int64(nil), embeddingBatch).
						Return([]Chunk{chunk}, nil),
					store.EXPECT().SaveEmbeddings(gomock.Any(), g.fingerprint, []ChunkEmbedding{
						{ChunkID: chunk.ID, ContentHash: chunk.ContentHash, Vector: []float32{1, 0}},
					}).DoAndReturn(func(context.Context, string, []ChunkEmbedding) error {
						close(saved)
						return nil
					}),
					store.EXPECT().
						NextUnembeddedBatch(gomock.Any(), g.fingerprint, []int64(nil), embeddingBatch).
						Return(nil, nil),
				)
				doc := EmbedRequest{
					Provider: model,
					Texts:    []string{"document: pending"},
				}
				gomock.InOrder(
					provider.EXPECT().
						Embed(gomock.Any(), doc).
						Return(nil, errors.New("provider offline")).
						Times(embeddingFailures),
					provider.EXPECT().Embed(gomock.Any(), doc).Return([][]float32{{1, 0}}, nil),
				)
				if trigger == "query" {
					model.Timeout = queryDeadline
					provider.EXPECT().Embed(gomock.Any(), EmbedRequest{
						Provider: model,
						Texts:    []string{"query: search"},
					}).
						Return([][]float32{{1, 0}}, nil)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				go svc.embedLoop(ctx)
				wake(svc.embedWake)
				<-stalled
				synctest.Wait()
				// Act by waiting for the timer or by making a successful interactive query before it fires.
				within := embeddingRetryMax + time.Second
				if trigger == "query" {
					_, err := svc.queryVector(ctx, g, "search")
					require.NoError(t, err)
					within = time.Second
				}
				// Assert the recovered provider causes a durable document save without a new chat commit.
				select {
				case <-saved:
				case <-time.After(within):
					t.Fatal("embedding backlog did not resume")
				}
				synctest.Wait()
			})
		})
	}
}

// TestSketchKeepsOpeningAndConclusion checks endpoint coverage in both selection modes.
func TestSketchKeepsOpeningAndConclusion(t *testing.T) {
	t.Parallel()
	for _, mode := range []mcp.SketchMode{mcp.SketchStructural, mcp.SketchVector} {
		for _, count := range []int{1, 3} {
			// Arrange a long final turn; in a one-turn conversation it is also the opening.
			opening := makeBlock(memory.BlockUser, "origin request", 1, 0, time.Unix(1, 0))
			verdict := makeBlock(memory.BlockAssistant, "final verdict", 4, 0, time.Unix(4, 0))
			large := historyTurn{
				number: int64(count),
				blocks: []historyBlock{
					opening,
					makeBlock(memory.BlockToolOutput, strings.Repeat("diagnostic ", 500), 3, 0, time.Unix(3, 0)),
					verdict,
				},
			}
			turns := []historyTurn{large}
			if count > 1 {
				turns = []historyTurn{
					{number: 1, blocks: []historyBlock{opening}},
					{number: 2, blocks: []historyBlock{opening}},
					large,
				}
			}
			// Act with a fixed rune budget.
			const budget = 400
			entries := sketchEntries(turns, map[int64][]float32{1: {1, 0}, 2: {0, 1}, 3: {1, 1}}, mode, budget)
			// Assert the opening and closing survive, in order, within the budget.
			require.NotEmpty(t, entries)
			require.Contains(t, entries[0].Excerpt, "origin request")
			require.Contains(t, entries[len(entries)-1].Excerpt, "final verdict")
			require.Equal(t, int64(count), entries[len(entries)-1].Turn)
			if count > 1 {
				require.Equal(t, memory.BlockAssistant, entries[len(entries)-1].BlockType)
				require.Equal(t, verdict.stamp, entries[len(entries)-1].Timestamp)
			}
			size := 0
			for _, entry := range entries {
				size += len([]rune(entry.Excerpt))
			}
			require.LessOrEqual(t, size, budget)
		}
	}
}
