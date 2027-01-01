// Package webfile authorizes and inspects host files selected in the browser or referenced in transcripts.
package webfile

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=webfile -build_constraint=!integration

// Host access errors retain the underlying OS cause when available.
var (
	ErrDenied       = errors.New("protected path")
	ErrNotFound     = errors.New("missing host file")
	ErrPermission   = errors.New("host permission denied")
	ErrNonRegular   = errors.New("non-regular host file")
	ErrInvalidPath  = errors.New("invalid relative file path")
	ErrConflict     = errors.New("file changed on disk before save")
	ErrFileTooLarge = errors.New("target file exceeds the editable size limit")
	ErrBinaryFile   = errors.New("target file is not editable UTF-8 text")
)

// Blame adapter failures distinguish eligibility, incompatible rows and failed Git operations.
var (
	ErrBlameIncompatibleContent = errors.New("source rows do not match Git blame")
	errBlameNotInRepository     = errors.New("file is not in a Git repository")
	errBlameUntracked           = errors.New("file is not tracked by Git")
	errBlameNoCommits           = errors.New("repository has no commits yet")
	ErrBlameGitUnavailable      = errors.New("host Git executable is unavailable")
	ErrBlameTimeout             = errors.New("timed out while checking Git blame")
	ErrBlameCommandFailed       = errors.New("could not compute Git blame")
)

// FileBlameReader checks and attributes bounded source at a verified physical file path.
type FileBlameReader interface {
	// CheckBlameAvailability reports Git eligibility and the current HEAD without running blame.
	CheckBlameAvailability(ctx context.Context, physicalPath string) (BlameAvailability, error)
	// BlameFile attributes exact source bytes already read from the authorized file.
	BlameFile(ctx context.Context, physicalPath string, content []byte) (BlameResult, error)
}

// BlameStatus describes the eligibility of a granted source file.
type BlameStatus string

// Semantic results from an availability check.
const (
	BlameAvailable       BlameStatus = "available"
	BlameNotInRepository BlameStatus = "not_in_repository"
	BlameUntracked       BlameStatus = "untracked"
	BlameNoCommits       BlameStatus = "no_commits"
	BlameGitUnavailable  BlameStatus = "git_unavailable"
)

// UnavailableError converts a negative status into the corresponding full-blame failure.
func (s BlameStatus) UnavailableError() error {
	switch s {
	case BlameAvailable:
		return nil
	case BlameNotInRepository:
		return errBlameNotInRepository
	case BlameUntracked:
		return errBlameUntracked
	case BlameNoCommits:
		return errBlameNoCommits
	case BlameGitUnavailable:
		return ErrBlameGitUnavailable
	default:
		return ErrBlameCommandFailed
	}
}

// BlameAvailability reports a source file's eligibility and current commit when eligible.
type BlameAvailability struct {
	Status  BlameStatus       // Semantic availability status.
	HeadOID mo.Option[string] // Full HEAD commit OID when blame is available.
}

// BlameResult attributes all rows of the supplied source snapshot.
type BlameResult struct {
	LineCount int           // Number of verified source rows.
	Commits   []BlameCommit // Deduplicated commit metadata.
	Blocks    []BlameBlock  // Contiguous line attributions in source order.
}

// BlameCommit describes a commit referenced by an attribution block.
type BlameCommit struct {
	OID          string            // Full Git object ID.
	ShortOID     string            // Display abbreviation.
	Author       string            // Author name.
	AuthoredAt   time.Time         // Authored instant.
	Subject      string            // Commit subject.
	PreviousPath mo.Option[string] // Admitted historical path, if different and unambiguous.
}

// BlameBlock describes an inclusive, one-based range of equal attribution.
type BlameBlock struct {
	StartLine int               // First row in the range.
	EndLine   int               // Last row in the range.
	CommitOID mo.Option[string] // Attributing commit; absent for uncommitted lines.
}

// BrowserOwnerKind identifies which owner checks apply to a browser-selected path.
type BrowserOwnerKind string

// Browser admission accepts a task or a registered project, not a transcript session.
const (
	BrowserOwnerTask    BrowserOwnerKind = "task"
	BrowserOwnerProject BrowserOwnerKind = "project"
)

// BrowserOpenOwner identifies a validated owner and optional checkout for file admission.
type BrowserOpenOwner struct {
	Kind         BrowserOwnerKind  // Kind of owner to verify.
	OwnerID      string            // Task identifier or registered project key.
	WorktreeID   mo.Option[string] // Linked checkout selector for project-relative opens.
	WorktreePath mo.Option[string] // Live checkout selected by physical path.
	SessionID    mo.Option[string] // Selected task member.
}

// NewBrowserOpenOwner converts a validated browser target to its admission identity.
func NewBrowserOpenOwner(target web.FileBrowserTarget) BrowserOpenOwner {
	kind, id := BrowserOwnerTask, target.TaskID
	if target.Kind == web.TargetKindProject {
		kind, id = BrowserOwnerProject, target.ProjectKey
	}
	return BrowserOpenOwner{
		Kind:         kind,
		OwnerID:      id,
		WorktreeID:   target.WorktreeID,
		WorktreePath: target.WorktreePath,
		SessionID:    target.SessionID,
	}
}

// origin attributes a grant to the owner independently of its selected checkout.
func (o BrowserOpenOwner) origin() web.FileOrigin {
	kind := web.FileOriginTask
	if o.Kind == BrowserOwnerProject {
		kind = web.FileOriginProject
	}
	return web.FileOrigin{
		Kind: kind,
		ID:   o.OwnerID,
	}
}

// GrantInvalidationPublisher publishes token revocations without exposing them as diagnostics.
type GrantInvalidationPublisher interface {
	// NotifyGrantInvalidated retires observation for an expired, evicted, or revoked grant.
	NotifyGrantInvalidated(token string)
}

// ResolvedProjectFile pairs the verified checkout root with the admitted physical file path.
type ResolvedProjectFile struct {
	// Root is the verified canonical checkout directory.
	Root string
	// Path is the admitted absolute file path within Root.
	Path string
}

// BrowserPathResolver admits requested paths before any browser grant is issued.
type BrowserPathResolver interface {
	// ResolveProjectFile verifies a checkout and admits a path within it.
	ResolveProjectFile(ctx context.Context, owner BrowserOpenOwner, relPath string) (ResolvedProjectFile, error)
	// ResolveHostFile verifies the owner and admits a host path.
	ResolveHostFile(ctx context.Context, owner BrowserOpenOwner, hostPath string) (string, error)
}

// FileCheckout pins a review file to its selected live owner.
type FileCheckout struct {
	TaskID       string            // Task owning a review.
	SessionID    mo.Option[string] // Exact member for a delegated review.
	ProjectKey   mo.Option[string] // Registered project for a project review.
	WorktreeID   mo.Option[string] // Selected linked checkout.
	WorktreePath mo.Option[string] // Live checkout selected by physical path.
	ExpectedRoot string            // Required physical top level.
}

// RootVerifier authorizes review files independently of Git history.
type RootVerifier interface {
	// VerifyFileRoot requires the selected live checkout to match the pinned root.
	VerifyFileRoot(context.Context, FileCheckout) error
}

// NavigationFS admits project paths beneath an already authorized root.
type NavigationFS interface {
	// NavigationFile rejects protected paths, links and non-regular files.
	NavigationFile(ctx context.Context, root, relPath string) (string, error)
	// NavigationPaths returns bounded absolute candidates and a truncation flag.
	NavigationPaths(ctx context.Context, root string) ([]string, bool, error)
}

// WriteOutcome reports the verified hash, byte size, and canonical physical path written by an atomic replacement.
type WriteOutcome struct {
	// ContentHash is the lowercase hex SHA-256 of the exact bytes written to disk.
	ContentHash string
	// Size is the exact byte length written to disk.
	Size int64
	// ResolvedPath is the canonical physical path replaced on disk, when resolved separately from the grant path.
	ResolvedPath string
}

// WriteTargetPolicy constrains which existing on-disk targets a conditional write may replace.
type WriteTargetPolicy struct {
	// MaxTargetBytes bounds the existing target file size eligible for replacement.
	MaxTargetBytes int64
	// AllowTarget optionally rejects an admitted target path (for example, non-text media extensions)
	// before hashing or replacing it. Nil accepts any valid UTF-8 regular file within MaxTargetBytes.
	AllowTarget func(resolvedPath string) bool
}

// ConflictError reports that the file on disk no longer matches the caller's expected SHA-256 hash.
type ConflictError struct {
	// CurrentHash is the lowercase hex SHA-256 currently observed on disk.
	CurrentHash string
}

// Error returns the conflict diagnostic.
func (e *ConflictError) Error() string { return ErrConflict.Error() }

// Unwrap exposes ErrConflict for sentinel classification.
func (e *ConflictError) Unwrap() error { return ErrConflict }

// ProjectFileWriter atomically replaces existing regular files confined to a verified checkout root.
type ProjectFileWriter interface {
	// WriteProjectFile rejects symlinks, validates target eligibility and expectedHash,
	// and atomically replaces relPath under root.
	WriteProjectFile(
		ctx context.Context,
		root, relPath string,
		content []byte,
		expectedHash string,
		policy WriteTargetPolicy,
	) (WriteOutcome, error)
}

// HostFileWriter atomically replaces existing admitted regular host files.
type HostFileWriter interface {
	// WriteHostFile enforces host path policy across symlink hops, validates target eligibility and expectedHash,
	// and atomically replaces the target.
	WriteHostFile(
		ctx context.Context,
		targetPath string,
		content []byte,
		expectedHash string,
		policy WriteTargetPolicy,
	) (WriteOutcome, error)
}

// HostFileReader checks policy without I/O during projection and again when opening.
type HostFileReader interface {
	IsRegular(path string) bool
	IsDenied(path string) bool
	Open(ctx context.Context, path string) (HostFile, error)
}

// HostFile contains a verified regular file and its resolved host path.
type HostFile struct {
	Path    string            // Resolved canonical filesystem path of the opened file.
	Size    int64             // Reported file size in bytes at open time.
	Content io.ReadSeekCloser // Open seekable reader positioned at offset zero.
}
