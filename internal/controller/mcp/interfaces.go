package mcp

import "context"

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=mcp -build_constraint=integration

// CatalogUsecase resolves a connection's caller and lists the available roles it may use.
type CatalogUsecase interface {
	ResolveInitialCaller(requested string) (string, error)
	ListSubagents(ctx context.Context, boundCaller string) ([]Subagent, error)
}

// DelegationUsecase issues and verifies durable orchestrator credentials.
type DelegationUsecase interface {
	Initialize(ctx context.Context) (Initialization, error)
	VerifyOrchestrator(ctx context.Context, token string) error
}

// Initialization is the credential a host agent uses to address its orchestrator.
type Initialization struct {
	Token string
}

// Subagent describes an available role permitted by the bound caller.
type Subagent struct {
	Name        string
	Description string
}
