//go:build !integration

package webfile

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// TestRevokeOrigins revokes task and session grants but keeps grants for another origin.
func TestRevokeOrigins(t *testing.T) {
	t.Parallel()
	// Arrange origin-scoped grants to the same file.
	reader := NewMockHostFileReader(gomock.NewController(t))
	reader.EXPECT().IsDenied("/example").Return(false).Times(3)
	reader.EXPECT().IsRegular("/example").Return(true)
	svc := New(reader, nil, nil, time.Now, "", mo.None[string](), nil, nil, nil, nil, nil)
	task := svc.IssueGrant(web.FileOrigin{
		Kind: web.FileOriginTask,
		ID:   "orch-1",
	}, "/example")
	session := svc.IssueGrant(sessionOrigin("sf-1"), "/example")
	unaffected := svc.IssueGrant(sessionOrigin("sf-2"), "/example")

	// Act by revoking the deleted origins.
	svc.RevokeOrigins([]string{"orch-1"}, []string{"sf-1"})

	// Assert only grants for deleted origins are removed and reported as expired.
	got := svc.AvailableFiles(t.Context(), []string{task, session, unaffected})
	require.Equal(t, []string{unaffected}, got.Available)
	require.ElementsMatch(t, []string{task, session}, got.Expired)
}
