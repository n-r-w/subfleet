package execution

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

const (
	// readSavedAgentReferences selects one driver's distinct saved delegated bindings, regardless of session status.
	readSavedAgentReferences = `SELECT DISTINCT coalesce(managed_agent_json,''), driver_launch_json
 FROM sessions WHERE driver = ?`
	// readManagedConversationReferences selects persisted managed chat envelopes across all statuses.
	readManagedConversationReferences = `SELECT settings, coalesce(prepared,'') FROM managed_conversations`
)

// ReadSavedAgentReferences returns immutable bindings without interpreting driver payloads.
func (s *Service) ReadSavedAgentReferences(
	ctx context.Context,
	kind driver.Kind,
) (_ []driver.AgentReference, err error) {
	seen := make(map[driver.AgentReference]struct{})
	var refs []driver.AgentReference
	addRef := func(ref driver.AgentReference) {
		if _, dup := seen[ref]; dup {
			return
		}
		seen[ref] = struct{}{}
		refs = append(refs, ref)
	}

	if sessionErr := s.readSessionAgentReferences(ctx, kind, addRef); sessionErr != nil {
		return nil, sessionErr
	}
	if managedErr := s.readManagedAgentReferences(ctx, kind, addRef); managedErr != nil {
		return nil, managedErr
	}
	return refs, nil
}

// readSessionAgentReferences reads delegated session bindings scoped to one driver.
func (s *Service) readSessionAgentReferences(
	ctx context.Context,
	kind driver.Kind,
	addRef func(driver.AgentReference),
) (err error) {
	rows, err := s.db.Reader.QueryContext(ctx, readSavedAgentReferences, kind)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		ref := driver.AgentReference{
			Driver:     kind,
			Definition: "",
			Launch:     "",
		}
		if scanErr := rows.Scan(&ref.Definition, &ref.Launch); scanErr != nil {
			return scanErr
		}
		addRef(ref)
	}
	return rows.Err()
}

// readManagedAgentReferences extracts saved managed-chat references for one driver from existing JSON envelopes.
func (s *Service) readManagedAgentReferences(
	ctx context.Context,
	kind driver.Kind,
	addRef func(driver.AgentReference),
) (err error) {
	rows, err := s.db.Reader.QueryContext(ctx, readManagedConversationReferences)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var settingsRaw, preparedRaw []byte
		if scanErr := rows.Scan(&settingsRaw, &preparedRaw); scanErr != nil {
			return scanErr
		}
		if len(preparedRaw) > 0 {
			var prepared uc.PreparedLaunch
			if decodeErr := json.Unmarshal(preparedRaw, &prepared); decodeErr != nil {
				return fmt.Errorf("decode managed conversation prepared launch: %w", decodeErr)
			}
			if prepared.Driver == kind {
				addRef(driver.AgentReference{
					Driver:     kind,
					Definition: prepared.ManagedAgent,
					Launch:     string(prepared.Snapshot),
				})
			}
			continue
		}
		var settings uc.ManagedSettings
		if decodeErr := json.Unmarshal(settingsRaw, &settings); decodeErr != nil {
			return fmt.Errorf("decode managed conversation settings: %w", decodeErr)
		}
		if settings.Backend.Driver == kind && settings.ManagedAgent != "" {
			addRef(driver.AgentReference{
				Driver:     kind,
				Definition: settings.ManagedAgent,
				Launch:     "",
			})
		}
	}
	return rows.Err()
}
