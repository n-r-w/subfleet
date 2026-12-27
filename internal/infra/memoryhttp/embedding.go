package memoryhttp

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"math"

	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// embeddingsRoute is the OpenAI-compatible vector generation path suffix.
const embeddingsRoute = "/embeddings"

// embeddingPayload is the provider's vector generation request.
type embeddingPayload struct {
	Model string   `json:"model"` // Model identifier.
	Input []string `json:"input"` // Texts in their original order.
}

// embeddingResponse holds the provider's vector batch.
type embeddingResponse struct {
	Data []embeddingItem `json:"data"` // Vectors in provider order, not necessarily input order.
}

// embeddingItem is a provider vector with its original input position.
type embeddingItem struct {
	Index     *int                `json:"index"`     // Zero-based input position; nil if missing or null.
	Embedding embeddingComponents `json:"embedding"` // Raw vector components.
}

// embeddingComponents decodes numeric coordinates without treating null as zero.
type embeddingComponents []float32

// UnmarshalJSONFrom reads the vector directly into a contiguous scalar slice.
func (v *embeddingComponents) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	start, startErr := dec.ReadToken()
	if startErr != nil {
		return startErr
	}
	if start.Kind() != '[' {
		return errors.New("embedding must be a JSON array")
	}
	*v = (*v)[:0]
	for dec.PeekKind() != ']' {
		token, err := dec.ReadToken()
		if err != nil {
			return err
		}
		if token.Kind() != '0' {
			return fmt.Errorf("embedding component %d must be a JSON number", len(*v))
		}
		value, err := token.Float()
		if err != nil {
			return fmt.Errorf("decode embedding component %d: %w", len(*v), err)
		}
		coordinate := float32(value)
		if math.IsInf(float64(coordinate), 0) {
			return fmt.Errorf("embedding component %d is out of float32 range", len(*v))
		}
		*v = append(*v, coordinate)
	}
	_, err := dec.ReadToken()
	return err
}

// alignEmbeddings validates and normalizes vectors for a non-empty input batch.
func alignEmbeddings(items []embeddingItem, count int) ([][]float32, error) {
	if len(items) != count {
		return nil, fmt.Errorf("memory provider returned %d embeddings for %d texts", len(items), count)
	}
	vectors := make([][]float32, count)
	dims := len(items[0].Embedding)
	for _, item := range items {
		if item.Index == nil || *item.Index < 0 || *item.Index >= count {
			return nil, fmt.Errorf("memory provider returned an embedding without an index in [0, %d)", count)
		}
		index := *item.Index
		if vectors[index] != nil {
			return nil, fmt.Errorf("memory provider repeated embedding index %d", index)
		}
		if len(item.Embedding) == 0 || len(item.Embedding) != dims {
			return nil, fmt.Errorf("memory provider returned invalid dimensions at embedding index %d", index)
		}

		// Float64 preserves component magnitudes when squaring; any non-finite value makes the norm non-finite.
		var sum float64
		for _, value := range item.Embedding {
			x := float64(value)
			sum += x * x
		}
		norm := math.Sqrt(sum)
		if norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
			return nil, fmt.Errorf("memory provider returned a zero or non-finite norm at embedding index %d", index)
		}
		for i, value := range item.Embedding {
			item.Embedding[i] = float32(float64(value) / norm)
		}
		vectors[index] = item.Embedding
	}
	return vectors, nil
}

// Embed returns one unit vector per input text, in input order.
func (s *Service) Embed(ctx context.Context, req memory.EmbedRequest) ([][]float32, error) {
	if len(req.Texts) == 0 {
		return nil, nil
	}
	p := req.Provider
	target := endpoint{
		baseURL:   p.BaseURL,
		route:     embeddingsRoute,
		apiKeyEnv: p.APIKeyEnv,
		timeout:   p.Timeout,
	}
	var response embeddingResponse
	if err := s.postJSON(ctx, target, embeddingPayload{
		Model: p.Model,
		Input: req.Texts,
	}, &response); err != nil {
		return nil, err
	}
	return alignEmbeddings(response.Data, len(req.Texts))
}
