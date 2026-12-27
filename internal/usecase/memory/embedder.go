package memory

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/cenkalti/backoff/v7"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// Limits bound provider work, retry delay and repeat failures for a passage.
const (
	documentTimeout       = 30 * time.Second
	embeddingBatch        = 16
	embeddingFailures     = 3
	embeddingRetryInitial = 2 * time.Second
	embeddingRetryMax     = 60 * time.Second
)

// embedLoop processes one root-sized batch at a time until the current backlog is exhausted.
func (s *Service) embedLoop(ctx context.Context) {
	var timer *time.Timer
	var retry <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.embedWake:
		case <-retry:
		}
		if timer != nil {
			timer.Stop()
			retry = nil
		}
		g := s.snapshot()
		if g.fingerprint == "" || s.embedder == nil || !s.drainEmbeddings(ctx, g) {
			continue
		}
		// A quiet backlog gets another pass without revisiting poison chunks in the same drain.
		if timer == nil {
			timer = time.NewTimer(embeddingRetryMax)
		} else {
			timer.Reset(embeddingRetryMax)
		}
		retry = timer.C
	}
}

// drainEmbeddings skips repeatedly failing passages for this pass and reports unfinished retryable work.
func (s *Service) drainEmbeddings(ctx context.Context, g generation) bool {
	retry := backoff.NewExponentialBackOff()
	retry.InitialInterval, retry.MaxInterval, retry.RandomizationFactor = embeddingRetryInitial, embeddingRetryMax, 0
	ctx, cancel := generationContext(ctx, g)
	defer cancel()
	failures := make(map[int64]int)
	var skipped []int64
	retrySkipped := false
	for ctx.Err() == nil {
		if s.snapshot().revision != g.revision {
			return false
		}
		active, err := s.store.ActiveEmbeddingFingerprint(ctx)
		if err != nil {
			s.recordStorage(ctx, err)
			return false
		}
		if active != g.fingerprint {
			return false
		}
		batch, err := s.store.NextUnembeddedBatch(ctx, g.fingerprint, skipped, embeddingBatch)
		if err != nil {
			s.recordStorage(ctx, err)
			return false
		}
		if len(batch) == 0 {
			return retrySkipped
		}
		err = s.embedBatch(ctx, g, batch)
		switch {
		case errors.Is(err, memory.ErrScopeDenied):
			for i := range batch {
				skipped = append(skipped, batch[i].ID)
			}
		case ctx.Err() != nil:
			return false
		case err != nil:
			for i := range batch {
				chunk := &batch[i]
				failures[chunk.ID]++
				if failures[chunk.ID] >= embeddingFailures {
					retrySkipped = true
					skipped = append(skipped, chunk.ID)
					slog.WarnContext(
						ctx,
						"memory embedding passage skipped after repeated failures",
						"chunk_id",
						chunk.ID,
						"error",
						err,
					)
				}
			}
			if !waitFor(ctx, retry.NextBackOff()) {
				return false
			}
		default:
			retry.Reset()
			for i := range batch {
				delete(failures, batch[i].ID)
			}
		}
	}
	return false
}

// embedBatch verifies durable eligibility immediately before dispatch and fences all persisted vectors.
func (s *Service) embedBatch(ctx context.Context, g generation, batch []Chunk) error {
	provider := g.cfg.Embeddings.OrEmpty()
	provider.Timeout = positiveTimeout(provider.Timeout, documentTimeout)
	req := EmbedRequest{
		Provider: provider,
		Texts:    make([]string, 0, len(batch)),
	}
	for i := range batch {
		req.Texts = append(req.Texts, sanitize(provider.DocumentPrefix+batch[i].Text))
	}
	if err := s.checkRoot(ctx, g, batch[0].RootID); err != nil {
		return err
	}
	call, cancel := context.WithTimeout(ctx, provider.Timeout)
	defer cancel()
	vectors, err := s.embedder.Embed(call, req)
	if err == nil && len(vectors) != len(batch) {
		err = fmt.Errorf("embedding response contains %d vectors for %d passages", len(vectors), len(batch))
	}
	var rows []ChunkEmbedding
	if err == nil {
		rows = make([]ChunkEmbedding, 0, len(batch))
		for i := range batch {
			chunk := &batch[i]
			vector, valid := normalized(vectors[i])
			if !valid || len(vector) != len(vectors[0]) {
				err = fmt.Errorf("invalid embedding vector at position %d", i)
				break
			}
			rows = append(rows, ChunkEmbedding{
				ChunkID:     chunk.ID,
				ContentHash: chunk.ContentHash,
				Vector:      vector,
			})
		}
	}
	s.recordProvider(ctx, g, true, err)
	if err != nil {
		return err
	}
	err = s.indexWrite(g, func() error { return s.store.SaveEmbeddings(ctx, g.fingerprint, rows) })
	if err != nil && !errors.Is(err, context.Canceled) {
		s.recordStorage(ctx, err)
	}
	return err
}

// checkRoot performs the last durable eligibility read prior to outbound or derived writes.
func (s *Service) checkRoot(ctx context.Context, g generation, rootID string) error {
	if err := g.ctx.Err(); err != nil {
		return err
	}
	root, err := s.history.ResolveRootEligibility(ctx, rootID)
	if err != nil {
		return err
	}
	if root.IsNone() || root.OrEmpty().MemoryExcluded {
		return memory.ErrScopeDenied
	}
	return g.ctx.Err()
}

// positiveTimeout applies the operation default when the provider did not supply a deadline.
func positiveTimeout(value, fallback time.Duration) time.Duration {
	if value > 0 {
		return value
	}
	return fallback
}
