//go:build !integration

package memory

import (
	"strings"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
)

// TestGetResumesInsideOneRenderedBlock checks Unicode progress across several continuation calls.
func TestGetResumesInsideOneRenderedBlock(t *testing.T) {
	t.Parallel()
	// Arrange authorization and a single long tool result, without an index.
	controller := gomock.NewController(t)
	history := NewMockHistorySource(controller)
	service := New(nil, history, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	identity := testConversation(root.RootID, root.ProjectKey)
	caller := testCaller(root, memory.ScopeCurrent)
	body := strings.Repeat("界😀", 25000)
	item := testItem(11, execution.EventKind(execution.ToolResult), "tool", body)
	item.Item.Tool, item.Item.ToolID = "shell", "invocation"
	source := ManagedConversation{
		Conversation:     identity,
		Watermark:        Watermark{},
		ChildSettlements: nil,
		Attempts:         []ManagedAttempt{testAttempt(1, item)},
	}
	history.EXPECT().ResolveConversationIdentity(gomock.Any(), identity.Key).Return(mo.Some(identity), nil).Times(5)
	history.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).Times(5)
	history.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         identity.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).Return(source, nil).Times(5)

	// Act by repeatedly resuming a limited read of tool outputs only.
	req := mcp.GetRequest{
		TargetID:  mo.None[string](),
		From:      mo.None[int64](),
		To:        mo.None[int64](),
		Tail:      mo.None[int64](),
		Cursor:    mo.None[string](),
		BlockType: memory.BlockFilterToolOutput,
		MaxChars:  10000,
	}
	var joined strings.Builder
	for range 5 {
		out, err := service.Get(t.Context(), caller, req)
		require.NoError(t, err)
		require.Len(t, out.Turns, 1)
		require.Len(t, out.Turns[0].Blocks, 1)
		joined.WriteString(out.Turns[0].Blocks[0].Text)
		req = mcp.GetRequest{
			TargetID:  mo.None[string](),
			From:      mo.None[int64](),
			To:        mo.None[int64](),
			Tail:      mo.None[int64](),
			BlockType: "",
			Cursor:    out.NextCursor,
			MaxChars:  10000,
		}
	}
	// Assert the text reassembles exactly and the last page has no continuation.
	require.True(t, req.Cursor.IsNone())
	require.Equal(t, body, joined.String())
}

// TestAgentTargetScope checks ambiguous local references, opaque references, and exclusion at the durable owner.
func TestAgentTargetScope(t *testing.T) {
	t.Parallel()
	// Arrange owned local references that collide and an opaque locator for another project.
	history := NewMockHistorySource(gomock.NewController(t))
	service := New(nil, history, nil, nil, nil, enabledMemory())
	home := testRoot("orch-1", "home")
	away := testRoot("orch-2", "away")
	caller := testCaller(home, memory.ScopeWorkspace)
	first := testConversation("sf-3", "home")
	first.LocalSessionID = mo.Some("sf-1")
	second := first
	second.Key = "sf-4"
	history.EXPECT().ResolveDirectChildren(gomock.Any(), home.RootID).Return([]Conversation{first, second}, nil)
	foreign := testConversation(away.RootID, away.ProjectKey)
	history.EXPECT().ResolveConversationIdentity(gomock.Any(), foreign.Key).Return(mo.Some(foreign), nil).Times(2)
	private := away
	private.MemoryExcluded = true
	history.EXPECT().ResolveRootEligibility(gomock.Any(), away.RootID).Return(mo.Some(away), nil)
	history.EXPECT().ResolveRootEligibility(gomock.Any(), away.RootID).Return(mo.Some(private), nil)

	// Act and assert that a local collision and unauthorized opaque locator never authorize a read.
	_, err := service.Scan(t.Context(), caller, mcp.ScanRequest{
		Offset:    0,
		BlockType: "",
		From:      mo.None[int64](),
		To:        mo.None[int64](),
		TargetID:  mo.Some("sf-1"),
		Query:     "x",
		Limit:     0,
	})
	require.ErrorIs(t, err, memory.ErrAmbiguousChildRef)
	req := mcp.ScanRequest{
		Offset:    0,
		BlockType: "",
		From:      mo.None[int64](),
		To:        mo.None[int64](),
		TargetID:  mo.Some(memory.EncodeRef(away.RootID, false)),
		Query:     "x",
		Limit:     0,
	}
	_, err = service.Scan(t.Context(), caller, req)
	require.ErrorIs(t, err, memory.ErrScopeDenied)
	// Act and assert that raising scope still cannot override durable exclusion.
	caller.MaxScope = memory.ScopeAll
	_, err = service.Scan(t.Context(), caller, req)
	require.ErrorIs(t, err, memory.ErrScopeDenied)
	// Act and assert that malformed opaque references are rejected before history access.
	req.TargetID = mo.Some("mref_?")
	_, err = service.Scan(t.Context(), caller, req)
	require.ErrorIs(t, err, memory.ErrTargetNotFound)
}

// TestFindUsesVisiblePolicy verifies disabled memory still reads open turns and memory tool output locally.
func TestFindUsesVisiblePolicy(t *testing.T) {
	t.Parallel()
	// Arrange open content with several matching blocks at one rendered row, and no store or provider.
	history := NewMockHistorySource(gomock.NewController(t))
	service := New(nil, history, nil, nil, nil, config.MemoryConfig{})
	c := testConversation("orch-1", "work")
	history.EXPECT().ResolveConversationIdentity(gomock.Any(), c.Key).Return(mo.Some(c), nil)
	tool := testItem(47, execution.EventKind(execution.ToolResult), "memory", "😀 needle")
	tool.Item.Tool, tool.Item.ToolServer, tool.Item.ToolID = "memory_get", "subfleet", "memory"
	thought := testItem(52, execution.EventKind(execution.Thinking), "thought", "NEEDLE")
	attempt := ManagedAttempt{
		ID:            1,
		Outcome:       mo.None[execution.Outcome](),
		Items:         []ManagedItem{tool, thought},
		Calls:         nil,
		WorkflowCalls: nil,
	}
	source := ManagedConversation{
		Conversation:     c,
		Watermark:        Watermark{},
		ChildSettlements: nil,
		Attempts:         []ManagedAttempt{attempt},
	}
	history.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         c.Key,
		After:       Watermark{},
		SettledOnly: false,
	}).Return(source, nil)
	// Act by requesting only the first matching rendered entry.
	out, err := service.FindInConversation(t.Context(), web.FindRequest{
		TaskID:    mo.Some(c.Key),
		SessionID: mo.None[string](),
		Query:     "needle",
		Limit:     1,
		Offset:    0,
	})
	// Assert both entries count and the first match points to the visible memory tool output.
	require.NoError(t, err)
	require.Equal(t, 2, out.TotalEntries)
	require.True(t, out.HasMore)
	require.Len(t, out.Matches, 1)
	require.Equal(t, int64(47), out.Matches[0].AnchorCursor)
	require.Equal(t, []web.MatchRange{{Start: 3, End: 9}}, out.Matches[0].MatchRanges)
}

// TestSessionsAndScan checks durable browsing and chronological literal results.
func TestSessionsAndScan(t *testing.T) {
	t.Parallel()
	// Arrange a delegated caller and a root with no title, using a bounded opening prompt.
	source := NewMockHistorySource(gomock.NewController(t))
	service := New(nil, source, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	caller := testCaller(root, memory.ScopeCurrent)
	caller.ConversationKey = "sf-2"
	child := testConversation("sf-3", "work")
	child.RootID, child.ParentID, child.LocalSessionID, child.Role = root.RootID, mo.Some(
		"sf-2",
	), mo.Some(
		"sf-1",
	), mo.Some(
		"worker",
	)
	root.Title = "  "
	filter := HistoryFilter{
		IncludeWatermarks: false,
		Scope:             memory.ScopeCurrent,
		RootID:            root.RootID,
		ProjectKey:        root.ProjectKey,
		GroupFilter:       projectgroup.Filter{},
		ConversationKey:   mo.None[string](),
		IncludeArchived:   true,
		IncludeDelegated:  false,
	}
	source.EXPECT().ListSessionsPage(gomock.Any(), SessionsQuery{
		Filter: filter,
		Limit:  1,
		Offset: 0,
		Since:  mo.None[time.Time](),
		Until:  mo.None[time.Time](),
	}).
		Return(SessionsPage{
			Sessions: []SessionSummary{{Root: root, OpeningPrompt: "first prompt", Turns: 2}},
			HasMore:  true,
		}, nil)
	// Act by listing the current user chat.
	page, err := service.Sessions(t.Context(), caller, mcp.SessionsRequest{
		Scope:           mo.None[memory.Scope](),
		Since:           mo.None[time.Time](),
		Until:           mo.None[time.Time](),
		IncludeArchived: mo.None[bool](),
		Limit:           1,
		Offset:          0,
	})
	// Assert the summary falls back to the opening prompt without adding a redundant project.
	require.NoError(t, err)
	require.True(t, page.HasMore)
	require.Len(t, page.Sessions, 1)
	require.Equal(t, "first prompt", page.Sessions[0].Title)
	require.Equal(t, memory.EncodeRef(root.RootID, false), page.Sessions[0].TargetID)
	require.True(t, page.Sessions[0].Project.IsNone())
	// Arrange history for the independently encoded child target.
	events := []execution.HistoryEvent{
		delegatedOutput(1, execution.Text, "", "First [term]"),
		delegatedOutput(2, execution.Text, "", "Second [TERM]"),
	}
	events[1].PromptNumber = 2
	source.EXPECT().ResolveConversationIdentity(gomock.Any(), child.Key).Return(mo.Some(child), nil)
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil)
	source.EXPECT().ReadDelegatedConversation(gomock.Any(), ConversationRead{
		Key:         child.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).Return(
		DelegatedConversation{
			Conversation: child,
			Watermark:    Watermark{},
			Events:       events,
			Positions: map[int64]transcript.SessionPosition{
				1: {Cursor: 1, Settlement: mo.None[execution.Outcome]()},
				2: {Cursor: 2, Settlement: mo.None[execution.Outcome]()},
			},
			Actions:     nil,
			Points:      nil,
			Settlements: nil,
		}, nil)
	// Act by scanning the child conversation with a one-entry page.
	out, err := service.Scan(t.Context(), caller, mcp.ScanRequest{
		Offset:    0,
		BlockType: "",
		From:      mo.None[int64](),
		To:        mo.None[int64](),
		Query:     "[term]",
		TargetID:  mo.Some(memory.EncodeRef(child.Key, true)),
		Limit:     1,
	})
	// Assert both child turns match and the page returns the earlier one.
	require.NoError(t, err)
	require.Equal(t, 2, out.TotalMatches)
	require.Len(t, out.Hits, 1)
	require.EqualValues(t, 1, out.Hits[0].Turn)
	require.Equal(t, time.Unix(1, 0), out.Hits[0].Timestamp)
}

// TestScanSelection verifies filtered chronological pages and verified delegation references.
func TestScanSelection(t *testing.T) {
	t.Parallel()
	// Arrange two settled turns with matches in every category and a verified start marker.
	source := NewMockHistorySource(gomock.NewController(t))
	service := New(nil, source, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	identity := testConversation(root.RootID, root.ProjectKey)
	first := testAttempt(1, testItem(1, execution.EventKind(execution.Text), "answer", "earlier sf-1"))
	second := testAttempt(2,
		testItem(2, execution.EventKind(execution.Thinking), "thought", "thinking sf-1"),
		testItem(4, execution.EventKind(execution.ToolResult), "output", "output sf-1"),
		testItem(5, execution.EventKind(execution.Text), "answer", "later sf-1"),
	)
	second.Calls = []ManagedCall{{Cursor: 3, Action: testMemoryStartAction()}}
	source.EXPECT().ResolveConversationIdentity(gomock.Any(), identity.Key).Return(mo.Some(identity), nil).Times(8)
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).Times(8)
	source.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         identity.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).Return(ManagedConversation{
		Conversation:     identity,
		Watermark:        Watermark{},
		ChildSettlements: nil,
		Attempts:         []ManagedAttempt{first, second},
	}, nil).Times(8)
	caller := testCaller(root, memory.ScopeCurrent)
	for _, tc := range []struct {
		name          string
		filter        memory.BlockFilter
		from, to      int64
		offset, total int
		turn          int64
		kind          memory.BlockKind
		more          bool
	}{
		{
			name: "first page", filter: "", from: 0, to: 0,
			offset: 0, total: 5, turn: 1, kind: memory.BlockAssistant, more: true,
		},
		{
			name: "second page", filter: memory.BlockFilterAll, from: 0, to: 0,
			offset: 1, total: 5, turn: 2, kind: memory.BlockThinking, more: true,
		},
		{
			name: "conversation", filter: memory.BlockFilterConversation, from: 2, to: 2,
			offset: 0, total: 1, turn: 2, kind: memory.BlockAssistant, more: false,
		},
		{
			name: "thinking", filter: memory.BlockFilterThinking, from: 2, to: 0,
			offset: 0, total: 1, turn: 2, kind: memory.BlockThinking, more: false,
		},
		{
			name: "call marker", filter: memory.BlockFilterToolCall, from: 0, to: 2,
			offset: 0, total: 1, turn: 2, kind: memory.BlockToolCall, more: false,
		},
		{
			name: "tool output", filter: memory.BlockFilterToolOutput, from: 0, to: 0,
			offset: 0, total: 1, turn: 2, kind: memory.BlockToolOutput, more: false,
		},
		{
			name: "upper bound", filter: memory.BlockFilterAll, from: 0, to: 1,
			offset: 0, total: 1, turn: 1, kind: memory.BlockAssistant, more: false,
		},
		{
			name: "past last match", filter: memory.BlockFilterConversation, from: 1, to: 2,
			offset: 3, total: 2, turn: 0, kind: "", more: false,
		},
	} {
		// Act by requesting a one-entry page with the selected filters.
		out, err := service.Scan(t.Context(), caller, mcp.ScanRequest{
			Query:     "SF-1",
			TargetID:  mo.None[string](),
			Limit:     1,
			Offset:    tc.offset,
			BlockType: tc.filter,
			From:      mo.EmptyableToOption(tc.from),
			To:        mo.EmptyableToOption(tc.to),
		})
		// Assert the filtered total, page position, and marker reference.
		require.NoError(t, err, tc.name)
		require.Equal(t, tc.total, out.TotalMatches, tc.name)
		require.Equal(t, tc.more, out.HasMore, tc.name)
		if tc.turn == 0 {
			require.Empty(t, out.Hits, tc.name)
			continue
		}
		require.Len(t, out.Hits, 1, tc.name)
		hit := out.Hits[0]
		require.Equal(t, tc.turn, hit.Turn, tc.name)
		require.Equal(t, tc.kind, hit.BlockType, tc.name)
		if tc.kind == memory.BlockToolCall {
			require.Equal(t, mo.Some(memory.EncodeRef("sf-6", true)), hit.SubagentTargetID, tc.name)
		} else {
			require.True(t, hit.SubagentTargetID.IsNone(), tc.name)
		}
	}
}

// TestScanInvalidSelection rejects invalid filters, pagination, and turn bounds.
func TestScanInvalidSelection(t *testing.T) {
	t.Parallel()
	// Arrange an authorized caller and an empty transcript.
	source := NewMockHistorySource(gomock.NewController(t))
	service := New(nil, source, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	identity := testConversation(root.RootID, root.ProjectKey)
	source.EXPECT().ResolveConversationIdentity(gomock.Any(), identity.Key).Return(mo.Some(identity), nil).AnyTimes()
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).AnyTimes()
	source.EXPECT().ReadManagedConversation(gomock.Any(), gomock.Any()).Return(ManagedConversation{}, nil).AnyTimes()
	caller := testCaller(root, memory.ScopeCurrent)
	for _, tc := range []struct {
		offset   int
		filter   memory.BlockFilter
		from, to mo.Option[int64]
		hint     string
	}{
		{offset: -1, filter: "", from: mo.None[int64](), to: mo.None[int64](), hint: ""},
		{offset: 0, filter: "invalid", from: mo.None[int64](), to: mo.None[int64](), hint: ""},
		{offset: 0, filter: "", from: mo.Some(int64(0)), to: mo.None[int64](), hint: ""},
		{offset: 0, filter: "", from: mo.Some(int64(2)), to: mo.Some(int64(1)), hint: invertedRangeHint},
	} {
		// Act by scanning with the invalid selector.
		_, err := service.Scan(t.Context(), caller, mcp.ScanRequest{
			Query:     "needle",
			TargetID:  mo.None[string](),
			Limit:     0,
			Offset:    tc.offset,
			BlockType: tc.filter,
			From:      tc.from,
			To:        tc.to,
		})
		// Assert validation fails and an inverted range explains how to correct it.
		require.ErrorIs(t, err, memory.ErrInvalidQuery)
		if tc.hint != "" {
			var invalid memory.QueryError
			require.ErrorAs(t, err, &invalid)
			require.Equal(t, tc.hint, invalid.Hint)
		}
	}
}

// TestAgentRequestsRejectUnavailableScopes checks that denied calls never reach history.
func TestAgentRequestsRejectUnavailableScopes(t *testing.T) {
	t.Parallel()
	// Arrange a service with no history provider and a current-only caller.
	service := New(nil, nil, nil, nil, nil, enabledMemory())
	caller := testCaller(testRoot("orch-1", "work"), memory.ScopeCurrent)
	// Act and assert disallowed explicit scope cannot reach the catalog.
	var list mcp.SessionsRequest
	list.Scope = mo.Some(memory.ScopeAll)
	_, err := service.Sessions(t.Context(), caller, list)
	require.ErrorIs(t, err, memory.ErrScopeDenied)
	// Act and assert exclusion denies the caller even on an opaque-target tool.
	caller.RootProjectExcluded = true
	_, err = service.Get(t.Context(), caller, mcp.GetRequest{})
	require.ErrorIs(t, err, memory.ErrScopeDenied)
	// Act and assert the feature toggle denies agent tools before touching history.
	service.ApplyConfig(config.MemoryConfig{})
	_, err = service.Get(t.Context(), caller, mcp.GetRequest{})
	require.ErrorIs(t, err, memory.ErrMemoryDisabled)
}

// TestGetRejectsCrossConversationCursor checks that continuations match the resolved conversation identity.
func TestGetRejectsCrossConversationCursor(t *testing.T) {
	t.Parallel()
	// Arrange two authorized conversations with compatible first blocks and a shared caller.
	history := NewMockHistorySource(gomock.NewController(t))
	service := New(nil, history, nil, nil, nil, enabledMemory())
	rootA := testRoot("orch-1", "work")
	rootB := testRoot("orch-2", "work")
	convA := testConversation(rootA.RootID, rootA.ProjectKey)
	convB := testConversation(rootB.RootID, rootB.ProjectKey)
	caller := testCaller(rootA, memory.ScopeWorkspace)
	sourceA := ManagedConversation{
		Conversation:     convA,
		Watermark:        Watermark{},
		ChildSettlements: nil,
		Attempts: []ManagedAttempt{
			testAttempt(1, testItem(1, execution.EventKind(execution.Text), "a", "scopebeacon prior checkout")),
		},
	}
	sourceB := ManagedConversation{
		Conversation:     convB,
		Watermark:        Watermark{},
		ChildSettlements: nil,
		Attempts: []ManagedAttempt{
			testAttempt(1, testItem(1, execution.EventKind(execution.Text), "b", "scopebeacon separate repo")),
		},
	}
	history.EXPECT().ResolveConversationIdentity(gomock.Any(), convA.Key).Return(mo.Some(convA), nil).Times(2)
	history.EXPECT().ResolveRootEligibility(gomock.Any(), rootA.RootID).Return(mo.Some(rootA), nil).Times(2)
	history.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         convA.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).Return(sourceA, nil).Times(2)
	history.EXPECT().ResolveConversationIdentity(gomock.Any(), convB.Key).Return(mo.Some(convB), nil)
	history.EXPECT().ResolveRootEligibility(gomock.Any(), rootB.RootID).Return(mo.Some(rootB), nil)
	history.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         convB.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).Return(sourceB, nil)

	// Act by reading the first two runes of A to obtain a continuation cursor.
	first, err := service.Get(t.Context(), caller, mcp.GetRequest{
		TargetID:  mo.Some(memory.EncodeRef(convA.Key, false)),
		From:      mo.None[int64](),
		To:        mo.None[int64](),
		Tail:      mo.None[int64](),
		Cursor:    mo.None[string](),
		BlockType: memory.BlockFilterConversation,
		MaxChars:  2,
	})
	// Assert the first page contains the requested prefix and a continuation.
	require.NoError(t, err)
	require.True(t, first.NextCursor.IsSome())
	require.Equal(t, "sc", first.Turns[0].Blocks[0].Text)

	// Act by continuing A without specifying its target.
	same, err := service.Get(t.Context(), caller, mcp.GetRequest{
		TargetID:  mo.None[string](),
		From:      mo.None[int64](),
		To:        mo.None[int64](),
		Tail:      mo.None[int64](),
		Cursor:    first.NextCursor,
		BlockType: "",
		MaxChars:  100,
	})
	// Assert the omitted target resumes the same conversation.
	require.NoError(t, err)
	require.Equal(t, "opebeacon prior checkout", same.Turns[0].Blocks[0].Text)

	// Act by submitting A's cursor against B.
	_, err = service.Get(t.Context(), caller, mcp.GetRequest{
		TargetID:  mo.Some(memory.EncodeRef(convB.Key, false)),
		From:      mo.None[int64](),
		To:        mo.None[int64](),
		Tail:      mo.None[int64](),
		Cursor:    first.NextCursor,
		BlockType: "",
		MaxChars:  100,
	})
	// Assert the cursor is rejected with guidance to start a new read.
	var invalid memory.QueryError
	require.ErrorIs(t, err, memory.ErrInvalidQuery)
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, invalidCursorHint, invalid.Hint)
}

// TestGetSelectorsRejectInvalidState checks conflicting selectors and malformed opaque cursors.
func TestGetSelectorsRejectInvalidState(t *testing.T) {
	t.Parallel()
	// Arrange conflicting choices, a reversed range, and an invalid continuation.
	both := mcp.GetRequest{
		TargetID:  mo.None[string](),
		From:      mo.None[int64](),
		To:        mo.Some(int64(1)),
		Tail:      mo.Some(int64(1)),
		Cursor:    mo.None[string](),
		BlockType: "",
		MaxChars:  0,
	}
	continued := mcp.GetRequest{
		TargetID:  mo.None[string](),
		From:      mo.Some(int64(1)),
		To:        mo.None[int64](),
		Tail:      mo.None[int64](),
		Cursor:    mo.Some("e30"),
		BlockType: "",
		MaxChars:  0,
	}
	reversed := mcp.GetRequest{
		TargetID:  mo.None[string](),
		From:      mo.Some(int64(3)),
		To:        mo.Some(int64(2)),
		Tail:      mo.None[int64](),
		Cursor:    mo.None[string](),
		BlockType: "",
		MaxChars:  0,
	}
	bad := mcp.GetRequest{
		TargetID:  mo.None[string](),
		From:      mo.None[int64](),
		To:        mo.None[int64](),
		Tail:      mo.None[int64](),
		Cursor:    mo.Some("!bad"),
		BlockType: "",
		MaxChars:  0,
	}
	for _, tc := range []struct {
		request mcp.GetRequest
		hint    string
	}{
		{request: both, hint: "tail cannot be combined with from or to."},
		{request: continued, hint: "cursor cannot be combined with from, to, or tail."},
		{request: reversed, hint: "to must be greater than or equal to from."},
		{request: bad, hint: "Invalid cursor. Start a new memory_get read without cursor."},
	} {
		// Act by resolving the conflicting or invalid selector.
		_, err := getPosition(tc.request, "orch-1", 3)
		// Assert the failure identifies the correction without echoing invalid input.
		var invalid memory.QueryError
		require.ErrorIs(t, err, memory.ErrInvalidQuery)
		require.ErrorAs(t, err, &invalid)
		require.Equal(t, tc.hint, invalid.Hint)
	}
}

// TestBlockReadSelection distinguishes exact and range pagination using one token.
func TestBlockReadSelection(t *testing.T) {
	t.Parallel()
	// Arrange a settled turn with a long thought followed by an answer.
	history := NewMockHistorySource(gomock.NewController(t))
	service := New(nil, history, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	identity := testConversation(root.RootID, root.ProjectKey)
	caller := testCaller(root, memory.ScopeCurrent)
	var source ManagedConversation
	source.Conversation = identity
	source.Attempts = []ManagedAttempt{
		testAttempt(1, testItem(1, execution.EventKind(execution.Text), "first", "prior")),
		testAttempt(
			2,
			testItem(2, execution.EventKind(execution.Thinking), "thought", "界😀abc"),
			testItem(3, execution.EventKind(execution.Text), "last", "answer"),
		),
	}
	history.EXPECT().ResolveConversationIdentity(gomock.Any(), identity.Key).Return(mo.Some(identity), nil).AnyTimes()
	history.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).AnyTimes()
	history.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         identity.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).Return(source, nil).AnyTimes()
	anchor := memory.BlockAnchor{
		Cursor: 2,
		Slot:   0,
		Kind:   memory.BlockThinking,
	}
	var req mcp.GetRequest
	req.TargetID = mo.Some(anchor.Reference(identity.Key, false))
	req.MaxChars = 2
	// Act by reading the thought without turn selectors.
	first, err := service.Get(t.Context(), caller, req)
	// Assert the original turn and Unicode prefix.
	require.NoError(t, err)
	require.Len(t, first.Turns, 1)
	require.EqualValues(t, 2, first.Turns[0].Turn)
	require.Equal(t, "界😀", first.Turns[0].Blocks[0].Text)
	// Act by continuing with a larger budget.
	req.Cursor, req.MaxChars = first.NextCursor, 100
	last, err := service.Get(t.Context(), caller, req)
	// Assert the next block is never included.
	require.NoError(t, err)
	require.Len(t, last.Turns[0].Blocks, 1)
	require.Equal(t, "abc", last.Turns[0].Blocks[0].Text)
	require.True(t, last.NextCursor.IsNone())
	// Act with a turn selector and continue the resulting conversation read.
	req.Cursor, req.Tail, req.MaxChars = mo.None[string](), mo.Some(int64(1)), 5
	page, err := service.Get(t.Context(), caller, req)
	require.NoError(t, err)
	req.Cursor, req.Tail, req.MaxChars = page.NextCursor, mo.None[int64](), 100
	rest, err := service.Get(t.Context(), caller, req)
	// Assert continuation still includes the answer.
	require.NoError(t, err)
	require.Equal(t, "answer", rest.Turns[0].Blocks[0].Text)
	// Act with an unavailable anchor.
	anchor.Cursor = 99
	req.Cursor, req.TargetID = mo.None[string](), mo.Some(anchor.Reference(identity.Key, false))
	_, err = service.Get(t.Context(), caller, req)
	// Assert no fallback to another block.
	require.ErrorIs(t, err, memory.ErrTargetNotFound)
	// Act on the visible answer via the row menu.
	refs, err := service.BlockReferences(t.Context(), memory.EncodeRef(identity.Key, false), 3, 0)
	// Assert settled contents are eligible independently of the index.
	require.NoError(t, err)
	require.Len(t, refs, 1)
	require.Equal(t, memory.BlockAssistant, refs[0].Kind)
}

// TestGetTailAndValidatedBlockSelection checks recent turn selection and skips unrequested content.
func TestGetTailAndValidatedBlockSelection(t *testing.T) {
	t.Parallel()
	// Arrange two settled turns, with thinking, a verified child marker, and an answer in the latest turn.
	history := NewMockHistorySource(gomock.NewController(t))
	service := New(nil, history, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	identity := testConversation(root.RootID, root.ProjectKey)
	older := testAttempt(1, testItem(1, execution.EventKind(execution.Text), "answer", "earlier"))
	latter := testAttempt(3, testItem(2, execution.EventKind(execution.Thinking), "thinking", "internal thought"),
		testItem(4, execution.EventKind(execution.Text), "answer", "visible answer"))
	latter.Calls = []ManagedCall{{Cursor: 3, Action: testMemoryStartAction()}}
	history.EXPECT().ResolveConversationIdentity(gomock.Any(), identity.Key).Return(mo.Some(identity), nil).Times(2)
	history.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).Times(2)
	history.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         identity.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).Return(
		ManagedConversation{
			Conversation:     identity,
			Watermark:        Watermark{},
			ChildSettlements: nil,
			Attempts:         []ManagedAttempt{older, latter},
		}, nil).Times(2)
	tail := mcp.GetRequest{
		TargetID:  mo.None[string](),
		From:      mo.None[int64](),
		To:        mo.None[int64](),
		Tail:      mo.Some(int64(1)),
		Cursor:    mo.None[string](),
		BlockType: "",
		MaxChars:  0,
	}
	caller := testCaller(root, memory.ScopeCurrent)
	// Act by reading the latest turn without filtering its blocks.
	out, err := service.Get(t.Context(), caller, tail)
	// Assert the latest turn includes an inline child locator.
	require.NoError(t, err)
	require.Len(t, out.Turns, 1)
	require.EqualValues(t, 2, out.Turns[0].Turn)
	require.Len(t, out.Turns[0].Blocks, 3)
	require.Equal(t, mo.Some(memory.EncodeRef("sf-6", true)), out.Turns[0].Blocks[1].SubagentTargetID)
	// Act by reading the latest turn again, limited to conversation text.
	tail.BlockType = memory.BlockFilterConversation
	out, err = service.Get(t.Context(), caller, tail)
	// Assert reasoning and invocation markers are omitted.
	require.NoError(t, err)
	require.Len(t, out.Turns[0].Blocks, 1)
	require.Equal(t, "visible answer", out.Turns[0].Blocks[0].Text)
	require.True(t, out.NextCursor.IsNone())
}

// TestGetResolvesUniqueDirectChild checks a local child name against one verified owner and conversation identity.
func TestGetResolvesUniqueDirectChild(t *testing.T) {
	t.Parallel()
	// Arrange a valid child plus an unrelated sibling, then a different authoritative root for the child.
	source := NewMockHistorySource(gomock.NewController(t))
	service := New(nil, source, nil, nil, nil, enabledMemory())
	root := testRoot("orch-1", "work")
	otherRoot := testRoot("orch-2", "away")
	child := testConversation("sf-6", "work")
	child.RootID, child.ParentID, child.LocalSessionID = root.RootID, mo.Some(root.RootID), mo.Some("sf-1")
	child.Role = mo.Some("worker")
	sibling := child
	sibling.Key, sibling.LocalSessionID = "sf-7", mo.Some("sf-2")
	children := []Conversation{sibling, child}
	source.EXPECT().ResolveDirectChildren(gomock.Any(), root.RootID).Return(children, nil).Times(2)
	source.EXPECT().ResolveConversationIdentity(gomock.Any(), child.Key).Return(mo.Some(child), nil)
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil)
	moved := child
	moved.RootID = otherRoot.RootID
	source.EXPECT().ResolveConversationIdentity(gomock.Any(), child.Key).Return(mo.Some(moved), nil)
	source.EXPECT().ResolveRootEligibility(gomock.Any(), otherRoot.RootID).Return(mo.Some(otherRoot), nil)
	source.EXPECT().ReadDelegatedConversation(gomock.Any(), ConversationRead{
		Key:         child.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).Return(
		DelegatedConversation{
			Conversation: child,
			Watermark:    Watermark{},
			Events:       nil,
			Positions:    nil,
			Actions:      nil,
			Points:       nil,
			Settlements:  nil,
		}, nil)
	request := mcp.GetRequest{
		TargetID:  mo.Some("sf-1"),
		From:      mo.None[int64](),
		To:        mo.None[int64](),
		Tail:      mo.None[int64](),
		Cursor:    mo.None[string](),
		BlockType: "",
		MaxChars:  0,
	}
	caller := testCaller(root, memory.ScopeCurrent)
	// Act and assert the local ID resolves to the authorized subagent.
	out, err := service.Get(t.Context(), caller, request)
	require.NoError(t, err)
	require.Equal(t, child.Role, out.Subagent)
	// Act and assert that resolving the same name does not authorize an out-of-scope durable root.
	_, err = service.Get(t.Context(), caller, request)
	require.ErrorIs(t, err, memory.ErrScopeDenied)
}

// enabledMemory enables the use case without optional providers.
func enabledMemory() config.MemoryConfig {
	return config.MemoryConfig{
		Enabled:    true,
		Embeddings: mo.None[config.MemoryEmbeddingsConfig](),
		Reranker:   mo.None[config.MemoryRerankerConfig](),
	}
}

// testRoot supplies complete authoritative metadata for an eligible managed root.
func testRoot(id, key string) RootEligibility {
	return RootEligibility{
		CheckoutPath:   "",
		Branch:         mo.None[string](),
		WorktreeActive: false,
		RootID:         id,
		ProjectKey:     key,
		ProjectName:    "Work",
		Title:          "Chat",
		WorkStage:      mo.None[string](),
		Archived:       false,
		MemoryExcluded: false,
		CreatedAt:      time.Time{},
		UpdatedAt:      time.Time{},
	}
}

// testConversation returns the identity of a managed root.
func testConversation(id, key string) Conversation {
	return Conversation{
		Key:            id,
		RootID:         id,
		ParentID:       mo.None[string](),
		LocalSessionID: mo.None[string](),
		Role:           mo.None[string](),
		ProjectKey:     key,
	}
}

// testCaller binds a caller to a managed root and declared role scope.
func testCaller(root RootEligibility, scope memory.Scope) mcp.CallerContext {
	return mcp.CallerContext{
		ConversationKey:     root.RootID,
		RootID:              root.RootID,
		RootProjectKey:      root.ProjectKey,
		RootProjectExcluded: false,
		MaxScope:            scope,
	}
}

// testMemoryStartAction returns a verified start marker shared by the read and scan fixtures.
func testMemoryStartAction() delegation.Action {
	return delegation.Action{
		ID:              "",
		Owner:           "",
		Tool:            delegation.Start,
		CallerSessionID: mo.None[string](),
		CallerAttempt:   mo.None[int64](),
		CallerPrompt:    mo.None[int64](),
		Invoked:         0,
		InvokedAt:       time.Time{},
		Effect:          mo.None[int64](),
		Returned:        mo.None[int64](),
		ReturnedAt:      mo.None[time.Time](),
		TargetID:        mo.Some("sf-6"),
		TargetLocalID:   mo.Some("sf-1"),
		TargetAttempt:   mo.None[int64](),
		TargetPrompt:    mo.None[int64](),
		TargetSeq:       mo.None[int64](),
		TargetCursor:    mo.None[int64](),
		Targets:         nil,
		Timeout:         0,
		TimedOut:        mo.None[bool](),
		Canceled:        false,
		Diagnostic:      mo.None[string](),
	}
}

// testItem returns a minimal keyed managed text update.
func testItem(cursor int64, kind execution.EventKind, id, body string) ManagedItem {
	var item chat.Item
	item.ID, item.Text = id, body
	return ManagedItem{
		Cursor:    cursor,
		Kind:      kind,
		Item:      item,
		HasImages: false,
		CreatedAt: time.Unix(cursor, 0),
		Outcome:   mo.None[execution.Outcome](),
		Workflow:  mo.None[workflow.Event](),
	}
}

// testAttempt groups updates under a settled successful managed attempt.
func testAttempt(number int64, events ...ManagedItem) ManagedAttempt {
	var attempt ManagedAttempt
	attempt.ID, attempt.Items, attempt.Outcome = number, events, mo.Some(execution.Completed)
	return attempt
}
