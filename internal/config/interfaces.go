package config

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=config -build_constraint=!integration github.com/n-r-w/subfleet/internal/config DriverConfigDecoder,OrchestratorClientConfigDecoder

// DriverConfigDecoder validates the authored settings owned by one driver.
type DriverConfigDecoder interface {
	// AuthoredType identifies the decoder in the YAML backend catalog.
	AuthoredType() string
	// DecodeBackend validates installation options and resolves the optional authored profile.
	DecodeBackend(
		fields fields.Fields,
		backend policy.Backend,
		profile mo.Option[driver.ProfileKind],
	) (policy.Backend, error)
	// DecodeAgent validates role options for a resolved backend.
	DecodeAgent(fields fields.Fields, agent policy.Agent, backend policy.Backend) ([]byte, error)
}

// ManagedConfigDecoder opts a driver into managed orchestrator launches.
type ManagedConfigDecoder interface {
	// SupportsManaged reports whether the runtime implements managed chat execution.
	SupportsManaged() bool
}

// ServerConfigDecoder validates a driver's settings under server.
type ServerConfigDecoder interface {
	DecodeServer(fields fields.Fields) ([]byte, error)
}

// OrchestratorClientConfigDecoder validates one orchestrator client's settings under orchestrator.clients.
type OrchestratorClientConfigDecoder interface {
	DecodeClient(fields fields.Fields) ([]byte, error)
}
