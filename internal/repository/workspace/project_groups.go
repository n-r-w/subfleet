package workspace

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
	projectgroupuc "github.com/n-r-w/subfleet/internal/usecase/projectgroup"
)

// ListGroups reads the sorted project-group catalog and workspace ungrouped totals in one read snapshot.
func (s *Service) ListGroups(ctx context.Context) (projectgroupuc.Catalog, error) {
	tx, err := s.db.Reader.BeginTx(ctx, nil)
	if err != nil {
		return projectgroupuc.Catalog{}, fmt.Errorf("begin project group read transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	groups, err := readGroups(ctx, tx)
	if err != nil {
		return projectgroupuc.Catalog{}, err
	}
	assignedProjects, groupNames, err := readMembershipProjectNames(ctx, tx)
	if err != nil {
		return projectgroupuc.Catalog{}, err
	}
	allProjectKeys, err := readVisibleWorkspaceProjectKeys(ctx, tx)
	if err != nil {
		return projectgroupuc.Catalog{}, err
	}

	records := make([]projectgroupuc.GroupRecord, 0, len(groups))
	for _, group := range groups {
		names := groupNames[group.ID]
		sortNamesCaseInsensitive(names)
		records = append(records, projectgroupuc.GroupRecord{
			Group:        group,
			ProjectCount: len(names),
			ProjectNames: names,
		})
	}
	sortGroupRecords(records)

	ungroupedCount := 0
	for key := range allProjectKeys {
		if _, assigned := assignedProjects[key]; !assigned {
			ungroupedCount++
		}
	}
	return projectgroupuc.Catalog{
		Groups:            records,
		UngroupedCount:    ungroupedCount,
		TotalProjectCount: len(allProjectKeys),
	}, nil
}

// CreateGroup inserts a uniquely named project group inside a serialized writer transaction.
func (s *Service) CreateGroup(
	ctx context.Context,
	input projectgroupuc.CreateGroupInput,
) (projectgroupuc.GroupRecord, error) {
	var result projectgroupuc.GroupRecord
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		existing, err := readGroups(ctx, tx)
		if err != nil {
			return err
		}
		if projectgroup.HasDuplicateName(existing, input.Name, "") {
			return projectgroup.ErrDuplicateName
		}
		now := currentMs()
		const insertQuery = `INSERT INTO project_groups(id, name, created_at_ms, updated_at_ms) VALUES (?, ?, ?3, ?3)`
		if _, writeErr := tx.ExecContext(ctx, insertQuery, input.ID, input.Name, now); writeErr != nil {
			return fmt.Errorf("insert project group: %w", writeErr)
		}
		result = projectgroupuc.GroupRecord{
			Group: projectgroup.Group{
				ID:          input.ID,
				Name:        input.Name,
				CreatedAtMs: now,
				UpdatedAtMs: now,
			},
			ProjectCount: 0,
			ProjectNames: nil,
		}
		return nil
	})
	return result, err
}

// UpdateGroup renames an existing project group while preserving Unicode case-folded uniqueness.
func (s *Service) UpdateGroup(
	ctx context.Context,
	input projectgroupuc.UpdateGroupInput,
) (projectgroupuc.GroupRecord, error) {
	var result projectgroupuc.GroupRecord
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		existing, err := readGroups(ctx, tx)
		if err != nil {
			return err
		}
		group, found := findGroup(existing, input.ID)
		if !found {
			return projectgroup.ErrNotFound
		}
		if projectgroup.HasDuplicateName(existing, input.Name, input.ID) {
			return projectgroup.ErrDuplicateName
		}
		now := currentMs()
		const updateQuery = `UPDATE project_groups SET name = ?, updated_at_ms = ? WHERE id = ?`
		if _, writeErr := tx.ExecContext(ctx, updateQuery, input.Name, now, input.ID); writeErr != nil {
			return fmt.Errorf("update project group %q: %w", input.ID, writeErr)
		}
		names, err := readGroupProjectNames(ctx, tx, input.ID)
		if err != nil {
			return err
		}
		sortNamesCaseInsensitive(names)
		group.Name = input.Name
		group.UpdatedAtMs = now
		result = projectgroupuc.GroupRecord{
			Group:        group,
			ProjectCount: len(names),
			ProjectNames: names,
		}
		return nil
	})
	return result, err
}

// DeleteGroup removes a group and returns how many project memberships cascaded away.
func (s *Service) DeleteGroup(ctx context.Context, id string) (projectgroupuc.DeleteOutput, error) {
	var result projectgroupuc.DeleteOutput
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		const existsQuery = `SELECT EXISTS(SELECT 1 FROM project_groups WHERE id = ?)`
		var exists bool
		if scanErr := tx.QueryRowContext(ctx, existsQuery, id).Scan(&exists); scanErr != nil {
			return fmt.Errorf("check project group %q: %w", id, scanErr)
		}
		if !exists {
			return projectgroup.ErrNotFound
		}
		// Foreign-key cascade deletes are not counted by DELETE, so count memberships first.
		const countQuery = `SELECT count(*) FROM project_group_memberships WHERE group_id = ?`
		var cleared int
		if scanErr := tx.QueryRowContext(ctx, countQuery, id).Scan(&cleared); scanErr != nil {
			return fmt.Errorf("count memberships for project group %q: %w", id, scanErr)
		}
		const deleteQuery = `DELETE FROM project_groups WHERE id = ?`
		if _, writeErr := tx.ExecContext(ctx, deleteQuery, id); writeErr != nil {
			return fmt.Errorf("delete project group %q: %w", id, writeErr)
		}
		result = projectgroupuc.DeleteOutput{
			DeletedID:    id,
			ClearedCount: cleared,
		}
		return nil
	})
	return result, err
}

// ValidateProjectGroupIDs verifies that every supplied group ID exists in project_groups.
func (s *Service) ValidateProjectGroupIDs(ctx context.Context, groupIDs []string) error {
	tx, err := s.db.Reader.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin project group validation transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	return workspacetx.ValidateProjectGroupIDsTx(ctx, tx, groupIDs)
}

// scanGroup decodes one durable project_groups row.
func scanGroup(row workspacetx.Scanner) (projectgroup.Group, error) {
	var g projectgroup.Group
	err := row.Scan(&g.ID, &g.Name, &g.CreatedAtMs, &g.UpdatedAtMs)
	return g, err
}

// readGroups loads all durable project groups from a consistent snapshot or transaction.
func readGroups(ctx context.Context, db queryer) ([]projectgroup.Group, error) {
	const query = `SELECT id, name, created_at_ms, updated_at_ms FROM project_groups`
	groups, err := selectMany(ctx, db, query, scanGroup)
	if err != nil {
		return nil, fmt.Errorf("query project groups: %w", err)
	}
	return groups, nil
}

// findGroup locates a catalog entry by its immutable ID.
func findGroup(groups []projectgroup.Group, id string) (projectgroup.Group, bool) {
	for _, group := range groups {
		if group.ID == id {
			return group, true
		}
	}
	return projectgroup.Group{}, false
}

// readMembershipProjectNames loads assigned project keys and per-group display labels.
func readMembershipProjectNames(
	ctx context.Context,
	db queryer,
) (assigned map[string]struct{}, byGroup map[string][]string, err error) {
	const query = `SELECT m.project_key, m.group_id, coalesce(p.display_name, p.name)
 FROM project_group_memberships m
 JOIN projects p ON p.key = m.project_key`
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, nil, fmt.Errorf("query project group memberships: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	assigned = make(map[string]struct{})
	byGroup = make(map[string][]string)
	for rows.Next() {
		var projectKey, groupID, projectName string
		if scanErr := rows.Scan(&projectKey, &groupID, &projectName); scanErr != nil {
			return nil, nil, fmt.Errorf("scan project group membership label: %w", scanErr)
		}
		assigned[projectKey] = struct{}{}
		byGroup[groupID] = append(byGroup[groupID], projectName)
	}
	return assigned, byGroup, rows.Err()
}

// readGroupProjectNames reads display labels for projects assigned to one group.
func readGroupProjectNames(ctx context.Context, db queryer, groupID string) (_ []string, err error) {
	const query = `SELECT coalesce(p.display_name, p.name)
 FROM project_group_memberships m
 JOIN projects p ON p.key = m.project_key
 WHERE m.group_id = ?`
	rows, err := db.QueryContext(ctx, query, groupID)
	if err != nil {
		return nil, fmt.Errorf("query project names for group %q: %w", groupID, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	var names []string
	for rows.Next() {
		var name string
		if scanErr := rows.Scan(&name); scanErr != nil {
			return nil, fmt.Errorf("scan project name for group %q: %w", groupID, scanErr)
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// readVisibleWorkspaceProjectKeys unions visible registered projects with observed and pathless navigation origins.
func readVisibleWorkspaceProjectKeys(ctx context.Context, db queryer) (map[string]struct{}, error) {
	keys := make(map[string]struct{})
	if err := readVisibleRegisteredProjectKeys(ctx, db, keys); err != nil {
		return nil, err
	}
	if err := readVisibleNavigationProjectKeys(ctx, db, keys); err != nil {
		return nil, err
	}
	return keys, nil
}

// readVisibleRegisteredProjectKeys adds keys for explicitly registered or configured projects to keys.
func readVisibleRegisteredProjectKeys(ctx context.Context, db queryer, keys map[string]struct{}) (err error) {
	const registeredQuery = `SELECT key FROM projects
 WHERE explicit = 1
    OR setup_script IS NOT NULL
    OR EXISTS(SELECT 1 FROM worktrees w WHERE w.project_key = projects.key AND w.status = ?)`
	rows, err := db.QueryContext(ctx, registeredQuery, workspace.WorktreeStatusReady)
	if err != nil {
		return fmt.Errorf("query visible registered projects: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	for rows.Next() {
		var key string
		if scanErr := rows.Scan(&key); scanErr != nil {
			return fmt.Errorf("scan visible registered project key: %w", scanErr)
		}
		keys[key] = struct{}{}
	}
	return rows.Err()
}

// readVisibleNavigationProjectKeys adds canonical keys for observed and pathless navigation roots to keys.
func readVisibleNavigationProjectKeys(ctx context.Context, db queryer, keys map[string]struct{}) (err error) {
	const originsQuery = `WITH ` + taskroot.NavigationCTE + `
 SELECT DISTINCT origin_git_common_dir, origin_physical_cwd FROM navigation_roots`
	rows, err := db.QueryContext(ctx, originsQuery)
	if err != nil {
		return fmt.Errorf("query visible navigation project origins: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	for rows.Next() {
		var gitCommonDir, physicalCWD string
		if scanErr := rows.Scan(&gitCommonDir, &physicalCWD); scanErr != nil {
			return fmt.Errorf("scan visible navigation project origin: %w", scanErr)
		}
		keys[projectid.Key(gitCommonDir, physicalCWD)] = struct{}{}
	}
	return rows.Err()
}

// sortNamesCaseInsensitive orders display names alphabetically without case sensitivity.
func sortNamesCaseInsensitive(names []string) {
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a), strings.ToLower(b)), cmp.Compare(a, b))
	})
}

// sortGroupRecords orders catalog entries alphabetically by case-folded name and then stable ID.
func sortGroupRecords(records []projectgroupuc.GroupRecord) {
	slices.SortFunc(records, func(a, b projectgroupuc.GroupRecord) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(a.Group.Name), strings.ToLower(b.Group.Name)),
			cmp.Compare(a.Group.ID, b.Group.ID),
		)
	})
}
