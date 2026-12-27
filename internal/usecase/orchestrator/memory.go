package orchestrator

import "context"

// ResolveManagedRoot resolves project policy for an already verified managed owner.
func (s *Service) ResolveManagedRoot(
	ctx context.Context,
	ownerID string,
) (projectKey string, excluded bool, err error) {
	return s.repo.ReadManagedRoot(ctx, ownerID)
}
