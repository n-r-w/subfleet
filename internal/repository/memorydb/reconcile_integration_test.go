//go:build integration

package memorydb

import (
	"testing"

	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	domain "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// TestReconciliationFaults verifies SQLite statement failures cannot leave the index half updated.
func TestReconciliationFaults(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		trigger     string
		keepChanged bool
	}{
		{name: "embedding invalidation", trigger: "DELETE ON memory_embeddings", keepChanged: true},
		{name: "chunk replacement", trigger: "UPDATE ON memory_chunks", keepChanged: true},
		{name: "obsolete chunk removal", trigger: "DELETE ON memory_chunks", keepChanged: false},
		{name: "watermark commit", trigger: "UPDATE ON memory_conversations", keepChanged: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a real transaction failure at a specific statement after creating an indexed passage and vector.
			s := openTestStore(t, t.TempDir())
			c := indexed("orch-1", "orch-1", "p")
			original := passage(c, 1, 1, domain.BlockAssistant, "initial")
			upsert(t, s, c, 1, original)
			f := filterFor(c.Conversation.Key)
			before := search(t, s, f, 1, 0, "initial")
			require.Len(t, before, 1)
			require.NoError(
				t,
				s.SaveEmbeddings(t.Context(), testFingerprint, []memory.ChunkEmbedding{embedding(before[0].Chunk)}),
			)
			_, err := s.writer.ExecContext(t.Context(), `CREATE TRIGGER reject_statement BEFORE `+tc.trigger+`
 BEGIN SELECT RAISE(ABORT, 'statement rejected'); END`)
			require.NoError(t, err)
			next := c
			next.Watermark.SourceCursor++
			batch := memory.ConversationChunks{
				Conversation: next,
				FirstTurn:    1,
				Chunks:       nil,
			}
			if tc.keepChanged {
				batch.Chunks = []memory.Chunk{passage(c, 1, 1, domain.BlockAssistant, "replacement")}
			}
			// Act by reconciling the passage and trying to advance its watermark.
			updateErr := s.UpsertConversationChunks(t.Context(), batch)
			// Assert SQLite's failure reached the caller and all original indexed state survived.
			require.ErrorAs(t, updateErr, new(*sqlite.Error))
			conversations, err := s.ListIndexedConversations(t.Context())
			require.NoError(t, err)
			require.Equal(t, []memory.IndexedConversation{c}, conversations)
			require.Equal(t, before, search(t, s, f, 1, 0, "initial"))
			require.Empty(t, search(t, s, f, 1, 0, "replacement"))
			vectors, err := s.LoadConversationVectors(t.Context(), c.Conversation.Key, testFingerprint)
			require.NoError(t, err)
			require.Len(t, vectors, 1)
			require.Equal(t, original.Text, vectors[0].Chunk.Text)
		})
	}
}
