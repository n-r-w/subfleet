package memory

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// Index notifications coalesce over a short interval; errors leave work queued for retry.
const (
	indexDebounce = 250 * time.Millisecond
	indexRetry    = time.Second
)

// indexLoop drains durable changes without keeping an activity stream or database snapshot open.
func (s *Service) indexLoop(ctx context.Context) {
	var source <-chan struct{}
	if s.changes != nil {
		source = s.changes.MemoryWake()
	}
	dirty := make(map[string]struct{})
	var progress indexProgress
	var retry <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-source:
			if !waitFor(ctx, indexDebounce) {
				return
			}
			ids, full := s.changes.DrainDirtyMemory()
			for _, id := range ids {
				dirty[id] = struct{}{}
			}
			if full {
				s.requestScan()
			}
		case <-s.indexWake:
		case <-retry:
		}
		g := s.snapshot()
		if !g.cfg.Enabled {
			clear(dirty)
			retry = nil
			continue
		}
		err := s.indexPass(ctx, g, dirty, &progress)
		switch {
		case err == nil:
			retry = nil
		case errors.Is(err, context.Canceled):
			retry = time.After(indexDebounce)
		default:
			s.recordStorage(ctx, err)
			retry = time.After(indexRetry)
		}
	}
}

// requestScan preserves a coalesced full-scan request until a pass claims it.
func (s *Service) requestScan() {
	s.fenceMu.Lock()
	s.fullScan = true
	s.fenceMu.Unlock()
}

// indexPass reconciles derived identities before replacing changed conversation suffixes.
func (s *Service) indexPass(
	ctx context.Context,
	g generation,
	dirty map[string]struct{},
	progress *indexProgress,
) error {
	s.fenceMu.Lock()
	if s.diagnostics.rebuilding || s.current.epoch != g.epoch {
		s.fenceMu.Unlock()
		return context.Canceled
	}
	reconcile := s.fullScan
	s.fullScan = false
	projects := make(map[string]struct{}, len(s.projects))
	for key := range s.projects {
		projects[key] = struct{}{}
	}
	s.fenceMu.Unlock()
	err := s.runIndexPass(ctx, g, dirty, reconcile, projects, progress)
	if err != nil && reconcile {
		s.requestScan()
	}
	if err != nil {
		return err
	}
	s.fenceMu.Lock()
	if s.current.epoch == g.epoch {
		for key := range projects {
			delete(s.projects, key)
		}
	}
	s.fenceMu.Unlock()
	clear(dirty)
	wake(s.embedWake)
	return nil
}

// runIndexPass selects authoritative candidates and retains their prior watermarks.
func (s *Service) runIndexPass(
	ctx context.Context,
	g generation,
	dirty map[string]struct{},
	reconcile bool,
	projects map[string]struct{},
	progress *indexProgress,
) error {
	if !reconcile && len(dirty) == 0 && len(projects) == 0 {
		return nil
	}
	ctx, cancel := generationContext(ctx, g)
	defer cancel()
	if err := s.refreshIndexProgress(ctx, g, reconcile, progress); err != nil {
		return err
	}
	ids := make([]string, 0, len(dirty))
	for id := range dirty {
		ids = append(ids, id)
	}
	candidates, err := s.history.ListDirtyCandidates(ctx, ids, reconcile || len(projects) != 0)
	if err != nil {
		return err
	}
	for _, candidate := range candidates {
		if !reconcile && len(dirty) == 0 {
			if _, requested := projects[candidate.ProjectKey]; !requested {
				continue
			}
		}
		next, indexErr := s.indexConversation(ctx, g, candidate, progress.positions[candidate.Key])
		if indexErr != nil {
			return indexErr
		}
		progress.positions[candidate.Key] = next
	}
	return nil
}

// indexProgress caches durable watermarks for one uninterrupted index generation.
type indexProgress struct {
	epoch     uint64               // Fence epoch in which cached watermarks were read.
	positions map[string]Watermark // Last successfully persisted watermark per conversation.
}

// refreshIndexProgress reloads the durable index only for reconciliation or after a purge/rebuild fence.
func (s *Service) refreshIndexProgress(
	ctx context.Context,
	g generation,
	reconcile bool,
	progress *indexProgress,
) error {
	if !reconcile && progress.epoch == g.epoch && progress.positions != nil {
		return nil
	}
	if reconcile {
		if err := s.reconcileFingerprint(ctx, g); err != nil {
			return err
		}
	}
	indexed, err := s.store.ListIndexedConversations(ctx)
	if err != nil {
		return err
	}
	if reconcile {
		if purgeErr := s.removeOrphans(ctx, g, indexed); purgeErr != nil {
			return purgeErr
		}
	}
	progress.epoch, progress.positions = g.epoch, indexedWatermarks(indexed)
	return nil
}

// indexedWatermarks maps committed replacement boundaries by conversation key.
func indexedWatermarks(indexed []IndexedConversation) map[string]Watermark {
	watermarks := make(map[string]Watermark, len(indexed))
	for i := range indexed {
		item := &indexed[i]
		watermarks[item.Conversation.Key] = item.Watermark
	}
	return watermarks
}

// removeOrphans purges indexed roots that no longer exist or have opted out.
func (s *Service) removeOrphans(ctx context.Context, g generation, indexed []IndexedConversation) error {
	seen := make(map[string]struct{})
	var removed []string
	for i := range indexed {
		conversation := &indexed[i]
		id := conversation.Conversation.RootID
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		root, err := s.history.ResolveRootEligibility(ctx, id)
		if err != nil {
			return err
		}
		if root.IsNone() || root.OrEmpty().MemoryExcluded {
			removed = append(removed, id)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	return s.indexWrite(g, func() error { return s.store.DeleteByRoots(ctx, removed) })
}

// reconcileFingerprint invalidates vectors produced by an offline or live model change.
func (s *Service) reconcileFingerprint(ctx context.Context, g generation) error {
	return s.indexWrite(g, func() error {
		active, err := s.store.ActiveEmbeddingFingerprint(ctx)
		if err != nil || active == g.fingerprint {
			return err
		}
		if clearErr := s.store.ClearMismatchedEmbeddings(ctx, g.fingerprint); clearErr != nil {
			return clearErr
		}
		return s.store.SetActiveEmbeddingFingerprint(ctx, g.fingerprint)
	})
}

// readSettledReplacement returns the complete suffix superseding committed index rows.
func (s *Service) readSettledReplacement(
	ctx context.Context,
	c Conversation,
	after Watermark,
) (assembledHistory, int64, error) {
	history, err := s.readHistory(ctx, c, after, true)
	if err != nil {
		return assembledHistory{}, 0, err
	}
	// Replayed delegated independent rows can precede their associated prompt. When the
	// affected replay includes an unbound point, read its full context before replacing.
	if c.ParentID.IsSome() && after != (Watermark{}) && len(history.turns) != 0 && history.turns[0].number == 0 {
		history, err = s.readHistory(ctx, c, Watermark{}, true)
		if err != nil {
			return assembledHistory{}, 0, err
		}
	}

	first := int64(math.MaxInt64)
	if len(history.turns) != 0 {
		first = history.turns[0].number
	}

	return history, first, nil
}

// indexConversation replaces the complete affected turn range under the generation write fence.
func (s *Service) indexConversation(
	ctx context.Context,
	g generation,
	c Conversation,
	after Watermark,
) (Watermark, error) {
	history, first, err := s.readSettledReplacement(ctx, c, after)
	if errors.Is(err, memory.ErrTargetNotFound) {
		return after, nil
	}
	if err != nil {
		return after, err
	}
	if len(history.turns) == 0 && history.watermark == after {
		return after, nil
	}
	if err = s.checkRoot(ctx, g, c.RootID); errors.Is(err, memory.ErrScopeDenied) {
		return after, nil
	}
	if err != nil {
		return after, err
	}
	batch := ConversationChunks{
		Conversation: IndexedConversation{
			Conversation: c,
			Watermark:    history.watermark,
			UpdatedAt:    time.Now().UTC(),
		},
		FirstTurn: first,
		Chunks:    chunksFor(c, history.turns),
	}
	if writeErr := s.indexWrite(
		g,
		func() error { return s.store.UpsertConversationChunks(ctx, batch) },
	); writeErr != nil {
		return after, writeErr
	}
	return history.watermark, nil
}

// indexWrite admits derived mutations only while their generation still owns the index.
func (s *Service) indexWrite(g generation, write func() error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.snapshot().epoch != g.epoch || g.ctx.Err() != nil {
		return context.Canceled
	}
	return write()
}

// Rebuild admits one asynchronous replacement of the disposable index.
func (s *Service) Rebuild(ctx context.Context) error {
	s.fenceMu.Lock()
	defer s.fenceMu.Unlock()
	switch {
	case s.closed:
		return context.Canceled
	case !s.current.cfg.Enabled:
		return memory.ErrMemoryDisabled
	case s.diagnostics.rebuilding:
		return memory.ErrRebuildInProgress
	}
	g := s.advanceFence()
	s.diagnostics.rebuilding, s.diagnostics.done, s.diagnostics.total = true, 0, 0
	s.diagnostics.rebuildStarted = time.Now()
	s.diagnostics.resetEmbeddingThroughput()
	s.workers.Add(1)
	go s.runRebuild(context.WithoutCancel(ctx), g)
	return nil
}

// runRebuild recreates storage, then yields the write lock between conversation replacements.
func (s *Service) runRebuild(ctx context.Context, g generation) {
	defer s.workers.Done()
	defer func() {
		s.fenceMu.Lock()
		s.diagnostics.rebuilding = false
		s.diagnostics.rebuildStarted = time.Time{}
		s.fullScan = true
		s.fenceMu.Unlock()
		wake(s.indexWake)
		wake(s.embedWake)
	}()
	ctx, cancel := generationContext(ctx, g)
	defer cancel()
	err := s.rebuildIndex(ctx, g)
	if err != nil && !errors.Is(err, context.Canceled) {
		s.recordStorage(ctx, err)
	}
}

// rebuildIndex resets derived data and updates progress at each successful conversation.
func (s *Service) rebuildIndex(ctx context.Context, g generation) error {
	if err := s.indexWrite(g, func() error { return s.store.Recreate(ctx) }); err != nil {
		return err
	}
	if err := s.reconcileFingerprint(ctx, g); err != nil {
		return err
	}
	candidates, err := s.history.ListDirtyCandidates(ctx, nil, true)
	if err != nil {
		return err
	}
	s.fenceMu.Lock()
	s.diagnostics.storageErr = nil
	s.diagnostics.total = len(candidates)
	s.fenceMu.Unlock()
	for _, candidate := range candidates {
		if _, indexErr := s.indexConversation(ctx, g, candidate, Watermark{}); indexErr != nil {
			return indexErr
		}
		s.fenceMu.Lock()
		s.diagnostics.done++
		s.fenceMu.Unlock()
	}
	return nil
}

// waitFor is a cancellable delay for debounce and background-only retries.
func waitFor(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
