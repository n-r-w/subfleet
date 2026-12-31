// Package projectgroup orchestrates durable project-group catalog CRUD and live invalidation.
package projectgroup

import (
	"context"

	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=projectgroup -build_constraint=!integration

// Repository persists project-group catalog edits and reads usage totals.
type Repository interface {
	// ListGroups reads the sorted catalog and distinct workspace ungrouped counts.
	ListGroups(context.Context) (Catalog, error)
	// CreateGroup inserts a uniquely named group.
	CreateGroup(context.Context, CreateGroupInput) (GroupRecord, error)
	// UpdateGroup renames an existing group while preserving uniqueness.
	UpdateGroup(context.Context, UpdateGroupInput) (GroupRecord, error)
	// DeleteGroup deletes a group and returns how many memberships were cleared.
	DeleteGroup(context.Context, string) (DeleteOutput, error)
}

// Live invalidates Workbench observers after committed catalog edits.
type Live interface {
	// NotifyWorkspaceChanged wakes workspace and project-group observers.
	NotifyWorkspaceChanged()
}

// GroupRecord describes a persisted project group and its assigned projects.
type GroupRecord struct {
	// Group is the persisted catalog entry.
	Group projectgroup.Group
	// ProjectCount counts assigned registered projects.
	ProjectCount int
	// ProjectNames lists assigned project display names sorted case-insensitively.
	ProjectNames []string
}

// Catalog holds the sorted project groups and workspace ungrouped totals.
type Catalog struct {
	// Groups lists all project groups ordered alphabetically.
	Groups []GroupRecord
	// UngroupedCount counts distinct visible workspace projects with zero assigned groups.
	UngroupedCount int
	// TotalProjectCount counts all distinct visible workspace projects.
	TotalProjectCount int
}

// CreateGroupInput carries a validated project group to insert.
type CreateGroupInput struct {
	// ID is the new stable opaque identifier.
	ID string
	// Name is the normalized group display name.
	Name string
}

// UpdateGroupInput carries a validated replacement name for an existing group.
type UpdateGroupInput struct {
	// ID identifies the existing catalog entry.
	ID string
	// Name is the normalized replacement display name.
	Name string
}

// DeleteOutput records the committed group deletion impact.
type DeleteOutput struct {
	// DeletedID identifies the deleted group.
	DeletedID string
	// ClearedCount counts project-group memberships cleared by deletion.
	ClearedCount int
}
