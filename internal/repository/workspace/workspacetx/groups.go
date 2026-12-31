package workspacetx

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
)

// LoadProjectGroupMembershipsTx loads sorted project group IDs keyed by project key inside one transaction.
func LoadProjectGroupMembershipsTx(ctx context.Context, tx *sql.Tx) (_ map[string][]string, err error) {
	const query = `SELECT project_key, group_id FROM project_group_memberships ORDER BY project_key, group_id`
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query project group memberships: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	memberships := make(map[string][]string)
	for rows.Next() {
		var projectKey, groupID string
		if scanErr := rows.Scan(&projectKey, &groupID); scanErr != nil {
			return nil, fmt.Errorf("scan project group membership: %w", scanErr)
		}
		memberships[projectKey] = append(memberships[projectKey], groupID)
	}
	return memberships, rows.Err()
}

// LoadProjectGroupIDsTx loads sorted group IDs assigned to one project inside one transaction.
func LoadProjectGroupIDsTx(ctx context.Context, tx *sql.Tx, projectKey string) (_ []string, err error) {
	const query = `SELECT group_id FROM project_group_memberships WHERE project_key = ? ORDER BY group_id`
	rows, err := tx.QueryContext(ctx, query, projectKey)
	if err != nil {
		return nil, fmt.Errorf("query group IDs for project %q: %w", projectKey, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	ids := make([]string, 0)
	for rows.Next() {
		var groupID string
		if scanErr := rows.Scan(&groupID); scanErr != nil {
			return nil, fmt.Errorf("scan group ID for project %q: %w", projectKey, scanErr)
		}
		ids = append(ids, groupID)
	}
	return ids, rows.Err()
}

// ValidateProjectGroupIDsTx verifies that every normalized group ID exists in project_groups.
func ValidateProjectGroupIDsTx(ctx context.Context, tx *sql.Tx, groupIDs []string) error {
	normalized, err := projectgroup.NormalizeIDs(groupIDs)
	if err != nil {
		return err
	}
	if len(normalized) == 0 {
		return nil
	}
	existing, err := existingGroupIDsTx(ctx, tx, normalized)
	if err != nil {
		return err
	}
	if len(existing) != len(normalized) {
		return projectgroup.ErrNotFound
	}
	return nil
}

// ReplaceProjectGroupsTx validates or filters group IDs and atomically replaces a project's memberships.
func ReplaceProjectGroupsTx(
	ctx context.Context,
	tx *sql.Tx,
	projectKey string,
	groupIDs []string,
	nowMs int64,
	ignoreMissing bool,
) ([]string, error) {
	normalized, err := projectgroup.NormalizeIDs(groupIDs)
	if err != nil {
		return nil, err
	}
	committed := make([]string, 0, len(normalized))
	if len(normalized) > 0 {
		existing, lookupErr := existingGroupIDsTx(ctx, tx, normalized)
		if lookupErr != nil {
			return nil, lookupErr
		}
		if !ignoreMissing && len(existing) != len(normalized) {
			return nil, projectgroup.ErrNotFound
		}
		committed = existing
	}

	const clearQuery = `DELETE FROM project_group_memberships WHERE project_key = ?`
	if _, err = tx.ExecContext(ctx, clearQuery, projectKey); err != nil {
		return nil, fmt.Errorf("clear group memberships for project %q: %w", projectKey, err)
	}
	const insertQuery = `INSERT INTO project_group_memberships(project_key, group_id, created_at_ms) VALUES (?, ?, ?)`
	for _, groupID := range committed {
		if _, err = tx.ExecContext(ctx, insertQuery, projectKey, groupID, nowMs); err != nil {
			return nil, fmt.Errorf("insert group membership %q for project %q: %w", groupID, projectKey, err)
		}
	}
	return committed, nil
}

// existingGroupIDsTx reads the sorted subset of normalized IDs currently present in project_groups.
func existingGroupIDsTx(ctx context.Context, tx *sql.Tx, normalized []string) (_ []string, err error) {
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Errorf("encode project group ids: %w", err)
	}
	const query = `SELECT id FROM project_groups WHERE id IN (SELECT value FROM json_each(?)) ORDER BY id`
	rows, err := tx.QueryContext(ctx, query, string(encoded))
	if err != nil {
		return nil, fmt.Errorf("lookup project groups: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	existing := make([]string, 0, len(normalized))
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr != nil {
			return nil, fmt.Errorf("scan project group id: %w", scanErr)
		}
		existing = append(existing, id)
	}
	return existing, rows.Err()
}
