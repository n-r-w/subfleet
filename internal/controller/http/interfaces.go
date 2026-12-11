package http

import (
	"context"
	"errors"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/catalog"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// ReloadUsecase applies configuration independently of the connection after admission.
type ReloadUsecase interface {
	Reload(context.Context) (warning, err error)
}

// ErrReloadClosed reports that the daemon stopped admitting reloads.
var ErrReloadClosed = errors.New("configuration reload admission is closed")

// CatalogUsecase provides operator views of configured backends and roles.
type CatalogUsecase interface {
	CheckBackends(ctx context.Context) map[string]catalog.Availability
	ListAgents(ctx context.Context, requested mo.Option[string]) (AgentCatalog, error)
}

// AgentCatalog is the catalog visible under an optional caller filter.
type AgentCatalog struct {
	Caller mo.Option[string]
	Agents []Agent
}

// Agent describes a configured role and the outcome of checking its backend.
type Agent struct {
	Name         string
	Description  string
	Backend      string
	Driver       driver.Kind
	Model        string
	Tags         []string
	Availability catalog.Availability
}

//go:generate go tool mockgen -destination=inspection_mock_test.go -package=http github.com/n-r-w/subfleet/internal/controller/http OperatorUsecase,HistoryStream

// OperatorUsecase supplies inspected session state and committed history.
type OperatorUsecase interface {
	ListSessions(context.Context, SessionSelection) (SessionListing, error)
	OpenHistory(context.Context, HistoryRequest) (HistoryStream, error)
}

// SessionSelection is the optional project and caller scope of an inspection.
type SessionSelection struct {
	Caller       mo.Option[string]
	Project      mo.Option[string]
	GitCommonDir mo.Option[string]
}

// SessionListing contains the sessions visible to the resolved caller, if one was selected.
type SessionListing struct {
	Caller   mo.Option[string]
	Sessions []SessionSummary
}

// SessionSummary contains the fields needed to present an inspected session in the Operator list.
type SessionSummary struct {
	View                                             state.View
	Owner, Caller, Backend, Driver, CWD, PhysicalCWD string
	BackendID, HandlerID, InstalledVersion           string
	PromptNumber                                     int64
	CreatedAt, UpdatedAt                             time.Time
	LastTurnAt                                       mo.Option[time.Time]
	BackendAgent, Model                              mo.Option[string]
	WriteFault                                       mo.Option[state.FailureError]
	AttachHint                                       state.AttachHint
}

// HistoryRequest identifies a session by its global ID and opens an exclusive replay cursor.
type HistoryRequest struct {
	Selection SessionSelection
	ID        string
	After     int64
	Live      bool
}

// HistoryStream reads committed events until snapshot EOF, cancellation, or loss of visibility.
type HistoryStream interface {
	Next(context.Context) (state.HistoryEvent, error)
	Close()
}

// Inspection errors classify rejected operator requests without discarding the diagnosis.
var (
	ErrInvalidProject = errors.New("invalid project")
	ErrCallerDenied   = errors.New("caller denied")
	ErrUnknownSession = errors.New("session not found")
)
