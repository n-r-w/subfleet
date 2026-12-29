//go:build !integration

package projectdir

import (
	"errors"
	"os/user"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestResolveHostUser verifies normalization, OS lookup precedence, and the optional environment fallback.
func TestResolveHostUser(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		username string
		err      error
		env      string
		want     mo.Option[string]
	}{
		{"OS account takes precedence", " daemon-user \n", nil, "env-user", mo.Some("daemon-user")},
		{"lookup error falls back", "", errors.New("lookup failed"), "\t env-user ", mo.Some("env-user")},
		{"blank OS account falls back", "\t ", nil, " env-user ", mo.Some("env-user")},
		{"no username", "", errors.New("lookup failed"), " \n", mo.None[string]()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange independent lookup and environment results.
			current := func() (*user.User, error) {
				if tc.err != nil {
					return nil, tc.err
				}
				return &user.User{
					Uid:      "",
					Gid:      "",
					Username: tc.username,
					Name:     "",
					HomeDir:  "",
				}, nil
			}
			getenv := func(key string) string {
				require.Equal(t, "USER", key)
				return tc.env
			}

			// Act by resolving the daemon username.
			got := resolveHostUser(current, getenv)

			// Assert the selected value is trimmed or absent.
			require.Equal(t, tc.want, got)
		})
	}
}
