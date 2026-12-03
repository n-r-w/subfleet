package mcp

import "context"

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=mcp -build_constraint=integration

// CatalogUsecase resolves the initial caller of a new connection.
type CatalogUsecase interface {
	ResolveInitialCaller(requested string) (string, error)
}

// DelegationUsecase creates a durable orchestrator credential.
type DelegationUsecase interface {
	Initialize(ctx context.Context) (Initialization, error)
}

// Initialization is the credential a host agent uses to address its orchestrator.
type Initialization struct {
	Token string
}
