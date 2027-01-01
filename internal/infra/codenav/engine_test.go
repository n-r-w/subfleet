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
	m.EXPECT().Read(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, p string) (nav.Snapshot, error) {
		require.NotEqual(t, path, p)
		s, ok := files[p]
		if !ok {
			return nav.Snapshot{}, fs.ErrNotExist
		}
		return nav.Snapshot{
			Path: p,
			Text: s,
		}, nil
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
		OpeningPath:  path,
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
		{
			"/w/static.ts", "import {A as Widget} from './ui'\nWidget.Card()", "/w/ui.ts",
			"export class A { static Card(){} }; export function Card(){}", 7, 24,
		},
		{
			"/w/import.ts", "import {Card} from './ui'\nCard()", "/w/ui.ts",
			"function Card() {}; export {Card}; export default Card", 1, 9,
		},
		{"/w/src/main.rs", "mod ui;\nfn main(){ ui::Card(); }", "/w/src/ui.rs", "pub fn Card() {}", 16, 7},
		{
			"/w/main.tsx", "import {Card as Tile} from './ui'\nconst x = <Tile/>",
			"/w/ui.tsx", "export function Card() {}", 12, 16,
		},
		{
			"/w/main.jsx", "import Tile from './ui.js'\nconst x = <Tile/>",
			"/w/ui.js", "export default function Card() {}", 11, 24,
		},
		{"/w/main.ts", "import {Card} from '../shared'\nCard()", "/shared.ts", "export const Card = 1", 0, 13},
		{"/w/main.js", "import {Card} from '../widgets'\nCard()", "/widgets/index.jsx", "export const Card = 1", 0, 13},
		{"/w/main.ts", "import * as ui from '../shared.ts'\nui.Card", "/shared.ts", "export const Card = 1", 4, 13},
		{"/main.py", "from .ui import Card as C\nC()", "/ui.py", "class Card: pass", 0, 6},
		{"/w/main.py", "from pkg import ui\nui.Card()", "/w/pkg/ui.py", "class Card: pass", 3, 6},
		{"/w/main.py", "import pkg.ui\npkg.ui.Card()", "/w/pkg/ui.py", "class Card: pass", 7, 6},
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
			if !strings.HasPrefix(tc.target, "/w/") {
				q.Root = ""
			}
			// Act on the imported name.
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

// Direct module qualifiers and function-local imports resolve in both directions.
func TestScopedImports(t *testing.T) {
	t.Parallel()
	const local = "def f():\n from ui import Card as C\n return C()\ndef g():\n from other import Tile as C\n return C()"
	for _, tc := range []struct {
		path, source, target, definition string
		line, col, start, width          int
	}{
		{"/w/pkg/a.py", "from . import ui as u\nu.Card()", "/w/pkg/ui.py", "class Card: pass", 1, 2, 6, 4},
		{"/w/src/a.rs", "use crate::ui as u;\nfn f(){u::Card()}", "/w/src/ui.rs", "pub fn Card(){}", 1, 10, 7, 4},
		{
			"/w/pkg/a.py", "class C: pass\ndef f():\n from .ui import Card as C\n return C()\nC()",
			"/w/pkg/ui.py", "class Card: pass", 3, 8, 6, 1,
		},
		{
			"/w/pkg/a.py", "def f(u):\n def g():\n  from . import ui as u\n  return u.Card()",
			"/w/pkg/ui.py", "class Card: pass", 3, 11, 6, 4,
		},
		{"/w/a.py", local, "/w/ui.py", "class Card: pass", 2, 8, 6, 1},
		{"/w/a.py", local, "/w/other.py", "class Tile: pass", 5, 8, 6, 1},
	} {
		t.Run(tc.target, func(t *testing.T) {
			t.Parallel()
			// Arrange both modules for the sibling functions.
			files := map[string]string{"/w/ui.py": "class Card: pass", "/w/other.py": "class Tile: pass"}
			files[tc.target] = tc.definition
			q := query(t, tc.path, tc.source, tc.line, tc.col, false, files)
			// Act on the call.
			got, err := New().Navigate(t.Context(), q)
			// Assert the selected module.
			require.NoError(t, err)
			require.Equal(t, []nav.Location{hit(tc.target, 0, tc.start, 4)}, got.Locations)
			// Act on its declaration.
			files[tc.path] = tc.source
			got, err = New().Navigate(t.Context(), query(t, tc.target, tc.definition, 0, tc.start, true, files))
			// Assert only this call uses the declaration.
			require.NoError(t, err)
			require.Equal(t, []nav.Location{hit(tc.path, tc.line, tc.col, tc.width)}, got.Locations)
		})
	}
}

// Only real uses of the outer binding count, including non-calls and aliased JSX tags.
func TestReferences(t *testing.T) {
	t.Parallel()
	// Arrange a dirty definition with a shadowing parameter, comment, string and astral character.
	const path = "/w/z.ts"
	q := query(
		t,
		path,
		"export const Card = 1\nexport default Card; function f(Card: number){return Card}\n'😀Card'; Card // Card",
		0,
		14,
		true,
		map[string]string{
			path:       "",
			"/w/b.ts":  "import Widget from './z'\nWidget",
			"/w/a.tsx": "import {Card as View} from './z'\nconst x=<View/>",
		},
	)
	// Act by finding references to the draft definition.
	got, err := New().Navigate(t.Context(), q)
	// Assert current first and UTF-16 columns.
	require.NoError(t, err)
	require.Equal(
		t,
		[]nav.Location{hit(path, 2, 10, 4), hit("/w/a.tsx", 1, 9, 4), hit("/w/b.ts", 1, 0, 6)},
		got.Locations,
	)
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
	// Act on the receiver with a known type.
	got, err := engine.Navigate(t.Context(), q)
	// Assert only B.Run matches.
	require.NoError(t, err)
	require.Equal(t, []nav.Location{hit(path, 3, 10, 3)}, got.Locations)
	// Act on an unresolved receiver in the draft.
	q.Character = 25
	got, err = engine.Navigate(t.Context(), q)
	// Assert both methods remain possible in source order.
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
			// Act on the method call.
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
	// Act by finding references to the exported class method.
	got, err := New().Navigate(t.Context(), q)
	// Assert only the call on the imported class matches.
	require.NoError(t, err)
	require.Equal(t, []nav.Location{hit("/w/main.ts", 1, 24, 3)}, got.Locations)
}

// A Go initializer still sees the outer binding before a short declaration takes effect.
func TestInitializer(t *testing.T) {
	t.Parallel()
	// Arrange an inner declaration initialized from its namesake.
	const path = "/w/a.go"
	q := query(t, path, "package p\nvar x=1\nfunc f(){ x:=x+1; _=x }", 1, 4, true, nil)
	// Act by finding references to the package variable.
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
	// Act by looking up references across the package.
	got, err := engine.Navigate(t.Context(), q)
	// Assert only the unshadowed calls match.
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

// Writes preserve binding identity; patterns and expression scopes keep independent names separate.
func TestLexicalIdentity(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		path, code      string
		outer           int
		refs            []int
		use, definition int
	}{
		{"/w/loop.js", "const x=1; for(const x of xs){console.log(x)}; x", 6, []int{47}, 42, 21},
		{"/w/reuse.js", "function f(xs){var x; for(var x of xs){print(x)} return x}", 19, []int{30, 45, 56}, 45, 19},
		{"/w/fresh.js", "function f(xs){for(var x of xs){print(x)} return x}", 23, []int{38, 49}, 49, 23},
		{"/w/assign.js", "let x; for(x of xs){print(x)}", 4, []int{11, 26}, 26, 4},
		{"/w/catch.ts", "let x=1; try {} catch(x) { console.log(x) }; x", 4, []int{45}, 39, 22},
		{"/w/loop.py", "for x in items: print(x)", 4, []int{22}, 22, 4},
		{"/w/case.go", "package p; func f(x int){switch x {case 1: x:=3;_=x; case 2:_=x}}", 43, []int{50}, 62, 18},
		{"/w/short.go", "package p; func f(x int){switch x {case 1: x:=3;_=x; case 2:x:=4;_=x}}", 43, []int{50}, 67, 60},
		{"/w/map.go", "package p; type M map[int]int; const K=1; var a=M{K:1}", 37, []int{50}, 50, 37},
		{"/w/write.go", "package p; func f(){x,e:=g();_=e;y,e:=g();_=e}", 22, []int{31, 35, 44}, 44, 22},
		{"/w/write.py", "def f(x): print(x); x=x+1; return x", 6, []int{16, 20, 22, 34}, 34, 6},
		{"/w/pattern.js", "const x=1; const f=({x})=>x; x", 6, []int{29}, 26, 21},
		{"/w/closure.rs", "fn f(x:i32){let g=|x|x+1; g(x);}", 5, []int{28}, 21, 19},
		{"/w/lambda.py", "def f(x): return (lambda x=x: x), x", 6, []int{27, 34}, 30, 25},
		{"/w/list.py", "def f(x): return [x for x in x], x", 6, []int{29, 33}, 18, 24},
		{"/w/switch.go", "package p; var x=1; func f(){switch x:=1;x{case 1:_=x};_=x}", 15, []int{57}, 52, 36},
		{"/w/labels.tsx", "const x=1; const a=<div x={x}/>; const b={x:x,[x]:x,x}", 6, []int{27, 44, 47, 50, 52}, 27, 6},
		{"/w/key.go", "package p; func F(){}; type S struct{F func()}; var a=S{F:F}", 16, []int{58}, 56, 37},
	} {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()
			// Arrange a declaration and same-spelling identifiers in different roles.
			q := query(t, tc.path, tc.code, 0, tc.outer, true, nil)
			var want []nav.Location
			for _, col := range tc.refs {
				want = append(want, hit(tc.path, 0, col, 1))
			}
			// Act on the outer declaration.
			got, err := New().Navigate(t.Context(), q)
			// Assert only its uses and writes match.
			require.NoError(t, err)
			require.Equal(t, want, got.Locations)
			// Act on a use.
			got, err = New().Navigate(t.Context(), query(t, tc.path, tc.code, 0, tc.use, false, nil))
			// Assert its exact binding.
			require.NoError(t, err)
			require.Equal(t, []nav.Location{hit(tc.path, 0, tc.definition, 1)}, got.Locations)
		})
	}
}

// A Python loop assigns to an existing parameter in the same function.
func TestLoopAssignment(t *testing.T) {
	t.Parallel()
	// Arrange a loop reusing a function parameter.
	const path = "/w/reuse.py"
	q := query(t, path, "def f(x):\n for x in items: print(x)", 0, 6, true, nil)
	// Act by finding references to the parameter.
	got, err := New().Navigate(t.Context(), q)
	// Assert both the write and read use the parameter.
	require.NoError(t, err)
	require.Equal(t, []nav.Location{hit(path, 1, 5, 1), hit(path, 1, 23, 1)}, got.Locations)
}

// A trailing nested Python function can end at the same byte as its enclosing function.
func TestNestedAssignment(t *testing.T) {
	t.Parallel()
	// Arrange an inner local assignment shadowing an outer parameter.
	const path = "/w/nested.py"
	q := query(t, path, "def f(x):\n def g():\n  x=1\n  return x", 3, 9, false, nil)
	// Act on the inner return expression.
	got, err := New().Navigate(t.Context(), q)
	// Assert the inner assignment creates its own binding.
	require.NoError(t, err)
	require.Equal(t, []nav.Location{hit(path, 2, 2, 1)}, got.Locations)
}

// Sibling declarations disambiguate concrete, interface and instantiated receiver calls.
func TestSiblingMethods(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		receiver, decl string
		col            int
	}{
		{"", "type B struct{}; var v B; func(b B) Run(){}", 36},
		{"v B", "type B interface{Run()}", 17},
		{"v *B[int]", "type B[T any] struct{}; func(b *B[T]) Run(){}", 38},
	} {
		t.Run(tc.receiver, func(t *testing.T) {
			t.Parallel()
			// Arrange another receiver with the same method.
			const sibling = "/w/b.go"
			q := query(t, "/w/a.go", "package p\nfunc f("+tc.receiver+"){\nv.Run()\n}", 2, 2, false, map[string]string{
				sibling: "package p\ntype A struct{}; func(a A) Run(){}\n" + tc.decl,
			})
			// Act on the method call in the importing file.
			got, err := New().Navigate(t.Context(), q)
			// Assert the sibling's exact receiver.
			require.NoError(t, err)
			require.Equal(t, []nav.Location{hit(sibling, 2, tc.col, 3)}, got.Locations)
		})
	}
}

// Dense local shadowing cannot trigger unbounded candidate comparisons.
func TestSearchBudget(t *testing.T) {
	t.Parallel()
	// Arrange many independent bindings of the same name.
	const path = "/w/dense.js"
	q := query(t, path, "let x=1; x;"+strings.Repeat("{let x=2; x;}", 3000), 0, 4, true, nil)
	// Act by finding references to the outer binding.
	got, err := New().Navigate(t.Context(), q)
	// Assert the incomplete search is surfaced without conflating bindings.
	require.NoError(t, err)
	require.True(t, got.Truncated)
	require.Equal(t, []nav.Location{hit(path, 0, 9, 1)}, got.Locations)
}

// Unsupported languages, oversized drafts and cancellation have distinct outcomes.
func TestLimits(t *testing.T) {
	t.Parallel()
	// Arrange an unsupported text file.
	e := New()
	q := query(t, "/w/file.txt", "name", 0, 0, false, nil)
	// Act on the unsupported language.
	got, err := e.Navigate(t.Context(), q)
	// Assert analysis is unavailable.
	require.NoError(t, err)
	require.True(t, got.Unavailable)
	// Act with a large source.
	q.Path = "/w/file.ts"
	q.Text = strings.Repeat("x", maxFile+1)
	got, err = e.Navigate(t.Context(), q)
	// Assert the source exceeds the analysis budget.
	require.NoError(t, err)
	require.True(t, got.Truncated)
	// Act after cancellation.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = e.Navigate(ctx, q)
	// Assert cancellation takes precedence over the size limit.
	require.ErrorIs(t, err, context.Canceled)
}
