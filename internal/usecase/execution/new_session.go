package execution

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// NewSession is the immutable information reserved before launching a backend.
type NewSession struct {
	Reservation  string                  // Unique pre-launch reservation ID used for stop fencing.
	Assignment   mo.Option[workflow.Run] // Initial workflow run assigned at creation, if any.
	Owner        string                  // Owner scope under which the session is registered.
	CallID       mo.Option[string]       // Initiating managed tool call ID, when started by a managed chat.
	CWD          string                  // Requested working directory path.
	PhysicalCWD  string                  // Canonical resolved working directory path.
	GitCommonDir mo.Option[string]       // Shared Git common directory, if resolved for PhysicalCWD.
	Description  string                  // Short human-readable task description.
	Settings     LaunchSettings          // Authorized role and backend settings frozen for launch.
	Prepared     PreparedLaunch          // Opaque driver preparation result bound to this session.
	CreatedAt    time.Time               // Reservation timestamp.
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
