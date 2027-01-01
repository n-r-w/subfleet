//go:build integration

package projectdir

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/pkg/filerevision"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// TestWriteProjectFileContainmentModeAndConflict checks rooted atomic writes, symlink rejection,
// and conflict detection.
func TestWriteProjectFileContainmentModeAndConflict(t *testing.T) {
	t.Parallel()
	// Arrange a checkout root with nested regular files, symlinks, protected paths, and an outside target.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	outside, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	outsideFile := filepath.Join(outside, "escape.txt")
	require.NoError(t, os.WriteFile(outsideFile, []byte("outside\n"), 0o600))

	subDir := filepath.Join(root, "sub")
	require.NoError(t, os.MkdirAll(subDir, 0o750))
	regular := filepath.Join(subDir, "app.go")
	initial := []byte("package app\n")
	require.NoError(t, os.WriteFile(regular, initial, 0o755))
	require.NoError(t, os.Chmod(regular, 0o755))

	leafLink := filepath.Join(subDir, "leaf-link.go")
	require.NoError(t, os.Symlink(regular, leafLink))
	escapeLink := filepath.Join(subDir, "escape-link.go")
	require.NoError(t, os.Symlink(outsideFile, escapeLink))
	dirLink := filepath.Join(root, "linked-dir")
	require.NoError(t, os.Symlink(subDir, dirLink))

	protectedDir := filepath.Join(root, "private")
	require.NoError(t, os.MkdirAll(protectedDir, 0o700))
	protectedFile := filepath.Join(protectedDir, "secret.txt")
	require.NoError(t, os.WriteFile(protectedFile, []byte("secret"), 0o600))

	host := hostfile.New(func(path string) bool { return strings.HasPrefix(path, protectedDir) })
	browser := NewBrowser(host, "")
	policy := webfile.WriteTargetPolicy{
		MaxTargetBytes: 2 << 20,
		AllowTarget:    nil,
	}

	// Act by saving valid updated bytes inside the project root.
	updated := []byte("package app\n\nfunc Main() {}\n")
	outcome, err := browser.WriteProjectFile(
		t.Context(),
		root,
		"sub/app.go",
		updated,
		filerevision.Hash(initial),
		policy,
	)

	// Assert atomic replacement, exact bytes, digest, and preserved executable permissions.
	require.NoError(t, err)
	require.Equal(t, filerevision.Hash(updated), outcome.ContentHash)
	require.Equal(t, int64(len(updated)), outcome.Size)
	require.Equal(t, regular, outcome.ResolvedPath)
	gotBytes, err := os.ReadFile(regular)
	require.NoError(t, err)
	require.Equal(t, updated, gotBytes)
	info, err := os.Lstat(regular)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o755), info.Mode().Perm())

	// Act and assert stale hash returns ConflictError without altering disk.
	_, conflictErr := browser.WriteProjectFile(
		t.Context(), root, "sub/app.go", []byte("stale"), filerevision.Hash(initial), policy,
	)
	var conflict *webfile.ConflictError
	require.ErrorAs(t, conflictErr, &conflict)
	require.Equal(t, outcome.ContentHash, conflict.CurrentHash)

	// Act and assert symlink leaves, symlink components, missing files, invalid paths, and protected paths are rejected.
	for _, rel := range []string{"sub/leaf-link.go", "sub/escape-link.go", "linked-dir/app.go", "sub"} {
		_, err = browser.WriteProjectFile(t.Context(), root, rel, []byte("x"), outcome.ContentHash, policy)
		require.ErrorIs(t, err, webfile.ErrNonRegular, rel)
	}
	missing := filepath.Join(subDir, "missing.go")
	_, err = browser.WriteProjectFile(t.Context(), root, "sub/missing.go", []byte("x"), filerevision.Hash(nil), policy)
	require.ErrorIs(t, err, webfile.ErrNotFound)
	_, statErr := os.Lstat(missing)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	for _, invalid := range []string{"", ".", "../outside", "/etc/passwd", ".git/config", "sub/.git/HEAD"} {
		_, err = browser.WriteProjectFile(t.Context(), root, invalid, []byte("x"), outcome.ContentHash, policy)
		require.ErrorIs(t, err, webfile.ErrInvalidPath, invalid)
	}
	_, err = browser.WriteProjectFile(
		t.Context(), root, "private/secret.txt", []byte("x"), filerevision.Hash([]byte("secret")), policy,
	)
	require.ErrorIs(t, err, webfile.ErrDenied)
}

// TestWriteProjectFileTargetEligibilityLimits verifies 1 MiB diff vs 2 MiB grant limits and binary target rejection.
func TestWriteProjectFileTargetEligibilityLimits(t *testing.T) {
	t.Parallel()
	// Arrange a project checkout containing a 1.5 MiB text file, a binary file, and an invalid UTF-8 file.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	const oneMiB, twoMiB = 1 << 20, 2 << 20
	midSizeBytes := []byte(strings.Repeat("a", oneMiB+oneMiB/2))
	nulBytes := []byte("hello\x00world")
	badUTF8 := []byte{0x80, 0x81, 0x82}
	require.NoError(t, os.WriteFile(filepath.Join(root, "large.txt"), midSizeBytes, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "nul.bin"), nulBytes, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "bad.txt"), badUTF8, 0o600))

	host := hostfile.New()
	browser := NewBrowser(host, "")
	diffPolicy := webfile.WriteTargetPolicy{
		MaxTargetBytes: oneMiB,
		AllowTarget:    nil,
	}
	grantPolicy := webfile.WriteTargetPolicy{
		MaxTargetBytes: twoMiB,
		AllowTarget:    nil,
	}

	// Act and assert binary/invalid-UTF-8 targets fail with ErrBinaryFile even when expected_hash matches disk.
	for name, raw := range map[string][]byte{"nul.bin": nulBytes, "bad.txt": badUTF8} {
		_, writeErr := browser.WriteProjectFile(
			t.Context(), root, name, []byte("text\n"), filerevision.Hash(raw), grantPolicy,
		)
		require.ErrorIs(t, writeErr, webfile.ErrBinaryFile, name)
		var conflict *webfile.ConflictError
		require.NotErrorAs(t, writeErr, &conflict, name)
	}

	// Act and assert a 1.5 MiB text file is rejected under the 1 MiB diff limit, yet accepted under the 2 MiB grant limit.
	_, diffErr := browser.WriteProjectFile(
		t.Context(), root, "large.txt", []byte("shrunk\n"), filerevision.Hash(midSizeBytes), diffPolicy,
	)
	require.ErrorIs(t, diffErr, webfile.ErrFileTooLarge)
	outcome, grantErr := browser.WriteProjectFile(
		t.Context(), root, "large.txt", []byte("shrunk\n"), filerevision.Hash(midSizeBytes), grantPolicy,
	)
	require.NoError(t, grantErr)
	require.Equal(t, filerevision.Hash([]byte("shrunk\n")), outcome.ContentHash)
}

// TestConcurrentDualRouteSaveSynchronization ensures simultaneous Project and Host writes serialize
// with exactly one conflict.
func TestConcurrentDualRouteSaveSynchronization(t *testing.T) {
	t.Parallel()
	// Arrange one physical file targeted simultaneously by ProjectFileWriter and HostFileWriter sharing hostfile.Service.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	target := filepath.Join(root, "shared.txt")
	initial := []byte("v0\n")
	require.NoError(t, os.WriteFile(target, initial, 0o600))
	initialHash := filerevision.Hash(initial)

	host := hostfile.New()
	browser := NewBrowser(host, "")
	policy := webfile.WriteTargetPolicy{
		MaxTargetBytes: 2 << 20,
		AllowTarget:    nil,
	}

	// Act by launching concurrent saves from both scopes with the same starting expected_hash.
	start := make(chan struct{})
	var wg sync.WaitGroup
	var projectOutcome, hostOutcome webfile.WriteOutcome
	var projectErr, hostErr error

	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		projectOutcome, projectErr = browser.WriteProjectFile(
			t.Context(),
			root,
			"shared.txt",
			[]byte("project\n"),
			initialHash,
			policy,
		)
	}()
	go func() {
		defer wg.Done()
		<-start
		hostOutcome, hostErr = host.WriteHostFile(t.Context(), target, []byte("host\n"), initialHash, policy)
	}()
	close(start)
	wg.Wait()

	// Assert exactly one writer succeeded and the other received a ConflictError naming the winner's hash.
	switch {
	case projectErr == nil:
		var conflict *webfile.ConflictError
		require.ErrorAs(t, hostErr, &conflict)
		require.Equal(t, projectOutcome.ContentHash, conflict.CurrentHash)
		onDisk, readErr := os.ReadFile(target)
		require.NoError(t, readErr)
		require.Equal(t, []byte("project\n"), onDisk)
	case hostErr == nil:
		var conflict *webfile.ConflictError
		require.ErrorAs(t, projectErr, &conflict)
		require.Equal(t, hostOutcome.ContentHash, conflict.CurrentHash)
		onDisk, readErr := os.ReadFile(target)
		require.NoError(t, readErr)
		require.Equal(t, []byte("host\n"), onDisk)
	default:
		t.Fatalf("expected exactly one writer to succeed, got projectErr=%v hostErr=%v", projectErr, hostErr)
	}
}
