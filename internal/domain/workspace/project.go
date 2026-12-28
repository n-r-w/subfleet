// Package workspace defines project and worktree entities and invariants.
package workspace

import "github.com/samber/mo"

// Project identifies a registered workspace root.
type Project struct {
	// MemoryExcluded prevents global retrieval and indexing of this project's history.
	MemoryExcluded bool
	// Key is the stable project identity.
	Key string
	// DisplayName overrides the folder label on user-facing surfaces.
	DisplayName mo.Option[string]
	// Name is the canonical folder name used for workspace operations.
	Name string
	// RootPath is the canonical main checkout or non-Git directory.
	RootPath string
	// GitCommonDir is the canonical shared Git metadata directory, when present.
	GitCommonDir mo.Option[string]
	// Explicit records explicit registration or a managed launch.
	Explicit bool
	// SetupScript holds the optional worktree setup script.
	SetupScript mo.Option[string]
	// CreatedAtMs records creation in Unix milliseconds.
	CreatedAtMs int64
	// UpdatedAtMs records the last update in Unix milliseconds.
	UpdatedAtMs int64
}

// Label returns the user-facing name without affecting checkout paths.
func (p Project) Label() string { return p.DisplayName.OrElse(p.Name) }

// IsGit reports whether the project has shared Git metadata.
func (p Project) IsGit() bool { return p.GitCommonDir.IsSome() }
