package memory

import (
	"context"
	"log/slog"

	"github.com/n-r-w/subfleet/internal/controller/web"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// diagnostics contains mutable operational status protected by fenceMu.
type diagnostics struct {
	embeddingErr error // Latest embeddings error for the active configuration.
	rerankerErr  error // Latest reranking error for the active configuration.
	storageErr   error // Most recent derived-store failure.
	rebuilding   bool  // Whether a rebuild has been admitted.
	done         int   // Conversations processed by the active or last rebuild.
	total        int   // Conversations selected for rebuild.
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
	index := web.IndexStatus{
		ChunksTotal:       count.Chunks,
		EmbeddingsPending: count.EmbeddingsPending,
		Rebuilding:        d.rebuilding,
		RebuildDone:       d.done,
		RebuildTotal:      d.total,
		StorageError:      errorText(firstError(err, s.store.StorageError(), d.storageErr)),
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
		derived, readErr := s.store.StatusCounts(ctx, projectKey, g.fingerprint)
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

// recordProvider publishes current-generation results and reports recovery from an earlier failure.
func (s *Service) recordProvider(ctx context.Context, g generation, embedding bool, err error) bool {
	s.fenceMu.Lock()
	if s.current.epoch != g.epoch || s.current.revision != g.revision || g.ctx.Err() != nil {
		s.fenceMu.Unlock()
		return false
	}
	var previous error
	if embedding {
		previous, s.diagnostics.embeddingErr = s.diagnostics.embeddingErr, err
	} else {
		previous, s.diagnostics.rerankerErr = s.diagnostics.rerankerErr, err
	}
	s.fenceMu.Unlock()
	if err != nil {
		slog.WarnContext(ctx, "memory provider request failed", "embeddings", embedding, "error", err)
	}
	return err == nil && previous != nil
}
