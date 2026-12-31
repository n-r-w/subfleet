package memory

import (
	"context"
	"log/slog"
	"math"
	"time"

	"github.com/n-r-w/subfleet/internal/controller/web"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// ETA thresholds suppress noisy estimates during warmup, rebuilds, or provider errors.
const (
	rebuildETAMinDone    = 10
	rebuildETAMinElapsed = 3 * time.Second
	embedETAMinSamples   = 2
	embedETASmoothing    = 0.3
	maxETASeconds        = 365 * 24 * 3600
)

// diagnostics contains mutable operational status protected by fenceMu.
type diagnostics struct {
	embeddingErr   error     // Latest embeddings error for the active configuration.
	rerankerErr    error     // Latest reranking error for the active configuration.
	storageErr     error     // Most recent derived-store failure.
	rebuilding     bool      // Whether a rebuild has been admitted.
	done           int       // Conversations processed by the active or last rebuild.
	total          int       // Conversations selected for rebuild.
	rebuildStarted time.Time // When the active rebuild began processing conversations.
	embedRate      float64   // Smoothed passages-per-second throughput for background embedding.
	embedSamples   int       // Successful embedding batches observed since the last reset.
}

// resetEmbeddingThroughput clears background embedding speed samples before warmup restarts.
func (d *diagnostics) resetEmbeddingThroughput() {
	d.embedRate = 0
	d.embedSamples = 0
}

// rebuildETASeconds estimates remaining rebuild time once enough conversations and elapsed time have accrued.
func (d diagnostics) rebuildETASeconds(now time.Time) mo.Option[int64] {
	if !d.rebuilding || d.done < rebuildETAMinDone || d.total <= d.done || d.rebuildStarted.IsZero() {
		return mo.None[int64]()
	}
	elapsed := now.Sub(d.rebuildStarted)
	if elapsed < rebuildETAMinElapsed {
		return mo.None[int64]()
	}
	return etaSeconds(float64(d.total-d.done), float64(d.done)/elapsed.Seconds())
}

// embeddingsETASeconds estimates remaining background embedding time only after rebuild settles.
func (d diagnostics) embeddingsETASeconds(pending int) mo.Option[int64] {
	if d.rebuilding || pending <= 0 || d.embeddingErr != nil ||
		d.embedSamples < embedETAMinSamples || d.embedRate <= 0 {
		return mo.None[int64]()
	}
	return etaSeconds(float64(pending), d.embedRate)
}

// etaSeconds converts remaining work and positive throughput into a bounded whole-second estimate.
func etaSeconds(remaining, rate float64) mo.Option[int64] {
	if remaining <= 0 || rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		return mo.None[int64]()
	}
	seconds := math.Round(remaining / rate)
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds > maxETASeconds {
		return mo.None[int64]()
	}
	return mo.Some(max(int64(1), int64(seconds)))
}

// Status returns availability without storage access in summary mode.
func (s *Service) Status(
	ctx context.Context,
	summaryOnly bool,
	projectKey mo.Option[string],
) (web.StatusSnapshot, error) {
	s.fenceMu.Lock()
	g, d := s.current, s.diagnostics
	_, queued := s.projects[projectKey.OrEmpty()]
	s.fenceMu.Unlock()
	if summaryOnly {
		return web.StatusSnapshot{
			Enabled:         g.cfg.Enabled,
			InteractiveMode: "",
			Embeddings:      web.ProviderStatus{},
			Reranker:        web.ProviderStatus{},
			Index:           web.IndexStatus{},
			Project:         mo.None[web.ProjectStatus](),
		}, nil
	}
	embeddings := providerStatus(
		g.cfg.Enabled && g.cfg.Embeddings.IsSome(),
		g.cfg.Embeddings.OrEmpty().Model,
		d.embeddingErr,
	)
	reranker := providerStatus(g.cfg.Enabled && g.cfg.Reranker.IsSome(), g.cfg.Reranker.OrEmpty().Model, d.rerankerErr)
	count, err := s.store.StatusCounts(ctx, mo.None[string](), g.fingerprint)
	now := time.Now()
	index := web.IndexStatus{
		ChunksTotal:          count.Chunks,
		EmbeddingsPending:    count.EmbeddingsPending,
		Rebuilding:           d.rebuilding,
		RebuildDone:          d.done,
		RebuildTotal:         d.total,
		RebuildETASeconds:    d.rebuildETASeconds(now),
		EmbeddingsETASeconds: d.embeddingsETASeconds(count.EmbeddingsPending),
		StorageError:         errorText(firstError(err, s.store.StorageError(), d.storageErr)),
	}
	out := web.StatusSnapshot{
		Enabled:         g.cfg.Enabled,
		InteractiveMode: retrievalMode(g, d.embeddingErr),
		Embeddings:      embeddings,
		Reranker:        reranker,
		Index:           index,
		Project:         mo.None[web.ProjectStatus](),
	}
	if key, ok := projectKey.Get(); ok {
		durable, readErr := s.history.ResolveProjectCounts(ctx, key)
		if readErr != nil {
			return out, readErr
		}
		// Project status reports only chunk volume, so skip per-project pending-embedding scans.
		derived, readErr := s.store.StatusCounts(ctx, projectKey, "")
		if readErr != nil && out.Index.StorageError.IsNone() {
			out.Index.StorageError = mo.Some(readErr.Error())
		}
		out.Project = mo.Some(web.ProjectStatus{
			Excluded:           durable.Excluded,
			IndexingQueued:     queued,
			ChunksCount:        derived.Chunks,
			ChatsCount:         durable.ChatsCount,
			ArchivedChatsCount: durable.ArchivedChatsCount,
		})
	}
	return out, nil
}

// retrievalMode turns active configuration and provider health into an interactive mode.
func retrievalMode(g generation, providerErr error) memory.RetrievalMode {
	switch {
	case !g.cfg.Enabled:
		return memory.ModeDisabled
	case g.fingerprint == "":
		return memory.ModeFullText
	case providerErr != nil:
		return memory.ModeFullTextFallback
	default:
		return memory.ModeHybrid
	}
}

// providerStatus describes configured provider readiness and its last diagnostic.
func providerStatus(enabled bool, model string, err error) web.ProviderStatus {
	if !enabled {
		return web.ProviderStatus{
			Status: memory.ProviderDisabled,
			Model:  mo.None[string](),
			Error:  mo.None[string](),
		}
	}
	status := memory.ProviderHealthy
	if err != nil {
		status = memory.ProviderUnavailable
	}
	return web.ProviderStatus{
		Status: status,
		Model:  mo.Some(model),
		Error:  errorText(err),
	}
}

// errorText preserves an original error for the operator.
func errorText(err error) mo.Option[string] {
	if err == nil {
		return mo.None[string]()
	}
	return mo.Some(err.Error())
}

// firstError selects the first available diagnostic in priority order.
func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// recordStorage records a failed derived operation without affecting durable caller writes.
func (s *Service) recordStorage(ctx context.Context, err error) {
	if err == nil {
		return
	}
	s.fenceMu.Lock()
	s.diagnostics.storageErr = err
	s.fenceMu.Unlock()
	slog.ErrorContext(ctx, "memory index operation failed", "error", err)
}

// recordProvider publishes current-generation provider health without leaking stale generation state.
func (s *Service) recordProvider(ctx context.Context, g generation, embedding bool, err error) {
	s.fenceMu.Lock()
	if s.current.epoch != g.epoch || s.current.revision != g.revision || g.ctx.Err() != nil {
		s.fenceMu.Unlock()
		return
	}
	if embedding {
		s.diagnostics.embeddingErr = err
		if err != nil {
			s.diagnostics.resetEmbeddingThroughput()
		}
	} else {
		s.diagnostics.rerankerErr = err
	}
	s.fenceMu.Unlock()
	if err != nil {
		slog.WarnContext(ctx, "memory provider request failed", "embeddings", embedding, "error", err)
	}
}

// recordEmbeddingBatch updates smoothed background embedding throughput for the active generation.
func (s *Service) recordEmbeddingBatch(g generation, count int, elapsed time.Duration) {
	if count <= 0 || elapsed <= 0 {
		return
	}
	rate := float64(count) / elapsed.Seconds()
	if math.IsNaN(rate) || math.IsInf(rate, 0) || rate <= 0 {
		return
	}
	s.fenceMu.Lock()
	defer s.fenceMu.Unlock()
	if s.current.epoch != g.epoch || s.current.revision != g.revision || g.ctx.Err() != nil ||
		s.diagnostics.rebuilding {
		return
	}
	if s.diagnostics.embedSamples == 0 {
		s.diagnostics.embedRate = rate
	} else {
		s.diagnostics.embedRate = embedETASmoothing*rate + (1-embedETASmoothing)*s.diagnostics.embedRate
	}
	s.diagnostics.embedSamples++
}
