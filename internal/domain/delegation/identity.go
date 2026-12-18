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
	Agent          string
	SessionID      mo.Option[string]
	OrchestratorID mo.Option[string]
	Depth          uint64
	Origin         Origin
}

// Origin identifies the immediate initiator and recorded project of work.
type Origin struct {
	Initiator    string
	CWD          string
	PhysicalCWD  string
	GitCommonDir mo.Option[string]
}

// ManagedBinding identifies a single handle of a managed root.
type ManagedBinding struct {
	Owner string
	Epoch int64
}

// Credentials identifies the owner and the agent acting for it.
type Credentials struct {
	SessionID mo.Option[string]
	Token     string
}
