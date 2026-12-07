package config

import policy "github.com/n-r-w/subfleet/internal/domain/config"

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=config -build_constraint=!integration github.com/n-r-w/subfleet/internal/config DriverConfigDecoder

// DriverConfigDecoder validates the authored settings owned by one driver.
type DriverConfigDecoder interface {
	DecodeBackend(fields Fields, backend policy.Backend) (policy.Backend, error)
	DecodeAgent(fields Fields, agent policy.Agent, backend policy.Backend) ([]byte, error)
}

// ServerConfigDecoder validates a driver's settings under server.
type ServerConfigDecoder interface {
	DecodeServer(fields Fields) ([]byte, error)
}
