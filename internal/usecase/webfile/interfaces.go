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
	ErrDenied     = errors.New("protected path")
	ErrNotFound   = errors.New("missing host file")
	ErrPermission = errors.New("host permission denied")
	ErrNonRegular = errors.New("non-regular host file")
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
	Kind       BrowserOwnerKind  // Kind of owner to verify.
	OwnerID    string            // Task identifier or registered project key.
	WorktreeID mo.Option[string] // Linked checkout selector for project-relative opens.
}

// NewBrowserOpenOwner converts a validated browser target to its admission identity.
func NewBrowserOpenOwner(target web.FileBrowserTarget) BrowserOpenOwner {
	kind, id := BrowserOwnerTask, target.TaskID
	if target.Kind == web.TargetKindProject {
		kind, id = BrowserOwnerProject, target.ProjectKey
	}
	return BrowserOpenOwner{
		Kind:       kind,
		OwnerID:    id,
		WorktreeID: target.WorktreeID,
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

// BrowserPathResolver admits requested paths before any browser grant is issued.
type BrowserPathResolver interface {
	// ResolveProjectFile verifies a checkout and admits a path within it.
	ResolveProjectFile(ctx context.Context, owner BrowserOpenOwner, relPath string) (string, error)
	// ResolveHostFile verifies the owner and admits a host path.
	ResolveHostFile(ctx context.Context, owner BrowserOpenOwner, hostPath string) (string, error)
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
