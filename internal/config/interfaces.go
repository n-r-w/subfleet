package config

import (
	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=config -build_constraint=!integration github.com/n-r-w/subfleet/internal/config DriverConfigDecoder,OrchestratorClientConfigDecoder

// DriverConfigDecoder validates the authored settings owned by one driver.
type DriverConfigDecoder interface {
	DecodeBackend(fields fields.Fields, backend policy.Backend) (policy.Backend, error)
	DecodeAgent(fields fields.Fields, agent policy.Agent, backend policy.Backend) ([]byte, error)
}

// ServerConfigDecoder validates a driver's settings under server.
type ServerConfigDecoder interface {
	DecodeServer(fields fields.Fields) ([]byte, error)
}

// OrchestratorClientConfigDecoder validates one orchestrator client's settings under orchestrator.clients.
type OrchestratorClientConfigDecoder interface {
	DecodeClient(fields fields.Fields) ([]byte, error)
}
