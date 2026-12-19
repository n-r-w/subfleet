package execution

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// NewSession is the immutable information reserved before launching a backend.
type NewSession struct {
	Reservation  string
	Assignment   mo.Option[workflow.Run]
	Owner        string
	CallID       mo.Option[string]
	CWD          string
	PhysicalCWD  string
	GitCommonDir mo.Option[string]
	Description  string
	Settings     LaunchSettings
	Prepared     PreparedLaunch
	CreatedAt    time.Time
}

// Origin identifies the immediate initiator and workspace even when reservation fails.
func (n NewSession) Origin() delegation.Origin {
	return delegation.Origin{
		Initiator:    n.Settings.Initiator,
		CWD:          n.CWD,
		PhysicalCWD:  n.PhysicalCWD,
		GitCommonDir: n.GitCommonDir,
	}
}
