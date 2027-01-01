package workbench

import (
	"cmp"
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
		return s.bindings.TaskMentionDirectory(ctx, target.TaskID)
	}
	origins, i, err := s.bindings.SelectReviewOrigins(ctx, target.TaskID, target.SessionID)
	if err != nil {
		return "", err
	}
	return origins[i].PhysicalCWD, nil
}

// Checkouts assembles task navigation independently of comparisons.
func (s *Reviewer) Checkouts(ctx context.Context, task string) (web.TaskCheckouts, error) {
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	origins, _, err := s.bindings.SelectReviewOrigins(ctx, task, mo.None[string]())
	if err != nil {
		return web.TaskCheckouts{}, err
	}
	known := make(map[string]reviewCheckout)
	root := s.reviewWorkspace(ctx, origins[0], known)
	roster := web.TaskCheckouts{
		RootBranch:      root.Branch,
		RootPath:        root.Root.OrElse(root.PhysicalCWD),
		InitialGitError: origins[0].InitialGitError,
		Workspaces:      []web.ReviewWorkspace{root.ReviewWorkspace},
	}
	anchor, anchorErr := s.bindings.ResolveTaskAnchor(ctx, origins)
	common := mo.Some(anchor.GitCommonDir)
	if anchorErr != nil {
		// Only expected absence permits a roster limited to recorded disclosures.
		if !errors.Is(anchorErr, checkout.ErrUnknownDirectory) && !errors.Is(anchorErr, checkout.ErrMissingDirectory) &&
			!errors.Is(anchorErr, checkout.ErrNotRepository) &&
			!errors.Is(anchorErr, workspace.ErrNoWorkingDirectory) && !errors.Is(anchorErr, checkout.ErrStale) {
			return web.TaskCheckouts{}, anchorErr
		}
		common = origins[0].GitCommonDir
	}
	if common.IsNone() {
		return roster, ctx.Err()
	}
	live, err := s.appendMembers(ctx, &roster, origins[1:], known, common, anchorErr == nil)
	if err != nil {
		return web.TaskCheckouts{}, err
	}
	if anchorErr != nil {
		return roster, ctx.Err()
	}
	siblings, err := s.bindings.ListTaskLiveWorktrees(ctx, anchor)
	if err != nil {
		return web.TaskCheckouts{}, err
	}
	roster.Workspaces = appendAlternates(roster.Workspaces, siblings, live)
	return roster, nil
}

// appendMembers preserves chronological selectors and returns roots claimed by task navigation.
func (s *Reviewer) appendMembers(
	ctx context.Context,
	roster *web.TaskCheckouts,
	origins []ReviewOrigin,
	known map[string]reviewCheckout,
	common mo.Option[string],
	anchored bool,
) (map[string]int, error) {
	root := roster.Workspaces[0]
	live, removed := map[string]int{}, map[string]int{}
	if path, ok := root.Root.Get(); ok {
		live[path] = 0
	}
	for _, origin := range origins {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		member := s.reviewWorkspace(ctx, origin, known)
		path, group := member.Root.OrEmpty(), live
		if member.Removed {
			if origin.GitCommonDir != common {
				continue
			}
			path, group = member.PhysicalCWD, removed
		} else if !anchored || !member.isSibling(root.Root, common) {
			continue
		}
		index, exists := group[path]
		if !exists && !member.Removed {
			guarded, err := s.bindings.CheckoutGuarded(ctx, path)
			if err != nil {
				return nil, err
			}
			if guarded {
				continue
			}
		}
		if !exists {
			index = len(roster.Workspaces)
			group[path] = index
			roster.Workspaces = append(roster.Workspaces, member.ReviewWorkspace)
		}
		row := &roster.Workspaces[index]
		row.SessionIDs = append(row.SessionIDs, origin.SessionID.OrEmpty())
	}
	return live, nil
}

// appendAlternates puts named branches before detached heads after member grouping.
func appendAlternates(rows []web.ReviewWorkspace, siblings []LiveWorktree, seen map[string]int) []web.ReviewWorkspace {
	slices.SortFunc(siblings, func(a, b LiveWorktree) int {
		if a.Info.Detached != b.Info.Detached {
			if a.Info.Detached {
				return 1
			}
			return -1
		}
		return cmp.Or(
			cmp.Compare(a.Info.Branch.OrEmpty(), b.Info.Branch.OrEmpty()),
			cmp.Compare(a.PhysicalPath, b.PhysicalPath),
		)
	})
	for _, tree := range siblings {
		if _, ok := seen[tree.PhysicalPath]; ok {
			continue
		}
		rows = append(rows, web.ReviewWorkspace{
			PhysicalCWD:  tree.PhysicalPath,
			SessionIDs:   nil,
			Root:         mo.Some(tree.PhysicalPath),
			WorktreePath: mo.Some(tree.PhysicalPath),
			IsMain:       mo.Some(!tree.Info.IsLinked),
			Branch:       tree.Info.Branch,
			Removed:      false,
			Err:          nil,
		})
	}
	return rows
}

// Changes compares only the selected checkout.
func (s *Reviewer) Changes(
	ctx context.Context,
	target web.ReviewTarget,
	base, commit mo.Option[string],
) (web.Changes, error) {
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	if target.Kind == web.TargetKindProject || target.WorktreePath.IsSome() {
		return s.resolvedChanges(ctx, target, base, commit)
	}
	origins, i, err := s.bindings.SelectReviewOrigins(ctx, target.TaskID, target.SessionID)
	if err != nil {
		return web.Changes{}, err
	}
	selected := s.reviewWorkspace(ctx, origins[i], make(map[string]reviewCheckout))
	result := web.Changes{
		HostUser:        s.hostUser,
		Status:          checkout.Status{},
		InitialGitError: origins[i].InitialGitError,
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

// isSibling requires live linked metadata from the same repository but not the chat checkout.
func (w reviewCheckout) isSibling(root, common mo.Option[string]) bool {
	return w.inspectErr == nil && w.info.IsLinked && w.info.GitCommonDir == common && w.Root != root &&
		workspace.ContainsPath(w.Root.OrEmpty(), w.PhysicalCWD)
}

// reviewWorkspace observes the review root under the same authorization used by Diff.
func (s *Reviewer) reviewWorkspace(
	ctx context.Context,
	origin ReviewOrigin,
	known map[string]reviewCheckout,
) reviewCheckout {
	w, found := known[origin.PhysicalCWD]
	if !found {
		root, err := s.bindings.ReviewWorktree(ctx, origin.PhysicalCWD)
		w.ReviewWorkspace = web.ReviewWorkspace{
			SessionIDs:   nil,
			WorktreePath: mo.None[string](),
			IsMain:       mo.None[bool](),
			PhysicalCWD:  origin.PhysicalCWD,
			Root:         mo.EmptyableToOption(root),
			Branch:       mo.None[string](),
			Removed:      errors.Is(err, checkout.ErrMissingDirectory),
			Err:          err,
		}
		if err == nil {
			w.info, w.inspectErr = s.bindings.InspectReviewCheckout(ctx, root)
			if w.inspectErr == nil {
				w.Branch = w.info.Branch
				w.IsMain = mo.Some(!w.info.IsLinked)
			}
		}
		known[origin.PhysicalCWD] = w
	}

	return w
}
