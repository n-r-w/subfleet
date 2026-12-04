package mcp

import (
	"context"
	"time"

	"github.com/n-r-w/subfleet-go/internal/domain/session"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=mcp -build_constraint=integration

// CatalogUsecase resolves a connection's caller and lists the available roles it may use.
type CatalogUsecase interface {
	ResolveInitialCaller(requested string) (string, error)
	ListSubagents(ctx context.Context, boundCaller string) ([]Subagent, error)
}

// DelegationUsecase initializes orchestrators and runs their owner-scoped operations.
type DelegationUsecase interface {
	Initialize(ctx context.Context) (Initialization, error)
	VerifyOrchestrator(ctx context.Context, token string) error
	Start(ctx context.Context, request StartRequest) (string, error)
	Send(ctx context.Context, token, localID, message string) error
	Stop(ctx context.Context, token, localID string) (session.Outcome, error)
	Status(ctx context.Context, token, localID string) ([]session.View, error)
	Wait(ctx context.Context, request WaitRequest, onProgress func(context.Context, WaitProgress)) (WaitResult, error)
}

// StartRequest selects the first task using the connection's bound caller and depth.
type StartRequest struct {
	Token       string
	Caller      string
	Depth       uint64
	Agent       string
	CWD         string
	Description string
	Prompt      string
}

// WaitRequest selects an owned batch and its observation deadline.
type WaitRequest struct {
	Token    string
	LocalIDs []string
	Any      bool
	Timeout  time.Duration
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

// Initialization is the credential a host agent uses to address its orchestrator.
type Initialization struct {
	Token string
}

// Subagent describes an available role permitted by the bound caller.
type Subagent struct {
	Name        string
	Description string
}
