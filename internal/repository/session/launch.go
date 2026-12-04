package session

import (
	"context"
	"encoding/json/v2"
	"fmt"

	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// selectLaunch reads immutable settings and the latest binding for an authorized global identity.
const selectLaunch = `SELECT cwd,agent,coalesce(backend_session_id,''),driver,coalesce(handler_id,''),
 coalesce(installed_version,''),driver_launch_json,launch_settings_json,prompt_number,
 coalesce(managed_agent_json,''),coalesce(observation_json,'') FROM sessions WHERE id=?`

// ReadLaunch loads settings without consulting the active catalog.
func (s *Service) ReadLaunch(ctx context.Context, id string) (session.SavedLaunch, error) {
	var saved session.SavedLaunch
	var settingsJSON []byte
	saved.Request.ID = id
	err := s.reader.QueryRowContext(ctx, selectLaunch, id).Scan(
		&saved.Request.CWD, &saved.Request.Agent, &saved.Request.BackendID,
		&saved.Prepared.Driver, &saved.Prepared.HandlerID, &saved.Prepared.InstalledVersion,
		&saved.Prepared.Snapshot, &settingsJSON, &saved.PromptNumber,
		&saved.Prepared.ManagedAgent, &saved.Request.Observation,
	)
	if err != nil {
		return session.SavedLaunch{}, fmt.Errorf("read launch for %s: %w", id, err)
	}
	var settings launchRecord
	if decodeErr := json.Unmarshal(settingsJSON, &settings); decodeErr != nil {
		return session.SavedLaunch{}, fmt.Errorf("decode launch for %s: %w", id, decodeErr)
	}
	saved.Request.Depth = settings.Depth
	saved.IdleTTLSeconds = settings.IdleTTLSeconds
	return saved, nil
}
