package workbench

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	checkout "github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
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
		dir, err := s.tasks.ResolveTaskDirectory(ctx, target.TaskID)
		return dir, reviewCheckoutError(err)
	}
	origins, i, err := s.resolve(ctx, target)
	if err != nil {
		return "", err
	}
	return origins[i].PhysicalCWD, nil
}

// Changes compares only the selected checkout. Other locations can fail independently.
func (s *Reviewer) Changes(
	ctx context.Context,
	target web.ReviewTarget,
	base, commit mo.Option[string], selectedOnly bool,
) (web.Changes, error) {
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	if target.Kind == web.TargetKindProject {
		return s.projectChanges(ctx, target, base, commit)
	}
	origins, i, err := s.resolve(ctx, target)
	if err != nil {
		return web.Changes{}, err
	}
	selectedOrigin := origins[i]
	known := make(map[string]reviewCheckout)
	selected := s.reviewWorkspace(ctx, selectedOrigin, known)
	root := selected
	rows := []web.ReviewWorkspace{selected.ReviewWorkspace}
	if !selectedOnly {
		root = s.reviewWorkspace(ctx, origins[0], known)
		rows = s.displayWorkspaces(ctx, origins, i, root, known)
	}
	result := web.Changes{
		HostUser:        s.hostUser,
		Status:          checkout.Status{},
		Workspaces:      rows,
		InitialGitError: selectedOrigin.InitialGitError,
		RootBranch:      root.Branch,
		RootPath:        root.Root.OrElse(root.PhysicalCWD),
		ProjectKey:      mo.None[string](),
		GitState:        mo.None[gitops.CheckoutState](),
		Committed:       mo.None[gitops.CommittedChanges](),
		RecentCommits:   mo.None[[]gitops.CommitSummary](),
		SelectedCommit:  mo.None[gitops.CommitDetail](),
	}
	if selected.Err != nil {
		return result, selected.Err
	}
	result.Status, err = s.files.Status(ctx, selected.Root.OrEmpty())
	if err == nil {
		s.readTaskHistory(ctx, &result, selected, base, commit)
	}
	return result, err
}

// reviewCheckout keeps live Git identity local to the navigation projection.
type reviewCheckout struct {
	web.ReviewWorkspace                        // Display data for one authorized origin.
	info                workspace.CheckoutInfo // Live Git identity for binding and navigation.
	inspectErr          error                  // Why live Git metadata could not be observed.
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
			w.info, w.inspectErr = s.inspectReviewCheckout(ctx, root)
			w.Branch = w.info.Branch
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
	if root.info.GitCommonDir.IsNone() {
		return rows
	}
	live, removed := make(map[string]int), make(map[string]int)
	for i := 1; i < len(origins) && ctx.Err() == nil; i++ {
		candidate := s.reviewWorkspace(ctx, origins[i], known)
		w := candidate.ReviewWorkspace
		path, group := w.Root.OrEmpty(), live
		if w.Removed {
			// Missing directories have only their launch-time repository identity.
			if origins[i].GitCommonDir != root.info.GitCommonDir {
				continue
			}
			path, group = w.PhysicalCWD, removed
		} else if !candidate.info.IsLinked || candidate.info.GitCommonDir != root.info.GitCommonDir || w.Root == root.Root {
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
