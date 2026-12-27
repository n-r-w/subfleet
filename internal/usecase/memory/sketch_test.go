//go:build !integration

package memory

import (
	"errors"
	"strings"
	"testing"
	"time"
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
	require.Empty(t, out.Entries)
	require.Zero(t, out.TotalTurns)
	require.ErrorIs(t, service.diagnostics.storageErr, storeErr)
}

// TestSketchUsesStoredNovelty checks partial-vector novelty, chronological output, and capped endpoint excerpts.
func TestSketchUsesStoredNovelty(t *testing.T) {
	t.Parallel()
	// Arrange five long turns so the budget fits both endpoints and only two milestones.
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
		strings.Repeat("earlier ", 60),
		strings.Repeat("middle ", 60),
		strings.Repeat("novel ", 60),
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
		4,
		4,
		memory.BlockAssistant,
		"",
	), rankChunk(
		5,
		5,
		memory.BlockAssistant,
		"",
	)
	novel.Turn, closing.Turn = 4, 5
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
		{Chunk: novel, Vector: []float32{0, 1}},
	}, nil)
	// Act using vectors for three turns, then for only two turns.
	caller := testCaller(root, memory.ScopeCurrent)
	req := mcp.SketchRequest{
		TargetID: mo.None[string](),
		MaxChars: 100,
	}
	vector, err := service.Sketch(t.Context(), caller, req)
	require.NoError(t, err)
	structural, err := service.Sketch(t.Context(), caller, req)
	// Assert vector coverage selects the off-center turn, while sparse coverage keeps the middle turn.
	require.NoError(t, err)
	require.Len(t, vector.Entries, 4)
	require.EqualValues(t, 4, vector.Entries[2].Turn)
	require.Len(t, structural.Entries, 4)
	require.EqualValues(t, 3, structural.Entries[2].Turn)

	// Assert both selections reserve the endpoints and stay chronological and within budget.
	for _, sample := range []mcp.SketchResponse{vector, structural} {
		require.Equal(t, 5, sample.TotalTurns)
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

// TestSketchOnlyUsesConversation checks that skipped turns leave gaps in the original ordinals.
func TestSketchOnlyUsesConversation(t *testing.T) {
	t.Parallel()
	// Arrange mixed turns and tool-only turns before, between, and after the conversation.
	thinking := sketchTestBlock(memory.BlockThinking, "private reasoning")
	call := sketchTestBlock(memory.BlockToolCall, "private arguments")
	result := sketchTestBlock(memory.BlockToolOutput, "private output")
	noise := []historyBlock{thinking, call, result}
	turns := []historyTurn{
		{number: 1, blocks: noise},
		{
			number: 2,
			blocks: []historyBlock{thinking, sketchTestBlock(memory.BlockUser, "opening request"), call, result},
		},
		{number: 3, blocks: noise},
		{number: 4, blocks: []historyBlock{call, sketchTestBlock(memory.BlockAssistant, "closing answer"), result}},
		{number: 5, blocks: noise},
	}

	// Act with ample budget to include every eligible turn.
	entries := sketchEntries(turns, nil, 4000)
	noConversation := sketchEntries(turns[:1], nil, 4000)

	// Assert no auxiliary block supplies an excerpt or its metadata.
	require.Empty(t, noConversation)
	require.Len(t, entries, 2)
	require.EqualValues(t, 2, entries[0].Turn)
	require.Equal(t, memory.BlockUser, entries[0].BlockType)
	require.Equal(t, "opening request", entries[0].Excerpt)
	require.EqualValues(t, 4, entries[1].Turn)
	require.Equal(t, memory.BlockAssistant, entries[1].BlockType)
	require.Equal(t, "closing answer", entries[1].Excerpt)
}

// TestSketchClipsWholeWords checks rune limits for both the opening prefix and closing suffix.
func TestSketchClipsWholeWords(t *testing.T) {
	t.Parallel()
	// Arrange Unicode text, including a short word whose cut is far from its trailing edge.
	turns := []historyTurn{
		{number: 1, blocks: []historyBlock{sketchTestBlock(memory.BlockUser, "entrée café après-demain")}},
		{number: 2, blocks: []historyBlock{sketchTestBlock(memory.BlockAssistant, "never split résumé café")}},
	}
	const budget = 32

	// Act with a cap that cuts through a word at each end.
	entries := sketchEntries(turns, nil, budget)

	// Assert neither clip contains a partial hyphenated word or a partial suffix word.
	require.Len(t, entries, 2)
	require.Equal(t, "entrée café…", entries[0].Excerpt)
	require.Equal(t, "…résumé café", entries[1].Excerpt)
	require.LessOrEqual(t, utf8.RuneCountInString(entries[0].Excerpt+entries[1].Excerpt), budget)
}

// TestClipSnippetKeepsText checks tight prefix and suffix clips with and without a reachable word boundary.
func TestClipSnippetKeepsText(t *testing.T) {
	t.Parallel()
	// Arrange edge words that cannot fit whole, and multi-word clips that can preserve whole words.
	cases := []struct {
		name  string
		text  string
		limit int
		tail  bool
		want  string
	}{
		{name: "tight prefix", text: "implementation details", limit: 10, tail: false, want: "implement…"},
		{name: "tight suffix", text: "x implementation", limit: 10, tail: true, want: "…mentation"},
		{name: "padded prefix", text: " \u2003 implementation details", limit: 10, tail: false, want: "implement…"},
		{name: "padded suffix", text: "x implementation \u2003 ", limit: 10, tail: true, want: "…mentation"},
		{name: "whole prefix words", text: "keep this implementation", limit: 13, tail: false, want: "keep this…"},
		{name: "whole suffix words", text: "implementation keep this", limit: 13, tail: true, want: "…keep this"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by clipping the requested edge.
			got := clipSnippet(tc.text, tc.limit, tc.tail)

			// Assert the excerpt retains source characters without exceeding the rune limit.
			require.Equal(t, tc.want, got)
			require.LessOrEqual(t, utf8.RuneCountInString(got), tc.limit)
		})
	}
}

// TestSketchBalancesUserAndLastReply checks that a short reply leaves room for more of the prompt.
func TestSketchBalancesUserAndLastReply(t *testing.T) {
	t.Parallel()
	// Arrange a long prompt with both narration and a final answer in the opening turn.
	turns := []historyTurn{
		{number: 1, blocks: []historyBlock{
			sketchTestBlock(memory.BlockUser, strings.Repeat("prompt ", 40)),
			sketchTestBlock(memory.BlockAssistant, "early narration"),
			sketchTestBlock(memory.BlockToolCall, "intervening call"),
			sketchTestBlock(memory.BlockAssistant, "final reply"),
		}},
		{number: 2, blocks: []historyBlock{sketchTestBlock(memory.BlockAssistant, "closing")}},
	}

	// Act with a 60-rune share for each turn.
	entries := sketchEntries(turns, nil, 120)

	// Assert the reply survives, and the prompt gets more than half of the excerpt's share.
	require.Len(t, entries, 2)
	require.Contains(t, entries[0].Excerpt, "final reply")
	require.NotContains(t, entries[0].Excerpt, "early narration")
	require.Greater(t, strings.Count(entries[0].Excerpt, "prompt")*len("prompt "), 30)
	require.LessOrEqual(t, utf8.RuneCountInString(entries[0].Excerpt), 60)
}

// TestSketchScalesMilestones checks that longer budgets increase chronological coverage, not transcript density.
func TestSketchScalesMilestones(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		longEvery int
	}{
		{name: "short", longEvery: 0},
		{name: "mixed", longEvery: 3},
		{name: "long", longEvery: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a long chat with short exchanges, long exchanges, or a mixture.
			const turnCount = 100
			turns := make([]historyTurn, 0, turnCount)
			for i := 1; i <= turnCount; i++ {
				reply := strings.Repeat("résumé", 13)
				if tc.longEvery != 0 && i%tc.longEvery == 0 {
					reply = strings.Repeat("résumé ", 100)
				}
				turns = append(turns, historyTurn{
					number: int64(i),
					blocks: []historyBlock{
						sketchTestBlock(memory.BlockUser, "Summarize your work."),
						sketchTestBlock(memory.BlockAssistant, reply),
					},
				})
			}

			for _, tc := range []struct{ budget, minEntries, maxEntries int }{
				{budget: 4000, minEntries: 9, maxEntries: 12},
				{budget: 10000, minEntries: 20, maxEntries: 30},
			} {
				// Act with the default and maximum budgets.
				entries := sketchEntries(turns, nil, tc.budget)

				// Assert a compact chronological outline includes both anchors and fits the budget.
				require.GreaterOrEqual(t, len(entries), tc.minEntries)
				require.LessOrEqual(t, len(entries), tc.maxEntries)
				require.EqualValues(t, 1, entries[0].Turn)
				require.EqualValues(t, turnCount, entries[len(entries)-1].Turn)
				var previous int64
				var size int
				for _, entry := range entries {
					require.Greater(t, entry.Turn, previous)
					previous = entry.Turn
					runes := utf8.RuneCountInString(entry.Excerpt)
					require.GreaterOrEqual(t, runes, 50)
					size += runes
				}
				require.LessOrEqual(t, size, tc.budget)
			}

			// Act on a much shorter chat with the default budget.
			short := sketchEntries(turns[:10], nil, 4000)

			// Assert all eligible turns fit.
			require.Len(t, short, 10)
			for i, entry := range short {
				require.EqualValues(t, i+1, entry.Turn)
			}
		})
	}
}

// TestSketchTinyBudgetKeepsSourceText checks that splitting does not spend the budget on omission marks.
func TestSketchTinyBudgetKeepsSourceText(t *testing.T) {
	t.Parallel()
	// Arrange a question and answer that both need clipping at these budgets.
	turns := []historyTurn{{number: 1, blocks: []historyBlock{
		sketchTestBlock(memory.BlockUser, "Please continue"),
		sketchTestBlock(memory.BlockAssistant, "Certainly"),
	}}}
	for budget := 1; budget <= 5; budget++ {
		// Act by sketching the exchange with a tight budget.
		entries := sketchEntries(turns, nil, budget)

		// Assert clipping fits and preserves source text whenever there is room for it.
		require.Len(t, entries, 1)
		excerpt := entries[0].Excerpt
		require.NotEmpty(t, excerpt)
		require.LessOrEqual(t, utf8.RuneCountInString(excerpt), budget)
		require.NotEqual(t, "…\n…", excerpt)
		if budget >= 2 {
			require.Contains(t, excerpt, "P")
		}
		if budget == 5 {
			require.Contains(t, excerpt, "y")
		}
	}
}

// TestSketchAnchorsInterruptedConclusion checks that an interrupted final turn does not displace the last answer.
func TestSketchAnchorsInterruptedConclusion(t *testing.T) {
	t.Parallel()
	// Arrange an off-center last answer and a final prompt that is longer than its turn's share.
	text := strings.Repeat("ask ", 40)
	prompt := sketchTestBlock(memory.BlockUser, text)
	turns := []historyTurn{
		{number: 1, blocks: []historyBlock{prompt}},
		{number: 2, blocks: []historyBlock{prompt}},
		{number: 3, blocks: []historyBlock{prompt}},
		{number: 4, blocks: []historyBlock{sketchTestBlock(memory.BlockAssistant, "last answer "+text)}},
		{number: 5, blocks: []historyBlock{prompt, sketchTestBlock(memory.BlockOutcome, "stopped")}},
	}

	// Act with room for four entries, and again with only room for two anchors.
	entries := sketchEntries(turns, nil, 48)
	tiny := sketchEntries(turns, nil, 2)

	// Assert the interruption is visible alongside the prompt, with anchors ordered chronologically.
	require.Len(t, entries, 4)
	require.EqualValues(t, 1, entries[0].Turn)
	require.EqualValues(t, 4, entries[2].Turn)
	require.EqualValues(t, 5, entries[3].Turn)
	require.Contains(t, entries[3].Excerpt, "ask")
	require.Contains(t, entries[3].Excerpt, "stopped")
	require.Len(t, tiny, 2)
	require.EqualValues(t, 1, tiny[0].Turn)
	require.EqualValues(t, 5, tiny[1].Turn)
	require.Equal(t, 2, utf8.RuneCountInString(tiny[0].Excerpt+tiny[1].Excerpt))
}

// TestSketchCoversLargestGapWithVectors verifies milestone selection stays inside the largest uncovered gap.
func TestSketchCoversLargestGapWithVectors(t *testing.T) {
	t.Parallel()
	// Arrange 14 long turns where early adjacent turns have far higher vector novelty than later turns.
	const turnCount = 14
	turns := make([]historyTurn, 0, turnCount)
	means := make(map[int64][]float32, turnCount)
	for i := 1; i <= turnCount; i++ {
		n := int64(i)
		turns = append(turns, historyTurn{
			number: n,
			blocks: []historyBlock{
				sketchTestBlock(memory.BlockAssistant, strings.Repeat("turn ", 25)),
			},
		})
		switch i {
		case 1, turnCount:
			means[n] = []float32{1, 0, 0}
		case 2, 4:
			means[n] = []float32{0, 1, 0}
		case 3:
			means[n] = []float32{0, 0, 1}
		default:
			means[n] = []float32{0.95, 0.3122499, 0}
		}
	}

	// Act with a budget that fits both anchors and two milestones.
	entries := sketchEntries(turns, means, 240)

	// Assert milestones land inside the largest uncovered gap windows instead of clumping at turns 3 and 4.
	require.Len(t, entries, 4)
	require.EqualValues(t, 1, entries[0].Turn)
	require.EqualValues(t, 7, entries[1].Turn)
	require.EqualValues(t, 10, entries[2].Turn)
	require.EqualValues(t, turnCount, entries[3].Turn)
}

// sketchTestBlock creates a visible history block for the supplied sketch fixture.
func sketchTestBlock(kind memory.BlockKind, text string) historyBlock {
	return makeBlock(kind, text, 1, 0, time.Unix(1, 0))
}
