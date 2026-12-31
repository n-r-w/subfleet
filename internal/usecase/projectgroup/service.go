package projectgroup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
)

// Group ID format for operator-created project groups.
const (
	groupIDPrefix = "grp_"
	groupIDBytes  = 8
)

// Service coordinates project-group validation, persistence, and live notifications.
type Service struct {
	repo Repository
	live Live
}

// Verify the controller-facing project-group catalog contract.
var _ web.ProjectGroupUsecase = (*Service)(nil)

// New constructs the project-group catalog use case.
func New(repo Repository, live Live) *Service {
	return &Service{
		repo: repo,
		live: live,
	}
}

// ListProjectGroups reads the catalog without notifying observers.
func (s *Service) ListProjectGroups(ctx context.Context) (web.ProjectGroupCatalog, error) {
	catalog, err := s.repo.ListGroups(ctx)
	if err != nil {
		return web.ProjectGroupCatalog{}, fmt.Errorf("list project groups: %w", err)
	}
	return web.ProjectGroupCatalog{
		Groups:            lo.Map(catalog.Groups, groupSummary),
		UngroupedCount:    catalog.UngroupedCount,
		TotalProjectCount: catalog.TotalProjectCount,
	}, nil
}

// CreateProjectGroup validates a name, assigns a stable ID, persists, and notifies observers.
func (s *Service) CreateProjectGroup(ctx context.Context, rawName string) (web.ProjectGroupSummary, error) {
	name, err := projectgroup.NormalizeName(rawName)
	if err != nil {
		return web.ProjectGroupSummary{}, err
	}
	var raw [groupIDBytes]byte
	_, _ = rand.Read(raw[:])
	record, err := s.repo.CreateGroup(ctx, CreateGroupInput{
		ID:   groupIDPrefix + hex.EncodeToString(raw[:]),
		Name: name,
	})
	if err != nil {
		return web.ProjectGroupSummary{}, fmt.Errorf("create project group: %w", err)
	}
	s.live.NotifyWorkspaceChanged()
	return groupSummary(record, 0), nil
}

// UpdateProjectGroup validates a replacement name, persists, and notifies observers.
func (s *Service) UpdateProjectGroup(ctx context.Context, id, rawName string) (web.ProjectGroupSummary, error) {
	name, err := projectgroup.NormalizeName(rawName)
	if err != nil {
		return web.ProjectGroupSummary{}, err
	}
	record, err := s.repo.UpdateGroup(ctx, UpdateGroupInput{
		ID:   id,
		Name: name,
	})
	if err != nil {
		return web.ProjectGroupSummary{}, fmt.Errorf("update project group %q: %w", id, err)
	}
	s.live.NotifyWorkspaceChanged()
	return groupSummary(record, 0), nil
}

// DeleteProjectGroup removes a group, notifies observers, and returns the cleared count.
func (s *Service) DeleteProjectGroup(ctx context.Context, id string) (web.DeleteProjectGroupResult, error) {
	out, err := s.repo.DeleteGroup(ctx, id)
	if err != nil {
		return web.DeleteProjectGroupResult{}, fmt.Errorf("delete project group %q: %w", id, err)
	}
	s.live.NotifyWorkspaceChanged()
	return web.DeleteProjectGroupResult{
		DeletedID:    out.DeletedID,
		ClearedCount: out.ClearedCount,
	}, nil
}

// groupSummary maps repository group usage counts to the Workbench contract.
func groupSummary(record GroupRecord, _ int) web.ProjectGroupSummary {
	return web.ProjectGroupSummary{
		Group:        record.Group,
		ProjectCount: record.ProjectCount,
		ProjectNames: record.ProjectNames,
	}
}
