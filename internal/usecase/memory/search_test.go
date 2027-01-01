//go:build !integration

package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
)

// TestPunctuationSearchUsesIndex verifies delegated current-chat scoping and exact fallback without a provider.
func TestPunctuationSearchUsesIndex(t *testing.T) {
	t.Parallel()
	// Arrange a delegated conversation scoped by its opaque global session key, with a current index.
	control := gomock.NewController(t)
	history := NewMockHistorySource(control)
	store := NewMockIndexStore(control)
	service := New(store, history, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	child := testConversation("sf-7", "work")
	child.RootID, child.ParentID, child.Role = root.RootID, mo.Some(root.RootID), mo.Some("worker")
	history.EXPECT().ResolveConversationIdentity(gomock.Any(), child.Key).Return(mo.Some(child), nil)
	history.EXPECT().ResolveEligibleConversations(gomock.Any(), HistoryFilter{
		IncludeWatermarks: true,
		Scope:             memory.ScopeCurrent,
		RootID:            root.RootID,
		ProjectKey:        "",
		GroupFilter:       projectgroup.Filter{},
		ConversationKey:   mo.Some(child.Key),
		IncludeArchived:   true,
		IncludeDelegated:  true,
	}).Return(EligibleConversations{
		Watermarks:              map[string]Watermark{child.Key: {SourceCursor: 21, EventSeq: 1}},
		Conversations:           []Conversation{child},
		Roots:                   map[string]RootEligibility{root.RootID: root},
		ExcludedProjectsOmitted: true,
	}, nil)
	store.EXPECT().StorageError().Return(nil)
	store.EXPECT().
		ListIndexedConversations(gomock.Any()).
		Return([]IndexedConversation{{
			Conversation: child, Watermark: Watermark{SourceCursor: 21, EventSeq: 1}, UpdatedAt: time.Now(),
		}}, nil)
	store.EXPECT().
		ScanLiteralCandidates(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, q LiteralQuery, visit func(Chunk) (bool, error)) error {
			require.Equal(t, []Conversation{child}, q.Conversations)
			ch := rankChunk(7, 21, memory.BlockAssistant, "search for [.*]")
			ch.ConversationKey = child.Key
			_, err := visit(ch)
			return err
		})
	// Act by searching punctuation without requesting a regular expression or forcing Exact.
	request := operatorSearch("[.*]", memory.ScopeCurrent)
	request.SessionID = mo.Some(child.Key)
	out, err := service.SearchHistory(t.Context(), request)
	// Assert the current child, literal snippet, and exact anchor come from the scoped index.
	require.NoError(t, err)
	require.Equal(t, memory.ModeExact, out.Mode)
	require.True(t, out.ExcludedProjectsOmitted)
	require.Len(t, out.Hits, 1)
	require.Equal(t, mo.Some(child.Key), out.Hits[0].SessionID)
	key, delegated, ok := memory.DecodeRef(out.Hits[0].MemoryRef)
	require.True(t, ok)
	require.True(t, delegated)
	require.Equal(t, child.Key, key)
	require.EqualValues(t, 21, out.Hits[0].AnchorCursor)
	require.Equal(t, []web.MatchRange{{Start: 11, End: 15}}, out.Hits[0].MatchRanges)
}

// TestSearchValidation rejects invalid filters before consulting durable history or an index.
func TestSearchValidation(t *testing.T) {
	t.Parallel()
	// Arrange an enabled service with no providers and malformed operator input.
	service := New(nil, nil, nil, nil, nil, enabledMemory())
	badPeriod, badKind, emptyKinds, badLimit := operatorSearch(
		"text",
		memory.ScopeAll,
	), operatorSearch(
		"text",
		memory.ScopeAll,
	), operatorSearch(
		"text",
		memory.ScopeAll,
	), operatorSearch(
		"text",
		memory.ScopeAll,
	)
	badPeriod.Period = "year"
	badKind.BlockKinds = []memory.BlockFilter{"unrecognized"}
	emptyKinds.BlockKinds = []memory.BlockFilter{}
	badLimit.Limit = 51
	requests := []web.SearchRequest{
		badPeriod, badKind, emptyKinds, badLimit, operatorSearch(" ", memory.ScopeAll),
		operatorSearch("q", memory.ScopeNone),
		operatorSearch("text", memory.ScopeCurrent), operatorSearch("text", memory.ScopeWorkspace),
	}
	// Act and assert each search is rejected at admission.
	for _, req := range requests {
		_, err := service.SearchHistory(t.Context(), req)
		require.ErrorIs(t, err, memory.ErrInvalidQuery)
	}
	// Act and assert invalid find and disabled search do not touch history.
	_, err := service.FindInConversation(t.Context(), web.FindRequest{})
	require.ErrorIs(t, err, memory.ErrInvalidQuery)
	service.ApplyConfig(config.MemoryConfig{})
	_, err = service.SearchHistory(t.Context(), operatorSearch("text", memory.ScopeAll))
	require.ErrorIs(t, err, memory.ErrMemoryDisabled)
}

// TestRerankerRecovery checks original errors, successful ordering, and a final exclusion check before dispatch.
func TestRerankerRecovery(t *testing.T) {
	t.Parallel()
	// Arrange two relevant roots, with one provider failure, one success and one later exclusion.
	control := gomock.NewController(t)
	source, provider := NewMockHistorySource(control), NewMockReranker(control)
	cfg := enabledMemory()
	model := config.MemoryRerankerConfig{
		BaseURL:   "http://example.test",
		Model:     "reranker",
		APIKeyEnv: mo.None[string](),
		Timeout:   rerankTimeout,
		MinScore:  mo.None[float64](),
	}
	cfg.Reranker = mo.Some(model)
	service := New(nil, source, nil, nil, provider, cfg)
	g := service.snapshot()
	blocks := testDefaultBlocks(t)
	root1, root2 := testRoot("orch-1", "work"), testRoot("orch-2", "other")
	blocked := root2
	blocked.MemoryExcluded = true
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root1.RootID).Return(mo.Some(root1), nil).Times(3)
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root2.RootID).Return(mo.Some(root2), nil).Times(2)
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root2.RootID).Return(mo.Some(blocked), nil)
	first, second := rankChunk(
		1,
		1,
		memory.BlockAssistant,
		"safe first",
	), rankChunk(
		2,
		2,
		memory.BlockAssistant,
		"safe second",
	)
	second.RootID, second.ConversationKey = root2.RootID, root2.RootID
	matches := mergeRanks([]LexicalMatch{{Chunk: first, MatchedTerms: 2}, {Chunk: second, MatchedTerms: 2}}, nil, 2)
	request := RerankRequest{
		Provider: model,
		Query:    protocolOmitted,
		Passages: []string{first.Text, second.Text},
	}
	failure := errors.New("upstream reranker failure")
	provider.EXPECT().Rerank(gomock.Any(), request).Return(nil, failure)
	provider.EXPECT().
		Rerank(gomock.Any(), request).
		Return([]RerankScore{{Index: 1, Score: .9}, {Index: 0, Score: .3}}, nil)
	// Act and assert the original diagnostic survives while ordering falls back gracefully.
	result := service.rerank(t.Context(), g, "sfo_secret", matches, blocks, 5)
	require.Equal(t, matches, result)
	require.ErrorIs(t, service.diagnostics.rerankerErr, failure)
	// Act and assert valid scores reorder the same passages and clear the previous diagnostic.
	result = service.rerank(t.Context(), g, "sfo_secret", matches, blocks, 5)
	require.Equal(t, second.ID, result[0].chunk.ID)
	require.NoError(t, service.diagnostics.rerankerErr)
	// Act and assert that exclusion discovered before dispatch costs no extra provider request.
	require.Equal(t, matches, service.rerank(t.Context(), g, "sfo_secret", matches, blocks, 5))
}

// TestExactProjectDates checks that Exact uses passage time independently of chat age.
func TestExactProjectDates(t *testing.T) {
	t.Parallel()
	// Arrange an old root with three matching passages across rolling 1d, 7d, and 30d periods.
	source := NewMockHistorySource(gomock.NewController(t))
	service := New(nil, source, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	identity := testConversation(root.RootID, root.ProjectKey)
	older, mid, newer := testItem(1, execution.EventKind(execution.Text), "first", "older [term]"),
		testItem(2, execution.EventKind(execution.Text), "second", "week [term]"),
		testItem(3, execution.EventKind(execution.Text), "third", "today [term]")
	older.CreatedAt = time.Now().Add(-2 * week)
	mid.CreatedAt = time.Now().Add(-3 * day)
	newer.CreatedAt = time.Now().Add(-2 * time.Hour)
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), HistoryFilter{
		IncludeWatermarks: true,
		Scope:             memory.ScopeWorkspace,
		RootID:            "",
		ProjectKey:        root.ProjectKey,
		GroupFilter:       projectgroup.Filter{},
		ConversationKey:   mo.None[string](),
		IncludeArchived:   false,
		IncludeDelegated:  false,
	}).Return(
		EligibleConversations{
			Watermarks:              nil,
			Conversations:           []Conversation{identity},
			Roots:                   map[string]RootEligibility{root.RootID: root},
			ExcludedProjectsOmitted: false,
		}, nil).Times(3)
	source.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         identity.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).Return(
		ManagedConversation{
			Conversation:     identity,
			Watermark:        Watermark{},
			ChildSettlements: nil,
			Attempts:         []ManagedAttempt{testAttempt(1, older), testAttempt(2, mid), testAttempt(3, newer)},
		}, nil,
	).Times(3)
	// Act by running exact search for the last 24 hours.
	req := operatorSearch("[term]", memory.ScopeWorkspace)
	req.Exact, req.ProjectKey, req.Period = true, mo.Some(root.ProjectKey), "1d"
	req.IncludeArchived, req.IncludeSubagents = mo.Some(false), mo.Some(false)
	today, err := service.SearchHistory(t.Context(), req)

	// Assert 1d matches only the passage within the last 24 hours.
	require.NoError(t, err)
	require.Len(t, today.Hits, 1)
	require.Contains(t, today.Hits[0].Snippet, "today")

	// Act by widening the rolling window to 7 days.
	req.Period = "7d"
	recent, err := service.SearchHistory(t.Context(), req)

	// Assert 7d includes passages from the last week while excluding older history.
	require.NoError(t, err)
	require.Len(t, recent.Hits, 2)

	// Act by widening the rolling window to 30 days.
	req.Period = "30d"
	wider, err := service.SearchHistory(t.Context(), req)

	// Assert 30d includes all three passages without using the index.
	require.NoError(t, err)
	require.Len(t, wider.Hits, 3)
	require.EqualValues(t, 3, wider.Hits[0].TurnOrdinal)
}

// TestSearchWithDegradedIndexPreservesDiagnostic checks a reader failure is surfaced without accessing a remote stage.
func TestSearchWithDegradedIndexPreservesDiagnostic(t *testing.T) {
	t.Parallel()
	// Arrange eligible history and an unavailable derived store.
	ctl := gomock.NewController(t)
	store, source := NewMockIndexStore(ctl), NewMockHistorySource(ctl)
	service := New(store, source, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	identity := testConversation(root.RootID, root.ProjectKey)
	storageErr := errors.New("FTS read failed")
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(
		EligibleConversations{
			Watermarks:              nil,
			Conversations:           []Conversation{identity},
			Roots:                   map[string]RootEligibility{root.RootID: root},
			ExcludedProjectsOmitted: false,
		}, nil)
	store.EXPECT().SearchFTS(gomock.Any(), gomock.Any()).Return(nil, storageErr)
	store.EXPECT().StatusCounts(gomock.Any(), mo.None[string](), "").Return(IndexCounts{}, nil)
	store.EXPECT().StorageError().Return(nil)

	// Act by using ranked Web search and then requesting index status.
	out, err := service.SearchHistory(t.Context(), operatorSearch("text", memory.ScopeAll))
	status, statusErr := service.Status(t.Context(), false, mo.None[string]())

	// Assert the search never invents hits and both responses preserve the original diagnostic.
	require.NoError(t, err)
	require.Empty(t, out.Hits)
	require.Equal(t, mo.Some(storageErr.Error()), out.DegradedReason)
	require.NoError(t, statusErr)
	require.Equal(t, mo.Some(storageErr.Error()), status.Index.StorageError)
}

// TestCanceledFTSSearchDoesNotRecordStorageError checks cancellation without poisoning subsequent diagnostics.
func TestCanceledFTSSearchDoesNotRecordStorageError(t *testing.T) {
	t.Parallel()
	// Arrange a ranked lookup whose FTS read is canceled by its caller.
	ctl := gomock.NewController(t)
	store, source := NewMockIndexStore(ctl), NewMockHistorySource(ctl)
	service := New(store, source, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(
		EligibleConversations{
			Watermarks:              nil,
			Conversations:           []Conversation{testConversation(root.RootID, root.ProjectKey)},
			Roots:                   map[string]RootEligibility{root.RootID: root},
			ExcludedProjectsOmitted: false,
		}, nil)
	store.EXPECT().
		SearchFTS(gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, _ FTSQuery) ([]LexicalMatch, error) {
			cancel()
			return nil, ctx.Err()
		})
	store.EXPECT().StatusCounts(gomock.Any(), mo.None[string](), "").Return(IndexCounts{}, nil)
	store.EXPECT().StorageError().Return(nil)

	// Act by running the canceled search and then requesting status independently.
	_, searchErr := service.SearchHistory(ctx, operatorSearch("text", memory.ScopeAll))
	status, statusErr := service.Status(t.Context(), false, mo.None[string]())

	// Assert the caller sees cancellation but the index remains healthy.
	require.ErrorIs(t, searchErr, context.Canceled)
	require.NoError(t, statusErr)
	require.True(t, status.Index.StorageError.IsNone())
}

// TestUnmatchedWebHitMarksTruncation checks an excerpt with lexical evidence but no contiguous match.
func TestUnmatchedWebHitMarksTruncation(t *testing.T) {
	t.Parallel()
	// Arrange a cut in the middle of a hyphenated word.
	prefix := strings.TrimSpace(strings.Repeat("before ", 33))
	chunk := rankChunk(1, 1, memory.BlockAssistant, prefix+" Pre-compaction details")
	match := rankedMatch{
		chunk:   chunk,
		score:   0,
		best:    0,
		lexical: true,
		vector:  false,
	}
	root := testRoot(chunk.RootID, chunk.ProjectKey)

	// Act by projecting the ranked candidate for Workbench.
	hit := webHit(&match, "before details", testConversation(root.RootID, root.ProjectKey), root)

	// Assert it marks the omitted suffix without inventing match ranges.
	require.Equal(t, prefix+"…", hit.Snippet)
	require.Empty(t, hit.MatchRanges)
}

// TestRecallSubagentAndProject verifies filtering, bounded excerpts, and scope-aware project names.
func TestRecallSubagentAndProject(t *testing.T) {
	t.Parallel()
	// Arrange a root and two subagents, only one of which matches for this recall.
	ctl := gomock.NewController(t)
	store, source := NewMockIndexStore(ctl), NewMockHistorySource(ctl)
	service := New(store, source, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	selected := testConversation("sf-7", "work")
	selected.RootID, selected.ParentID, selected.Role = root.RootID, mo.Some(root.RootID), mo.Some("reviewer")
	other := selected
	other.Key, other.Role = "sf-8", mo.Some("coder")
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(
		EligibleConversations{
			Watermarks:              nil,
			Conversations:           []Conversation{other, selected},
			Roots:                   map[string]RootEligibility{root.RootID: root},
			ExcludedProjectsOmitted: false,
		}, nil).Times(2)
	block := rankChunk(2, 2, memory.BlockAssistant, "needle "+strings.Repeat("界", 700)+" answer")
	block.ConversationKey, block.Turn = selected.Key, 2
	filter := chunkFilter(
		[]Conversation{selected},
		testDefaultBlocks(t),
		mo.None[time.Time](),
		mo.None[time.Time](),
	)
	store.EXPECT().SearchFTS(gomock.Any(), FTSQuery{
		Filter:     filter,
		Terms:      []string{"needle", "answer"},
		ProseLimit: totalCandidates,
		ToolLimit:  0,
	}).Return(
		[]LexicalMatch{{Chunk: block, MatchedTerms: 2}}, nil).Times(2)
	events := []execution.HistoryEvent{
		delegatedOutput(1, execution.Text, "", "earlier exchange"),
		delegatedOutput(2, execution.Text, "", block.Text),
		delegatedOutput(3, execution.Text, "", "later exchange"),
	}
	positions := make(map[int64]transcript.SessionPosition)
	for i := range events {
		number := int64(i + 1)
		events[i].PromptNumber = number
		positions[number] = transcript.SessionPosition{
			Cursor:     number,
			Settlement: mo.None[execution.Outcome](),
		}
	}
	source.EXPECT().ReadDelegatedConversation(gomock.Any(), ConversationRead{
		Key:         selected.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).Return(
		DelegatedConversation{
			Conversation: selected,
			Watermark:    Watermark{},
			Events:       events,
			Positions:    positions,
			Actions:      nil,
			Points:       nil,
			Settlements:  nil,
		}, nil).Times(2)
	req := mcp.RecallRequest{
		TargetID:       mo.None[string](),
		ExcludeCurrent: false,
		Query:          "needle answer",
		Scope:          mo.None[memory.Scope](),
		BlockTypes:     nil,
		Subagent:       mo.Some("reviewer"),
		Since:          mo.None[time.Time](),
		Until:          mo.None[time.Time](),
		Limit:          1,
	}
	caller := testCaller(root, memory.ScopeAll)
	// Act by recalling with the default scope and a named subagent.
	workspace, err := service.Recall(t.Context(), caller, req)
	// Assert the durable turn and subagent are usable, with no redundant project name.
	require.NoError(t, err)
	require.Len(t, workspace.Hits, 1)
	hit := workspace.Hits[0]
	require.Equal(t, memory.EncodeRef(selected.Key, true), hit.TargetID)
	require.EqualValues(t, 2, hit.Turn)
	require.Equal(t, mo.Some("reviewer"), hit.Subagent)
	require.Len(t, []rune(hit.Snippet), 500)
	require.True(t, hit.Project.IsNone())

	// Act by widening the same query to all projects.
	req.Scope = mo.Some(memory.ScopeAll)
	all, err := service.Recall(t.Context(), caller, req)
	// Assert the project identifies the matching conversation across projects.
	require.NoError(t, err)
	require.Len(t, all.Hits, 1)
	require.Equal(t, mo.Some(root.ProjectName), all.Hits[0].Project)
}

// TestRecallTargetAndExclusion checks the selected conversation tree or session and its provenance.
func TestRecallTargetAndExclusion(t *testing.T) {
	t.Parallel()
	const query = "[.*]"
	for _, tc := range []struct {
		name                string
		target, role        string
		scope               mo.Option[memory.Scope]
		exclude             bool
		wantRoot, wantChild bool
	}{
		{
			name: "root tree", target: "root", role: "", scope: mo.None[memory.Scope](),
			exclude: false, wantRoot: true, wantChild: true,
		},
		{
			name: "root by role", target: "root", role: "worker", scope: mo.None[memory.Scope](),
			exclude: false, wantRoot: false, wantChild: true,
		},
		{
			name: "child reference", target: "child", role: "worker", scope: mo.None[memory.Scope](),
			exclude: false, wantRoot: false, wantChild: true,
		},
		{
			name: "direct child ID", target: "direct", role: "", scope: mo.None[memory.Scope](),
			exclude: false, wantRoot: false, wantChild: true,
		},
		{
			name: "child with another role", target: "child", role: "other", scope: mo.None[memory.Scope](),
			exclude: false, wantRoot: false, wantChild: false,
		},
		{
			name: "workspace exclusion", target: "", role: "", scope: mo.None[memory.Scope](),
			exclude: true, wantRoot: true, wantChild: true,
		},
		{
			name: "all exclusion", target: "", role: "", scope: mo.Some(memory.ScopeAll),
			exclude: true, wantRoot: true, wantChild: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange two conversation trees in active worktrees of the same workspace.
			source := NewMockHistorySource(gomock.NewController(t))
			store := NewMockIndexStore(gomock.NewController(t))
			service := New(store, source, nil, nil, nil, enabledMemory())
			home := testRoot("orch-1", "work")
			home.CheckoutPath = "/checkout/home"
			root := testRoot("orch-2", home.ProjectKey)
			root.CheckoutPath, root.Branch, root.WorktreeActive = "/checkout/other", mo.Some("topic"), true
			main := testConversation(root.RootID, root.ProjectKey)
			child := testConversation("sf-7", root.ProjectKey)
			child.RootID, child.ParentID, child.Role, child.LocalSessionID = root.RootID, mo.Some(
				root.RootID,
			), mo.Some(
				"worker",
			), mo.Some(
				"sf-1",
			)
			self := testConversation(home.RootID, home.ProjectKey)
			selfChild := child
			selfChild.Key, selfChild.RootID, selfChild.ParentID = "sf-8", home.RootID, mo.Some(home.RootID)
			caller := testCaller(home, memory.ScopeAll)
			project := mo.TupleToOption(root.ProjectName, tc.scope.OrEmpty() == memory.ScopeAll)
			ref := mo.None[string]()
			if tc.target == "direct" {
				caller = testCaller(root, memory.ScopeCurrent)
				ref = child.LocalSessionID
				source.EXPECT().ResolveDirectChildren(gomock.Any(), root.RootID).Return([]Conversation{child}, nil)
			} else if tc.target != "" {
				key := child.Key
				if tc.target == "root" {
					key = root.RootID
				}
				ref = mo.Some(memory.EncodeRef(key, tc.target != "root"))
				if tc.wantRoot || tc.wantChild {
					source.EXPECT().ResolveRootEligibility(gomock.Any(), home.RootID).Return(mo.Some(home), nil)
				}
			}
			if ref.IsSome() {
				identity := child
				if tc.target == "root" {
					identity = main
				}
				source.EXPECT().ResolveConversationIdentity(gomock.Any(), identity.Key).Return(mo.Some(identity), nil)
				source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil)
			}
			key := mo.None[string]()
			id, scope := root.RootID, memory.ScopeCurrent
			conversations := []Conversation{main, child}
			roots := map[string]RootEligibility{root.RootID: root}
			if tc.target == "child" || tc.target == "direct" {
				conversations = []Conversation{child}
				key = mo.Some(child.Key)
			}
			if tc.exclude {
				id, scope = home.RootID, tc.scope.OrElse(memory.ScopeWorkspace)
				conversations = append(conversations, self, selfChild)
				roots[home.RootID] = home
			}
			source.EXPECT().ResolveEligibleConversations(gomock.Any(), HistoryFilter{
				IncludeWatermarks: true,
				Scope:             scope,
				RootID:            id,
				ProjectKey:        root.ProjectKey,
				GroupFilter:       projectgroup.Filter{},
				ConversationKey:   key,
				IncludeArchived:   true,
				IncludeDelegated:  true,
			}).Return(EligibleConversations{
				Watermarks: map[string]Watermark{
					main.Key:  {SourceCursor: 1, EventSeq: 0},
					child.Key: {SourceCursor: 1, EventSeq: 1},
				},
				Conversations:           conversations,
				Roots:                   roots,
				ExcludedProjectsOmitted: false,
			}, nil)
			var want []string
			var selected []Conversation
			if tc.wantRoot {
				selected = append(selected, main)
				want = append(want, memory.EncodeRef(main.Key, false))
				item := testItem(1, execution.EventKind(execution.Text), "answer", query)
				source.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
					Key:         main.Key,
					After:       Watermark{},
					SettledOnly: true,
				}).Return(ManagedConversation{
					Conversation:     main,
					Watermark:        Watermark{},
					ChildSettlements: nil,
					Attempts:         []ManagedAttempt{testAttempt(1, item)},
				}, nil)
			}
			if tc.wantChild {
				selected = append(selected, child)
				want = append(want, memory.EncodeRef(child.Key, true))
				source.EXPECT().ReadDelegatedConversation(gomock.Any(), ConversationRead{
					Key:         child.Key,
					After:       Watermark{},
					SettledOnly: true,
				}).Return(DelegatedConversation{
					Conversation: child,
					Watermark:    Watermark{},
					Events:       []execution.HistoryEvent{delegatedOutput(1, execution.Text, "", query)},
					Positions: map[int64]transcript.SessionPosition{
						1: {Cursor: 1, Settlement: mo.None[execution.Outcome]()},
					},
					Actions:     nil,
					Points:      nil,
					Settlements: nil,
				}, nil)
			}
			if len(selected) > 0 {
				store.EXPECT().StorageError().Return(nil)
				var rows []IndexedConversation
				for _, c := range selected {
					rows = append(
						rows,
						IndexedConversation{
							Conversation: c,
							Watermark:    Watermark{SourceCursor: 1, EventSeq: 1},
							UpdatedAt:    time.Now(),
						},
					)
				}
				store.EXPECT().ListIndexedConversations(gomock.Any()).Return(rows, nil)
				store.EXPECT().
					ScanLiteralCandidates(gomock.Any(), gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, q LiteralQuery, visit func(Chunk) (bool, error)) error {
						require.Equal(t, selected, q.Conversations)
						for i, c := range selected {
							ch := rankChunk(int64(len(selected)-i), 1, memory.BlockAssistant, query)
							ch.ConversationKey, ch.RootID = c.Key, c.RootID
							if _, err := visit(ch); err != nil {
								return err
							}
						}
						return nil
					})
			}
			// Act by recalling the chosen target or excluding the caller's tree.
			out, err := service.Recall(t.Context(), caller, mcp.RecallRequest{
				Query:          query,
				TargetID:       ref,
				Scope:          tc.scope,
				ExcludeCurrent: tc.exclude,
				BlockTypes:     nil,
				Subagent:       mo.EmptyableToOption(tc.role),
				Since:          mo.None[time.Time](),
				Until:          mo.None[time.Time](),
				Limit:          0,
			})
			// Assert the selected identities carry the expected project and worktree provenance.
			require.NoError(t, err)
			var got []string
			for _, hit := range out.Hits {
				got = append(got, hit.TargetID)
				require.Equal(t, project, hit.Project)
				require.Equal(t, root.Branch, hit.Branch)
				require.Equal(t, tc.target != "direct", hit.OtherWorktree)
			}
			require.ElementsMatch(t, want, got)
		})
	}
}

// TestRecallRejectsInvalidSelectors checks conflicting selectors and live target access.
func TestRecallRejectsInvalidSelectors(t *testing.T) {
	t.Parallel()
	// Arrange a caller and a target in a different project.
	source := NewMockHistorySource(gomock.NewController(t))
	service := New(nil, source, nil, nil, nil, enabledMemory())
	home := testRoot("orch-1", "work")
	root := testRoot("orch-2", "other project")
	target := testConversation(root.RootID, root.ProjectKey)
	ref := mo.Some(memory.EncodeRef(root.RootID, false))
	source.EXPECT().ResolveConversationIdentity(gomock.Any(), target.Key).Return(mo.Some(target), nil).Times(2)
	excluded := root
	excluded.MemoryExcluded = true
	gomock.InOrder(
		source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil),
		source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(excluded), nil),
	)
	for _, tc := range []struct {
		grant   memory.Scope
		scope   mo.Option[memory.Scope]
		target  mo.Option[string]
		exclude bool
		want    error
	}{
		{
			grant: memory.ScopeAll, scope: mo.Some(memory.ScopeWorkspace), target: ref,
			exclude: false, want: memory.ErrInvalidQuery,
		},
		{grant: memory.ScopeAll, scope: mo.None[memory.Scope](), target: ref, exclude: true, want: memory.ErrInvalidQuery},
		{
			grant: memory.ScopeAll, scope: mo.Some(memory.ScopeCurrent), target: mo.None[string](),
			exclude: true, want: memory.ErrInvalidQuery,
		},
		{
			grant: memory.ScopeCurrent, scope: mo.None[memory.Scope](), target: mo.None[string](),
			exclude: true, want: memory.ErrScopeDenied,
		},
		{
			grant: memory.ScopeWorkspace, scope: mo.None[memory.Scope](), target: ref,
			exclude: false, want: memory.ErrScopeDenied,
		},
		{grant: memory.ScopeAll, scope: mo.None[memory.Scope](), target: ref, exclude: false, want: memory.ErrScopeDenied},
	} {
		// Act by submitting a conflicting or unauthorized selection.
		_, err := service.Recall(t.Context(), testCaller(home, tc.grant), mcp.RecallRequest{
			Query:          "context",
			TargetID:       tc.target,
			Scope:          tc.scope,
			ExcludeCurrent: tc.exclude,
			BlockTypes:     nil,
			Subagent:       mo.None[string](),
			Since:          mo.None[time.Time](),
			Until:          mo.None[time.Time](),
			Limit:          0,
		})
		// Assert conflicts give corrective advice and denied access does not.
		require.ErrorIs(t, err, tc.want)
		if errors.Is(tc.want, memory.ErrInvalidQuery) {
			var invalid memory.QueryError
			require.ErrorAs(t, err, &invalid)
			require.NotEmpty(t, invalid.Hint)
		}
	}
}

// TestFindReturnsSourceErrors checks unresolved and inaccessible conversations do not produce phantom entries.
func TestFindReturnsSourceErrors(t *testing.T) {
	t.Parallel()
	// Arrange an unknown ID, an authoritative identity read failure, and a transcript read failure.
	source := NewMockHistorySource(gomock.NewController(t))
	service := New(nil, source, nil, nil, nil, enabledMemory())
	identity := testConversation("orch-1", "work")
	failure := errors.New("source unavailable")
	source.EXPECT().ResolveConversationIdentity(gomock.Any(), "missing").Return(mo.None[Conversation](), nil)
	source.EXPECT().ResolveConversationIdentity(gomock.Any(), "broken").Return(mo.None[Conversation](), failure)
	source.EXPECT().ResolveConversationIdentity(gomock.Any(), identity.Key).Return(mo.Some(identity), nil)
	source.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         identity.Key,
		After:       Watermark{},
		SettledOnly: false,
	}).Return(
		ManagedConversation{}, failure)
	// Act and assert original source failures and missing-target classification remain distinct.
	for _, tc := range []struct {
		id   string
		want error
	}{{id: "missing", want: memory.ErrTargetNotFound}, {id: "broken", want: failure}, {id: identity.Key, want: failure}} {
		req := web.FindRequest{
			TaskID:    mo.Some(tc.id),
			SessionID: mo.None[string](),
			Query:     "text",
			Limit:     0,
			Offset:    0,
		}
		_, err := service.FindInConversation(t.Context(), req)
		require.ErrorIs(t, err, tc.want)
	}
}

// TestRerankBoundsOversizedPassages clips unchunked literal fallbacks before provider dispatch.
func TestRerankBoundsOversizedPassages(t *testing.T) {
	t.Parallel()
	// Arrange a multi-kilobyte literal fallback passage larger than the chunk cap.
	ctl := gomock.NewController(t)
	source, provider := NewMockHistorySource(ctl), NewMockReranker(ctl)
	cfg := enabledMemory()
	cfg.Reranker = mo.Some(config.MemoryRerankerConfig{
		BaseURL:   "http://example.test",
		Model:     "reranker",
		APIKeyEnv: mo.None[string](),
		Timeout:   rerankTimeout,
		MinScore:  mo.None[float64](),
	})
	svc := New(nil, source, nil, nil, provider, cfg)
	g := svc.snapshot()
	root := testRoot("orch-1", "work")
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil)
	oversized := rankChunk(1, 1, memory.BlockToolOutput, strings.Repeat("語", passageCap+500))
	var sent string
	provider.EXPECT().Rerank(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req RerankRequest) ([]RerankScore, error) {
			sent = req.Passages[0]
			return []RerankScore{{Index: 0, Score: 1}}, nil
		})
	// Act by reranking the unchunked candidate.
	svc.rerank(
		t.Context(),
		g,
		"::",
		[]rankedMatch{{chunk: oversized, score: 0, best: 0, lexical: true, vector: false}},
		testDefaultBlocks(t),
		5,
	)
	// Assert the outbound passage is bounded to passageCap runes.
	require.Len(t, []rune(sent), passageCap)
}

// TestRerankScalingAndMinScore checks candidate pool scaling and optional min_score cutoff without unscored tail leaks.
func TestRerankScalingAndMinScore(t *testing.T) {
	t.Parallel()
	// Arrange 30 ranked matches so scaling caps are distinguishable from the full pool.
	ctl := gomock.NewController(t)
	source, provider := NewMockHistorySource(ctl), NewMockReranker(ctl)
	cfg := enabledMemory()
	rerankerCfg := config.MemoryRerankerConfig{
		BaseURL:   "http://example.test",
		Model:     "reranker",
		APIKeyEnv: mo.None[string](),
		Timeout:   rerankTimeout,
		MinScore:  mo.None[float64](),
	}
	cfg.Reranker = mo.Some(rerankerCfg)
	svc := New(nil, source, nil, nil, provider, cfg)
	root := testRoot("orch-1", "work")
	matches := make([]rankedMatch, 30)
	for i := range matches {
		matches[i] = rankedMatch{
			chunk:   rankChunk(int64(i+1), int64(i+1), memory.BlockAssistant, "candidate"),
			score:   float64(100 - i),
			best:    float64(100 - i),
			lexical: true,
			vector:  false,
		}
	}
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).AnyTimes()

	// Act without min_score for limit=5 (15 candidates) and limit=10 (20 candidates).
	var counts []int
	provider.EXPECT().Rerank(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req RerankRequest) ([]RerankScore, error) {
			counts = append(counts, len(req.Passages))
			out := make([]RerankScore, len(req.Passages))
			for i := range req.Passages {
				out[i] = RerankScore{
					Index: i,
					Score: float64(len(req.Passages) - i),
				}
			}
			return out, nil
		}).Times(2)
	g := svc.snapshot()
	blocks := testDefaultBlocks(t)
	unfiltered5 := svc.rerank(t.Context(), g, "candidate", matches, blocks, 5)
	unfiltered10 := svc.rerank(t.Context(), g, "candidate", matches, blocks, 10)
	// Assert candidate counts scale as min(max(limit*2, 15), 20) and unscored tail stays appended without min_score.
	require.Equal(t, []int{15, 20}, counts)
	require.Len(t, unfiltered5, 30)
	require.Len(t, unfiltered10, 30)

	// Act with negative logit min_score (-5.0) where only two scored candidates pass.
	rerankerCfg.MinScore = mo.Some(-5.0)
	cfg.Reranker = mo.Some(rerankerCfg)
	require.True(t, svc.ApplyConfig(cfg))
	g = svc.snapshot()
	provider.EXPECT().Rerank(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req RerankRequest) ([]RerankScore, error) {
			require.Len(t, req.Passages, 15)
			out := make([]RerankScore, len(req.Passages))
			for i := range req.Passages {
				out[i] = RerankScore{
					Index: i,
					Score: -8.0,
				}
			}
			out[3] = RerankScore{
				Index: 3,
				Score: -2.5,
			}
			out[7] = RerankScore{
				Index: 7,
				Score: -5.0,
			}
			return out, nil
		})
	filtered := svc.rerank(t.Context(), g, "candidate", matches, blocks, 5)
	// Assert only passing scored items survive in descending score order and unscored tail items are omitted.
	require.Len(t, filtered, 2)
	require.Equal(t, matches[3].chunk.ID, filtered[0].chunk.ID)
	require.Equal(t, matches[7].chunk.ID, filtered[1].chunk.ID)

	// Act when reranking fails under configured min_score.
	provider.EXPECT().Rerank(gomock.Any(), gomock.Any()).Return(nil, errors.New("reranker down"))
	fallback := svc.rerank(t.Context(), g, "candidate", matches, blocks, 5)
	// Assert provider failure falls back to the un-reranked hybrid pool.
	require.Equal(t, matches, fallback)
}

// TestRecallReranksMixedProse reserves room for prose even when auxiliary candidates dominate lexical ranking.
func TestRecallReranksMixedProse(t *testing.T) {
	t.Parallel()
	// Arrange 22 higher-ranked tool outputs ahead of two prose hits in a reranker-only setup.
	const (
		query   = "signal"
		passing = "signal accepted decision"
		failing = "signal rejected decision"
	)
	var items []ManagedItem
	var lexical []LexicalMatch
	for i := 1; i <= 24; i++ {
		id := int64(i)
		kind, event, body := memory.BlockToolOutput, execution.ToolResult, fmt.Sprintf("signal tool %d", i)
		switch i {
		case 23:
			kind, event, body = memory.BlockAssistant, execution.Text, passing
		case 24:
			kind, event, body = memory.BlockAssistant, execution.Text, failing
		}
		items = append(items, testItem(id, execution.EventKind(event), fmt.Sprint(id), body))
		lexical = append(lexical, LexicalMatch{
			Chunk:        rankChunk(id, id, kind, body),
			MatchedTerms: 1,
		})
	}
	ctl := gomock.NewController(t)
	store := NewMockIndexStore(ctl)
	service, provider, caller := recallWithReranker(ctl, store, []ManagedAttempt{testAttempt(1, items...)})
	store.EXPECT().SearchFTS(gomock.Any(), gomock.Any()).Return(lexical, nil).Times(3)
	req := mcp.RecallRequest{
		TargetID:       mo.None[string](),
		ExcludeCurrent: false,
		Query:          query,
		Scope:          mo.None[memory.Scope](),
		BlockTypes:     []memory.BlockFilter{memory.BlockFilterConversation, memory.BlockFilterToolOutput},
		Subagent:       mo.None[string](),
		Since:          mo.None[time.Time](),
		Until:          mo.None[time.Time](),
		Limit:          5,
	}

	// Act with partial scores: one passing tool, one passing decision and one decision below the floor.
	provider.EXPECT().Rerank(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req RerankRequest) ([]RerankScore, error) {
			require.Len(t, req.Passages, 15)
			var scores []RerankScore
			var tools int
			for i, passage := range req.Passages {
				switch passage {
				case passing:
					scores = append(scores, RerankScore{
						Index: i,
						Score: 2,
					})
				case failing:
					scores = append(scores, RerankScore{
						Index: i,
						Score: -1,
					})
				default:
					require.Contains(t, passage, "signal tool")
					tools++
					if tools == 1 {
						scores = append(scores, RerankScore{
							Index: i,
							Score: 1,
						})
					}
				}
			}
			require.Equal(t, 13, tools)
			return scores, nil
		})
	filtered, err := service.Recall(t.Context(), caller, req)

	// Assert the returned indices map back to the decision and tool; rejected and unscored hits do not count.
	require.NoError(t, err)
	require.Len(t, filtered.Hits, 2)
	require.Equal(t, passing, filtered.Hits[0].Snippet)
	require.Equal(t, memory.BlockAssistant, filtered.Hits[0].BlockType)
	require.Equal(t, memory.BlockToolOutput, filtered.Hits[1].BlockType)
	require.False(t, filtered.HasMore)

	// Act with an unavailable provider.
	provider.EXPECT().Rerank(gomock.Any(), gomock.Any()).Return(nil, errors.New("reranker down"))
	fallback, err := service.Recall(t.Context(), caller, req)

	// Assert the original pool still balances the page and retains both prose decisions.
	require.NoError(t, err)
	require.Len(t, fallback.Hits, 5)
	require.True(t, fallback.HasMore)
	for i, hit := range fallback.Hits[:3] {
		require.Equal(t, lexical[i].Chunk.Text, hit.Snippet)
	}
	require.Equal(t, passing, fallback.Hits[3].Snippet)
	require.Equal(t, failing, fallback.Hits[4].Snippet)

	// Act with a one-hit limit, where the original reranker prefix needs no prose reservation.
	req.Limit = 1
	provider.EXPECT().Rerank(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req RerankRequest) ([]RerankScore, error) {
			require.Len(t, req.Passages, 15)
			for i, passage := range req.Passages {
				require.Equal(t, lexical[i].Chunk.Text, passage)
			}
			return []RerankScore{{Index: 0, Score: 1}}, nil
		})
	single, err := service.Recall(t.Context(), caller, req)

	// Assert the highest ranked tool remains first and was the only passing hit.
	require.NoError(t, err)
	require.Len(t, single.Hits, 1)
	require.Equal(t, lexical[0].Chunk.Text, single.Hits[0].Snippet)
	require.False(t, single.HasMore)
}

// TestRecallReranksLiteralWindow checks that tokenless recall fills the scoring window and degrades to literal order.
func TestRecallReranksLiteralWindow(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ limit, candidates int }{
		{limit: 5, candidates: 15},
		{limit: 10, candidates: 20},
	} {
		t.Run(fmt.Sprint(tc.limit), func(t *testing.T) {
			t.Parallel()
			// Arrange enough settled attempts to fill either literal scoring window, without an index.
			const query = "=>"
			attempts := make([]ManagedAttempt, 25)
			for i := range attempts {
				n := int64(i + 1)
				attempts[i] = testAttempt(
					n,
					testItem(n, execution.EventKind(execution.Text), "answer", fmt.Sprintf("%s %d", query, n)),
				)
			}
			service, provider, caller := recallWithReranker(gomock.NewController(t), nil, attempts)
			req := mcp.RecallRequest{
				TargetID:       mo.None[string](),
				ExcludeCurrent: false,
				Query:          query,
				Scope:          mo.None[memory.Scope](),
				BlockTypes:     nil,
				Subagent:       mo.None[string](),
				Since:          mo.None[time.Time](),
				Until:          mo.None[time.Time](),
				Limit:          tc.limit,
			}

			// Act with a floor that only later candidates can pass, and promote the last candidate first.
			provider.EXPECT().Rerank(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, req RerankRequest) ([]RerankScore, error) {
					require.Len(t, req.Passages, tc.candidates)
					scores := make([]RerankScore, 0, len(req.Passages))
					for i, passage := range req.Passages {
						require.Equal(t, fmt.Sprintf("%s %d", query, len(attempts)-i), passage)
						scores = append(scores, RerankScore{
							Index: i,
							Score: float64(i - 9),
						})
					}
					return scores, nil
				})
			ranked, err := service.Recall(t.Context(), caller, req)

			// Assert the scored page contains late turns and reports the extra passing result.
			require.NoError(t, err)
			require.Len(t, ranked.Hits, tc.limit)
			require.True(t, ranked.HasMore)
			for i, hit := range ranked.Hits {
				require.EqualValues(t, len(attempts)-tc.candidates+1+i, hit.Turn)
			}

			// Act after the provider fails, with the floor still configured.
			provider.EXPECT().Rerank(gomock.Any(), gomock.Any()).Return(nil, errors.New("reranker down"))
			fallback, err := service.Recall(t.Context(), caller, req)

			// Assert recall keeps the original literal order and continuation signal.
			require.NoError(t, err)
			require.Len(t, fallback.Hits, tc.limit)
			require.True(t, fallback.HasMore)
			for i, hit := range fallback.Hits {
				require.EqualValues(t, len(attempts)-i, hit.Turn)
			}
		})
	}
}

// recallWithReranker supplies settled managed history and a cutoff-enabled reranker without embeddings.
func recallWithReranker(
	ctl *gomock.Controller, store IndexStore, attempts []ManagedAttempt,
) (*Service, *MockReranker, mcp.CallerContext) {
	source, provider := NewMockHistorySource(ctl), NewMockReranker(ctl)
	cfg := enabledMemory()
	cfg.Reranker = mo.Some(config.MemoryRerankerConfig{
		BaseURL:   "http://example.test",
		Model:     "reranker",
		APIKeyEnv: mo.None[string](),
		Timeout:   rerankTimeout,
		MinScore:  mo.Some(0.0),
	})
	root := testRoot("orch-1", "work")
	identity := testConversation(root.RootID, root.ProjectKey)
	source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(EligibleConversations{
		Watermarks:              nil,
		Conversations:           []Conversation{identity},
		Roots:                   map[string]RootEligibility{root.RootID: root},
		ExcludedProjectsOmitted: false,
	}, nil).AnyTimes()
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).AnyTimes()
	source.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         identity.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).Return(ManagedConversation{
		Conversation:     identity,
		Watermark:        Watermark{},
		ChildSettlements: nil,
		Attempts:         attempts,
	}, nil).AnyTimes()
	return New(store, source, nil, nil, provider, cfg), provider, testCaller(root, memory.ScopeCurrent)
}

// operatorSearch constructs a default operator request with an explicitly chosen scope.
func operatorSearch(query string, scope memory.Scope) web.SearchRequest {
	return web.SearchRequest{
		Query:            query,
		Scope:            scope,
		TaskID:           mo.None[string](),
		SessionID:        mo.None[string](),
		ProjectKey:       mo.None[string](),
		GroupFilter:      projectgroup.Filter{},
		IncludeArchived:  mo.None[bool](),
		IncludeSubagents: mo.None[bool](),
		BlockKinds:       nil,
		Period:           "all",
		Exact:            false,
		Limit:            0,
	}
}

// TestWebFilterGroupScope forwards an active GroupFilter under ScopeAll into the durable eligibility filter.
func TestWebFilterGroupScope(t *testing.T) {
	t.Parallel()
	// Arrange a group-scoped operator search translated to ScopeAll.
	groups := projectgroup.Filter{
		GroupIDs:         []string{"grp_work"},
		IncludeUngrouped: true,
	}
	req := operatorSearch("needle", memory.ScopeAll)
	req.GroupFilter = groups

	// Act by translating the request into a durable eligibility filter.
	filter, err := webFilter(req)

	// Assert ScopeAll carries GroupFilter intact.
	require.NoError(t, err)
	require.Equal(t, groups, filter.GroupFilter)
}
