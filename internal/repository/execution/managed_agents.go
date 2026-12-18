package execution

import (
	"context"
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// readSavedAgentReferences selects one driver's distinct saved bindings, regardless of session status.
const readSavedAgentReferences = `SELECT DISTINCT coalesce(managed_agent_json,''), driver_launch_json
 FROM sessions WHERE driver = ?`

// ReadSavedAgentReferences returns immutable bindings without interpreting the driver's payloads.
func (s *Service) ReadSavedAgentReferences(
	ctx context.Context,
	kind driver.Kind,
) (_ []driver.AgentReference, err error) {
	rows, err := s.db.Reader.QueryContext(ctx, readSavedAgentReferences, kind)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var refs []driver.AgentReference
	for rows.Next() {
		ref := driver.AgentReference{
			Driver:     kind,
			Definition: "",
			Launch:     "",
		}
		if scanErr := rows.Scan(&ref.Definition, &ref.Launch); scanErr != nil {
			return nil, scanErr
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}
