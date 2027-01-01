//go:build !integration

package codenav

import (
	"context"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	nav "github.com/n-r-w/subfleet/internal/usecase/codenav"
	navmocks "github.com/n-r-w/subfleet/internal/usecase/codenav/mocks"
)

// query supplies only in-memory admitted files to the real parser and resolver.
func query(t *testing.T, path, text string, line, col int, refs bool, files map[string]string) nav.Query {
	t.Helper()
	m := navmocks.NewMockFiles(gomock.NewController(t))
	m.EXPECT().Paths(gomock.Any()).Return(slices.Sorted(maps.Keys(files)), false, nil).AnyTimes()
	m.EXPECT().Read(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, p string) (string, error) {
		require.NotEqual(t, path, p)
		s, ok := files[p]
		if !ok {
			return "", fs.ErrNotExist
		}
		return s, nil
	}).AnyTimes()
	return nav.Query{
		Root:       "/w",
		Path:       path,
		Text:       text,
		Line:       line,
		Character:  col,
		References: refs,
		Files:      m,
	}
}

// hit describes an expected single-line UTF-16 identifier range.
func hit(path string, line, col, width int) nav.Location {
	return nav.Location{
		Path:         path,
		Line:         line,
		Character:    col,
		EndLine:      line,
		EndCharacter: col + width,
	}
}

// Imported bindings resolve to their exported declarations across language variants.
func TestImports(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		path, text, target, source string
		col, start                 int
	}{
		{
			"/w/view.tsx", "import View from './ui'\nconst x=<View/>", "/w/ui.ts",
			"const Card=()=>1; export default Card", 10, 6,
		},
		{"/w/import.ts", "import {Card} from './ui'\nCard()", "/w/ui.ts", "function Card() {}; export {Card}", 1, 9},
		{"/w/src/main.rs", "mod ui;\nfn main(){ ui::Card(); }", "/w/src/ui.rs", "pub fn Card() {}", 16, 7},
		{
			"/w/main.tsx", "import {Card as Tile} from './ui'\nconst x = <Tile/>",
			"/w/ui.tsx", "export function Card() {}", 12, 16,
		},
		{
			"/w/main.jsx", "import Tile from './ui.js'\nconst x = <Tile/>",
			"/w/ui.js", "export default function Card() {}", 11, 24,
		},
		{"/w/main.ts", "import * as ui from '../shared.ts'\nui.Card", "/shared.ts", "export const Card = 1", 4, 13},
		{"/w/main.py", "from ui import Card as Tile\nx = Tile", "/w/ui.py", "class Card: pass", 5, 6},
		{"/w/main.rs", "use crate::ui::Card as Tile;\nfn main(){ Tile(); }", "/w/ui.rs", "pub fn Card() {}", 12, 7},
		{
			"/w/main.go", "package p; import u \"example.org/x/ui\"\nfunc f(){u.Card()}",
			"/w/ui/ui.go", "package ui\nfunc Card(){}", 12, 5,
		},
	} {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()
			// Arrange an admitted module and an unrelated declaration.
			files := map[string]string{
				tc.target: tc.source,
				"/w/unrelated/" + strings.TrimPrefix(tc.target, "/w/"): tc.source,
			}
			q := query(t, tc.path, tc.text, 1, tc.col, false, files)
			if tc.target == "/shared.ts" {
				q.Root = ""
			}
			// Act.
			got, err := New().Navigate(t.Context(), q)
			// Assert the exported symbol range, not the alias.
			require.NoError(t, err)
			line := 0
			if strings.Contains(tc.source, "\n") {
				line = 1
			}
			require.Equal(t, []nav.Location{hit(tc.target, line, tc.start, 4)}, got.Locations)
		})
	}
}

// Only real uses of the outer binding count, including non-calls and aliased JSX tags.
func TestReferences(t *testing.T) {
	t.Parallel()
	// Arrange a dirty definition with a shadowing parameter, comment, string and astral character.
	const path = "/w/z.ts"
	q := query(t, path, "export const Card = 1\nfunction f(Card: number){return Card}\n'😀Card'; Card // Card",
		0, 14, true, map[string]string{path: "", "/w/a.tsx": "import {Card as View} from './z'\nconst x=<View/>"})
	// Act.
	got, err := New().Navigate(t.Context(), q)
	// Assert current first and UTF-16 columns.
	require.NoError(t, err)
	require.Equal(t, []nav.Location{hit(path, 2, 10, 4), hit("/w/a.tsx", 1, 9, 4)}, got.Locations)
}

// Known receiver types disambiguate methods while unknown types preserve alternatives.
func TestMethods(t *testing.T) {
	t.Parallel()
	// Arrange two receiver types in the same package.
	const path = "/w/a.go"
	const code = "package p\ntype A struct{}; type B struct{}\n" +
		"func(a A) Run(){}\nfunc(b B) Run(){}\nfunc f(x *B){x.Run(); y.Run()}"
	engine := New()
	q := query(t, path, code, 4, 16, false, nil)
	// Act.
	got, err := engine.Navigate(t.Context(), q)
	// Assert.
	require.NoError(t, err)
	require.Equal(t, []nav.Location{hit(path, 3, 10, 3)}, got.Locations)
	// Act on an unresolved receiver in the draft.
	q.Character = 25
	got, err = engine.Navigate(t.Context(), q)
	// Assert.
	require.NoError(t, err)
	require.Equal(t, []nav.Location{hit(path, 2, 10, 3), hit(path, 3, 10, 3)}, got.Locations)
}

// Receiver expressions inside methods and package variables preserve their owner.
func TestReceiverTypes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		path, code       string
		line, col, start int
	}{
		{"/w/a.ts", "class A { run(){} }\nclass B { run(){} f(){this.run()} }", 1, 28, 10},
		{"/w/a.py", "class A:\n def run(self): pass\nclass B:\n def run(self): self.run()", 3, 22, 5},
		{
			"/w/a.go",
			"package p\ntype A struct{};type B struct{}\nfunc(a A) Run(){}\nfunc(b B) Run(){}\nvar v B\nfunc f(){v.Run()}",
			5, 12, 10,
		},
	} {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()
			// Arrange two classes with a common method.
			q := query(t, tc.path, tc.code, tc.line, tc.col, false, nil)
			// Act.
			got, err := New().Navigate(t.Context(), q)
			// Assert the receiver selects the second declaration.
			require.NoError(t, err)
			require.Equal(t, []nav.Location{hit(tc.path, min(tc.line, 3), tc.start, 3)}, got.Locations)
		})
	}
}

// Receiver hints restrict uses even when a type has no matching method.
func TestMethodReferences(t *testing.T) {
	t.Parallel()
	// Arrange an unrelated call and an imported class constructed through an alias.
	const path = "/w/ui.ts"
	const text = "export class A { run(){} }\nclass B {}\nconst b=new B(); b.run()"
	files := map[string]string{"/w/main.ts": "import {A as Widget} from './ui'\nconst w=new Widget(); w.run()"}
	q := query(t, path, text, 0, 18, true, files)
	// Act.
	got, err := New().Navigate(t.Context(), q)
	// Assert.
	require.NoError(t, err)
	require.Equal(t, []nav.Location{hit("/w/main.ts", 1, 24, 3)}, got.Locations)
}

// A Go initializer still sees the outer binding before a short declaration takes effect.
func TestInitializer(t *testing.T) {
	t.Parallel()
	// Arrange an inner declaration initialized from its namesake.
	const path = "/w/a.go"
	q := query(t, path, "package p\nvar x=1\nfunc f(){ x:=x+1; _=x }", 1, 4, true, nil)
	// Act.
	got, err := New().Navigate(t.Context(), q)
	// Assert only the initializer refers to the package variable.
	require.NoError(t, err)
	require.Equal(t, []nav.Location{hit(path, 2, 13, 1)}, got.Locations)
}

// Re-read admitted revisions while respecting local shadows and package identity.
func TestRevision(t *testing.T) {
	t.Parallel()
	// Arrange a Go package with a sibling use and a block-local binding.
	const path = "/w/a.go"
	files := map[string]string{"/w/b.go": "package p\nvar g=F", "/w/c.go": "package other\nvar x=F"}
	q := query(t, path, "package p\nfunc F(){}\nfunc g(){ { F:=1; _=F }; F() }", 1, 5, true, files)
	engine := New()
	// Act.
	got, err := engine.Navigate(t.Context(), q)
	// Assert.
	require.NoError(t, err)
	require.Equal(t, []nav.Location{hit(path, 2, 25, 1), hit("/w/b.go", 1, 6, 1)}, got.Locations)
	// Act after both files change.
	files["/w/b.go"] = "package p\nvar g=G"
	q.Text = "package p\nfunc F(){}"
	got, err = engine.Navigate(t.Context(), q)
	// Assert no stale occurrences.
	require.NoError(t, err)
	require.Empty(t, got.Locations)
}

// Dense local shadowing cannot trigger unbounded candidate comparisons.
func TestSearchBudget(t *testing.T) {
	t.Parallel()
	// Arrange many independent bindings of the same name.
	const path = "/w/dense.js"
	q := query(t, path, "let x=1; x;"+strings.Repeat("{let x=2; x;}", 3000), 0, 4, true, nil)
	// Act.
	got, err := New().Navigate(t.Context(), q)
	// Assert the incomplete search is surfaced without conflating bindings.
	require.NoError(t, err)
	require.True(t, got.Truncated)
	require.Equal(t, []nav.Location{hit(path, 0, 9, 1)}, got.Locations)
}

// Unsupported languages, oversized drafts and cancellation have distinct outcomes.
func TestLimits(t *testing.T) {
	t.Parallel()
	// Arrange.
	e := New()
	q := query(t, "/w/file.txt", "name", 0, 0, false, nil)
	// Act.
	got, err := e.Navigate(t.Context(), q)
	// Assert.
	require.NoError(t, err)
	require.True(t, got.Unavailable)
	// Act with a large source.
	q.Path = "/w/file.ts"
	q.Text = strings.Repeat("x", 2<<20)
	got, err = e.Navigate(t.Context(), q)
	// Assert.
	require.NoError(t, err)
	require.True(t, got.Truncated)
	// Act after cancellation.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = e.Navigate(ctx, q)
	// Assert.
	require.ErrorIs(t, err, context.Canceled)
}
