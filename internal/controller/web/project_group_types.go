package web

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
)

// ProjectGroupSummary describes one durable project group and its assigned projects.
type ProjectGroupSummary struct {
	// Group is the durable catalog entry.
	Group projectgroup.Group
	// ProjectCount counts assigned registered projects.
	ProjectCount int
	// ProjectNames lists assigned project display names sorted case-insensitively.
	ProjectNames []string
}

// ProjectGroupCatalog describes the full project-group catalog and workspace ungrouped totals.
type ProjectGroupCatalog struct {
	// Groups lists all project groups ordered alphabetically.
	Groups []ProjectGroupSummary
	// UngroupedCount counts distinct visible workspace projects with zero assigned groups.
	UngroupedCount int
	// TotalProjectCount counts all distinct visible workspace projects.
	TotalProjectCount int
}

// DeleteProjectGroupResult describes a committed group deletion.
type DeleteProjectGroupResult struct {
	// DeletedID identifies the removed group.
	DeletedID string
	// ClearedCount is the number of project-group membership links removed.
	ClearedCount int
}

// UpdateProjectGeneralRequest updates a project's display name, group memberships, or both atomically.
type UpdateProjectGeneralRequest struct {
	// DisplayName sets or clears the project's label when present.
	DisplayName mo.Option[string]
	// GroupIDs replaces the project's group memberships when present.
	GroupIDs mo.Option[[]string]
}
