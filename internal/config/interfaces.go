package config

import policy "github.com/n-r-w/subfleet-go/internal/domain/config"

// DriverConfigDecoder validates the authored settings owned by one driver.
type DriverConfigDecoder interface {
	DecodeBackend(fields Fields, backend policy.Backend) (policy.Backend, error)
	DecodeAgent(fields Fields, agent policy.Agent, backend policy.Backend) ([]byte, error)
}

// ServerConfigDecoder validates a driver's settings under server.
type ServerConfigDecoder interface {
	DecodeServer(fields Fields) ([]byte, error)
}
