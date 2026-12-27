package config

import (
	"time"

	"github.com/samber/mo"
)

// MemoryConfig enables indexing and optionally configures inference providers.
type MemoryConfig struct {
	// Enabled permits background indexing and global retrieval.
	Enabled bool
	// Embeddings enables semantic retrieval when a provider is configured.
	Embeddings mo.Option[MemoryEmbeddingsConfig]
	// Reranker enables reranking for agent recall when configured.
	Reranker mo.Option[MemoryRerankerConfig]
}

// MemoryEmbeddingsConfig configures document and query vector generation.
type MemoryEmbeddingsConfig struct {
	// BaseURL is the provider endpoint prefix.
	BaseURL string
	// Model selects the provider's embedding model.
	Model string
	// APIKeyEnv names the environment variable read at request time.
	APIKeyEnv mo.Option[string]
	// QueryPrefix is prepended to retrieval queries.
	QueryPrefix string
	// DocumentPrefix is prepended to indexed documents.
	DocumentPrefix string
	// Timeout is the provider request deadline before any interactive cap.
	Timeout time.Duration
}

// MemoryRerankerConfig configures ranked candidate rescoring.
type MemoryRerankerConfig struct {
	// BaseURL is the provider endpoint prefix.
	BaseURL string
	// Model selects the provider's reranking model.
	Model string
	// APIKeyEnv names the environment variable read at request time.
	APIKeyEnv mo.Option[string]
	// Timeout is the provider request deadline.
	Timeout time.Duration
}
