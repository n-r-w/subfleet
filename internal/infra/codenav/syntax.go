package codenav

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf16"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
	"github.com/samber/mo"
	"m31labs.dev/canopy/pkg/facts"

	nav "github.com/n-r-w/subfleet/internal/usecase/codenav"
)

// Work limits per parser invocation and nested syntax traversal.
const (
	maxParseMicros = 1_000_000
	maxDepth       = 256
)

// occurrence records one syntax identifier, not text in strings or comments.
type occurrence struct {
	loc        nav.Location // Half-open editor range.
	offset     uint32       // Byte position for lexical lookup.
	name       string       // Identifier spelling.
	qualifier  string       // Expression or type qualifying a field selection.
	literalKey bool         // Qualifier names the explicit composite type, not a variable.
}

// region is a half-open visibility interval in logical document bytes.
type region struct {
	start uint32 // First visible byte.
	end   uint32 // End of enclosing lexical construct.
}

// declaration associates a binding with its visibility interval and receiver information.
type declaration struct {
	word     int               // Index of the defining occurrence.
	scope    mo.Option[region] // Lexical region, absent for module bindings.
	owner    string            // Declaring receiver type for methods and fields.
	hint     string            // Explicit or constructed type of a variable.
	exported []string          // Direct public names, empty for private bindings.
	mapType  bool              // Direct Go map declaration, whose keys are ordinary expressions.
	excluded region            // Outer-scope input inside a comprehension.
}

// document is immutable once published and contains no parser or tree pointers.
type document struct {
	root    string                   // Verified checkout base for module resolution.
	path    string                   // Admitted identity.
	lang    string                   // Grammar family.
	pkg     string                   // Go package name.
	imports map[string][]binding     // Imports by local spelling and lexical region.
	words   []occurrence             // In source order, including declarations.
	defs    map[string][]declaration // Bindings by local spelling.
	partial bool                     // Syntax processing hit a work limit.
}

// at finds the identifier under the cursor in logical editor coordinates.
func (d *document) at(line, col int) *occurrence {
	for i, w := range d.words {
		if w.loc.Line == line && w.loc.Character <= col && col < w.loc.EndCharacter {
			return &d.words[i]
		}
	}
	return nil
}

// importAt chooses the innermost visible alias, falling back to module imports.
func (d *document) importAt(name string, offset uint32) (binding, bool) {
	var best binding
	found := false
	for _, b := range d.imports[name] {
		if b.scope.end != 0 && (offset < b.scope.start || offset >= b.scope.end) {
			continue
		}
		if !found || b.scope.start >= best.scope.start {
			best, found = b, true
		}
	}
	return best, found
}

// explicitPaths requests only direct import candidates, including outside a verified workspace.
func (d *document) explicitPaths() []string {
	var paths []string
	seen := make(map[string]bool)
	for _, bindings := range d.imports {
		for _, b := range bindings {
			if !strings.HasPrefix(b.module, ".") {
				continue
			}
			if d.lang == python {
				paths = append(paths, b.pythonPaths(d)...)
				continue
			}
			if seen[b.module] {
				continue
			}
			seen[b.module] = true
			if language(b.module) != "" {
				paths = append(paths, filepath.Join(filepath.Dir(d.path), b.module))
			} else if d.lang == javascript {
				for _, base := range b.scriptBases(d) {
					for ext := range scriptGrammars() {
						paths = append(paths, base+ext)
					}
				}
			}
		}
	}
	slices.Sort(paths)
	return paths
}

// visibleAt excludes member names, shadowed initializers and out-of-scope uses.
func (decl declaration) visibleAt(offset uint32, lang string) bool {
	if decl.owner != "" {
		return false
	}
	scope, scoped := decl.scope.Get()
	if !scoped {
		return lang != golang || decl.hint != ""
	}
	return offset >= scope.start && offset < scope.end &&
		(offset < decl.excluded.start || offset >= decl.excluded.end)
}

// local selects the innermost visible declaration and handles a cursor on a definition itself.
func (d *document) local(name string, offset uint32) (declaration, bool) {
	var best declaration
	found := false
	for _, decl := range d.defs[name] {
		start := d.words[decl.word].offset
		if start == offset {
			return decl, true
		}
		if !decl.visibleAt(offset, d.lang) {
			continue
		}
		scope, scoped := decl.scope.Get()
		previous, hasScope := best.scope.Get()
		if !found || !hasScope || scoped && scope.start >= previous.start {
			best = decl
			found = true
		}
	}
	// A function-local Python import shadows declarations in enclosing scopes.
	if found && d.lang == python {
		if b, ok := d.importAt(name, offset); ok && b.scope.start > best.scope.OrEmpty().start {
			return declaration{}, false
		}
	}
	return best, found
}

// parse keeps parser resources local and releases the tree before publishing the summary.
func parse(ctx context.Context, root, path, text, lang string) (*document, error) {
	entry := grammars.DetectLanguageByName(lang)
	if entry == nil {
		return nil, fmt.Errorf("missing embedded grammar %q", lang)
	}
	grammar := entry.Language()
	parser := ts.NewParser(grammar)
	var canceled uint32
	parser.SetCancellationFlag(&canceled)
	stop := context.AfterFunc(ctx, func() { atomic.StoreUint32(&canceled, 1) })
	defer stop()
	parser.SetTimeoutMicros(maxParseMicros)
	src := []byte(text)
	var tree *ts.Tree
	var err error
	if entry.TokenSourceFactory != nil {
		tree, err = parser.ParseWithTokenSource(src, entry.TokenSourceFactory(src, grammar))
	} else {
		tree, err = parser.Parse(src)
	}
	if tree != nil {
		defer tree.Release()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	doc := &document{
		root:    root,
		path:    path,
		lang:    family(lang),
		pkg:     "",
		imports: make(map[string][]binding),
		words:   nil,
		defs:    make(map[string][]declaration),
		partial: tree.ParseRuntime().Truncated,
	}

	scan := scanner{
		exports:     make(map[string][]string),
		bound:       make(map[scopeName]bool),
		doc:         doc,
		lang:        grammar,
		source:      src,
		definitions: make(map[uint32]bool),
		cursor:      0,
		column:      0,
	}
	for _, def := range facts.ExtractDefinitionSpans(tree) {
		scan.definitions[def.NameStartByte] = true
	}
	scan.bind(tree.RootNode(), facts.ExtractImports(tree))
	scan.walk(tree.RootNode(), 0)
	for local, public := range scan.exports {
		for i, decl := range doc.defs[local] {
			if decl.scope.IsNone() && decl.owner == "" {
				doc.defs[local][i].exported = slices.Concat(decl.exported, public)
			}
		}
	}
	return doc, ctx.Err()
}

// scopeName identifies a writable binding; Go parameters share the body’s closing brace.
type scopeName struct {
	name     string // Local spelling.
	boundary uint32 // Go or script scope end or Python body start, zero at module level.
}

// scanner supplements Canopy declarations with lexical and non-call identifier syntax.
type scanner struct {
	bound       map[scopeName]bool  // Names already declared in each assignment scope.
	exports     map[string][]string // Local names listed by a separate export statement.
	doc         *document           // Summary being built.
	lang        *ts.Language        // Grammar for field and node names.
	source      []byte              // Logical parser input.
	definitions map[uint32]bool     // Canopy declaration name positions.
	cursor      int                 // End of last converted span in bytes.
	column      int                 // Corresponding UTF-16 column.
}

// walk visits named nodes in source order without indexing import clauses as uses.
func (s *scanner) walk(n *ts.Node, depth int) {
	if n == nil {
		return
	}
	if depth > maxDepth || len(s.doc.words) >= maxNames {
		s.doc.partial = true
		return
	}
	switch n.Type(s.lang) {
	case nodeExportStatement:
		value := n.ChildByFieldName(fieldValue, s.lang)
		if value != nil && value.Type(s.lang) == nodeIdentifier && s.isDefaultExport(n) {
			local := value.Text(s.source)
			s.exports[local] = append(s.exports[local], nodeDefault)
			return
		}
	case nodeExportSpecifier:
		local := s.field(n, fieldName)
		alias := s.field(n, fieldAlias)
		if alias == "" {
			alias = local
		}
		s.exports[local] = append(s.exports[local], alias)
		return
	case nodeImportStatement, nodeImportFromStatement, nodeImportDeclaration, nodePackageClause,
		nodeUseDeclaration:
		return
	case nodeIdentifier, nodeFieldIdentifier, nodeTypeIdentifier, nodePropertyIdentifier,
		nodeShorthandPropertyIdentifier, nodeShorthandPropertyIdentifierPattern:
		s.record(n)
		return
	}
	for i := range n.ChildCount() {
		if child := n.Child(i); child.IsNamed() {
			s.walk(child, depth+1)
		}
	}
}

// bind translates language facts into local aliases without retaining any syntax nodes.
func (s *scanner) bind(root *ts.Node, imports []facts.ImportRef) {
	d := s.doc
	for _, ref := range imports {
		if ref.Kind == factPackage {
			d.pkg = ref.Name
			continue
		}
		if ref.Kind == factMod {
			d.imports[ref.Name] = []binding{{
				scope:  region{},
				module: ref.Name,
				member: "",
			}}
			continue
		}
		switch ref.Kind {
		case factImport, factFromImport, factUse:
		default:
			continue
		}
		local, b := importedBinding(d.lang, ref)
		if local == "" || local == blankIdentifier {
			continue
		}
		if d.lang == python {
			for p := root.NamedDescendantForByteRange(ref.StartByte, ref.StartByte); p != nil; p = p.Parent() {
				if p.Type(s.lang) == nodeFunctionDefinition {
					b.scope = s.functionScope(p)
					break
				}
			}
		}
		d.imports[local] = append(d.imports[local], b)
	}
}

// isDefaultExport distinguishes named and default exports for both clauses and declarations.
func (s *scanner) isDefaultExport(statement *ts.Node) bool {
	return statement.ChildCount() > 1 && statement.Child(1).Type(s.lang) == nodeDefault
}

// advance converts each byte only once, including on long single-line documents.
func (s *scanner) advance(end int) int {
	for _, r := range string(s.source[s.cursor:end]) {
		if r == '\n' {
			s.column = 0
		} else {
			s.column += utf16.RuneLen(r)
		}
	}
	s.cursor = end
	return s.column
}

// record separates the declaration site from identifier uses and qualified selections.
func (s *scanner) record(n *ts.Node) {
	if n.EndByte() <= n.StartByte() || n.Parent() == nil {
		return
	}
	if int(n.StartByte()) < s.cursor || int(n.EndByte()) > len(s.source) {
		return
	}
	name := n.Text(s.source)
	if name == blankIdentifier && s.doc.lang == golang {
		return
	}
	line := int(n.StartPoint().Row)
	start := s.advance(int(n.StartByte()))
	end := s.advance(int(n.EndByte()))
	loc := nav.Location{
		Path:         s.doc.path,
		Line:         line,
		Character:    start,
		EndLine:      line,
		EndCharacter: end,
	}
	s.indexWord(n, name, loc)
}

// indexWord classifies labels and qualified names before recording lexical declarations.
func (s *scanner) indexWord(n *ts.Node, name string, loc nav.Location) {
	parent := n.Parent()
	qualifier := ""
	switch parent.Type(s.lang) {
	case nodeJsxAttribute, nodePair, nodePairPattern:
		if s.doc.lang == javascript && parent.NamedChild(0) == n {
			return
		}
	case nodeLiteralElement:
		qualifier = s.literalOwner(parent)
	case nodeSelectorExpression, nodeMemberExpression, nodeAttribute, nodeFieldExpression,
		nodeScopedIdentifier, nodeQualifiedType:
		if parent.NamedChildCount() > 1 && parent.NamedChild(0) != n {
			qualifier = s.qualifier(parent)
		}
	}
	wordIndex := len(s.doc.words)
	s.doc.words = append(s.doc.words, occurrence{
		loc:        loc,
		offset:     n.StartByte(),
		name:       name,
		qualifier:  qualifier,
		literalKey: parent.Type(s.lang) == nodeLiteralElement && qualifier != "",
	})
	if qualifier != "" || !s.declares(n) {
		return
	}
	s.declare(n, name, wordIndex)
}

// functionVar recognizes both ordinary and loop-header JavaScript var declarations.
func (s *scanner) functionVar(parent *ts.Node, kind string) bool {
	return s.doc.lang == javascript && (kind == nodeForInStatement && s.field(parent, fieldKind) == nodeVar ||
		kind == nodeVariableDeclarator && parent.Parent().Type(s.lang) == nodeVariableDeclaration)
}

// declare keeps one identity for repeated writes in the same scope.
func (s *scanner) declare(n *ts.Node, name string, wordIndex int) {
	parent := n.Parent()
	kind := parent.Type(s.lang)
	functionVar := s.functionVar(parent, kind)
	decl := s.binding(n, wordIndex, functionVar)
	if s.doc.lang == golang || s.doc.lang == python || s.doc.lang == javascript {
		scope := decl.scope.OrEmpty()
		key := scopeName{
			name:     name,
			boundary: scope.end,
		}
		// Nested Python suites can share their last statement.
		if s.doc.lang == python {
			key.boundary = scope.start
		}
		// Subsequent assignments and reused short-declaration names are writes, not shadows.
		short := kind == nodeExpressionList && parent.Parent().Type(s.lang) == nodeShortVarDeclaration
		if s.bound[key] && (kind == nodeAssignment || kind == nodeForStatement || short || functionVar) {
			return
		}
		if decl.owner == "" {
			s.bound[key] = true
		}
	}
	s.doc.defs[name] = append(s.doc.defs[name], decl)
}

// literalOwner distinguishes an explicitly typed Go field key from a map index or value.
func (s *scanner) literalOwner(element *ts.Node) string {
	key := element.Parent()
	if key == nil || key.Type(s.lang) != nodeKeyedElement || key.NamedChild(0) != element {
		return ""
	}
	body := key.Parent()
	if body == nil || body.Type(s.lang) != nodeLiteralValue || body.Parent() == nil {
		return ""
	}
	typ := body.Parent().ChildByFieldName(fieldType, s.lang)
	if typ == nil {
		return ""
	}
	switch typ.Type(s.lang) {
	case nodeTypeIdentifier, nodeQualifiedType, nodeGenericType:
		return baseType(typ.Text(s.source))
	}
	return ""
}

// qualifier maps implicit method receivers to their enclosing class or implementation.
func (s *scanner) qualifier(parent *ts.Node) string {
	name := parent.NamedChild(0).Text(s.source)
	if name != nodeThis && name != nodeSelf {
		return name
	}
	for p := parent.Parent(); p != nil; p = p.Parent() {
		switch p.Type(s.lang) {
		case nodeClassDefinition, nodeClassDeclaration, nodeImplItem:
			return s.field(p, fieldName, fieldType)
		}
	}
	return name
}

// declares recognizes locals and parameters not covered by top-level facts.
func (s *scanner) declares(n *ts.Node) bool {
	p := n.Parent()
	kind := p.Type(s.lang)
	switch kind {
	case nodeExpressionList:
		outer := p.Parent()
		return outer != nil &&
			(outer.Type(s.lang) == nodeShortVarDeclaration || outer.Type(s.lang) == nodeRangeClause) && outer.NamedChild(0) == p
	case nodeObjectPattern, nodeArrayPattern, nodeRestPattern, nodeParameters, nodeFormalParameters,
		nodeLambdaParameters, nodeClosureParameters:
		return true
	case nodeAssignmentPattern, nodeObjectAssignmentPattern, nodeForInClause:
		return p.NamedChild(0) == n
	case nodeForInStatement, nodeCatchClause, nodeForStatement:
		return s.controlBinding(p, n)
	case nodePairPattern:
		return p.ChildByFieldName(fieldValue, s.lang) == n
	case nodeMethodElem:
		return p.ChildByFieldName(fieldName, s.lang) == n
	case nodeParameterDeclaration, nodeVarSpec, nodeConstSpec, nodeFieldDeclaration:
		return n.Type(s.lang) != nodeTypeIdentifier && p.ChildByFieldName(fieldType, s.lang) != n
	case nodeAssignment, nodeLetDeclaration, nodeVariableDeclarator, nodeRequiredParameter,
		nodeOptionalParameter, nodeTypedParameter, nodeDefaultParameter, nodeParameter, nodeTypeSpec,
		nodePropertySignature, nodePublicFieldDefinition:
		return p.NamedChild(0) == n
	case nodeArrowFunction:
		return p.ChildByFieldName(nodeParameter, s.lang) == n
	case nodeFunctionDeclaration, nodeFunctionDefinition, nodeFunctionItem,
		nodeMethodDeclaration, nodeMethodDefinition, nodeClassDefinition, nodeClassDeclaration,
		nodeInterfaceDeclaration, nodeTypeAliasDeclaration, nodeStructItem, nodeEnumItem:
		return p.ChildByFieldName(fieldName, s.lang) == n
	}
	return s.definitions[n.StartByte()]
}

// controlBinding distinguishes direct loop and catch declarations from assignment targets.
func (s *scanner) controlBinding(p, n *ts.Node) bool {
	switch p.Type(s.lang) {
	case nodeForInStatement:
		return p.ChildByFieldName(fieldLeft, s.lang) == n && p.ChildByFieldName(fieldKind, s.lang) != nil
	case nodeCatchClause:
		return p.ChildByFieldName(nodeParameter, s.lang) == n
	case nodeForStatement:
		return s.doc.lang == python && p.ChildByFieldName(fieldLeft, s.lang) == n
	}
	return false
}

// isMapType identifies a direct named Go map without chasing underlying types.
func (s *scanner) isMapType(parent *ts.Node) bool {
	if parent.Type(s.lang) != nodeTypeSpec {
		return false
	}
	typ := parent.ChildByFieldName(fieldType, s.lang)
	return typ != nil && typ.Type(s.lang) == nodeMapType
}

// binding walks outward from a name, keeping parameters inside the function but its name outside.
func (s *scanner) binding(n *ts.Node, wordIndex int, functionVar bool) declaration {
	parent := n.Parent()
	d := declaration{
		word:     wordIndex,
		scope:    mo.None[region](),
		owner:    "",
		hint:     s.typeHint(parent),
		exported: nil,
		mapType:  s.isMapType(parent),
		excluded: region{},
	}
	if s.doc.lang != javascript {
		d.exported = []string{n.Text(s.source)}
	}
	for p := parent; p != nil; p = p.Parent() {
		switch p.Type(s.lang) {
		case nodeExportStatement:
			d.exported = []string{n.Text(s.source)}
			if s.isDefaultExport(p) {
				d.exported = []string{nodeDefault}
			}
		case nodeFunctionDeclaration, nodeFunctionDefinition, nodeFunctionItem,
			nodeMethodDeclaration, nodeMethodDefinition, nodeArrowFunction, nodeFunctionExpression,
			nodeFuncLiteral, nodeLambda, nodeClosureExpression:
			if p == parent && p.ChildByFieldName(fieldName, s.lang) == n {
				d.owner = s.receiverType(p)
				continue
			}
			d.scope = mo.Some(s.functionScope(p))
			return d
		case nodeListComprehension, nodeSetComprehension, nodeDictionaryComprehension, nodeGeneratorExpression:
			if parent.Type(s.lang) == nodeForInClause {
				d.scope = mo.Some(region{
					start: p.StartByte(),
					end:   p.EndByte(),
				})
				d.excluded = region{
					start: parent.StartByte(),
					end:   parent.EndByte(),
				}
				return d
			}
		case nodeBlock, nodeStatementBlock, nodeForStatement, nodeIfStatement,
			nodeExpressionSwitchStatement, nodeTypeSwitchStatement, nodeExpressionCase, nodeTypeCase,
			nodeDefaultCase, nodeForInStatement, nodeCatchClause:
			if s.doc.lang == python || functionVar {
				continue
			}
			d.scope = mo.Some(s.visibility(parent, p))
			return d
		case nodeClassDefinition, nodeClassDeclaration, nodeTypeSpec, nodeInterfaceDeclaration,
			nodeStructItem, nodeImplItem:
			if p != parent {
				d.owner = s.field(p, fieldName, fieldType)
				return d
			}
		}
	}
	return d
}

// functionScope excludes Python default expressions evaluated outside the function.
func (s *scanner) functionScope(p *ts.Node) region {
	start := p.StartByte()
	if body := p.ChildByFieldName(fieldBody, s.lang); s.doc.lang == python && body != nil {
		start = body.StartByte()
	}
	return region{
		start: start,
		end:   p.EndByte(),
	}
}

// receiverType extracts the annotated owner of a Go method.
func (s *scanner) receiverType(p *ts.Node) string {
	receiver := p.ChildByFieldName(fieldReceiver, s.lang)
	if receiver == nil || receiver.NamedChildCount() == 0 {
		return ""
	}
	return s.typeHint(receiver.NamedChild(0))
}

// visibility excludes a Go or Rust initializer from its new variable's scope.
func (s *scanner) visibility(parent, block *ts.Node) region {
	start := block.StartByte()
	switch parent.Type(s.lang) {
	case nodeExpressionList:
		start = parent.Parent().EndByte()
	case nodeLetDeclaration, nodeVarSpec, nodeConstSpec:
		start = parent.EndByte()
	}
	return region{
		start: start,
		end:   block.EndByte(),
	}
}

// field returns the first matching grammar field.
func (s *scanner) field(n *ts.Node, names ...string) string {
	for _, name := range names {
		if child := n.ChildByFieldName(name, s.lang); child != nil {
			return child.Text(s.source)
		}
	}
	return ""
}

// baseType strips pointer and instantiation syntax from a Go receiver.
func baseType(hint string) string {
	name, _, _ := strings.Cut(strings.TrimLeft(hint, " *"), "[")
	return name
}

// typeHint handles explicit annotations and direct construction without evaluating expressions.
func (s *scanner) typeHint(n *ts.Node) string {
	if n.Type(s.lang) == nodeExpressionList && n.Parent() != nil {
		n = n.Parent()
	}
	if hint := s.field(n, fieldType); hint != "" {
		if s.doc.lang == golang {
			return baseType(hint)
		}
		return strings.TrimLeft(hint, ": *&")
	}
	value := n.ChildByFieldName(fieldValue, s.lang)
	if value == nil {
		value = n.ChildByFieldName(fieldRight, s.lang)
	}
	for value != nil {
		switch value.Type(s.lang) {
		case nodeExpressionList, nodeUnaryExpression:
			if value.NamedChildCount() != 1 {
				return ""
			}
			value = value.NamedChild(0)
		case nodeCompositeLiteral:
			return baseType(s.field(value, fieldType))
		case nodeNewExpression, nodeStructExpression, nodeCall:
			return s.field(value, fieldConstructor, fieldType, fieldName, fieldFunction)
		default:
			return ""
		}
	}
	return ""
}
