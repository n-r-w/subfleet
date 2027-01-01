//go:build integration

package projectdir

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/infra/fswatch"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// TestDecorateProjectFiles checks index and worktree folding in a Files directory below the real Git root.
func TestDecorateProjectFiles(t *testing.T) {
	t.Parallel()
	// Arrange tracked files with a rename and a staged delete followed by an untracked replacement.
	root := reviewDir(t)
	runGit(t, root, "init", "-b", "main")
	writeReviewFile(t, root, "docs/old.txt", "renamed content\n")
	writeReviewFile(t, root, "docs/deleted/file.txt", "original\n")
	writeReviewFile(t, root, ".gitignore", "*.tmp\n")
	runGit(t, root, "add", "--all")
	runGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "initial")
	runGit(t, root, "mv", "docs/old.txt", "docs/renamed.txt")
	runGit(t, root, "rm", "docs/deleted/file.txt")
	writeReviewFile(t, root, "docs/deleted/file.txt", "replacement\n")
	writeReviewFile(t, root, "docs/added.txt", "added\n")
	writeReviewFile(t, root, "docs/added-edited.txt", "added\n")
	runGit(t, root, "add", "docs/added.txt", "docs/added-edited.txt")
	writeReviewFile(t, root, "docs/added-edited.txt", "edited after staging\n")
	writeReviewFile(t, root, "docs/ignored/child.tmp", "ignored\n")
	browser := NewBrowser(hostfile.New(), root)

	// Act on a Files root below the repository and include both directories and files.
	result, err := browser.DecorateProjectFiles(t.Context(), filepath.Join(root, "docs"), []string{
		"added.txt", "added-edited.txt", "renamed.txt", "deleted", "deleted/file.txt", "ignored", "ignored/child.tmp",
	})

	// Assert the strongest marker, independent ignore state, and preserved deletion on the ancestor.
	require.NoError(t, err)
	require.Empty(t, result.Error)
	require.Equal(t, map[string]filebrowser.Decoration{
		"added.txt":         {Status: "A", FolderStatus: "", Ignored: false},
		"added-edited.txt":  {Status: "M", FolderStatus: "", Ignored: false},
		"renamed.txt":       {Status: "R", FolderStatus: "", Ignored: false},
		"deleted":           {Status: "", FolderStatus: "modified", Ignored: false},
		"deleted/file.txt":  {Status: "U", FolderStatus: "", Ignored: false},
		"ignored":           {Status: "", FolderStatus: "", Ignored: false},
		"ignored/child.tmp": {Status: "", FolderStatus: "", Ignored: true},
	}, result.Entries)
}

// TestGitWatchMetadataDistinguishesLinkedControls checks actual private and shared paths and a tracked exception.
func TestGitWatchMetadataDistinguishesLinkedControls(t *testing.T) {
	t.Parallel()
	// Arrange a linked worktree and an ignored rule which also matches a directory with a tracked child.
	parent := reviewDir(t)
	root, linked := filepath.Join(parent, "main"), filepath.Join(parent, "linked")
	require.NoError(t, os.Mkdir(root, 0o700))
	runGit(t, root, "init", "-b", "main")
	writeReviewFile(t, root, "dist/kept.txt", "tracked\n")
	writeReviewFile(t, root, "tracked.log", "tracked log\n")
	runGit(t, root, "add", "--all")
	runGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "initial")
	runGit(t, root, "worktree", "add", "-b", "linked", linked)
	writeReviewFile(t, linked, ".gitignore", "dist/\nvendor/\n*.log\nbuild/\n")
	writeReviewFile(t, linked, "sub/.gitignore", "!build/\n")
	writeReviewFile(t, linked, "sub/build/file", "unignored\n")
	writeReviewFile(t, linked, "build/sub/out.o", "ignored\n")
	writeReviewFile(t, linked, "build.log", "ignored\n")
	writeReviewFile(t, linked, "sub/build.log", "keep nested hints conservative\n")

	// Act by discovering watch dependencies through Git, not by inspecting `.git` spelling in the adapter.
	adapter := NewReview(hostfile.New(), parent)
	identity, err := adapter.ResolveCheckoutIdentityWatch(t.Context(), linked)
	require.NoError(t, err)
	require.Len(t, identity, 2)
	require.Equal(t, liveworkspace.IgnoreHint, identity[0].Hint(filepath.Join(linked, "file")))
	require.Equal(t, filepath.Join(root, ".git", "worktrees", "linked", "HEAD"), identity[1].Path)
	require.Equal(t, liveworkspace.IgnoreHint, identity[1].Hint(identity[1].Path+".lock"))
	inventory, err := adapter.ResolveWorktreeInventoryWatch(t.Context(), linked)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(root, ".git", "worktrees"), inventory.Path)
	bindings, err := adapter.ResolveGitWatch(t.Context(), linked)

	// Assert private HEAD and index differ from main but refs and common config are shared.
	require.NoError(t, err)
	paths := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		paths = append(paths, binding.Path)
	}
	require.Contains(t, paths, filepath.Join(root, ".git", "worktrees", "linked", "HEAD"))
	require.Contains(t, paths, filepath.Join(root, ".git", "worktrees", "linked", "index"))
	require.Contains(t, paths, filepath.Join(root, ".git", "refs"))
	require.Contains(t, paths, filepath.Join(root, ".git", "config"))
	require.NotContains(t, paths, filepath.Join(root, ".git", "objects"))
	require.False(t, bindings[0].SkipDir("dist"))
	require.True(t, bindings[0].SkipDir("vendor"))
	require.False(t, bindings[0].SkipDir("tracked.log"))
	require.False(t, bindings[0].SkipDir("sub/build"))
	require.False(t, bindings[0].SkipDir("sub/build/file"))

	// Act and assert: only untracked root files are classified using the root ignore snapshot.
	hint := bindings[0].Hint
	require.Equal(t, liveworkspace.DirtyHint, hint(filepath.Join(linked, "tracked.log")))
	require.Equal(t, liveworkspace.RecheckHint, hint(filepath.Join(linked, ".gitignore")))
	require.Equal(t, liveworkspace.RecheckHint, hint(filepath.Join(linked, "sub/.gitignore")))
	require.Equal(t, liveworkspace.DirtyHint, hint(filepath.Join(linked, "sub/build.log")))
	require.Equal(t, liveworkspace.IgnoreHint, hint(filepath.Join(linked, "build.log")))

	// Act on the real Git-only watcher and assert both relevant writes are seen without an ignored path hint.
	assertGitWatchWrites(t, bindings[0])
}

// TestGitWatchPruningWithLargeTrackedDirectory verifies many tracked descendants share a root exception.
func TestGitWatchPruningWithLargeTrackedDirectory(t *testing.T) {
	t.Parallel()
	// Arrange a large index without populating the worktree with identical files.
	root := reviewDir(t)
	runGit(t, root, "init", "-b", "main")
	writeReviewFile(t, root, ".gitignore", "src/\nvendor/\n")
	blob := exec.CommandContext(t.Context(), gitBinary, "hash-object", "-w", ".gitignore")
	blob.Dir = root
	out, err := blob.Output()
	require.NoError(t, err)
	oid := strings.TrimSpace(string(out))
	var input strings.Builder
	for i := range maxTrackedPrefixes {
		_, err := fmt.Fprintf(&input, "100644 %s\tsrc/nested/file-%05d\n", oid, i)
		require.NoError(t, err)
	}
	index := exec.CommandContext(t.Context(), gitBinary, "update-index", "--index-info")
	index.Dir = root
	index.Stdin = strings.NewReader(input.String())
	out, err = index.CombinedOutput()
	require.NoError(t, err, "%s", out)

	// Act by resolving the worktree binding against the real Git index.
	bindings, err := NewReview(hostfile.New(), root).ResolveGitWatch(t.Context(), root)

	// Assert the tracked root is retained and unrelated ignored siblings are still pruned.
	require.NoError(t, err)
	require.NotEmpty(t, bindings)
	require.False(t, bindings[0].SkipDir("src"))
	require.True(t, bindings[0].SkipDir("vendor"))
}

// TestGitWatchDirectoryRuleKeepsRegularFile observes a root file named by a directory-only ignore rule.
func TestGitWatchDirectoryRuleKeepsRegularFile(t *testing.T) {
	t.Parallel()
	// Arrange a Git-only watcher with a directory-only ignore rule and no build entry yet.
	root := reviewDir(t)
	runGit(t, root, "init", "-b", "main")
	writeReviewFile(t, root, ".gitignore", "build/\n")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	bindings, err := NewReview(hostfile.New(), root).ResolveGitWatch(ctx, root)
	require.NoError(t, err)
	require.NotEmpty(t, bindings)
	signals := startGitWatch(t, ctx, bindings[0])
	path := filepath.Join(root, "build")

	// Act and assert: both creation and a later independent write produce Git hints.
	for _, content := range []string{"", "edited\n"} {
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		for {
			signal := nextGitWatchSignal(t, ctx, signals)
			if slices.Contains(signal.Paths, path) {
				require.Equal(t, liveworkspace.DirtyHint, bindings[0].Hint(path))
				break
			}
		}
	}
}

// assertGitWatchWrites exercises the same predicate through the native watcher rather than polling Git status.
func assertGitWatchWrites(t *testing.T, binding liveworkspace.WatchBinding) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	signals := startGitWatch(t, ctx, binding)
	quiet := filepath.Join(binding.Path, "build", "sub", "out.o")
	require.NoError(t, os.WriteFile(quiet, []byte("still ignored\n"), 0o600))
	waiting := map[string]bool{
		filepath.Join(binding.Path, "tracked.log"):          true,
		filepath.Join(binding.Path, "sub", "build", "file"): true,
	}
	for path := range waiting {
		require.NoError(t, os.WriteFile(path, []byte("changed\n"), 0o600))
	}
	for len(waiting) != 0 {
		signal := nextGitWatchSignal(t, ctx, signals)
		require.NotContains(t, signal.Paths, quiet)
		for _, path := range signal.Paths {
			delete(waiting, path)
		}
	}
}

// startGitWatch installs the worktree binding and waits for its readiness barrier.
func startGitWatch(
	t *testing.T,
	ctx context.Context,
	binding liveworkspace.WatchBinding,
) <-chan liveworkspace.WatchSignal {
	t.Helper()
	watcher := fswatch.New(fswatch.Config{})
	t.Cleanup(func() { require.NoError(t, watcher.Close()) })
	require.NoError(t, watcher.Apply(liveworkspace.WatchTarget{
		ID:         "git",
		Generation: 1,
		Mode:       binding.Mode,
		Path:       binding.Path,
		SkipDir:    binding.SkipDir,
	}))
	require.Equal(t, liveworkspace.WatchReady, nextGitWatchSignal(t, ctx, watcher.Signals()).Kind)
	return watcher.Signals()
}

// nextGitWatchSignal waits for native delivery within the test deadline.
func nextGitWatchSignal(
	t *testing.T,
	ctx context.Context,
	signals <-chan liveworkspace.WatchSignal,
) liveworkspace.WatchSignal {
	t.Helper()
	select {
	case signal, open := <-signals:
		require.True(t, open)
		require.NoError(t, signal.Err)
		return signal
	case <-ctx.Done():
		t.Fatal(ctx.Err())
		return liveworkspace.WatchSignal{}
	}
}

// watchRepository substitutes the owner catalog for a single physical repository.
type watchRepository struct {
	root   string
	review *Review
}

func (r watchRepository) ResolveWorktreeInventoryRoot(
	ctx context.Context,
	_ liveworkspace.ReviewOwner,
) (string, error) {
	return r.review.Worktree(ctx, r.root)
}

func (r watchRepository) ResolveCheckoutIdentityDir(ctx context.Context, v liveworkspace.ReviewOwner) (string, error) {
	return r.review.Worktree(ctx, v.WorktreePath.OrElse(r.root))
}

func (r watchRepository) ResolveReviewWatch(ctx context.Context, v liveworkspace.ReviewOwner) (string, error) {
	return r.ResolveCheckoutIdentityDir(ctx, v)
}

// TestNarrowGitPaths distinguishes non-Git directories, nested anchors and broken metadata.
func TestNarrowGitPaths(t *testing.T) {
	t.Parallel()
	// Arrange a repository with narrow metadata watches.
	root := reviewDir(t)
	adapter := NewReview(hostfile.New(), root)
	ctx := t.Context()
	// Act and assert: a plain directory still supports identity monitoring.
	bindings, err := adapter.ResolveCheckoutIdentityWatch(ctx, root)
	require.NoError(t, err)
	require.Len(t, bindings, 1)
	_, err = adapter.ResolveWorktreeInventoryWatch(ctx, root)
	require.Error(t, err)
	runGit(t, root, "init")
	nested := filepath.Join(root, "nested")
	require.NoError(t, os.Mkdir(nested, 0o700))
	_, err = adapter.ResolveWorktreeInventoryWatch(ctx, nested)
	require.Error(t, err)
	// Act and assert: the unarmed parent filters unrelated metadata without following a non-directory.
	parent, err := adapter.ResolveWorktreeInventoryWatch(ctx, root)
	require.NoError(t, err)
	child := filepath.Join(parent.Path, "worktrees")
	require.Equal(t, liveworkspace.RecheckHint, parent.Hint(parent.Path))
	require.Equal(t, liveworkspace.RecheckHint, parent.Hint(child))
	require.Equal(t, liveworkspace.IgnoreHint, parent.Hint(filepath.Join(parent.Path, "index.lock")))
	require.NoError(t, os.WriteFile(child, nil, 0o600))
	_, err = adapter.ResolveWorktreeInventoryWatch(ctx, root)
	require.Error(t, err)
}

// TestLiveInventory follows real Git topology, private HEAD swaps and checkout deletion.
func TestLiveInventory(t *testing.T) {
	t.Parallel()
	// Arrange a live feed for a repository without linked checkouts.
	parent := reviewDir(t)
	root, first, second := filepath.Join(parent, "main"), filepath.Join(parent, "one"), filepath.Join(parent, "two")
	require.NoError(t, os.Mkdir(root, 0o700))
	runGit(t, root, "init", "-b", "main")
	runGit(
		t,
		root,
		"-c",
		"user.name=Test",
		"-c",
		"user.email=test@example.invalid",
		"commit",
		"--allow-empty",
		"-m",
		"initial",
	)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	review := NewReview(hostfile.New(), parent)
	svc := liveworkspace.New(fswatch.New(fswatch.Config{}), liveworkspace.WallClock(), nil, nil, watchRepository{
		root:   root,
		review: review,
	}, nil, review, nil, nil, nil)
	t.Cleanup(func() { require.NoError(t, svc.Close()) })
	feed, err := svc.OpenFeed(ctx)
	require.NoError(t, err)
	defer feed.Close()
	ready, ok := feed.TryNext()
	require.True(t, ok)
	interest := web.MonitorInterest{
		Key:          "roster",
		Kind:         web.MonitorWorktrees,
		ProjectKey:   "project",
		WorktreePath: "",
		WorktreeID:   "",
		TaskID:       "",
		SessionID:    "",
		Scope:        "",
		Path:         "",
		Token:        "",
	}
	demand := web.MonitorDemand{
		Revision:     1,
		ConnectionID: ready.Monitor.OrEmpty().ConnectionID,
		Visible:      true,
		Interests:    []web.MonitorInterest{interest},
	}
	await := func(state web.MonitorState) {
		t.Helper()
		for {
			event, pending := feed.TryNext()
			if !pending {
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-feed.Wake():
				}
				continue
			}
			for _, item := range event.Monitor.OrEmpty().Items {
				if item.State == web.MonitorStarting {
					continue
				}
				if interest.Kind == web.MonitorWorktrees {
					require.Equal(t, web.MonitorReady, item.State, item.Message)
				}
				if item.State == state && item.Dirty {
					if state == web.MonitorUnavailable {
						require.Equal(t, "target_unavailable", item.Reason)
					}
					return
				}
			}
		}
	}
	// Act and assert: each roster operation must produce a covered invalidation.
	require.NoError(t, svc.ReplaceMonitorDemand(ctx, demand))
	await(web.MonitorReady)
	for _, args := range [][]string{
		{"add", "--detach", first},
		{"add", "--detach", second},
		{"remove", second},
		{"remove", first},
		{"add", "--detach", first},
	} {
		runGit(t, root, append([]string{"worktree"}, args...)...)
		await(web.MonitorReady)
	}
	// Act and assert: monitor the linked checkout independently of inventory.
	interest.Key, interest.Kind, interest.WorktreePath = "active", web.MonitorCheckout, first
	demand.Revision++
	demand.Interests = []web.MonitorInterest{interest}
	require.NoError(t, svc.ReplaceMonitorDemand(ctx, demand))
	await(web.MonitorReady)
	runGit(t, first, "switch", "-c", "topic")
	await(web.MonitorReady)
	runGit(t, first, "checkout", "--detach")
	await(web.MonitorReady)
	require.NoError(t, os.RemoveAll(first))
	await(web.MonitorUnavailable)
}
