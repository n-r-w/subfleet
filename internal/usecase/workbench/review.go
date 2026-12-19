package workbench

import (
	"context"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	checkout "github.com/n-r-w/subfleet/internal/domain/review"
)

// Bounds and timeout for read-only review queries.
const (
	maxMentions   = 100
	reviewTimeout = 10 * time.Second
)

// resolve loads review origins for the task and locates the index matching target.SessionID.
func (s *Reviewer) resolve(ctx context.Context, target web.ReviewTarget) ([]ReviewOrigin, int, error) {
	origins, err := s.origins.ReviewDirectories(ctx, target.TaskID)
	if err != nil {
		return nil, 0, err
	}
	if len(origins) == 0 {
		return nil, 0, web.ErrUnknownTask
	}
	index := slices.IndexFunc(origins, func(o ReviewOrigin) bool { return o.SessionID == target.SessionID })
	if index < 0 {
		return nil, 0, web.ErrUnknownSession
	}
	return origins, index, nil
}

// Mentions searches only inside the actual session directory.
func (s *Reviewer) Mentions(ctx context.Context, target web.ReviewTarget, query string) (web.Mentions, error) {
	origins, i, err := s.resolve(ctx, target)
	if err != nil {
		return web.Mentions{}, err
	}
	paths, more, err := s.files.Search(ctx, origins[i].PhysicalCWD, query, maxMentions)
	return web.Mentions{
		Paths:     paths,
		Truncated: more,
	}, err
}

// Changes compares only the selected checkout. Other locations can fail independently.
func (s *Reviewer) Changes(ctx context.Context, target web.ReviewTarget) (web.Changes, error) {
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	origins, i, err := s.resolve(ctx, target)
	if err != nil {
		return web.Changes{}, err
	}
	var result web.Changes
	result.InitialGitError = origins[i].InitialGitError
	known := make(map[string]web.ReviewWorkspace)
	counts := make(map[string]int)
	for _, origin := range origins {
		if ctx.Err() != nil {
			return web.Changes{}, ctx.Err()
		}
		w, ok := known[origin.PhysicalCWD]
		if !ok {
			root, lookupErr := s.files.Worktree(ctx, origin.PhysicalCWD)
			w = web.ReviewWorkspace{
				SessionID:   origin.SessionID,
				PhysicalCWD: origin.PhysicalCWD,
				Root:        mo.EmptyableToOption(root),
				Shared:      false,
				Err:         lookupErr,
			}
			known[origin.PhysicalCWD] = w
		}
		w.SessionID = origin.SessionID
		if root, found := w.Root.Get(); found {
			counts[root]++
		}
		result.Workspaces = append(result.Workspaces, w)
	}
	for j, w := range result.Workspaces {
		result.Workspaces[j].Shared = counts[w.Root.OrEmpty()] > 1
	}
	selected := result.Workspaces[i]
	if selected.Err != nil {
		return result, selected.Err
	}
	result.Status, err = s.files.Status(ctx, selected.Root.OrEmpty())
	return result, err
}

// Diff treats the supplied checkout as a precondition, never as authority to read a path.
func (s *Reviewer) Diff(
	ctx context.Context,
	target web.ReviewTarget,
	expectedRoot, path string,
) (checkout.Diff, error) {
	origins, i, err := s.resolve(ctx, target)
	if err != nil {
		return checkout.Diff{}, err
	}
	root, err := s.files.Worktree(ctx, origins[i].PhysicalCWD)
	if err != nil {
		return checkout.Diff{}, err
	}
	if root != expectedRoot {
		return checkout.Diff{}, checkout.ErrStale
	}
	return s.files.Patch(ctx, root, path)
}
