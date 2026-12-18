// Package workbench coordinates reviewed host choices and managed commands.
package workbench

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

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
