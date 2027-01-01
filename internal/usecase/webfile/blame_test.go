//go:build !integration

package webfile

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// TestFileBlameUsesPhysicalSnapshot shares the exact viewed bytes with the adapter under the original grant.
func TestFileBlameUsesPhysicalSnapshot(t *testing.T) {
	t.Parallel()
	// Arrange a granted alias and a Git adapter that accepts only the resolved path and exact bytes.
	ctrl := gomock.NewController(t)
	reader, blame := NewMockHostFileReader(ctrl), NewMockFileBlameReader(ctrl)
	svc := New(reader, nil, nil, time.Now, "", mo.None[string](), nil, nil, blame, nil, nil)
	const alias, physical, source = "/alias.go", "/repo/real.go", "source\r\n"
	reader.EXPECT().IsDenied(alias).Return(false)
	token := svc.IssueGrant(sessionOrigin("s"), alias)
	reader.EXPECT().Open(gomock.Any(), alias).DoAndReturn(func(_ any, _ string) (HostFile, error) {
		return HostFile{
			Path:    physical,
			Size:    int64(len(source)),
			Content: seekable(source),
		}, nil
	}).Times(3)
	blame.EXPECT().CheckBlameAvailability(gomock.Any(), physical).Return(BlameAvailability{
		Status:  BlameAvailable,
		HeadOID: mo.Some("tip"),
	}, nil)
	blame.EXPECT().BlameFile(gomock.Any(), physical, []byte(source)).Return(BlameResult{
		LineCount: 1,
		Commits:   nil,
		Blocks:    []BlameBlock{{StartLine: 1, EndLine: 1, CommitOID: mo.None[string]()}},
	}, nil)
	// Act by inspecting, probing, and blaming the same grant.
	inspected, err := svc.InspectFile(t.Context(), token)
	require.NoError(t, err)
	availability, err := svc.CheckFileBlameStatus(t.Context(), token)
	require.NoError(t, err)
	blamed, err := svc.BlameFile(t.Context(), token)
	// Assert the API views preserve eligibility and associate the attribution with the inspected bytes.
	require.NoError(t, err)
	require.Equal(t, mo.Some("tip"), availability.HeadOID)
	require.NotEmpty(t, inspected.ContentHash.OrEmpty())
	require.Equal(t, inspected.ContentHash.OrEmpty(), blamed.ContentHash)
	require.Equal(t, []web.FileBlameBlockView{{StartLine: 1, EndLine: 1, CommitOID: mo.None[string]()}}, blamed.Blocks)
}

// TestFileBlamePreservesCommandDiagnostic classifies a command failure without changing its diagnostic.
func TestFileBlamePreservesCommandDiagnostic(t *testing.T) {
	t.Parallel()
	// Arrange a granted source and a classified Git failure with multiline stderr.
	ctrl := gomock.NewController(t)
	reader, blame := NewMockHostFileReader(ctrl), NewMockFileBlameReader(ctrl)
	svc := New(reader, nil, nil, time.Now, "", mo.None[string](), nil, nil, blame, nil, nil)
	const path, source = "/repo/app.go", "source\n"
	reader.EXPECT().IsDenied(path).Return(false)
	token := svc.IssueGrant(sessionOrigin("s"), path)
	reader.EXPECT().Open(gomock.Any(), path).Return(HostFile{
		Path:    path,
		Size:    int64(len(source)),
		Content: seekable(source),
	}, nil)
	stderr := errors.New("fatal: failed to read commit\nerror: invalid object")
	cause := fmt.Errorf("git blame: %w\n%w", ErrBlameCommandFailed, stderr)
	blame.EXPECT().BlameFile(gomock.Any(), path, []byte(source)).Return(BlameResult{}, cause)

	// Act by blaming the valid grant.
	_, err := svc.BlameFile(t.Context(), token)

	// Assert the API-facing error preserves the complete adapter cause and its classification.
	require.EqualError(t, err, cause.Error())
	require.ErrorIs(t, err, web.ErrBlameCommandFailed)
	require.ErrorIs(t, err, cause)
	require.ErrorIs(t, err, stderr)
}

// TestBlameRejectsLoneCarriageReturn rejects an incompatible trailing separator before executing Git.
func TestBlameRejectsLoneCarriageReturn(t *testing.T) {
	t.Parallel()
	// Arrange a readable source with a bare CR to which the adapter must not be called.
	ctrl := gomock.NewController(t)
	reader := NewMockHostFileReader(ctrl)
	svc := New(reader, nil, nil, time.Now, "", mo.None[string](), nil, nil, NewMockFileBlameReader(ctrl), nil, nil)
	const path = "/repo/app.go"
	reader.EXPECT().IsDenied(path).Return(false)
	token := svc.IssueGrant(sessionOrigin("s"), path)
	reader.EXPECT().Open(gomock.Any(), path).Return(HostFile{
		Path:    path,
		Size:    2,
		Content: seekable("a\r"),
	}, nil)
	// Act on the valid grant.
	_, err := svc.BlameFile(t.Context(), token)
	// Assert incompatibility is not reported as access loss and preserves the grant context.
	require.ErrorIs(t, err, web.ErrBlameIncompatibleContent)
	var detail *web.FileGrantError
	require.ErrorAs(t, err, &detail)
	require.Equal(t, path, detail.Path)
}
