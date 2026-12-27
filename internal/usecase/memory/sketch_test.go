//go:build !integration

package memory

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// TestSketchStaysAvailableWithoutStoredVectors checks structural fallback on a derived-store outage.
func TestSketchStaysAvailableWithoutStoredVectors(t *testing.T) {
	t.Parallel()
	// Arrange intact durable history with a storage error loading active vectors.
	ctl := gomock.NewController(t)
	store, source := NewMockIndexStore(ctl), NewMockHistorySource(ctl)
	cfg := enabledMemory()
	cfg.Embeddings = mo.Some(testEmbedding("model"))
	service := New(store, source, nil, NewMockEmbedder(ctl), nil, cfg)
	root := testRoot("orch-1", "work")
	identity := testConversation(root.RootID, root.ProjectKey)
	storeErr := errors.New("index unavailable")
	source.EXPECT().ResolveConversationIdentity(gomock.Any(), identity.Key).Return(mo.Some(identity), nil)
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil)
	source.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         identity.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).Return(
		ManagedConversation{
			Conversation:     identity,
			Watermark:        Watermark{},
			ChildSettlements: nil,
			Attempts:         nil,
		}, nil)
	store.EXPECT().LoadConversationVectors(gomock.Any(), identity.Key, documentFingerprint(cfg)).Return(nil, storeErr)
	// Act by sketching without any usable index data.
	out, err := service.Sketch(t.Context(), testCaller(root, memory.ScopeCurrent), mcp.SketchRequest{})
	// Assert the result is a truthful empty structural outline and preserves the operator's original diagnostic.
	require.NoError(t, err)
	require.Equal(t, mcp.SketchStructural, out.Mode)
	require.Empty(t, out.Entries)
	require.Zero(t, out.TotalTurns)
	require.ErrorIs(t, service.diagnostics.storageErr, storeErr)
}

// TestSketchUsesStoredNovelty checks partial-vector novelty, chronological output, and capped endpoint excerpts.
func TestSketchUsesStoredNovelty(t *testing.T) {
	t.Parallel()
	// Arrange five ordered turns, with stored vectors for three and oversized endpoints.
	control := gomock.NewController(t)
	store, source := NewMockIndexStore(control), NewMockHistorySource(control)
	cfg := enabledMemory()
	cfg.Embeddings = mo.Some(testEmbedding("model"))
	service := New(store, source, nil, NewMockEmbedder(control), NewMockReranker(control), cfg)
	root := testRoot("orch-1", "work")
	c := testConversation(root.RootID, root.ProjectKey)
	var attempts []ManagedAttempt
	texts := []string{
		strings.Repeat("界", 300),
		"redundant",
		strings.Repeat("novel ", 60),
		"no vector",
		strings.Repeat("😀", 300),
	}
	for i, text := range texts {
		n := int64(i + 1)
		attempts = append(attempts, testAttempt(n, testItem(n, execution.EventKind(execution.Text), "answer", text)))
	}
	source.EXPECT().ResolveConversationIdentity(gomock.Any(), c.Key).Return(mo.Some(c), nil).Times(2)
	source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).Times(2)
	source.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
		Key:         c.Key,
		After:       Watermark{},
		SettledOnly: true,
	}).
		Return(ManagedConversation{
			Conversation:     c,
			Watermark:        Watermark{},
			ChildSettlements: nil,
			Attempts:         attempts,
		}, nil).Times(2)
	opening, novel, closing := rankChunk(
		1,
		1,
		memory.BlockAssistant,
		"",
	), rankChunk(
		3,
		3,
		memory.BlockAssistant,
		"",
	), rankChunk(
		5,
		5,
		memory.BlockAssistant,
		"",
	)
	novel.Turn, closing.Turn = 3, 5
	store.EXPECT().LoadConversationVectors(gomock.Any(), c.Key, documentFingerprint(cfg)).Return([]VectorChunk{
		{
			Chunk:  opening,
			Vector: []float32{1, 0},
		},
		{Chunk: novel, Vector: []float32{0, 1}},
		{Chunk: closing, Vector: []float32{1, 0}},
	}, nil)
	store.EXPECT().LoadConversationVectors(gomock.Any(), c.Key, documentFingerprint(cfg)).Return([]VectorChunk{
		{Chunk: opening, Vector: []float32{1, 0}},
	}, nil)
	// Act using partial vectors, then using fewer than half of the turns as vector evidence.
	caller := testCaller(root, memory.ScopeCurrent)
	req := mcp.SketchRequest{
		TargetID: mo.None[string](),
		MaxChars: 100,
	}
	vector, err := service.Sketch(t.Context(), caller, req)
	require.NoError(t, err)
	structural, err := service.Sketch(t.Context(), caller, req)
	// Assert actual selection mode, endpoint reservation, chronology and total budget without external inference.
	require.NoError(t, err)
	require.Equal(t, mcp.SketchVector, vector.Mode)
	require.Equal(t, mcp.SketchStructural, structural.Mode)
	for _, sample := range []mcp.SketchResponse{vector, structural} {
		require.Equal(t, 5, sample.TotalTurns)
		require.GreaterOrEqual(t, len(sample.Entries), 3)
		require.EqualValues(t, 1, sample.Entries[0].Turn)
		require.EqualValues(t, 5, sample.Entries[len(sample.Entries)-1].Turn)
		require.LessOrEqual(t, utf8.RuneCountInString(sample.Entries[0].Excerpt), 25)
		require.LessOrEqual(t, utf8.RuneCountInString(sample.Entries[len(sample.Entries)-1].Excerpt), 25)
		var runes int
		var previous int64
		for _, entry := range sample.Entries {
			require.Greater(t, entry.Turn, previous)
			previous = entry.Turn
			runes += utf8.RuneCountInString(entry.Excerpt)
		}
		require.LessOrEqual(t, runes, 100)
	}
}
