package execution

import (
	"context"
	"encoding/json/v2"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// launchColumns read the bound physical workspace, immutable settings and the latest handler binding.
const launchColumns = `s.physical_cwd,s.git_common_dir,s.agent,s.backend,s.initiator,
 s.` + registration.AcceptedSession + `,
 coalesce(s.backend_session_id,''),
 s.driver,coalesce(s.handler_id,''),coalesce(s.installed_version,''),s.driver_launch_json,s.launch_settings_json,
 s.prompt_number,coalesce(s.managed_agent_json,''),coalesce(s.observation_json,''),
 s.runtime_json IS NOT NULL AND coalesce((SELECT b.kind FROM session_events b
   WHERE b.session_id=s.id
     AND b.kind IN ('` + string(
	execution.RuntimeCleanupBlocked,
) + `','` + string(
	execution.RuntimeBound,
) + `')
   ORDER BY b.seq DESC LIMIT 1) = '` + string(
	execution.RuntimeCleanupBlocked,
) + `',0)`

// selectLaunch reads the saved launch for an authorized global identity.
const selectLaunch = `SELECT ` + launchColumns + `,coalesce(s.runtime_json,'') FROM sessions s WHERE s.id=?`

// ReadLaunch loads settings without consulting the active catalog.
func (s *Service) ReadLaunch(ctx context.Context, id string) (executionuc.SavedLaunch, string, error) {
	var saved executionuc.SavedLaunch
	var settingsJSON []byte
	var runtime string
	saved.Request.ID = id
	fields := launchFields(&saved, &settingsJSON)
	if err := s.db.Reader.QueryRowContext(ctx, selectLaunch, id).Scan(append(fields, &runtime)...); err != nil {
		return executionuc.SavedLaunch{}, "", fmt.Errorf("read launch for %s: %w", id, err)
	}
	if err := decodeLaunchSettings(&saved, settingsJSON); err != nil {
		return executionuc.SavedLaunch{}, "", err
	}
	return saved, runtime, nil
}

// launchFields matches the common launch columns used for continuation and restoration.
func launchFields(saved *executionuc.SavedLaunch, settingsJSON *[]byte) []any {
	return []any{
		&saved.Request.PhysicalCWD,
		&saved.GitCommonDir,
		&saved.Request.Agent,
		&saved.Backend,
		&saved.Initiator,
		&saved.Accepted,
		&saved.Request.BackendID,
		&saved.Prepared.Driver,
		&saved.Prepared.HandlerID,
		&saved.Prepared.InstalledVersion,
		&saved.Prepared.Snapshot,
		settingsJSON,
		&saved.PromptNumber,
		&saved.Prepared.ManagedAgent,
		&saved.Request.Observation,
		&saved.CleanupBlocked,
	}
}

// decodeLaunchSettings extracts the saved values without applying current policy.
func decodeLaunchSettings(saved *executionuc.SavedLaunch, data []byte) error {
	var settings launchRecord
	if err := json.Unmarshal(data, &settings); err != nil {
		return fmt.Errorf("decode launch for %s: %w", saved.Request.ID, err)
	}
	saved.Request.Depth = settings.Depth
	saved.IdleTTLSeconds = settings.IdleTTLSeconds
	saved.Model = settings.Model
	saved.Thinking = settings.Thinking
	if saved.Backend == "" {
		saved.Backend = settings.Backend
	}
	return nil
}
