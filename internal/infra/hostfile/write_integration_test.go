//go:build integration

package hostfile

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/pkg/filerevision"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// TestWriteHostFileAtomicAndModePreservation verifies exact-byte replacement, permission preservation,
// and conflict retry.
func TestWriteHostFileAtomicAndModePreservation(t *testing.T) {
	t.Parallel()
	// Arrange an executable regular file with CRLF and BOM bytes.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	target := filepath.Join(root, "script.sh")
	initial := []byte("\xef\xbb\xbf#!/bin/sh\r\necho one\r\n")
	require.NoError(t, os.WriteFile(target, initial, 0o750))
	require.NoError(t, os.Chmod(target, 0o750))
	svc := New()
	policy := webfile.WriteTargetPolicy{
		MaxTargetBytes: 2 << 20,
		AllowTarget:    nil,
	}
	initialHash := filerevision.Hash(initial)

	// Act by saving updated bytes with the matching expected hash.
	updated := []byte("\xef\xbb\xbf#!/bin/sh\r\necho two\r\n")
	outcome, err := svc.WriteHostFile(t.Context(), target, updated, initialHash, policy)

	// Assert exact bytes, digest, size, and original permission bits are preserved.
	require.NoError(t, err)
	require.Equal(t, filerevision.Hash(updated), outcome.ContentHash)
	require.Equal(t, int64(len(updated)), outcome.Size)
	require.Equal(t, target, outcome.ResolvedPath)
	gotBytes, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, updated, gotBytes)
	info, err := os.Lstat(target)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o750), info.Mode().Perm())

	// Act by attempting a stale write with the old hash.
	_, conflictErr := svc.WriteHostFile(t.Context(), target, []byte("stale\n"), initialHash, policy)

	// Assert a typed conflict carrying the current on-disk hash without modifying disk.
	var conflict *webfile.ConflictError
	require.ErrorAs(t, conflictErr, &conflict)
	require.ErrorIs(t, conflictErr, webfile.ErrConflict)
	require.Equal(t, outcome.ContentHash, conflict.CurrentHash)
	stillBytes, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, updated, stillBytes)

	// Act by retrying against conflict.CurrentHash.
	finalBytes := []byte("resolved\n")
	retryOutcome, err := svc.WriteHostFile(t.Context(), target, finalBytes, conflict.CurrentHash, policy)

	// Assert confirmed retry succeeds and updates disk cleanly.
	require.NoError(t, err)
	require.Equal(t, filerevision.Hash(finalBytes), retryOutcome.ContentHash)
	finalOnDisk, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, finalBytes, finalOnDisk)
}

// TestWriteHostFileSymlinkPolicyAndErrors checks symlink target preservation, dangling links,
// missing files, and policy denial.
func TestWriteHostFileSymlinkPolicyAndErrors(t *testing.T) {
	t.Parallel()
	// Arrange admitted and denied targets, symlinks, a dangling link, a directory, and a FIFO.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	realFile := filepath.Join(root, "real.txt")
	initial := []byte("before\n")
	require.NoError(t, os.WriteFile(realFile, initial, 0o640))
	require.NoError(t, os.Chmod(realFile, 0o640))
	linkPath := filepath.Join(root, "alias.txt")
	require.NoError(t, os.Symlink(realFile, linkPath))
	dangling := filepath.Join(root, "dangling.txt")
	require.NoError(t, os.Symlink(filepath.Join(root, "absent.txt"), dangling))
	protectedDir := filepath.Join(root, "private")
	require.NoError(t, os.Mkdir(protectedDir, 0o700))
	protectedFile := filepath.Join(protectedDir, "secret.txt")
	require.NoError(t, os.WriteFile(protectedFile, []byte("secret"), 0o600))
	deniedLink := filepath.Join(root, "denied-link.txt")
	require.NoError(t, os.Symlink(protectedFile, deniedLink))
	fifo := filepath.Join(root, "pipe")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	svc := New(func(path string) bool { return strings.HasPrefix(path, protectedDir) })
	policy := webfile.WriteTargetPolicy{
		MaxTargetBytes: 2 << 20,
		AllowTarget:    nil,
	}

	// Act by saving through an admitted symlink.
	next := []byte("after\n")
	outcome, err := svc.WriteHostFile(t.Context(), linkPath, next, filerevision.Hash(initial), policy)

	// Assert the resolved target is updated while the symlink itself remains intact.
	require.NoError(t, err)
	require.Equal(t, filerevision.Hash(next), outcome.ContentHash)
	require.Equal(t, realFile, outcome.ResolvedPath)
	linkInfo, err := os.Lstat(linkPath)
	require.NoError(t, err)
	require.NotZero(t, linkInfo.Mode()&os.ModeSymlink)
	targetBytes, err := os.ReadFile(realFile)
	require.NoError(t, err)
	require.Equal(t, next, targetBytes)

	// Act and assert missing files, dangling symlinks, denied paths, and non-regular files fail cleanly.
	missing := filepath.Join(root, "missing.txt")
	_, err = svc.WriteHostFile(t.Context(), missing, []byte("nope"), filerevision.Hash(nil), policy)
	require.ErrorIs(t, err, webfile.ErrNotFound)
	_, statErr := os.Lstat(missing)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	_, err = svc.WriteHostFile(t.Context(), dangling, []byte("nope"), filerevision.Hash(nil), policy)
	require.ErrorIs(t, err, webfile.ErrNotFound)

	for _, denied := range []string{protectedFile, deniedLink} {
		_, err = svc.WriteHostFile(t.Context(), denied, []byte("nope"), filerevision.Hash([]byte("secret")), policy)
		require.ErrorIs(t, err, webfile.ErrDenied, denied)
	}

	for _, nonRegular := range []string{root, fifo} {
		_, err = svc.WriteHostFile(t.Context(), nonRegular, []byte("nope"), filerevision.Hash(nil), policy)
		require.ErrorIs(t, err, webfile.ErrNonRegular, nonRegular)
	}
}

// TestWriteHostFileTargetEligibilityRejectsBinaryOversizedAndDisallowedMedia verifies that neither stale saves
// nor confirmed retries with a matching hash can overwrite an ineligible on-disk target.
func TestWriteHostFileTargetEligibilityRejectsBinaryOversizedAndDisallowedMedia(t *testing.T) {
	t.Parallel()
	// Arrange a regular file replaced on disk by NUL bytes, invalid UTF-8, oversized text, and disallowed media.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	svc := New()
	const limit = 32
	policy := webfile.WriteTargetPolicy{
		MaxTargetBytes: limit,
		AllowTarget: func(resolvedPath string) bool {
			return filepath.Ext(resolvedPath) != ".png"
		},
	}

	for _, tc := range []struct {
		name    string
		file    string
		onDisk  []byte
		wantErr error
	}{
		{"nul bytes", "nul.txt", []byte("ab\x00cd"), webfile.ErrBinaryFile},
		{"invalid utf8", "badutf8.txt", []byte{0xff, 0xfe, 0xfd}, webfile.ErrBinaryFile},
		{"oversized target", "big.txt", []byte(strings.Repeat("x", limit+1)), webfile.ErrFileTooLarge},
		{"disallowed media extension", "image.png", []byte("not really binary"), webfile.ErrBinaryFile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			target := filepath.Join(root, tc.file)
			require.NoError(t, os.WriteFile(target, tc.onDisk, 0o600))
			diskHash := filerevision.Hash(tc.onDisk)

			// Act with both a stale hash and the exact on-disk hash (simulating confirmed overwrite).
			for _, hash := range []string{"stale-hash", diskHash} {
				_, writeErr := svc.WriteHostFile(t.Context(), target, []byte("text\n"), hash, policy)
				// Assert typed non-conflict rejection and untouched disk bytes.
				require.ErrorIs(t, writeErr, tc.wantErr)
				var conflict *webfile.ConflictError
				require.NotErrorAs(t, writeErr, &conflict)
				got, readErr := os.ReadFile(target)
				require.NoError(t, readErr)
				require.Equal(t, tc.onDisk, got)
			}
		})
	}

	// Act and assert an exact-limit valid UTF-8 target remains eligible and is replaced cleanly.
	exactTarget := filepath.Join(root, "exact.txt")
	exactBytes := []byte(strings.Repeat("a", limit))
	require.NoError(t, os.WriteFile(exactTarget, exactBytes, 0o600))
	outcome, err := svc.WriteHostFile(t.Context(), exactTarget, []byte("ok\n"), filerevision.Hash(exactBytes), policy)
	require.NoError(t, err)
	require.Equal(t, filerevision.Hash([]byte("ok\n")), outcome.ContentHash)
}
