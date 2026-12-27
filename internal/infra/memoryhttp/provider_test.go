//go:build !integration

package memoryhttp

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"

	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// TestAlignEmbeddings returns unit vectors in input order even across extreme float32 magnitudes.
func TestAlignEmbeddings(t *testing.T) {
	t.Parallel()

	// Arrange reversed positions and components whose squares exceed float32's range.
	items := []embeddingItem{
		{Index: new(1), Embedding: []float32{0, math.SmallestNonzeroFloat32}},
		{Index: new(0), Embedding: []float32{math.MaxFloat32, math.MaxFloat32}},
	}

	// Act on the provider batch.
	got, err := alignEmbeddings(items, 2)

	// Assert the expected input order and normalized components.
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.InDeltaSlice(t, []float32{math.Sqrt2 / 2, math.Sqrt2 / 2}, got[0], 1e-6)
	require.Equal(t, []float32{0, 1}, got[1])
}

// TestAlignEmbeddingsRejectsMalformedBatches rejects incomplete or unusable provider vectors.
func TestAlignEmbeddingsRejectsMalformedBatches(t *testing.T) {
	t.Parallel()

	// Arrange one vector batch for each malformed provider behavior.
	for name, items := range map[string][]embeddingItem{
		"count":         {{Index: new(0), Embedding: []float32{1, 2}}},
		"duplicate":     {{Index: new(0), Embedding: []float32{1, 2}}, {Index: new(0), Embedding: []float32{3, 4}}},
		"out of range":  {{Index: new(0), Embedding: []float32{1, 2}}, {Index: new(2), Embedding: []float32{3, 4}}},
		"missing index": {{Index: new(0), Embedding: []float32{1, 2}}, {Index: nil, Embedding: []float32{3, 4}}},
		"dimensions":    {{Index: new(0), Embedding: []float32{1, 2}}, {Index: new(1), Embedding: []float32{3}}},
		"empty vector":  {{Index: new(0), Embedding: nil}, {Index: new(1), Embedding: []float32{3, 4}}},
		"zero vector":   {{Index: new(0), Embedding: []float32{1, 2}}, {Index: new(1), Embedding: []float32{0, 0}}},
		"NaN": {
			{Index: new(0), Embedding: []float32{1, 2}},
			{Index: new(1), Embedding: []float32{float32(math.NaN()), 1}},
		},
		"infinity": {
			{Index: new(0), Embedding: []float32{1, 2}},
			{Index: new(1), Embedding: []float32{1, float32(math.Inf(1))}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Act on the malformed provider batch.
			got, err := alignEmbeddings(items, 2)

			// Assert a failure without partial embeddings.
			require.Error(t, err)
			require.Nil(t, got)
		})
	}
}

// TestValidateScores preserves provider order and scores, even for a subset of the input.
func TestValidateScores(t *testing.T) {
	t.Parallel()

	// Arrange valid sparse scores in provider order, including a real zero score.
	items := []rerankItem{
		{Index: new(2), Score: new(0.75)},
		{Index: new(0), Score: new(float64(0))},
	}

	// Act on the provider results.
	got, err := validateScores(items, 3)

	// Assert the scores' original values and passage identities.
	require.NoError(t, err)
	require.Equal(t, []memory.RerankScore{{Index: 2, Score: 0.75}, {Index: 0, Score: 0}}, got)
}

// TestValidateScoresRejectsMalformedResults rejects empty or ambiguous rankings.
func TestValidateScoresRejectsMalformedResults(t *testing.T) {
	t.Parallel()

	// Arrange one result set for each malformed provider behavior.
	for name, items := range map[string][]rerankItem{
		"empty":         nil,
		"duplicate":     {{Index: new(0), Score: new(0.2)}, {Index: new(0), Score: new(0.1)}},
		"out of range":  {{Index: new(-1), Score: new(0.2)}},
		"missing index": {{Index: nil, Score: new(0.2)}},
		"missing score": {{Index: new(0), Score: nil}},
		"NaN":           {{Index: new(0), Score: new(math.NaN())}},
		"infinity":      {{Index: new(0), Score: new(math.Inf(-1))}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Act on the malformed provider rankings.
			got, err := validateScores(items, 2)

			// Assert a failure without partial scores.
			require.Error(t, err)
			require.Nil(t, got)
		})
	}
}

// TestEmptyInputsSkipProvider returns no results without resolving provider credentials.
func TestEmptyInputsSkipProvider(t *testing.T) {
	t.Parallel()

	// Arrange an adapter with no provider endpoint.
	service := New()
	t.Cleanup(service.CloseIdleConnections)

	// Act on requests with no candidate input.
	vectors, embedErr := service.Embed(t.Context(), memory.EmbedRequest{})
	scores, rerankErr := service.Rerank(t.Context(), memory.RerankRequest{})

	// Assert neither empty request needs a working provider.
	require.NoError(t, embedErr)
	require.NoError(t, rerankErr)
	require.Nil(t, vectors)
	require.Nil(t, scores)
}

// TestMissingCredential identifies a genuinely unset environment variable before constructing a request.
func TestMissingCredential(t *testing.T) {
	// Arrange an unset provider key; preserve the environment after the test.
	const name = "SUBFLEET_TEST_MEMORYHTTP_UNSET_KEY"
	t.Setenv(name, "")
	require.NoError(t, os.Unsetenv(name))
	target := endpoint{
		baseURL:   "",
		route:     "",
		apiKeyEnv: mo.Some(name),
		timeout:   0,
	}

	// Act on the configured credential reference.
	key, err := target.apiKey()

	// Assert the operator receives the variable name and no key.
	require.ErrorContains(t, err, name)
	require.Empty(t, key)
}

// TestRedactError keeps safe causes inspectable and prevents exposing a secret through unwrapping.
func TestRedactError(t *testing.T) {
	t.Parallel()

	// Arrange ordinary provider errors and a credential-bearing wrapped cause.
	const key = "provider-secret"
	safe := errors.New("connection interrupted")
	unsafe := fmt.Errorf("provider rejected credentials: %w", errors.New(key))

	// Act on safe and secret-bearing provider diagnostics.
	gotSafe := redactError(safe, key)
	gotRedacted := redactError(unsafe, key)

	// Assert diagnostics survive without preserving any secret-bearing cause.
	require.ErrorIs(t, gotSafe, safe)
	require.ErrorContains(t, gotRedacted, "provider rejected credentials")
	require.NotContains(t, gotRedacted.Error(), key)
	require.NoError(t, errors.Unwrap(gotRedacted))
}

// TestInvalidRequestFailsLocally rejects malformed URLs and text without contacting a provider.
func TestInvalidRequestFailsLocally(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		base string
		text string
	}{
		{name: "malformed URL", base: "://", text: "one"},
		{name: "invalid UTF-8", base: "https://provider.invalid", text: "\xff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange malformed input and a valid adapter, with an already-canceled parent to avoid network I/O.
			svc := New()
			t.Cleanup(svc.CloseIdleConnections)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			req := memory.EmbedRequest{
				Provider: config.MemoryEmbeddingsConfig{
					BaseURL:        tc.base,
					Model:          "embed",
					APIKeyEnv:      mo.None[string](),
					QueryPrefix:    "",
					DocumentPrefix: "",
					Timeout:        0,
					MinScore:       0,
				},
				Texts: []string{tc.text},
			}

			// Act on the malformed request.
			got, err := svc.Embed(ctx, req)

			// Assert invalid input failed before attempting transport.
			require.Error(t, err)
			require.NotErrorIs(t, err, context.Canceled)
			require.Nil(t, got)
		})
	}
}
