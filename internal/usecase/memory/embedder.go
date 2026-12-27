package memory

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/cenkalti/backoff/v7"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// Limits bound provider work, retry delay, and consecutive failed batch attempts.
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

// drainEmbeddings skips a repeatedly failing batch for this pass and reports unfinished retryable work.
func (s *Service) drainEmbeddings(ctx context.Context, g generation) bool {
	retry := backoff.NewExponentialBackOff()
	retry.InitialInterval, retry.MaxInterval, retry.RandomizationFactor = embeddingRetryInitial, embeddingRetryMax, 0
	ctx, cancel := generationContext(ctx, g)
	defer cancel()
	if !s.fingerprintActive(ctx, g.fingerprint) {
		return false
	}
	var skipped []int64
	batchFailures := 0
	retrySkipped := false
	for ctx.Err() == nil {
		if s.snapshot().revision != g.revision {
			return false
		}
		batch, fetchErr := s.store.NextUnembeddedBatch(ctx, g.fingerprint, skipped, embeddingBatch)
		if fetchErr != nil {
			s.recordLiveStorage(ctx, fetchErr)
			return false
		}
		if len(batch) == 0 {
			return retrySkipped
		}
		started := time.Now()
		err := s.embedBatch(ctx, g, batch)
		switch {
		case errors.Is(err, memory.ErrScopeDenied):
			batchFailures = 0
			for i := range batch {
				skipped = append(skipped, batch[i].ID)
			}
		case ctx.Err() != nil:
			return false
		case err != nil:
			batchFailures++
			if batchFailures >= embeddingFailures {
				retrySkipped = true
				batchFailures = 0
				for i := range batch {
					skipped = append(skipped, batch[i].ID)
				}
				slog.WarnContext(
					ctx,
					"memory embedding batch skipped after repeated failures",
					"batch_size",
					len(batch),
					"first_chunk_id",
					batch[0].ID,
					"error",
					err,
				)
			}
			if !waitFor(ctx, retry.NextBackOff()) {
				return false
			}
		default:
			s.recordEmbeddingBatch(g, len(batch), time.Since(started))
			retry.Reset()
			batchFailures = 0
		}
	}
	return false
}

// fingerprintActive checks once per pass whether the store's vectors still match the active model.
func (s *Service) fingerprintActive(ctx context.Context, fingerprint string) bool {
	if ctx.Err() != nil {
		return false
	}
	active, err := s.store.ActiveEmbeddingFingerprint(ctx)
	if err != nil {
		s.recordLiveStorage(ctx, err)
		return false
	}
	return active == fingerprint
}

// recordLiveStorage publishes a storage error only while the operation context is still active.
func (s *Service) recordLiveStorage(ctx context.Context, err error) {
	if ctx.Err() == nil {
		s.recordStorage(ctx, err)
	}
}

// embedBatch verifies durable eligibility, reuses cached hash vectors, and fences persisted embeddings.
func (s *Service) embedBatch(ctx context.Context, g generation, batch []Chunk) error {
	if err := s.checkRoot(ctx, g, batch[0].RootID); err != nil {
		return err
	}
	provider := g.cfg.Embeddings.OrEmpty()
	provider.Timeout = positiveTimeout(provider.Timeout, documentTimeout)
	cached, err := s.cachedEmbeddings(ctx, g.fingerprint, batch)
	if err != nil {
		return err
	}
	missingTexts, missingSlot := planMissingEmbeddings(batch, cached, provider.DocumentPrefix)
	vectors, err := s.computeMissingEmbeddings(ctx, g, provider, missingTexts)
	if err != nil {
		return err
	}
	rows := buildEmbeddingRows(batch, cached, vectors, missingSlot)
	err = s.indexWrite(g, func() error { return s.store.SaveEmbeddings(ctx, g.fingerprint, rows) })
	if err != nil && !errors.Is(err, context.Canceled) {
		s.recordStorage(ctx, err)
	}
	return err
}

// cachedEmbeddings loads reusable active-fingerprint vectors for distinct non-empty hashes in batch.
func (s *Service) cachedEmbeddings(
	ctx context.Context,
	fingerprint string,
	batch []Chunk,
) (map[string][]float32, error) {
	hashes := uniqueContentHashes(batch)
	if len(hashes) == 0 {
		return map[string][]float32{}, nil
	}
	cached, err := s.store.LookupEmbeddingsByHash(ctx, fingerprint, hashes)
	if err != nil {
		s.recordLiveStorage(ctx, err)
		return nil, err
	}
	return cached, nil
}

// planMissingEmbeddings deduplicates uncached non-empty hashes and maps each batch row to a provider slot.
func planMissingEmbeddings(
	batch []Chunk,
	cached map[string][]float32,
	prefix string,
) (texts []string, slots []int) {
	texts = make([]string, 0, len(batch))
	slots = make([]int, len(batch))
	byHash := make(map[string]int, len(batch))
	for i := range batch {
		chunk := &batch[i]
		if chunk.ContentHash != "" {
			if _, ok := cached[chunk.ContentHash]; ok {
				slots[i] = -1
				continue
			}
			if slot, seen := byHash[chunk.ContentHash]; seen {
				slots[i] = slot
				continue
			}
			slot := len(texts)
			byHash[chunk.ContentHash] = slot
			slots[i] = slot
		} else {
			slots[i] = len(texts)
		}
		texts = append(texts, sanitize(prefix+sanitize(chunk.Text)))
	}
	return texts, slots
}

// computeMissingEmbeddings dispatches uncached unique passages once and updates provider diagnostics.
func (s *Service) computeMissingEmbeddings(
	ctx context.Context,
	g generation,
	provider config.MemoryEmbeddingsConfig,
	texts []string,
) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	call, cancel := context.WithTimeout(ctx, provider.Timeout)
	defer cancel()
	vectors, err := s.embedder.Embed(call, EmbedRequest{
		Provider: provider,
		Texts:    texts,
	})
	if err == nil && len(vectors) != len(texts) {
		err = fmt.Errorf(
			"embedding response contains %d vectors for %d passages",
			len(vectors),
			len(texts),
		)
	}
	s.recordProvider(ctx, g, true, err)
	return vectors, err
}

// buildEmbeddingRows combines cached and freshly computed vectors in batch order.
func buildEmbeddingRows(
	batch []Chunk,
	cached map[string][]float32,
	vectors [][]float32,
	slots []int,
) []ChunkEmbedding {
	rows := make([]ChunkEmbedding, 0, len(batch))
	for i := range batch {
		chunk := &batch[i]
		vec := cached[chunk.ContentHash]
		if slot := slots[i]; slot >= 0 {
			vec = vectors[slot]
		}
		rows = append(rows, ChunkEmbedding{
			ChunkID:     chunk.ID,
			ContentHash: chunk.ContentHash,
			Vector:      vec,
		})
	}
	return rows
}

// uniqueContentHashes collects distinct non-empty passage hashes in batch order.
func uniqueContentHashes(batch []Chunk) []string {
	var hashes []string
	seen := make(map[string]struct{}, len(batch))
	for i := range batch {
		hash := batch[i].ContentHash
		if hash == "" {
			continue
		}
		if _, ok := seen[hash]; ok {
			continue
		}
		seen[hash] = struct{}{}
		hashes = append(hashes, hash)
	}
	return hashes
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
