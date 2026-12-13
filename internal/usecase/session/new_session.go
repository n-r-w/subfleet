package session

import (
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// NewSession is the immutable information reserved before launching a backend.
type NewSession struct {
	Assignment   mo.Option[workflow.Run]
	SessionToken string
	Owner        string
	CWD          string
	PhysicalCWD  string
	GitCommonDir mo.Option[string]
	Description  string
	Settings     LaunchSettings
	Prepared     PreparedLaunch
	CreatedAt    time.Time
}

// Origin identifies the immediate initiator and workspace even when reservation fails.
func (n NewSession) Origin() state.Origin {
	return state.Origin{
		Initiator:    n.Settings.Initiator,
		CWD:          n.CWD,
		PhysicalCWD:  n.PhysicalCWD,
		GitCommonDir: n.GitCommonDir,
	}
}
