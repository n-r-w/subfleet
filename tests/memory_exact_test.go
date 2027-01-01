//go:build integration

package tests

import (
	"encoding/json/jsontext"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/memoryprovider"
)

// TestMemoryExactRecovery checks fragment order and whole-message matches across online rebuild.
func TestMemoryExactRecovery(t *testing.T) {
	t.Parallel()
	// Arrange interleaved matches with no usable derived index.
	provider := memoryprovider.Start(t, "", nil)
	h := newMemoryDaemon(t, providerMemoryConfig(provider.URL))
	require.NoError(t, os.WriteFile(filepath.Join(h.daemon.StateDir(), "memory.db"), []byte("corrupt"), 0o600))
	startMemoryDaemon(t, h)
	awaitMemoryStatus(t, h, func(status webapi.WebMemoryStatusResponse) bool {
		return status.Index != nil && status.Index.StorageError != nil
	})
	first := launchMemoryChat(t, h, h.dir, "first-chat")
	sendMemoryTurn(t, h, first, "oldest", "old "+memoryLiteral)
	second := launchMemoryChat(t, h, h.dir, "second-chat")
	sendMemoryTurn(t, h, second, "middle", "😀 "+memoryLiteral)
	// The query starts before the overlap and ends beyond the first 1200-rune passage.
	tail := strings.Repeat("z", 60)
	long := strings.Repeat("y", 180) + memoryLiteral + tail
	prompt := strings.Repeat("x", 1000) + long + strings.Repeat("f", 400)
	sendMemoryTurn(t, h, first, "newest", prompt)
	filters := url.Values{"exact": {"1"}}

	// Act immediately after settlement, before any indexing is possible.
	fallback := searchMemory(t, h, memoryLiteral, filters)

	// Assert newest matching fragments first, not grouped by conversation.
	require.Empty(t, provider.Requests(""))
	require.Equal(t, webapi.WebMemorySearchExact, fallback.Mode)
	require.Nil(t, fallback.DegradedReason)
	require.Len(t, fallback.Hits, 3)
	latest, middle, oldest := fallback.Hits[0], fallback.Hits[1], fallback.Hits[2]
	require.Equal(t, first, latest.TaskId)
	require.Equal(t, second, middle.TaskId)
	require.Equal(t, first, oldest.TaskId)
	require.True(t, latest.CreatedAt.After(middle.CreatedAt))
	require.True(t, middle.CreatedAt.After(oldest.CreatedAt))
	require.Equal(t, "😀 "+memoryLiteral, middle.Snippet)
	require.Equal(t, []webapi.WebMemoryMatchRange{{Start: 3, End: 14}}, middle.MatchRanges)
	require.Equal(t, "…"+strings.Repeat("y", 120)+memoryLiteral+tail+strings.Repeat("f", 60)+"…", latest.Snippet)
	require.Equal(t, []webapi.WebMemoryMatchRange{{Start: 121, End: 132}}, latest.MatchRanges)

	// Act after rebuild and background document embeddings finish.
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryRebuildPath, http.StatusAccepted, nil)
	awaitMemoryStatus(t, h, memoryReady)
	before := len(provider.Requests(""))
	indexed := searchMemory(t, h, memoryLiteral, filters)
	boundary := searchMemory(t, h, long, filters)

	// Assert full snippet parity, original visible anchor and no query-time inference.
	require.Len(t, provider.Requests(""), before)
	require.Equal(t, fallback, indexed)
	require.Len(t, boundary.Hits, 1)
	hit := boundary.Hits[0]
	require.Equal(t, first, hit.TaskId)
	require.Equal(t, latest.AnchorCursor, hit.AnchorCursor)
	require.Equal(t, "…"+strings.Repeat("x", 120)+long+strings.Repeat("f", 120)+"…", hit.Snippet)
	require.Equal(t, []webapi.WebMemoryMatchRange{{Start: 121, End: 121 + len(long)}}, hit.MatchRanges)
	// Act using direct In-Chat Find as the durable anchor reference.
	query := url.Values{"task_id": {first}, "q": {long}}
	found := scriptedHTTP[webapi.WebConversationFindResponse](t, h, http.MethodGet,
		memoryFindPath+"?"+query.Encode(), http.StatusOK, nil)

	// Assert both searches jump to the same visible message.
	require.Len(t, found.Matches, 1)
	require.Equal(t, found.Matches[0].AnchorCursor, hit.AnchorCursor)
	require.Equal(t, found.Matches[0].AnchorSlot, hit.AnchorSlot)
}
