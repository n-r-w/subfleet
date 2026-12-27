package memoryhttp

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// rerankRoute is the Cohere/Jina-compatible passage scoring path suffix.
const rerankRoute = "/rerank"

// rerankPayload is the provider's passage scoring request.
type rerankPayload struct {
	Model     string   `json:"model"`     // Model identifier.
	Query     string   `json:"query"`     // Query against which to score the passages.
	Documents []string `json:"documents"` // Passages in their original order.
	TopN      int      `json:"top_n"`     // Maximum number of returned scores.
}

// rerankResponse holds the provider's scores.
type rerankResponse struct {
	Results []rerankItem `json:"results"` // Scores in provider order.
}

// rerankItem is a provider score with its original passage position.
type rerankItem struct {
	Index *int     `json:"index"`           // Zero-based passage index; nil if missing or null.
	Score *float64 `json:"relevance_score"` // Provider relevance; nil if missing or null.
}

// validateScores maps a non-empty subset of uniquely indexed finite scores.
func validateScores(items []rerankItem, count int) ([]memory.RerankScore, error) {
	if len(items) == 0 {
		return nil, errors.New("memory provider returned no rerank scores")
	}
	seen := make([]bool, count)
	scores := make([]memory.RerankScore, 0, len(items))
	for _, item := range items {
		if item.Index == nil || *item.Index < 0 || *item.Index >= count {
			return nil, fmt.Errorf("memory provider returned a rerank score without an index in [0, %d)", count)
		}
		index := *item.Index
		if seen[index] {
			return nil, fmt.Errorf("memory provider repeated rerank index %d", index)
		}
		if item.Score == nil || math.IsNaN(*item.Score) || math.IsInf(*item.Score, 0) {
			return nil, fmt.Errorf("memory provider returned a missing or non-finite score at rerank index %d", index)
		}
		seen[index] = true
		scores = append(scores, memory.RerankScore{
			Index: index,
			Score: *item.Score,
		})
	}
	return scores, nil
}

// Rerank returns the provider scores and original indices of the returned passages.
func (s *Service) Rerank(ctx context.Context, req memory.RerankRequest) ([]memory.RerankScore, error) {
	if len(req.Passages) == 0 {
		return nil, nil
	}
	p := req.Provider
	target := endpoint{
		baseURL:   p.BaseURL,
		route:     rerankRoute,
		apiKeyEnv: p.APIKeyEnv,
		timeout:   p.Timeout,
	}
	payload := rerankPayload{
		Model:     p.Model,
		Query:     req.Query,
		Documents: req.Passages,
		TopN:      len(req.Passages),
	}
	var response rerankResponse
	if err := s.postJSON(ctx, target, payload, &response); err != nil {
		return nil, err
	}
	return validateScores(response.Results, len(req.Passages))
}
