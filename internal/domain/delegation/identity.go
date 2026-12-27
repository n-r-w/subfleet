// Package delegation defines ownership, prompt delivery and the result a parent can observe.
package delegation

import (
	"strconv"
	"strings"

	"github.com/samber/mo"
)

// IDPrefix identifies both global and owner-local session numbers.
const IDPrefix = "sf-"

// ValidID accepts the positive decimal sequence numbers allocated for Subfleet sessions.
func ValidID(id string) bool {
	raw, ok := strings.CutPrefix(id, IDPrefix)
	if !ok || raw == "" || raw[0] < '1' || raw[0] > '9' {
		return false
	}
	_, err := strconv.ParseInt(raw, 10, 64)
	return err == nil
}

// Identity attributes work to the external orchestrator or a particular delegated session.
type Identity struct {
	// ManagedRootID identifies the enclosing managed chat, if any.
	ManagedRootID mo.Option[string]
	// RootProjectKey is the canonical project of the enclosing task.
	RootProjectKey string
	// RootProjectExcluded records the durable memory policy of the enclosing project.
	RootProjectExcluded bool
	// Agent is the configured role name, or orchestrator for external callers.
	Agent string
	// SessionID holds the global session ID when acting as a delegated session.
	SessionID mo.Option[string]
	// OrchestratorID holds the owning external orchestrator registration ID when present.
	OrchestratorID mo.Option[string]
	// Depth is the nesting level below the root caller.
	Depth uint64
	// Origin records the initiator and workspace context of the work.
	Origin Origin
}

// Origin identifies the immediate initiator and recorded project of work.
type Origin struct {
	// Initiator identifies who started the root task or session.
	Initiator string
	// CWD is the logical working directory supplied for the task.
	CWD string
	// PhysicalCWD is the canonicalized filesystem path corresponding to CWD.
	PhysicalCWD string
	// GitCommonDir holds the resolved Git common directory when inside a repository.
	GitCommonDir mo.Option[string]
}

// ManagedBinding identifies a single handle of a managed root.
type ManagedBinding struct {
	// Owner is the global ID of the managed root task.
	Owner string
	// Epoch is the handle generation number bound to this launch.
	Epoch int64
	// AutomaticDelivery enables private observation for this live handle.
	AutomaticDelivery bool
}

// Credentials identifies the owner and the agent acting for it.
type Credentials struct {
	// SessionID holds the global session ID when authenticating as a delegated session.
	SessionID mo.Option[string]
	// Token is the bearer secret proving ownership of the session or orchestrator registration.
	Token string
}
