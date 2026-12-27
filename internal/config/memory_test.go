//go:build !integration

package config

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// TestMemoryYAML verifies optional defaults and strict provider decoding.
func TestMemoryYAML(t *testing.T) {
	t.Parallel()
	// Arrange valid configurations and field and value errors at each nesting level.
	for _, input := range []string{
		"{}", "memory: {}", "memory: {enabled: false}",
		"memory: {embeddings: {base_url: 'https://localhost/v1', model: example}}",
		"memory: {unknown: true}", "memory: {enabled: 'true'}", "memory: true",
		"memory: {embeddings: {wrong: value}}", "memory: {reranker: {wrong: value}}",
		"memory: {embeddings: {base_url: 'ftp://host', model: example}}",
		"memory: {embeddings: {base_url: 'https:///v1', model: example}}",
		"memory: {embeddings: {base_url: 'https://host', model: ' '}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, timeout: 0s}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, timeout: bad}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, api_key_env: invalid-name}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, query_prefix: true}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, document_prefix: true}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, api_key_env: true}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, timeout: 1}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, min_score: 0}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, min_score: 1}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, min_score: -0.1}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, min_score: 1.2}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, min_score: .nan}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, min_score: .inf}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, min_score: '0.5'}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, min_score: null}}",
		"memory: {embeddings: {base_url: 'https://host', model: example, min_score: true}}",
		"memory: {reranker: {base_url: 'https://host', model: rank, min_score: .nan}}",
		"memory: {reranker: {base_url: 'https://host', model: rank, min_score: .inf}}",
		"memory: {reranker: {base_url: 'https://host', model: rank, min_score: -.inf}}",
		"memory: {reranker: {base_url: 'https://host', model: rank, min_score: '0.5'}}",
		"memory: {reranker: {base_url: 'https://host', model: rank, min_score: null}}",
		"memory: {reranker: {base_url: 'https://host', model: rank, min_score: true}}",
		"memory: {reranker: null}",
	} {
		// Act through the same YAML document validation used by Load.
		doc := defaultDocument()
		require.NoError(t, fields.Decode(strings.NewReader(input), &doc))
		cfg, err := doc.validate("/isolated-config", decoders{})

		// Assert optional settings and failures are preserved.
		switch input {
		case "{}", "memory: {}":
			require.NoError(t, err)
			require.True(t, cfg.Memory.Enabled)
			require.True(t, cfg.Memory.Embeddings.IsNone())
			require.True(t, cfg.Memory.Reranker.IsNone())
		case "memory: {enabled: false}":
			require.NoError(t, err)
			require.False(t, cfg.Memory.Enabled)
		case "memory: {embeddings: {base_url: 'https://localhost/v1', model: example}}":
			require.NoError(t, err)
			provider := cfg.Memory.Embeddings.MustGet()
			require.Equal(t, 30*time.Second, provider.Timeout)
			require.True(t, provider.APIKeyEnv.IsNone())
			require.InDelta(t, 0.55, provider.MinScore, 1e-9)
		default:
			require.Error(t, err, "%s", input)
		}
	}
}

// TestMemoryYAMLProviderOverrides verifies provider-specific settings and deadlines.
func TestMemoryYAMLProviderOverrides(t *testing.T) {
	t.Parallel()
	// Arrange both provider mappings.
	const authored = `memory:
  embeddings:
    base_url: http://localhost/v1
    model: vector
    api_key_env: KEY_1
    query_prefix: 'query: '
    document_prefix: 'doc: '
    timeout: 2s
    min_score: 0.62
  reranker: {base_url: 'https://localhost/rank', model: rank, api_key_env: _KEY}
`
	doc := defaultDocument()
	require.NoError(t, fields.Decode(strings.NewReader(authored), &doc))

	// Act through document validation.
	cfg, err := doc.validate("/isolated-config", decoders{})

	// Assert values, including the independent reranker default.
	require.NoError(t, err)
	require.True(t, cfg.Memory.Embeddings.IsSome())
	embed := cfg.Memory.Embeddings.MustGet()
	require.Equal(t, "http://localhost/v1", embed.BaseURL)
	require.Equal(t, "vector", embed.Model)
	require.Equal(t, "KEY_1", embed.APIKeyEnv.OrEmpty())
	require.Equal(t, "query: ", embed.QueryPrefix)
	require.Equal(t, "doc: ", embed.DocumentPrefix)
	require.Equal(t, 2*time.Second, embed.Timeout)
	require.InDelta(t, 0.62, embed.MinScore, 1e-9)
	rerank := cfg.Memory.Reranker.MustGet()
	require.Equal(t, "https://localhost/rank", rerank.BaseURL)
	require.Equal(t, "rank", rerank.Model)
	require.Equal(t, "_KEY", rerank.APIKeyEnv.OrEmpty())
	require.Equal(t, 15*time.Second, rerank.Timeout)
	require.True(t, rerank.MinScore.IsNone())

	// Arrange explicit reranker min_score values including negative logits, zero, and positive floats.
	for _, tc := range []struct {
		raw  string
		want float64
	}{
		{raw: "-5.0", want: -5.0},
		{raw: "0", want: 0},
		{raw: "0.25", want: 0.25},
	} {
		// Act by decoding each finite min_score setting.
		const template = "memory: {reranker: {base_url: 'https://localhost/rank', model: rank, min_score: "
		doc := defaultDocument()
		require.NoError(t, fields.Decode(strings.NewReader(template+tc.raw+"}}"), &doc))
		parsed, parseErr := doc.validate("/isolated-config", decoders{})
		// Assert the finite value is preserved on the reranker configuration.
		require.NoError(t, parseErr, "%s", tc.raw)
		score, ok := parsed.Memory.Reranker.MustGet().MinScore.Get()
		require.True(t, ok, "%s", tc.raw)
		require.InDelta(t, tc.want, score, 1e-9, "%s", tc.raw)
	}
}

// TestMemoryScopeYAML verifies the accepted role scopes and omitted default.
func TestMemoryScopeYAML(t *testing.T) {
	t.Parallel()
	// Arrange supported and unsupported settings.
	for yaml, scope := range map[string]memory.Scope{
		"{}": memory.ScopeNone, "{memory_scope: none}": memory.ScopeNone,
		"{memory_scope: current}": memory.ScopeCurrent, "{memory_scope: workspace}": memory.ScopeWorkspace,
		"{memory_scope: all}": memory.ScopeAll,
	} {
		// Act and assert accepted settings are consumed.
		f := testFields(t, yaml)
		actual, err := readMemoryScope(f)
		require.NoError(t, err)
		require.Equal(t, scope, actual)
		require.NoError(t, f.CheckEmpty())
	}
	for _, input := range []string{"{memory_scope: project}", "{memory_scope: ''}", "{memory_scope: false}"} {
		// Act and assert invalid values fail before driver decoding.
		_, err := readMemoryScope(testFields(t, input))
		require.Error(t, err)
	}
}

// testFields decodes a single mapping for a role field test.
func testFields(t *testing.T, input string) fields.Fields {
	t.Helper()
	var nodes map[string]yaml.Node
	require.NoError(t, fields.Decode(strings.NewReader(input), &nodes))
	return fields.New("", nodes)
}
