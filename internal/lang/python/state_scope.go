package python

import (
	"maps"
	"slices"
	"strings"

	gts "github.com/odvcencio/gotreesitter"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

type pySymImport struct {
	spec string
	orig string
}

var (
	pySkipFromMods = map[string]bool{
		"__future__": true, "typing": true, "typing_extensions": true,
	}
	pyPassiveClassBases = map[string]bool{
		"Enum": true, "IntEnum": true, "StrEnum": true, "Flag": true, "IntFlag": true,
		"NamedTuple": true, "TypedDict": true, "Protocol": true, "BaseModel": true,
	}
	pyScopeBarrierNodes = map[string]bool{
		"function_definition": true, "class_definition": true, "lambda": true,
	}
	pyPatternNodes = map[string]bool{
		"pattern_list": true, "tuple_pattern": true, "list_pattern": true, "as_pattern_target": true,
	}
	pyParamWrapNodes = map[string]bool{
		"default_parameter": true, "typed_parameter": true, "typed_default_parameter": true,
		"list_splat_pattern": true, "dictionary_splat_pattern": true,
	}
	pyLockNames = map[string]bool{"mu": true, "lock": true, "rlock": true, "mutex": true}
	pyKindRank  = map[string]int{"dep": 1, "mut": 2, "sync": 3, "lock": 4}
)

type pyScopeCollector struct {
	l           *gts.Language
	src         []byte
	topDecls    map[string]string
	localWrites map[string]bool
	modImports  map[string]string
	symImports  map[string]pySymImport
	refs        map[string]bool
	topHandlers map[string]func(*gts.Node, bool)
}

// collectPyStateScope extracts module-level mutable state declarations, class-level
// singleton mutable containers, `global` writes, and cross-file imported state accesses.
func collectPyStateScope(root *gts.Node, l *gts.Language, src []byte, ir *lang.FileIR) {
	if ir.IsTest || root == nil {
		return
	}
	c := &pyScopeCollector{
		l:           l,
		src:         src,
		topDecls:    map[string]string{},
		localWrites: map[string]bool{},
		modImports:  map[string]string{},
		symImports:  map[string]pySymImport{},
		refs:        map[string]bool{},
	}
	c.topHandlers = map[string]func(*gts.Node, bool){
		"expression_statement": func(n *gts.Node, dc bool) {
			if n.NamedChildCount() > 0 {
				c.collectTopNode(n.NamedChild(0), dc)
			}
		},
		"decorated_definition": c.collectDecoratedTop,
		"import_statement":     func(n *gts.Node, _ bool) { c.collectImportStmt(n) },
		"import_from_statement": func(n *gts.Node, _ bool) { c.collectImportFromStmt(n) },
		"assignment":           func(n *gts.Node, _ bool) { c.collectTopAssign(n) },
		"class_definition":     c.collectClassStateDecls,
	}
	for i := 0; i < root.NamedChildCount(); i++ {
		c.collectTopNode(root.NamedChild(i), false)
	}
	c.scanExecSubtree(root, nil, nil, false)
	c.attach(ir)
}

func (c *pyScopeCollector) recordTopDecl(name, kind string) {
	if name != "" && !strings.HasPrefix(name, "__") && pyKindRank[kind] > pyKindRank[c.topDecls[name]] {
		c.topDecls[name] = kind
	}
}

func (c *pyScopeCollector) recordRef(target string, write bool) {
	c.refs[target] = c.refs[target] || write
}

func (c *pyScopeCollector) collectTopNode(n *gts.Node, isDataclass bool) {
	if fn := c.topHandlers[n.Type(c.l)]; fn != nil {
		fn(n, isDataclass)
	}
}

func (c *pyScopeCollector) collectDecoratedTop(n *gts.Node, isDataclass bool) {
	dc := isDataclass || strings.Contains(n.Text(c.src), "dataclass")
	for i := 0; i < n.NamedChildCount(); i++ {
		if ch := n.NamedChild(i); ch.Type(c.l) != "decorator" {
			c.collectTopNode(ch, dc)
		}
	}
}

func (c *pyScopeCollector) collectTopAssign(n *gts.Node) {
	left, right := n.ChildByFieldName("left", c.l), n.ChildByFieldName("right", c.l)
	if left != nil && left.Type(c.l) == "identifier" && right != nil {
		c.recordTopDecl(strings.TrimSpace(left.Text(c.src)), classifyPyTopStateKind(right, c.l, c.src))
	}
}

func (c *pyScopeCollector) collectImportStmt(n *gts.Node) {
	for i := 0; i < n.NamedChildCount(); i++ {
		if orig, alias, ok := pyImportItem(n.NamedChild(i), c.l, c.src); ok {
			c.modImports[alias] = orig
		}
	}
}

func (c *pyScopeCollector) collectImportFromStmt(n *gts.Node) {
	modNode := n.ChildByFieldName("module_name", c.l)
	if modNode == nil {
		return
	}
	base := strings.TrimSpace(modNode.Text(c.src))
	if base == "" || pySkipFromMods[base] {
		return
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		if ch := n.NamedChild(i); ch != modNode {
			if orig, local, ok := pyImportItem(ch, c.l, c.src); ok {
				c.symImports[local] = pySymImport{spec: base, orig: orig}
			}
		}
	}
}

func pyImportItem(ch *gts.Node, l *gts.Language, src []byte) (orig, local string, ok bool) {
	t := ch.Type(l)
	if t == "aliased_import" {
		orig, local = lang.FieldText(ch, l, "name", src), lang.FieldText(ch, l, "alias", src)
		return orig, local, orig != "" && local != ""
	}
	orig = strings.TrimSpace(ch.Text(src))
	return orig, orig, t == "dotted_name" && orig != ""
}

func (c *pyScopeCollector) collectClassStateDecls(cls *gts.Node, isDataclass bool) {
	clsName := lang.FieldText(cls, c.l, "name", c.src)
	body := cls.ChildByFieldName("body", c.l)
	if clsName == "" || body == nil || isDataclass || isPassivePyClass(cls, c.l, c.src) {
		return
	}
	for i := 0; i < body.NamedChildCount(); i++ {
		stmt := body.NamedChild(i)
		if stmt.Type(c.l) == "expression_statement" && stmt.NamedChildCount() > 0 {
			stmt = stmt.NamedChild(0)
		}
		left, right := stmt.ChildByFieldName("left", c.l), stmt.ChildByFieldName("right", c.l)
		if stmt.Type(c.l) != "assignment" || left == nil || left.Type(c.l) != "identifier" || right == nil {
			continue
		}
		attr := strings.TrimSpace(left.Text(c.src))
		if kind := classifyPyTopStateKind(right, c.l, c.src); attr != "" && !strings.HasPrefix(attr, "__") && kind != "dep" {
			c.recordTopDecl(clsName+"."+attr, kind)
		}
	}
}

func isPassivePyClass(cls *gts.Node, l *gts.Language, src []byte) bool {
	supers := cls.ChildByFieldName("superclasses", l)
	for i := 0; supers != nil && i < supers.NamedChildCount(); i++ {
		leaf := strings.TrimSpace(supers.NamedChild(i).Text(src))
		if idx := strings.LastIndex(leaf, "."); idx >= 0 {
			leaf = leaf[idx+1:]
		}
		if pyPassiveClassBases[leaf] {
			return true
		}
	}
	return false
}

// collectPyFuncBindings gathers local and `global`-declared names in a single AST pass.
func collectPyFuncBindings(fn, body *gts.Node, l *gts.Language, src []byte) (locals, globals map[string]bool) {
	locals, globals = map[string]bool{}, map[string]bool{}
	params := fn.ChildByFieldName("parameters", l)
	for i := 0; params != nil && i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		name := pyParamIdent(p, l, src)
		if name != "" {
			locals[name] = true
		}
	}

	lang.WalkNamed(body, func(n *gts.Node) bool {
		t := n.Type(l)
		if pyScopeBarrierNodes[t] {
			if name := lang.FieldText(n, l, "name", src); name != "" {
				locals[name] = true
			}
			return false
		}
		if t == "global_statement" {
			for i := 0; i < n.NamedChildCount(); i++ {
				if ch := n.NamedChild(i); ch.Type(l) == "identifier" {
					globals[strings.TrimSpace(ch.Text(src))] = true
				}
			}
			return false
		}
		if t == "assignment" || t == "augmented_assignment" || t == "for_statement" {
			addPyTargetIdents(n.ChildByFieldName("left", l), l, src, locals)
		} else if t == "as_pattern_target" {
			addPyTargetIdents(n, l, src, locals)
		}
		return true
	})
	for g := range globals {
		delete(locals, g)
	}
	return locals, globals
}

func pyParamIdent(p *gts.Node, l *gts.Language, src []byte) string {
	if p.Type(l) == "identifier" {
		return strings.TrimSpace(p.Text(src))
	}
	if !pyParamWrapNodes[p.Type(l)] {
		return ""
	}
	if name := lang.FieldText(p, l, "name", src); name != "" {
		return name
	}
	if p.NamedChildCount() > 0 && p.NamedChild(0).Type(l) == "identifier" {
		return strings.TrimSpace(p.NamedChild(0).Text(src))
	}
	return ""
}

func addPyTargetIdents(n *gts.Node, l *gts.Language, src []byte, locals map[string]bool) {
	lang.WalkNamed(n, func(cur *gts.Node) bool {
		t := cur.Type(l)
		if t == "identifier" {
			if name := strings.TrimSpace(cur.Text(src)); name != "" && name != "_" {
				locals[name] = true
			}
			return false
		}
		return pyPatternNodes[t]
	})
}

func (c *pyScopeCollector) scanExecSubtree(root *gts.Node, locals, globals map[string]bool, inFunc bool) {
	handlers := map[string]func(*gts.Node) bool{
		"import_statement":      func(*gts.Node) bool { return false },
		"import_from_statement": func(*gts.Node) bool { return false },
		"if_statement":          func(n *gts.Node) bool { return !isTypeCheckingGuard(n, c.l, c.src) },
		"function_definition": func(n *gts.Node) bool {
			if body := n.ChildByFieldName("body", c.l); body != nil {
				fl, fg := collectPyFuncBindings(n, body, c.l, c.src)
				c.scanExecSubtree(body, fl, fg, true)
			}
			return false
		},
		"assignment": func(n *gts.Node) bool {
			left := n.ChildByFieldName("left", c.l)
			if inFunc || (left != nil && left.Type(c.l) != "identifier") {
				c.recordWriteExpr(left, locals, globals, inFunc)
			}
			c.scanExecSubtree(n.ChildByFieldName("right", c.l), locals, globals, inFunc)
			return false
		},
		"augmented_assignment": func(n *gts.Node) bool {
			c.recordWriteExpr(n.ChildByFieldName("left", c.l), locals, globals, inFunc)
			c.scanExecSubtree(n.ChildByFieldName("right", c.l), locals, globals, inFunc)
			return false
		},
		"delete_statement": func(n *gts.Node) bool {
			for i := 0; i < n.NamedChildCount(); i++ {
				c.recordWriteExpr(n.NamedChild(i), locals, globals, inFunc)
			}
			return false
		},
		"with_item": func(n *gts.Node) bool {
			if n.NamedChildCount() > 0 && n.NamedChild(0).Type(c.l) != "as_pattern" {
				c.recordWithLockAccess(n.NamedChild(0), locals)
			}
			return true
		},
		"call": func(n *gts.Node) bool {
			c.scanCallNode(n, locals, globals, inFunc)
			return false
		},
		"attribute": func(n *gts.Node) bool {
			if chain := pyAttrChain(n, c.l, c.src); len(chain) >= 2 {
				c.recordChainAccess(chain, locals, false)
				return false
			}
			return true
		},
	}
	lang.WalkNamed(root, func(n *gts.Node) bool {
		if fn := handlers[n.Type(c.l)]; fn != nil {
			return fn(n)
		}
		return true
	})
}

func (c *pyScopeCollector) scanCallNode(n *gts.Node, locals, globals map[string]bool, inFunc bool) {
	fn := n.ChildByFieldName("function", c.l)
	if fn != nil && fn.Type(c.l) == "attribute" {
		obj := fn.ChildByFieldName("object", c.l)
		if pyMutatorMethods[lang.FieldText(fn, c.l, "attribute", c.src)] {
			c.recordInPlaceMut(obj, locals)
		}
		c.scanExecSubtree(obj, locals, globals, inFunc)
	} else {
		c.scanExecSubtree(fn, locals, globals, inFunc)
	}
	c.scanExecSubtree(n.ChildByFieldName("arguments", c.l), locals, globals, inFunc)
}

func (c *pyScopeCollector) recordWriteExpr(lhs *gts.Node, locals, globals map[string]bool, inFunc bool) {
	if lhs == nil {
		return
	}
	handlers := map[string]func(){
		"identifier": func() {
			if name := strings.TrimSpace(lhs.Text(c.src)); name != "" && (!inFunc || globals[name]) {
				c.markRootWrite(name)
			}
		},
		"subscript": func() {
			c.recordInPlaceMut(lhs.ChildByFieldName("value", c.l), locals)
			c.scanExecSubtree(lhs.ChildByFieldName("subscript", c.l), locals, globals, inFunc)
		},
		"attribute": func() {
			c.recordChainAccess(pyAttrChain(lhs, c.l, c.src), locals, true)
		},
	}
	if fn := handlers[lhs.Type(c.l)]; fn != nil {
		fn()
	} else if pyPatternNodes[lhs.Type(c.l)] {
		for i := 0; i < lhs.NamedChildCount(); i++ {
			c.recordWriteExpr(lhs.NamedChild(i), locals, globals, inFunc)
		}
	}
}

func (c *pyScopeCollector) recordInPlaceMut(target *gts.Node, locals map[string]bool) {
	for target != nil && target.Type(c.l) == "subscript" {
		target = target.ChildByFieldName("value", c.l)
	}
	if target != nil && target.Type(c.l) == "identifier" {
		if name := strings.TrimSpace(target.Text(c.src)); name != "" && !locals[name] {
			c.markRootWrite(name)
		}
		return
	}
	c.recordChainAccess(pyAttrChain(target, c.l, c.src), locals, true)
}

func (c *pyScopeCollector) markRootWrite(name string) {
	if c.topDecls[name] != "" {
		c.localWrites[name] = true
	}
	if b, ok := c.symImports[name]; ok {
		c.recordRef(b.spec+"::"+b.orig, true)
	}
}

func (c *pyScopeCollector) recordWithLockAccess(expr *gts.Node, locals map[string]bool) {
	if expr.Type(c.l) == "identifier" {
		name := strings.TrimSpace(expr.Text(c.src))
		if name != "" && !locals[name] && (c.topDecls[name] == "lock" || isLockLikeName(name)) {
			c.markRootWrite(name)
		}
		return
	}
	if chain := pyAttrChain(expr, c.l, c.src); len(chain) >= 2 && isLockLikeName(chain[len(chain)-1]) {
		c.recordChainAccess(chain, locals, true)
	}
}

func isLockLikeName(name string) bool {
	low := strings.ToLower(name)
	return pyLockNames[low] || strings.HasSuffix(low, "_lock") || strings.HasSuffix(low, "_mu") ||
		strings.HasSuffix(low, "_mutex") || strings.HasSuffix(low, "_sem")
}

func (c *pyScopeCollector) recordChainAccess(chain []string, locals map[string]bool, write bool) {
	if len(chain) < 2 || locals[chain[0]] {
		return
	}
	for prefixLen := len(chain) - 1; prefixLen >= 1; prefixLen-- {
		if modSpec, ok := c.modImports[strings.Join(chain[:prefixLen], ".")]; ok {
			rest := chain[prefixLen:]
			c.recordRef(modSpec+"::"+rest[0], write)
			if len(rest) >= 2 {
				c.recordRef(modSpec+"::"+rest[0]+"."+rest[1], write)
			}
			return
		}
	}
	if b, ok := c.symImports[chain[0]]; ok {
		if write {
			c.recordRef(b.spec+"::"+b.orig, true)
		}
		subSpec := joinPySubSpec(b.spec, b.orig)
		c.recordRef(b.spec+"::"+b.orig+"."+chain[1], write)
		c.recordRef(subSpec+"::"+chain[1], write)
		if len(chain) >= 3 {
			c.recordRef(subSpec+"::"+chain[1]+"."+chain[2], write)
		}
		return
	}
	if write {
		c.markRootWrite(chain[0])
		if clsAttr := chain[0] + "." + chain[1]; c.topDecls[clsAttr] != "" {
			c.localWrites[clsAttr] = true
		}
	}
}

func joinPySubSpec(base, sub string) string {
	if strings.Trim(base, ".") == "" {
		return base + sub
	}
	return base + "." + sub
}

func pyAttrChain(n *gts.Node, l *gts.Language, src []byte) []string {
	var rev []string
	cur := n
	for cur != nil {
		for cur != nil && cur.Type(l) == "subscript" {
			cur = cur.ChildByFieldName("value", l)
		}
		if cur == nil || cur.Type(l) != "attribute" {
			break
		}
		attr := lang.FieldText(cur, l, "attribute", src)
		if attr == "" {
			return nil
		}
		rev = append(rev, attr)
		cur = cur.ChildByFieldName("object", l)
	}
	if cur != nil && cur.Type(l) == "identifier" {
		rev = append(rev, strings.TrimSpace(cur.Text(src)))
		slices.Reverse(rev)
		return rev
	}
	return nil
}

func (c *pyScopeCollector) attach(ir *lang.FileIR) {
	var decls []lang.StateFieldDecl
	for _, name := range slices.Sorted(maps.Keys(c.topDecls)) {
		kind := c.topDecls[name]
		if c.localWrites[name] {
			if kind == "dep" {
				kind = "mut"
			}
			c.recordRef(name, true)
		}
		decls = append(decls, lang.StateFieldDecl{Name: name, Kind: kind})
	}
	for _, local := range slices.Sorted(maps.Keys(c.symImports)) {
		b := c.symImports[local]
		c.recordRef(b.spec+"::"+b.orig, false)
	}
	var refs []lang.StateRef
	for _, k := range slices.Sorted(maps.Keys(c.refs)) {
		refs = append(refs, lang.StateRef{Target: k, Write: c.refs[k]})
	}
	if len(decls) > 0 || len(refs) > 0 {
		ir.StateScope = &lang.StateScope{Decls: decls, Refs: refs}
	}
}
