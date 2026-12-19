// Package workbench coordinates reviewed host choices and managed commands.
package workbench

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	checkout "github.com/n-r-w/subfleet/internal/domain/review"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=workbench -build_constraint=!integration . Directories

// ErrInvalidDirectory identifies a host path that the operator can correct.
var ErrInvalidDirectory = errors.New("invalid directory")

// DirectoryEntry describes a child folder and its direct Git marker.
type DirectoryEntry struct {
	Name, Path string
	IsGit      bool
}

// DirectoryListing contains one level of host navigation.
type DirectoryListing struct {
	Path, HomePath string
	ParentPath     mo.Option[string]
	IsRoot         bool
	Entries        []DirectoryEntry
}

// LaunchOptions lists names and workflow IDs from one publication.
type LaunchOptions struct {
	Names, Workflows []string
	Revision         string
}
type (

	// Catalog reads the current root selection policy.
	Catalog interface{ LaunchOptions() LaunchOptions }

	// Directories resolves host paths, treating Git as optional metadata.
	Directories interface {
		ListDirectories(context.Context, string, bool) (DirectoryListing, error)
		ResolveWorkingDirectory(string) (string, error)
		ResolveGitCommonDir(context.Context, string) (mo.Option[string], error)
	}
)

// Inspection reads workspace origins and operation receipts.
type Inspection interface {
	KnownDirectories(context.Context) ([]string, error)
	ReadImage(context.Context, string, string) ([]byte, error)
	ReadReceipt(context.Context, string) (chat.Intent, chat.Receipt, error)
}

// ReviewOrigin never substitutes an inferred grouping hint for a physical directory.
type ReviewOrigin struct {
	SessionID       mo.Option[string]
	PhysicalCWD     string
	InitialGitError mo.Option[string]
}

// ReviewOrigins returns the task root and its entire verified delegation tree.
type ReviewOrigins interface {
	ReviewDirectories(context.Context, string) ([]ReviewOrigin, error)
}

// ReviewFiles reads the host checkout without using project identity as a path.
type ReviewFiles interface {
	Worktree(ctx context.Context, cwd string) (string, error)
	Search(ctx context.Context, cwd, query string, limit int) ([]string, bool, error)
	Status(ctx context.Context, root string) (checkout.Status, error)
	Patch(ctx context.Context, root, path string) (checkout.Diff, error)
}

// Create pins the reviewed host workspace for admission.
type Create struct {
	Origin                                      delegation.Origin
	Configuration, Revision, Workflow, GitError string
}

// Fleet owns preview, confirmation and independent cancellation.
type Fleet interface {
	Preview(context.Context, branch.Target) (branch.Scope, error)
	Stop(context.Context, chat.Intent, branch.Scope) (chat.Receipt, branch.Scope, error)
}

// Execution owns durable admission and handle lifetimes.
type Execution interface {
	CreateChat(context.Context, chat.Intent, Create) (chat.Receipt, error)
	CommandChat(context.Context, chat.Intent, chat.Request) (chat.Receipt, error)
}
