package session

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
)

// Registration restricts a negotiated client to a direct or delegated identity.
type Registration struct {
	Name      string
	Delegated bool
}

// Allows checks the selector against the saved executor, never the initiating agent.
func (r Registration) Allows(identity Identity) bool {
	if r.Delegated != identity.SessionID.IsSome() {
		return false
	}
	return r.Name == identity.Agent || (r.Delegated && r.Name == config.Wildcard)
}

// Identity attributes work to a main agent or a particular delegated session.
type Identity struct {
	Agent     string
	SessionID mo.Option[string]
	Depth     uint64
	Origin    Origin
}

// Origin identifies the immediate initiator and recorded project of work.
type Origin struct {
	Initiator    string
	CWD          string
	PhysicalCWD  string
	GitCommonDir mo.Option[string]
}

// Access combines the negotiated registration with the proof provided for this call.
type Access struct {
	Registration Registration
	SessionToken mo.Option[string]
}
