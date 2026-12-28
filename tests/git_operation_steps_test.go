//go:build integration

package tests

import (
	"context"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// prepareGitOperationCLIs runs this case in a separate process to isolate hosting CLI lookup.
func prepareGitOperationCLIs(
	binary func() (harness.ClientExecutable, error),
) func(context.Context, *runtimeCase, struct{}) (map[string]string, error) {
	return func(_ context.Context, h *runtimeCase, _ struct{}) (map[string]string, error) {
		bin, err := binary()
		if err != nil {
			return nil, err
		}
		return h.daemon.PrepareGitOperationCLIs(bin)
	}
}
