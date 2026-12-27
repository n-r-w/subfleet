package config

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"time"

	"github.com/samber/mo"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// Memory provider settings define timeout defaults and the YAML key for a score cutoff.
const (
	defaultEmbeddingsTimeout = 30 * time.Second
	defaultRerankerTimeout   = 15 * time.Second
	memoryMinScoreField      = "min_score"
)

// memoryEnvName matches conventional environment variable names without shell expansion.
var memoryEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// readMemory decodes global memory configuration, defaulting to enabled.
func readMemory(f fields.Fields) (policy.MemoryConfig, error) {
	var nodes map[string]yaml.Node
	if err := f.Read("memory", &nodes); err != nil {
		return policy.MemoryConfig{}, err
	}
	settings := fields.New(f.Base(), nodes)
	cfg := policy.MemoryConfig{
		Enabled:    true,
		Embeddings: mo.None[policy.MemoryEmbeddingsConfig](),
		Reranker:   mo.None[policy.MemoryRerankerConfig](),
	}
	if err := settings.Read("enabled", &cfg.Enabled); err != nil {
		return policy.MemoryConfig{}, fmt.Errorf("memory: %w", err)
	}
	var err error
	cfg.Embeddings, err = readMemoryProvider(settings, "embeddings", readEmbeddings)
	if err != nil {
		return policy.MemoryConfig{}, fmt.Errorf("memory: %w", err)
	}
	cfg.Reranker, err = readMemoryProvider(settings, "reranker", readReranker)
	if err != nil {
		return policy.MemoryConfig{}, fmt.Errorf("memory: %w", err)
	}
	if err = settings.CheckEmpty(); err != nil {
		return policy.MemoryConfig{}, fmt.Errorf("memory: %w", err)
	}
	return cfg, nil
}

// readMemoryProvider validates the mapping before decoding a configured provider.
func readMemoryProvider[T any](
	f fields.Fields,
	key string,
	decode func(fields.Fields) (T, error),
) (mo.Option[T], error) {
	if !f.Has(key) {
		return mo.None[T](), nil
	}
	var nodes map[string]yaml.Node
	if err := f.Read(key, &nodes); err != nil {
		return mo.None[T](), err
	}
	settings := fields.New(f.Base(), nodes)
	cfg, err := decode(settings)
	if err == nil {
		err = settings.CheckEmpty()
	}
	if err != nil {
		return mo.None[T](), fmt.Errorf("%s: %w", key, err)
	}
	return mo.Some(cfg), nil
}

// readEmbeddings decodes embedding settings, including prefixes and optional cosine similarity floor.
func readEmbeddings(f fields.Fields) (policy.MemoryEmbeddingsConfig, error) {
	common, err := readProviderSettings(f, defaultEmbeddingsTimeout)
	if err != nil {
		return policy.MemoryEmbeddingsConfig{}, err
	}
	var query, document string
	if readErr := f.Read("query_prefix", &query); readErr != nil {
		return policy.MemoryEmbeddingsConfig{}, readErr
	}
	if readErr := f.Read("document_prefix", &document); readErr != nil {
		return policy.MemoryEmbeddingsConfig{}, readErr
	}
	minScore := policy.DefaultMemoryMinScore
	if f.Has(memoryMinScoreField) {
		minScore = 0
		if readErr := f.Read(memoryMinScoreField, &minScore); readErr != nil {
			return policy.MemoryEmbeddingsConfig{}, readErr
		}
		if math.IsNaN(minScore) || math.IsInf(minScore, 0) || minScore <= 0 || minScore >= 1 {
			return policy.MemoryEmbeddingsConfig{}, errors.New("min_score must be between 0 and 1 exclusive")
		}
	}
	return policy.MemoryEmbeddingsConfig{
		BaseURL:        common.BaseURL,
		Model:          common.Model,
		APIKeyEnv:      common.APIKeyEnv,
		Timeout:        common.Timeout,
		QueryPrefix:    query,
		DocumentPrefix: document,
		MinScore:       minScore,
	}, nil
}

// readReranker decodes the reranker's common provider fields and optional relevance cutoff.
func readReranker(f fields.Fields) (policy.MemoryRerankerConfig, error) {
	cfg, err := readProviderSettings(f, defaultRerankerTimeout)
	if err != nil {
		return policy.MemoryRerankerConfig{}, err
	}
	minScore := mo.None[float64]()
	if f.Has(memoryMinScoreField) {
		var value float64
		if readErr := f.Read(memoryMinScoreField, &value); readErr != nil {
			return policy.MemoryRerankerConfig{}, readErr
		}
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return policy.MemoryRerankerConfig{}, errors.New("min_score must be a finite number")
		}
		minScore = mo.Some(value)
	}
	return policy.MemoryRerankerConfig{
		BaseURL:   cfg.BaseURL,
		Model:     cfg.Model,
		APIKeyEnv: cfg.APIKeyEnv,
		Timeout:   cfg.Timeout,
		MinScore:  minScore,
	}, nil
}

// memoryProviderSettings holds the shared YAML fields without selecting a provider capability.
type memoryProviderSettings struct {
	BaseURL   string            // Provider endpoint prefix.
	Model     string            // Required model identifier.
	APIKeyEnv mo.Option[string] // Optional environment variable holding the API credential.
	Timeout   time.Duration     // Request time budget.
}

// readProviderSettings validates the endpoint, model, authentication reference and request deadline.
func readProviderSettings(f fields.Fields, timeout time.Duration) (memoryProviderSettings, error) {
	var cfg memoryProviderSettings
	if err := required(f, "base_url", &cfg.BaseURL); err != nil {
		return cfg, err
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return cfg, errors.New("base_url must be an HTTP(S) URL with a host")
	}
	if readErr := required(f, "model", &cfg.Model); readErr != nil {
		return cfg, readErr
	}
	const envField = "api_key_env"
	if f.Has(envField) {
		var name string
		if readErr := f.Read(envField, &name); readErr != nil {
			return cfg, readErr
		}
		if !memoryEnvName.MatchString(name) {
			return cfg, errors.New("api_key_env must be a valid environment variable name")
		}
		cfg.APIKeyEnv = mo.Some(name)
	}
	duration := timeout.String()
	if readErr := f.Read("timeout", &duration); readErr != nil {
		return cfg, readErr
	}
	cfg.Timeout, err = time.ParseDuration(duration)
	if err != nil || cfg.Timeout <= 0 {
		return cfg, errors.New("timeout must be a positive duration")
	}
	return cfg, nil
}

// readMemoryScope decodes a role's maximum memory scope.
func readMemoryScope(f fields.Fields) (memory.Scope, error) {
	value := memory.ScopeNone.String()
	if err := f.Read("memory_scope", &value); err != nil {
		return memory.ScopeNone, err
	}
	return memory.ParseScope(value)
}
