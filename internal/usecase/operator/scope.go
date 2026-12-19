package operator

import (
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

// Scope limits durable data by a physical root, a Git common directory, and the initiating agent.
type Scope struct {
	// Root filters by resolved physical working directory prefix when set.
	Root mo.Option[string]
	// GitCommonDir filters by exact Git common directory path when set.
	GitCommonDir mo.Option[string]
	// Initiator filters by exact initiating agent name when set.
	Initiator mo.Option[string]
}

// includes applies exact attribution, Git identity and the physical path boundary together.
func (scope Scope) includes(origin delegation.Origin) bool {
	if name, ok := scope.Initiator.Get(); ok && name != origin.Initiator {
		return false
	}
	if git, ok := scope.GitCommonDir.Get(); ok && git != origin.GitCommonDir.OrEmpty() {
		return false
	}
	if root, ok := scope.Root.Get(); ok {
		return origin.PhysicalCWD == root || strings.HasPrefix(origin.PhysicalCWD, strings.TrimSuffix(root, "/")+"/")
	}
	return true
}
