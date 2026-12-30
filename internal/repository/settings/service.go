// Package settings persists sparse explicit settings in the daemon database.
package settings

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/settings"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	settingsuc "github.com/n-r-w/subfleet/internal/usecase/settings"
)

// Service stores preference overrides in SQLite.
type Service struct{ db *sqlite.Service }

// Verify that the SQLite adapter supplies the settings persistence contract.
var _ settingsuc.Store = (*Service)(nil)

// New binds settings persistence to the daemon database.
func New(db *sqlite.Service) *Service { return &Service{db: db} }

// ProjectExists reports whether a registered project exists.
func (s *Service) ProjectExists(ctx context.Context, projectKey string) (bool, error) {
	return projectExists(s.db.Reader.QueryRowContext(ctx, projectExistsSQL, projectKey))
}

// Get reads known explicit fields without exposing repository JSON.
func (s *Service) Get(ctx context.Context, scope settings.Scope, projectKey string, namespace settings.Namespace,
	kinds map[string]settings.ValueKind,
) (map[string]settings.Value, error) {
	payload, err := readPayload(s.db.Reader.QueryRowContext(ctx, selectPayloadSQL, scope, projectKey, namespace))
	if err != nil {
		return nil, err
	}
	values := make(map[string]settings.Value, len(kinds))
	for key, kind := range kinds {
		raw, ok := payload[key]
		if !ok {
			continue
		}
		value, decodeErr := decodeValue(kind, raw)
		if decodeErr != nil {
			return nil, fmt.Errorf("decode settings field %q: %w", key, decodeErr)
		}
		values[key] = value
	}
	return values, nil
}

// ApplyPatch atomically merges a namespace mutation.
func (s *Service) ApplyPatch(ctx context.Context, mutation settingsuc.PatchMutation) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		if mutation.Scope == settings.ScopeProject {
			if err := checkProjectWrite(ctx, tx, mutation.ProjectKey); err != nil {
				return err
			}
		}
		payload, err := readPayload(
			tx.QueryRowContext(ctx, selectPayloadSQL, mutation.Scope, mutation.ProjectKey, mutation.Namespace),
		)
		if err != nil {
			return err
		}
		for key, value := range mutation.Set {
			raw, encodeErr := encodeValue(value)
			if encodeErr != nil {
				return fmt.Errorf("encode settings field %q: %w", key, encodeErr)
			}
			payload[key] = raw
		}
		for _, key := range mutation.Reset {
			delete(payload, key)
		}
		return writePayload(ctx, tx, mutation, payload)
	})
}

// SQL for project admission and namespace-level reads and writes.
const (
	projectExistsSQL = `SELECT EXISTS(SELECT 1 FROM projects WHERE key = ?)`
	selectPayloadSQL = `SELECT payload_json FROM shared_settings WHERE scope = ? AND project_key = ? AND namespace = ?`
	deletePayloadSQL = `DELETE FROM shared_settings WHERE scope = ? AND project_key = ? AND namespace = ?`
	upsertPayloadSQL = `INSERT INTO shared_settings(scope, project_key, namespace, payload_json, updated_at_ms)
 VALUES(?, ?, ?, ?, ?) ON CONFLICT(scope, project_key, namespace) DO UPDATE
 SET payload_json = excluded.payload_json, updated_at_ms = excluded.updated_at_ms`
)

// projectExists reads registration from either pool, including inside the writer transaction.
func projectExists(row *sql.Row) (bool, error) {
	var exists bool
	if err := row.Scan(&exists); err != nil {
		return false, fmt.Errorf("check settings project registration: %w", err)
	}
	return exists, nil
}

// checkProjectWrite enforces lifecycle exclusions on the same connection as the write.
func checkProjectWrite(ctx context.Context, tx *sql.Tx, projectKey string) error {
	deleting, err := taskroot.CheckProjectDeleting(ctx, tx, projectKey)
	if err != nil {
		return fmt.Errorf("check settings project deletion: %w", err)
	}
	if deleting {
		return workspace.ErrProjectDeleting
	}
	exists, err := projectExists(tx.QueryRowContext(ctx, projectExistsSQL, projectKey))
	if err != nil {
		return err
	}
	if !exists {
		return workspace.ErrProjectNotFound
	}
	return nil
}

// readPayload preserves raw JSON values so writes do not interpret unrecognized fields.
func readPayload(row *sql.Row) (map[string]jsontext.Value, error) {
	var raw []byte
	payload := make(map[string]jsontext.Value)
	if err := row.Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return payload, nil
		}
		return nil, fmt.Errorf("read settings payload: %w", err)
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("decode settings object: %w", err)
	}
	return payload, nil
}

// writePayload keeps empty override rows out of durable storage.
func writePayload(
	ctx context.Context,
	tx *sql.Tx,
	mutation settingsuc.PatchMutation,
	payload map[string]jsontext.Value,
) error {
	if len(payload) == 0 {
		if _, err := tx.ExecContext(
			ctx,
			deletePayloadSQL,
			mutation.Scope,
			mutation.ProjectKey,
			mutation.Namespace,
		); err != nil {
			return fmt.Errorf("delete empty settings: %w", err)
		}
		return nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode settings object: %w", err)
	}
	if _, err = tx.ExecContext(
		ctx,
		upsertPayloadSQL,
		mutation.Scope,
		mutation.ProjectKey,
		mutation.Namespace,
		string(raw),
		mutation.UpdatedAtMs,
	); err != nil {
		return fmt.Errorf("write settings payload: %w", err)
	}
	return nil
}

// decodeValue enforces the registered type without treating JSON null as a zero value.
func decodeValue(kind settings.ValueKind, raw jsontext.Value) (settings.Value, error) {
	switch kind {
	case settings.KindString:
		if raw.Kind() == jsontext.KindString {
			var value string
			err := json.Unmarshal(raw, &value)
			return settings.StringValue(value), err
		}
	case settings.KindBool:
		if raw.Kind() == jsontext.KindTrue || raw.Kind() == jsontext.KindFalse {
			return settings.BoolValue(raw.Kind() == jsontext.KindTrue), nil
		}
	case settings.KindStringList:
		if raw.Kind() == jsontext.KindBeginArray {
			return decodeStringList(raw)
		}
	}
	return settings.Value{}, fmt.Errorf("expected %s, got JSON %s", kind, raw.Kind())
}

// decodeStringList rejects non-string elements before they can become zero values.
func decodeStringList(raw jsontext.Value) (settings.Value, error) {
	var elements []jsontext.Value
	if err := json.Unmarshal(raw, &elements); err != nil {
		return settings.Value{}, err
	}
	values := make([]string, len(elements))
	for i, element := range elements {
		if element.Kind() != jsontext.KindString {
			return settings.Value{}, fmt.Errorf("expected string at index %d, got JSON %s", i, element.Kind())
		}
		if err := json.Unmarshal(element, &values[i]); err != nil {
			return settings.Value{}, err
		}
	}
	return settings.StringListValue(values), nil
}

// encodeValue writes only the active arm, with no wire-envelope metadata.
func encodeValue(value settings.Value) (jsontext.Value, error) {
	switch value.Kind {
	case settings.KindString:
		return json.Marshal(value.String)
	case settings.KindBool:
		return json.Marshal(value.Bool)
	case settings.KindStringList:
		return json.Marshal(value.StringList)
	default:
		return nil, fmt.Errorf("unsupported settings kind %q", value.Kind)
	}
}
