package workbench

import (
	"context"
	"errors"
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

// Mentions uses the registered task directory unless an explicit member was selected.
func (s *Reviewer) Mentions(ctx context.Context, target web.ReviewTarget, query string) (web.Mentions, error) {
	cwd, err := s.mentionDirectory(ctx, target)
	if err != nil {
		return web.Mentions{}, err
	}
	matches, err := s.files.Search(ctx, cwd, query, maxMentions)
	if err != nil {
		return web.Mentions{}, err
	}
	items := make([]web.MentionItem, 0, len(matches.Entries))
	for _, entry := range matches.Entries {
		kind := web.FileEntryFile
		if entry.IsDir {
			kind = web.FileEntryDir
		}
		items = append(items, web.MentionItem{
			AbsPath: entry.AbsPath,
			NavPath: entry.NavPath,
			Name:    entry.Name,
			Parent:  entry.Parent,
			Kind:    kind,
		})
	}
	return web.Mentions{
		BasePath:  cwd,
		Items:     items,
		Truncated: matches.Truncated,
	}, nil
}

// mentionDirectory preserves explicit member lookup and verifies registered task-only origins.
func (s *Reviewer) mentionDirectory(ctx context.Context, target web.ReviewTarget) (string, error) {
	if target.SessionID.IsNone() {
		return s.tasks.ResolveTaskDirectory(ctx, target.TaskID)
	}
	origins, i, err := s.resolve(ctx, target)
	if err != nil {
		return "", err
	}
	return origins[i].PhysicalCWD, nil
}

// Changes compares only the selected checkout. Other locations can fail independently.
func (s *Reviewer) Changes(ctx context.Context, target web.ReviewTarget) (web.Changes, error) {
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	origins, i, err := s.resolve(ctx, target)
	if err != nil {
		return web.Changes{}, err
	}
	selectedOrigin := origins[i]
	known := make(map[string]reviewCheckout)
	selected := s.reviewWorkspace(ctx, selectedOrigin, known)
	root := s.reviewWorkspace(ctx, origins[0], known)
	result := web.Changes{
		Status:          checkout.Status{},
		Workspaces:      nil,
		InitialGitError: selectedOrigin.InitialGitError,
		RootBranch:      root.Branch,
		RootPath:        root.Root.OrElse(root.PhysicalCWD),
	}
	result.Workspaces = s.displayWorkspaces(ctx, origins, i, root, known)
	if selected.Err != nil {
		return result, selected.Err
	}
	result.Status, err = s.files.Status(ctx, selected.Root.OrEmpty())
	return result, err
}

// reviewCheckout keeps live Git identity local to the navigation projection.
type reviewCheckout struct {
	web.ReviewWorkspace                   // Display data for one authorized origin.
	commonDir           mo.Option[string] // Canonical Git metadata directory shared by worktrees.
	linked              bool              // Whether Git identifies this checkout as a linked worktree.
}

// reviewWorkspace observes the review root under the same authorization used by Diff.
func (s *Reviewer) reviewWorkspace(
	ctx context.Context,
	origin ReviewOrigin,
	known map[string]reviewCheckout,
) reviewCheckout {
	w, found := known[origin.PhysicalCWD]
	if !found {
		root, err := s.files.Worktree(ctx, origin.PhysicalCWD)
		w.ReviewWorkspace = web.ReviewWorkspace{
			SessionID:    origin.SessionID,
			PhysicalCWD:  origin.PhysicalCWD,
			Root:         mo.EmptyableToOption(root),
			Branch:       mo.None[string](),
			Shared:       false,
			SessionCount: 0,
			Removed:      errors.Is(err, checkout.ErrMissingDirectory),
			Err:          err,
		}
		if err == nil {
			if info, inspectErr := s.checkout.InspectCheckout(ctx, root); inspectErr == nil {
				w.Branch = info.Branch
				w.commonDir = info.GitCommonDir
				w.linked = info.IsLinked
			}
		}
		known[origin.PhysicalCWD] = w
	}
	w.SessionID = origin.SessionID
	return w
}

// displayWorkspaces collapses navigation rows, not the authorized origins or their selection.
func (s *Reviewer) displayWorkspaces(
	ctx context.Context,
	origins []ReviewOrigin,
	selected int,
	root reviewCheckout,
	known map[string]reviewCheckout,
) []web.ReviewWorkspace {
	rows := []web.ReviewWorkspace{root.ReviewWorkspace}
	if root.commonDir.IsNone() {
		return rows
	}
	live, removed := make(map[string]int), make(map[string]int)
	for i := 1; i < len(origins) && ctx.Err() == nil; i++ {
		candidate := s.reviewWorkspace(ctx, origins[i], known)
		w := candidate.ReviewWorkspace
		path, group := w.Root.OrEmpty(), live
		if w.Removed {
			// Missing directories have only their launch-time repository identity.
			if origins[i].GitCommonDir != root.commonDir {
				continue
			}
			path, group = w.PhysicalCWD, removed
		} else if !candidate.linked || candidate.commonDir != root.commonDir || w.Root == root.Root {
			continue
		}
		if index, found := group[path]; found {
			count := rows[index].SessionCount + 1
			if i == selected {
				rows[index] = w
			}
			rows[index].SessionCount = count
			rows[index].Shared = true
			continue
		}
		group[path] = len(rows)
		w.SessionCount = 1
		rows = append(rows, w)
	}
	return rows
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
