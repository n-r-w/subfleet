package mcp

import (
	"context"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/session"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=mcp -build_constraint=integration

// CatalogUsecase selects the available launch targets for a verified agent.
type CatalogUsecase interface {
	ListSubagents(ctx context.Context, actor session.Identity) ([]Subagent, error)
}

// Credentials identifies the owner and the agent acting for it.
type Credentials struct {
	Access session.Access
	Token  string
}

// DelegationUsecase admits registrations and runs owner-scoped operations.
type DelegationUsecase interface {
	AdmitRegistration(ctx context.Context, reg session.Registration) (bool, error)
	Initialize(ctx context.Context, access session.Access) (Initialization, error)
	VerifyOrchestrator(ctx context.Context, credentials Credentials) (session.Identity, error)
	Start(ctx context.Context, request StartRequest) (string, error)
	Send(ctx context.Context, credentials Credentials, localID, message string) error
	Stop(ctx context.Context, credentials Credentials, localID string) (session.Outcome, error)
	Status(ctx context.Context, credentials Credentials, localID string) ([]session.View, error)
	Wait(ctx context.Context, request WaitRequest, onProgress func(context.Context, WaitProgress)) (WaitResult, error)
}

// StartRequest selects the first task under a verified identity.
type StartRequest struct {
	Credentials Credentials
	Agent       string
	CWD         string
	Description string
	Prompt      string
}

// WaitRequest selects an owned batch and its observation deadline.
type WaitRequest struct {
	Credentials Credentials
	LocalIDs    []string
	Any         bool
	Timeout     time.Duration
}

// WaitProgress describes committed changes observed in an owned batch.
type WaitProgress struct {
	Settled int
	Total   int
}

// WaitResult returns committed results and any live write-fault outcomes.
type WaitResult struct {
	TimedOut bool
	Results  []session.View
}

// Initialization is the credential an agent uses to address its orchestrator.
type Initialization struct {
	Token string
}

// Subagent describes an available role permitted by the acting agent.
type Subagent struct {
	Name        string
	Description string
}
