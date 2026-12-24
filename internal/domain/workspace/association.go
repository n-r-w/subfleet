package workspace

import "github.com/samber/mo"

// CheckoutIndex locates registrations by durable binding or live canonical root.
type CheckoutIndex struct {
	byID  map[string]Worktree // All registrations, including historical removals.
	ready map[string]Worktree // Ready registrations indexed by canonical path.
}

// NewCheckoutIndex indexes worktrees for association without filesystem access.
func NewCheckoutIndex(trees []Worktree) CheckoutIndex {
	index := CheckoutIndex{
		byID:  make(map[string]Worktree),
		ready: make(map[string]Worktree),
	}
	for i := range trees {
		tree := &trees[i]
		index.byID[tree.ID] = *tree
		if tree.Status == WorktreeStatusReady {
			index.ready[tree.Path] = *tree
		}
	}
	return index
}

// Associate preserves explicit bindings and only matches unbound origins to live checkouts.
func (index CheckoutIndex) Associate(p Project, cwd string, id mo.Option[string], observed CheckoutInfo) Association {
	if bound, ok := id.Get(); ok {
		tree, found := index.byID[bound]
		return Association{
			Tree:   mo.TupleToOption(tree, found),
			Main:   false,
			Linked: true,
		}
	}
	if observed.MissingOnDisk {
		inMain := cwd == p.RootPath || IsStrictlyInside(cwd, p.RootPath)
		return Association{
			Tree:   mo.None[Worktree](),
			Main:   inMain,
			Linked: p.IsGit() && !inMain,
		}
	}
	root := observed.Root
	if !p.IsGit() && root == "" {
		root = cwd
	}
	if root == p.RootPath {
		return Association{
			Tree:   mo.None[Worktree](),
			Main:   true,
			Linked: false,
		}
	}
	if tree, ok := index.ready[root]; ok && tree.ProjectKey == p.Key && observed.MatchesLinked(root, p.GitCommonDir) {
		return Association{
			Tree:   mo.Some(tree),
			Main:   false,
			Linked: true,
		}
	}
	linked := observed.IsLinked && observed.GitCommonDir == p.GitCommonDir
	return Association{
		Tree:   mo.None[Worktree](),
		Main:   false,
		Linked: linked,
	}
}

// Association expresses which checkout owns a task without changing its stored binding.
type Association struct {
	Tree   mo.Option[Worktree] // Associated registration, if any.
	Main   bool                // Whether the origin belongs to the main checkout.
	Linked bool                // Whether the origin belongs to a linked checkout.
}
