//go:build !integration

package memory

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
)

// TestSummaryStatus exposes configuration before startup without consulting the index.
func TestSummaryStatus(t *testing.T) {
	t.Parallel()
	// Arrange an enabled service whose store expects no calls.
	store := NewMockIndexStore(gomock.NewController(t))
	service := New(store, nil, nil, nil, nil, config.MemoryConfig{
		Enabled:    true,
		Embeddings: mo.None[config.MemoryEmbeddingsConfig](),
		Reranker:   mo.None[config.MemoryRerankerConfig](),
	})
	// Act before starting it.
	status, err := service.Status(t.Context(), true, mo.Some("project"))
	// Assert only configuration was needed.
	require.NoError(t, err)
	require.True(t, status.Enabled)
}
