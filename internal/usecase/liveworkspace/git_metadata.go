package liveworkspace

import (
	"context"
	"strconv"
	"sync/atomic"
)

// metadataCycle shares immutable bindings until the observed checkout changes or loses its last interest.
type metadataCycle struct {
	// projection isolates reads queued for different dirty generations.
	projection string
	// bindings is published only on successful discovery; failures remain retryable.
	bindings atomic.Pointer[[]WatchBinding]
}

// newMetadataCycle gives a checkout's current reconciliation its own scheduler projection.
func (s *Service) newMetadataCycle() *metadataCycle {
	return &metadataCycle{
		projection: gitMetadataProjection + ":" + strconv.FormatUint(s.scheduler.sequence.Add(1), 10),
		bindings:   atomic.Pointer[[]WatchBinding]{},
	}
}

// resolveGitMetadata shares physical discovery after each caller's distinct owner authorization.
func (s *Service) resolveGitMetadata(ctx context.Context, root string) ([]WatchBinding, error) {
	s.mu.Lock()
	var cycle *metadataCycle
	if batch := s.gitBatches[root]; batch != nil {
		cycle = batch.metadata
	}
	s.mu.Unlock()

	projection := gitMetadataProjection
	if cycle != nil {
		projection = cycle.projection
		if bindings := cycle.bindings.Load(); bindings != nil {
			return *bindings, ctx.Err()
		}
	}
	result, err := s.scheduler.run(ctx, gitJobKey{
		root:       root,
		projection: projection,
	}, func(job context.Context) (any, error) {
		return s.discoverGitMetadata(job, root, cycle)
	})
	bindings, _ := result.([]WatchBinding)
	return bindings, err
}

// discoverGitMetadata checks the snapshot again after queue admission, since a prior worker may have finished.
func (s *Service) discoverGitMetadata(ctx context.Context, root string, cycle *metadataCycle) ([]WatchBinding, error) {
	if cycle != nil {
		if bindings := cycle.bindings.Load(); bindings != nil {
			return *bindings, nil
		}
	}
	bindings, err := s.git.ResolveGitWatch(ctx, root)
	if err == nil && ctx.Err() == nil && cycle != nil {
		cycle.bindings.Store(&bindings)
	}
	return bindings, err
}
