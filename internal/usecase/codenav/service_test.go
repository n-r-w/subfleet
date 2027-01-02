//go:build !integration

package codenav_test

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	nav "github.com/n-r-w/subfleet/internal/usecase/codenav"
	"github.com/n-r-w/subfleet/internal/usecase/codenav/mocks"
)

// TestCleanNavigation binds analysis to exact disk bytes before logical normalization.
func TestCleanNavigation(t *testing.T) {
	t.Parallel()
	// Arrange a granted source with a BOM and Windows endings.
	ctrl := gomock.NewController(t)
	access, engine, files := mocks.NewMockAccess(ctrl), mocks.NewMockEngine(ctrl), mocks.NewMockWorkspace(ctrl)
	svc := nav.New(access, engine)
	const raw = "\ufeffx\r\n"
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
	access.EXPECT().
		OpenNavigation(gomock.Any(), nav.Selection{
			WorktreePath: mo.None[string](),
			TaskID:       "",
			SessionID:    mo.None[string](),
			ProjectKey:   "",
			WorktreeID:   mo.None[string](),
			Root:         "",
			Path:         "",
			Token:        "a",
		}).
		Return(nav.Source{
			Root:  "",
			Path:  "/a",
			Raw:   raw,
			Files: files,
		}, nil).
		Times(2)
	// Act with a stale clean revision.
	_, err := svc.NavigateCode(
		t.Context(),
		web.CodeNavigationCommand{
			Target:       web.ReviewTarget{},
			Root:         "",
			Path:         "",
			Line:         0,
			Character:    0,
			Content:      mo.None[string](),
			References:   false,
			Token:        "a",
			ExpectedHash: mo.Some("old"),
		},
	)
	// Assert the current hash is available for recovery.
	var conflict *web.FileConflictError
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, hash, conflict.CurrentHash)
	// Arrange a matching clean revision.
	engine.EXPECT().
		Navigate(gomock.Any(), nav.Query{
			Root:       "",
			Line:       0,
			Character:  0,
			References: false,
			Path:       "/a",
			Text:       "x\n",
			Files:      files,
		}).
		Return(nav.Result{
			Truncated:   false,
			Locations:   nil,
			Unavailable: true,
		}, nil)
	// Act using the on-disk hash.
	result, err := svc.NavigateCode(
		t.Context(),
		web.CodeNavigationCommand{
			Target:       web.ReviewTarget{},
			Root:         "",
			Path:         "",
			Line:         0,
			Character:    0,
			Content:      mo.None[string](),
			References:   false,
			Token:        "a",
			ExpectedHash: mo.Some(hash),
		},
	)
	// Assert unsupported sources remain distinct from zero matches.
	require.NoError(t, err)
	require.True(t, result.Unavailable)
}

// TestReferenceNavigation projects only admitted locations and previews the active draft.
func TestReferenceNavigation(t *testing.T) {
	t.Parallel()
	// Arrange a draft with a long Unicode line and two neighboring candidates.
	ctrl := gomock.NewController(t)
	access, engine, files := mocks.NewMockAccess(ctrl), mocks.NewMockEngine(ctrl), mocks.NewMockWorkspace(ctrl)
	draft := "a\n" + strings.Repeat("😀", 300) + "hit()"
	access.EXPECT().
		OpenNavigation(gomock.Any(), nav.Selection{
			WorktreePath: mo.None[string](),
			Token:        "",
			ProjectKey:   "",
			WorktreeID:   mo.None[string](),
			TaskID:       "t",
			SessionID:    mo.Some("s"),
			Root:         "/p",
			Path:         "a",
		}).
		Return(nav.Source{
			Root:  "/p",
			Path:  "/p/a",
			Raw:   "disk",
			Files: files,
		}, nil)
	engine.EXPECT().
		Navigate(gomock.Any(), nav.Query{
			Path:       "/p/a",
			Root:       "/p",
			Text:       draft,
			Files:      files,
			References: true,
			Line:       1,
			Character:  601,
		}).
		Return(nav.Result{
			Unavailable: false,
			Truncated:   true,
			Locations: []nav.Location{
				{
					Path:         "/p/a",
					OpeningPath:  "/p/a",
					Line:         1,
					Character:    600,
					EndLine:      1,
					EndCharacter: 603,
				},
				{Line: 0, Character: 0, EndLine: 0, Path: "/b", OpeningPath: "/alias", EndCharacter: 3},
				{Line: 0, Character: 0, EndLine: 0, Path: "/private", OpeningPath: "/private", EndCharacter: 3},
			},
		}, nil)
	files.EXPECT().Grant(gomock.Any(), "/p/a", "/p/a").Return(nav.Target{
		Text:        "disk",
		ReadOnly:    false,
		Token:       "a",
		DisplayPath: "a",
	}, nil)
	files.EXPECT().Grant(gomock.Any(), "/alias", "/b").Return(nav.Target{
		Text:        "hit()\nother",
		Token:       "b",
		DisplayPath: "/b",
		ReadOnly:    true,
	}, nil)
	files.EXPECT().Grant(gomock.Any(), "/private", "/private").Return(nav.Target{}, web.ErrFilePermissionDenied)
	// Act on the unsaved revision.
	result, err := nav.New(access, engine).
		NavigateCode(t.Context(), web.CodeNavigationCommand{
			Token:        "",
			ExpectedHash: mo.None[string](),
			Target: web.ReviewTarget{
				WorktreePath: mo.None[string](),
				Kind:         web.TargetKindTask,
				ProjectKey:   "",
				WorktreeID:   mo.None[string](),
				TaskID:       "t",
				SessionID:    mo.Some("s"),
			},
			Root:       "/p",
			Path:       "a",
			Content:    mo.Some(draft),
			Line:       1,
			Character:  601,
			References: true,
		})
	// Assert compact UTF-16 offsets and read-only provenance.
	require.NoError(t, err)
	require.True(t, result.Truncated)
	require.Len(t, result.Locations, 2)
	first := result.Locations[0]
	require.True(t, first.SameFile)
	require.Equal(t, []string{"a"}, first.Before)
	require.Positive(t, first.PreviewStart)
	require.Equal(t, strings.Repeat("😀", (600-first.PreviewStart)/2)+"hit()", first.Preview.MustGet())
	require.Equal(
		t,
		web.CodeNavigationLocation{
			Line:         0,
			Character:    0,
			EndLine:      0,
			SameFile:     false,
			PreviewStart: 0,
			Path:         "/b",
			Token:        "b",
			DisplayPath:  "/b",
			ReadOnly:     true,
			EndCharacter: 3,
			Preview:      mo.Some("hit()"),
			Before:       nil,
			After:        []string{"other"},
		},
		result.Locations[1],
	)
}

// TestDefinitionLimit reports only admitted alternatives beyond the picker limit.
func TestDefinitionLimit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		denied bool // The first extra hit is no longer accessible.
		later  bool // A separate admitted target follows the denied hit.
	}{{false, false}, {true, false}, {true, true}} {
		// Arrange overflow within the file, only revoked hits, or a later accessible file.
		ctrl := gomock.NewController(t)
		access, engine, files := mocks.NewMockAccess(ctrl), mocks.NewMockEngine(ctrl), mocks.NewMockWorkspace(ctrl)
		access.EXPECT().
			OpenNavigation(gomock.Any(), nav.Selection{
				WorktreePath: mo.None[string](),
				TaskID:       "",
				SessionID:    mo.None[string](),
				ProjectKey:   "",
				WorktreeID:   mo.None[string](),
				Root:         "",
				Path:         "",
				Token:        "a",
			}).
			Return(nav.Source{
				Root:  "",
				Raw:   "",
				Path:  "/a",
				Files: files,
			}, nil)
		hits := make([]nav.Location, 0, 502)
		for i := range 501 {
			hits = append(hits, nav.Location{
				OpeningPath:  "/a",
				Character:    0,
				Path:         "/a",
				Line:         i,
				EndLine:      i,
				EndCharacter: 1,
			})
		}
		if tc.denied {
			hits[500].Path, hits[500].OpeningPath = "/b", "/b"
			files.EXPECT().Grant(gomock.Any(), "/b", "/b").Return(nav.Target{}, web.ErrFileGrantInvalid).AnyTimes()
		}
		if tc.later {
			last := hits[500]
			last.Path, last.OpeningPath = "/c", "/c"
			hits = append(hits, last)
			files.EXPECT().Grant(gomock.Any(), "/c", "/c").Return(nav.Target{
				Text:        "",
				DisplayPath: "",
				ReadOnly:    false,
				Token:       "c",
			}, nil).AnyTimes()
		}
		engine.EXPECT().
			Navigate(gomock.Any(), gomock.Any()).
			Return(nav.Result{
				Unavailable: false,
				Truncated:   false,
				Locations:   hits,
			}, nil)
		files.EXPECT().
			Grant(gomock.Any(), "/a", "/a").
			Return(nav.Target{
				Text:        "",
				DisplayPath: "",
				ReadOnly:    false,
				Token:       "a",
			}, nil).
			AnyTimes()
		// Act on the draft.
		result, err := nav.New(access, engine).
			NavigateCode(t.Context(), web.CodeNavigationCommand{
				Target:       web.ReviewTarget{},
				Root:         "",
				Path:         "",
				Line:         0,
				Character:    0,
				ExpectedHash: mo.None[string](),
				References:   false,
				Token:        "a",
				Content:      mo.Some(strings.Repeat("x\n", 501)),
			})

		// Assert only an accessible extra hit makes the list incomplete.
		require.NoError(t, err)
		require.Len(t, result.Locations, 500)
		require.Equal(t, !tc.denied || tc.later, result.Truncated)
	}
}
