package cpp

import (
	"maps"
	"path"
	"slices"
	"strings"

	gts "github.com/odvcencio/gotreesitter"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

const (
	qualConst uint8 = 1 << iota
	qualConstexpr
	qualMutable
	qualStatic
	qualExtern
	qualSkip
)

var (
	cppHeaderExts = map[string]bool{
		".h": true, ".hh": true, ".hpp": true, ".hxx": true, ".cuh": true,
	}
	cppDeclQualBits = map[string]uint8{
		"const": qualConst, "constexpr": qualConstexpr, "constinit": qualConstexpr, "consteval": qualConstexpr,
		"mutable": qualMutable, "static": qualStatic, "extern": qualExtern, "typedef": qualSkip,
	}
	cppSkipDeclChild = map[string]bool{
		"friend_declaration": true, "virtual": true, "type_definition": true, "static_assert_declaration": true,
	}
	// Unified C/C++ type classification table: "lock" | "sync" | "mut" | "smartptr" | "ext".
	cppTypeKinds = map[string]string{
		"mutex": "lock", "shared_mutex": "lock", "recursive_mutex": "lock", "timed_mutex": "lock",
		"shared_timed_mutex": "lock", "recursive_timed_mutex": "lock",
		"pthread_mutex_t": "lock", "pthread_rwlock_t": "lock", "pthread_spinlock_t": "lock",
		"mtx_t": "lock", "CRITICAL_SECTION": "lock", "SRWLOCK": "lock",
		"Mutex": "lock", "SharedMutex": "lock", "RWMutex": "lock", "SpinLock": "lock",
		"atomic": "sync", "atomic_flag": "sync", "atomic_bool": "sync", "atomic_int": "sync",
		"atomic_uint": "sync", "atomic_size_t": "sync", "atomic_int64_t": "sync", "atomic_uint64_t": "sync",
		"condition_variable": "sync", "condition_variable_any": "sync", "once_flag": "sync",
		"counting_semaphore": "sync", "binary_semaphore": "sync", "latch": "sync", "barrier": "sync",
		"vector": "mut", "map": "mut", "unordered_map": "mut", "set": "mut", "unordered_set": "mut",
		"multimap": "mut", "multiset": "mut", "deque": "mut", "list": "mut", "forward_list": "mut",
		"queue": "mut", "priority_queue": "mut", "stack": "mut", "string": "mut", "wstring": "mut",
		"u8string": "mut", "flat_map": "mut", "flat_set": "mut", "flat_hash_map": "mut",
		"flat_hash_set": "mut", "node_hash_map": "mut", "btree_map": "mut", "btree_set": "mut",
		"small_vector": "mut", "SmallVector": "mut", "DenseMap": "mut", "DenseSet": "mut",
		"bool": "mut", "char": "mut", "signed": "mut", "unsigned": "mut", "short": "mut", "int": "mut",
		"long": "mut", "float": "mut", "double": "mut", "wchar_t": "mut", "char8_t": "mut",
		"char16_t": "mut", "char32_t": "mut", "size_t": "mut", "ssize_t": "mut", "ptrdiff_t": "mut",
		"int8_t": "mut", "int16_t": "mut", "int32_t": "mut", "int64_t": "mut",
		"uint8_t": "mut", "uint16_t": "mut", "uint32_t": "mut", "uint64_t": "mut",
		"intptr_t": "mut", "uintptr_t": "mut", "half": "mut", "bfloat16_t": "mut",
		"shared_ptr": "smartptr", "unique_ptr": "smartptr", "weak_ptr": "smartptr",
		"string_view": "ext", "span": "ext", "function": "ext", "path": "ext", "time_point": "ext",
		"duration": "ext", "error_code": "ext", "thread": "ext", "jthread": "ext", "FILE": "ext",
		"GM_ADDR": "ext", "Tensor": "ext", "ScalarType": "ext", "Device": "ext", "event_t": "ext", "pipe_t": "ext",
	}
	cppLockGuardTypes = map[string]bool{
		"lock_guard": true, "unique_lock": true, "scoped_lock": true, "shared_lock": true,
		"MutexLock": true, "ReaderMutexLock": true, "WriterMutexLock": true, "LockGuard": true,
	}
	cppMutatorMethods = map[string]bool{
		"lock": true, "unlock": true, "try_lock": true, "lock_shared": true, "unlock_shared": true, "try_lock_shared": true,
		"store": true, "exchange": true, "fetch_add": true, "fetch_sub": true, "fetch_and": true, "fetch_or": true, "fetch_xor": true,
		"compare_exchange_weak": true, "compare_exchange_strong": true, "test_and_set": true,
		"push_back": true, "emplace_back": true, "pop_back": true, "push_front": true, "emplace_front": true, "pop_front": true,
		"push": true, "pop": true, "emplace": true, "insert": true, "insert_or_assign": true, "try_emplace": true,
		"erase": true, "clear": true, "assign": true, "resize": true, "reserve": true, "swap": true, "append": true,
		"notify_one": true, "notify_all": true, "wait": true, "reset": true, "release": true,
	}
	cppLockCallFns = map[string]bool{
		"pthread_mutex_lock": true, "pthread_mutex_trylock": true, "pthread_mutex_unlock": true,
		"pthread_rwlock_wrlock": true, "pthread_rwlock_rdlock": true, "pthread_rwlock_unlock": true,
		"pthread_spin_lock": true, "pthread_spin_unlock": true, "mtx_lock": true, "mtx_unlock": true,
		"atomic_store": true, "atomic_exchange": true, "atomic_fetch_add": true, "atomic_fetch_sub": true,
		"EnterCriticalSection": true, "LeaveCriticalSection": true, "AcquireSRWLockExclusive": true,
	}
	cppIgnoreBareIdents = map[string]bool{
		"nullptr": true, "NULL": true, "true": true, "false": true, "this": true, "std": true,
	}
	cppTypeSpecNodes = map[string]bool{
		"struct_specifier": true, "class_specifier": true, "union_specifier": true,
	}
	cppContainerScopeNodes = map[string]bool{
		"translation_unit": true, "declaration_list": true, "field_declaration_list": true,
		"template_declaration": true, "linkage_specification": true,
		"preproc_if": true, "preproc_ifdef": true, "preproc_else": true, "preproc_elif": true,
	}
	cppDeclWrapNodes = map[string]bool{
		"init_declarator": true, "pointer_declarator": true, "reference_declarator": true,
		"array_declarator": true, "parenthesized_declarator": true, "attributed_declarator": true, "function_declarator": true,
	}
)

type cppScopeCollector struct {
	l           *gts.Language
	src         []byte
	isHeader    bool
	decls       []lang.StateFieldDecl
	seenDecls   map[string]bool
	refs        map[string]bool
	hostMethods map[string]int
}

// collectCppStateScope extracts file/header-level non-const mutable globals, struct/class
// field skeletons, cross-file member/global accesses (including RAII lock guards), and
// class method host spans while strictly exempting const/constexpr constants and pure DTOs.
func collectCppStateScope(root *gts.Node, l *gts.Language, src []byte, relPath string, ir *lang.FileIR) {
	if ir.IsTest || root == nil {
		return
	}
	c := &cppScopeCollector{
		l:           l,
		src:         src,
		isHeader:    cppHeaderExts[strings.ToLower(path.Ext(relPath))],
		seenDecls:   map[string]bool{},
		refs:        map[string]bool{},
		hostMethods: map[string]int{},
	}
	c.walkDecls(root, "", false)
	if len(c.decls) == 0 && len(c.refs) == 0 && len(c.hostMethods) == 0 {
		return
	}
	scope := &lang.StateScope{Decls: c.decls}
	for _, k := range slices.Sorted(maps.Keys(c.refs)) {
		scope.Refs = append(scope.Refs, lang.StateRef{Target: k, Write: c.refs[k]})
	}
	for _, t := range slices.Sorted(maps.Keys(c.hostMethods)) {
		scope.Hosts = append(scope.Hosts, lang.HostSpan{Type: t, Methods: c.hostMethods[t], PtrMethods: c.hostMethods[t]})
	}
	ir.StateScope = scope
}

func (c *cppScopeCollector) addDecl(owner, name, kind string) {
	key := owner + "\x00" + name
	if name == "" || kind == "" || c.seenDecls[key] {
		return
	}
	c.seenDecls[key] = true
	c.decls = append(c.decls, lang.StateFieldDecl{Owner: owner, Name: name, Kind: kind})
}

func (c *cppScopeCollector) addRef(target string, write bool) {
	c.refs[target] = c.refs[target] || write
}

func (c *cppScopeCollector) walkDecls(root *gts.Node, curType string, inAnonNS bool) {
	handlers := map[string]func(*gts.Node) bool{
		"namespace_definition": func(n *gts.Node) bool {
			c.walkDecls(n.ChildByFieldName("body", c.l), curType, inAnonNS || n.ChildByFieldName("name", c.l) == nil)
			return false
		},
		"field_declaration": func(n *gts.Node) bool {
			if curType != "" {
				c.collectFieldDecl(curType, n)
			}
			return false
		},
		"declaration": func(n *gts.Node) bool {
			if curType == "" {
				c.collectGlobalVarDecl(n, inAnonNS)
			}
			return false
		},
		"function_definition": func(n *gts.Node) bool { c.collectFunc(n, curType); return false },
	}
	lang.WalkNamed(root, func(n *gts.Node) bool {
		t := n.Type(c.l)
		if cppTypeSpecNodes[t] {
			c.walkTypeDecl(n, curType, inAnonNS)
			return false
		}
		if fn := handlers[t]; fn != nil {
			return fn(n)
		}
		return cppContainerScopeNodes[t]
	})
}

func (c *cppScopeCollector) walkTypeDecl(n *gts.Node, curType string, inAnonNS bool) {
	if body := n.ChildByFieldName("body", c.l); body != nil {
		nextType := joinScope(curType, stripCppTemplateArgs(lang.FieldText(n, c.l, "name", c.src)))
		c.walkDecls(body, nextType, inAnonNS)
	}
}

func (c *cppScopeCollector) collectFieldDecl(owner string, n *gts.Node) {
	q := scanCppDeclQuals(n, c.l, c.src)
	if q&(qualSkip|qualConstexpr) != 0 || (q&(qualStatic|qualConst) == qualStatic|qualConst) {
		return
	}
	typeNode := n.ChildByFieldName("type", c.l)
	lang.ForEachFieldChild(n, c.l, "declarator", func(ch *gts.Node) {
		if isMethodProtoDeclarator(ch, c.l) {
			return
		}
		kind := "dep"
		if !isTopConstCppVar(q, ch, c.l, c.src) {
			kind = classifyCppFieldKind(typeNode, ch, c.l, c.src)
		}
		c.addDecl(owner, extractCppVarName(ch, c.l, c.src), kind)
	})
}

func (c *cppScopeCollector) collectGlobalVarDecl(n *gts.Node, inAnonNS bool) {
	if n.HasError() || !strings.HasSuffix(strings.TrimSpace(n.Text(c.src)), ";") {
		return
	}
	q := scanCppDeclQuals(n, c.l, c.src)
	if q&(qualSkip|qualConstexpr) != 0 || (!c.isHeader && (q&qualStatic != 0 || inAnonNS)) {
		return
	}
	typeNode := n.ChildByFieldName("type", c.l)
	if typeNode != nil && cppTypeSpecNodes[typeNode.Type(c.l)] {
		c.walkTypeDecl(typeNode, "", inAnonNS)
	}
	lang.ForEachFieldChild(n, c.l, "declarator", func(declr *gts.Node) {
		if isMethodProtoDeclarator(declr, c.l) || isTopConstCppVar(q, declr, c.l, c.src) {
			return
		}
		varName := extractCppVarName(declr, c.l, c.src)
		if varName == "" || strings.HasPrefix(varName, "__") {
			return
		}
		c.addDecl("", varName, classifyCppGlobalKind(typeNode, declr, q&qualConst != 0, c.l, c.src))
		// Non-extern definition in an implementation file counts as one defining file
		// (so state.cpp + worker.cpp = 2 files, while a.h extern + a.cpp = 1 file).
		if q&qualExtern == 0 && !c.isHeader {
			c.addRef(varName, false)
		}
	})
}

func (c *cppScopeCollector) collectFunc(n *gts.Node, curType string) {
	fnName, qualPrefix, paramList := extractDeclaratorInfo(n.ChildByFieldName("declarator", c.l), c.l, c.src)
	if fnName == "" {
		return
	}
	hostType := curType
	if hostType == "" && qualPrefix != "" {
		parts := strings.Split(qualPrefix, "::")
		if seg := stripCppTemplateArgs(parts[len(parts)-1]); seg != "" && seg != "std" {
			hostType = seg
		}
	}
	if hostType != "" {
		c.hostMethods[hostType]++
	}
	if body := n.ChildByFieldName("body", c.l); body != nil {
		c.collectFuncRefs(body, paramList, hostType)
	}
}

func scanCppDeclQuals(n *gts.Node, l *gts.Language, src []byte) uint8 {
	var q uint8
	for i := 0; i < n.ChildCount(); i++ {
		ch := n.Child(i)
		t := ch.Type(l)
		if cppSkipDeclChild[t] {
			q |= qualSkip
		} else if t == "type_qualifier" || t == "storage_class_specifier" {
			q |= cppDeclQualBits[strings.TrimSpace(ch.Text(src))]
		}
	}
	return q
}

func isTopConstCppVar(q uint8, declr *gts.Node, l *gts.Language, src []byte) bool {
	if q&qualMutable != 0 || q&qualConst == 0 {
		return false
	}
	d := unwrapInitDeclarator(declr, l)
	return d == nil || d.Type(l) != "pointer_declarator" || scanCppDeclQuals(d, l, src)&qualConst != 0
}

func unwrapInitDeclarator(n *gts.Node, l *gts.Language) *gts.Node {
	if n != nil && n.Type(l) == "init_declarator" {
		return n.ChildByFieldName("declarator", l)
	}
	return n
}

func extractCppVarName(n *gts.Node, l *gts.Language, src []byte) string {
	for n != nil {
		t := n.Type(l)
		if t == "identifier" || t == "field_identifier" {
			return strings.TrimSpace(n.Text(src))
		}
		if t == "qualified_identifier" {
			return strings.TrimSpace(lang.FieldText(n, l, "name", src))
		}
		if !cppDeclWrapNodes[t] {
			return ""
		}
		next := n.ChildByFieldName("declarator", l)
		if next == nil {
			next = n.NamedChild(n.NamedChildCount() - 1)
		}
		n = next
	}
	return ""
}

func classifyCppGlobalKind(typeNode, declr *gts.Node, hasConst bool, l *gts.Language, src []byte) string {
	d := unwrapInitDeclarator(declr, l)
	if hasConst && d != nil && d.Type(l) == "pointer_declarator" {
		return "dep"
	}
	if k := classifyCppFieldKind(typeNode, declr, l, src); k == "lock" || k == "sync" {
		return k
	}
	return "mut"
}

func unwrapCppLocalType(typeNode *gts.Node, l *gts.Language, src []byte) (leaf string, knownKind string, isStd bool, smartTarget string) {
	leaf, isStd, tmplArg := inspectCppTypeNode(typeNode, l, src)
	knownKind = cppTypeKinds[leaf]
	if knownKind == "smartptr" && tmplArg != "" && cppTypeKinds[tmplArg] == "" {
		smartTarget = tmplArg
	}
	return
}

func classifyCppFieldKind(typeNode, declr *gts.Node, l *gts.Language, src []byte) string {
	d := unwrapInitDeclarator(declr, l)
	if d != nil && d.Type(l) == "array_declarator" {
		return "mut"
	}
	leaf, kind, isStd, smartTarget := unwrapCppLocalType(typeNode, l, src)
	if smartTarget != "" {
		return "ptr:" + smartTarget
	}
	if kind == "lock" || kind == "sync" || kind == "mut" || (typeNode != nil && (typeNode.Type(l) == "primitive_type" || typeNode.Type(l) == "sized_type_specifier")) {
		if kind != "" {
			return kind
		}
		return "mut"
	}
	if kind != "" || leaf == "" || isStd {
		return "dep"
	}
	if d != nil && (d.Type(l) == "pointer_declarator" || d.Type(l) == "reference_declarator") {
		return "ptr:" + leaf
	}
	return "sub:" + leaf
}

func inspectCppTypeNode(n *gts.Node, l *gts.Language, src []byte) (leaf string, isStd bool, firstTmplType string) {
	if n == nil {
		return "", false, ""
	}
	t := n.Type(l)
	inspectors := map[string]func() (string, bool, string){
		"qualified_identifier": func() (string, bool, string) {
			scope := lang.FieldText(n, l, "scope", src)
			innerLeaf, innerStd, tmpl := inspectCppTypeNode(n.ChildByFieldName("name", l), l, src)
			return innerLeaf, innerStd || scope == "std" || strings.HasPrefix(scope, "std::"), tmpl
		},
		"template_type": func() (string, bool, string) {
			var firstArg string
			if args := n.ChildByFieldName("arguments", l); args != nil && args.NamedChildCount() > 0 {
				arg0 := args.NamedChild(0)
				if arg0.Type(l) == "type_descriptor" {
					arg0 = arg0.ChildByFieldName("type", l)
				}
				firstArg, _, _ = inspectCppTypeNode(arg0, l, src)
			}
			return strings.TrimSpace(lang.FieldText(n, l, "name", src)), false, firstArg
		},
		"primitive_type":       func() (string, bool, string) { return strings.TrimSpace(n.Text(src)), false, "" },
		"type_identifier":      func() (string, bool, string) { return strings.TrimSpace(n.Text(src)), false, "" },
		"sized_type_specifier": func() (string, bool, string) { return strings.TrimSpace(n.Text(src)), false, "" },
	}
	if fn := inspectors[t]; fn != nil {
		return fn()
	}
	if cppTypeSpecNodes[t] {
		return stripCppTemplateArgs(lang.FieldText(n, l, "name", src)), false, ""
	}
	return "", false, ""
}

func stripCppTemplateArgs(s string) string {
	s, _, _ = strings.Cut(s, "<")
	return strings.TrimSpace(s)
}

func extractCppLocalTypeName(typeNode *gts.Node, l *gts.Language, src []byte) string {
	leaf, kind, isStd, smartTarget := unwrapCppLocalType(typeNode, l, src)
	if smartTarget != "" {
		return smartTarget
	}
	if kind != "" || leaf == "" || isStd {
		return ""
	}
	return leaf
}

func bindCppParams(params *gts.Node, l *gts.Language, src []byte, locals map[string]bool, prefixes map[string]string) {
	for i := 0; params != nil && i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		if name := extractCppVarName(p.ChildByFieldName("declarator", l), l, src); name != "" {
			locals[name] = true
			if tName := extractCppLocalTypeName(p.ChildByFieldName("type", l), l, src); tName != "" {
				prefixes[name] = tName
			}
		}
	}
}

func (c *cppScopeCollector) collectFuncRefs(body, paramList *gts.Node, hostType string) {
	locals := map[string]bool{}
	prefixes := map[string]string{}
	bindCppParams(paramList, c.l, c.src, locals, prefixes)

	written := map[*gts.Node]bool{}
	callFuns := map[*gts.Node]bool{}
	prescan := map[string]func(*gts.Node){
		"declaration":           func(n *gts.Node) { c.prescanLocalDecl(n, hostType, locals, prefixes, written) },
		"for_range_loop":        func(n *gts.Node) { locals[extractCppVarName(n.ChildByFieldName("declarator", c.l), c.l, c.src)] = true },
		"catch_clause":          func(n *gts.Node) { bindCppParams(n.ChildByFieldName("parameters", c.l), c.l, c.src, locals, prefixes) },
		"assignment_expression": func(n *gts.Node) { markCppWriteTarget(n.ChildByFieldName("left", c.l), c.l, written) },
		"update_expression":     func(n *gts.Node) { markCppWriteTarget(n.ChildByFieldName("argument", c.l), c.l, written) },
		"call_expression":       func(n *gts.Node) { c.prescanCall(n, written, callFuns) },
	}
	lang.WalkNamed(body, func(n *gts.Node) bool {
		if fn := prescan[n.Type(c.l)]; fn != nil {
			fn(n)
		}
		return true
	})
	delete(locals, "")
	c.emitFuncRefs(body, hostType, locals, prefixes, written, callFuns)
}

func (c *cppScopeCollector) prescanCall(n *gts.Node, written, callFuns map[*gts.Node]bool) {
	fn := n.ChildByFieldName("function", c.l)
	if fn == nil {
		return
	}
	callFuns[fn] = true
	if fn.Type(c.l) == "field_expression" && cppMutatorMethods[lang.FieldText(fn, c.l, "field", c.src)] {
		markCppWriteTarget(fn.ChildByFieldName("argument", c.l), c.l, written)
	} else if fn.Type(c.l) == "identifier" && cppLockCallFns[strings.TrimSpace(fn.Text(c.src))] {
		if args := n.ChildByFieldName("arguments", c.l); args != nil && args.NamedChildCount() > 0 {
			markCppWriteTarget(args.NamedChild(0), c.l, written)
		}
	}
}

func (c *cppScopeCollector) prescanLocalDecl(n *gts.Node, hostType string, locals map[string]bool, prefixes map[string]string, written map[*gts.Node]bool) {
	typeNode := n.ChildByFieldName("type", c.l)
	leaf, _, _ := inspectCppTypeNode(typeNode, c.l, c.src)
	isLockGuard := cppLockGuardTypes[leaf]
	isAuto := typeNode != nil && typeNode.Type(c.l) == "placeholder_type_specifier"
	localType := extractCppLocalTypeName(typeNode, c.l, c.src)

	lang.ForEachFieldChild(n, c.l, "declarator", func(declr *gts.Node) {
		if isLockGuard {
			c.recordLockGuardDeclarator(declr, hostType, locals, written)
		}
		name := extractCppVarName(declr, c.l, c.src)
		if name == "" {
			return
		}
		locals[name] = true
		if localType != "" {
			prefixes[name] = localType
		} else if isAuto && declr.Type(c.l) == "init_declarator" {
			if pref := c.inferAutoPrefix(declr.ChildByFieldName("value", c.l), hostType, locals, prefixes); pref != "" {
				prefixes[name] = pref
			}
		}
	})
}

func (c *cppScopeCollector) recordLockGuardDeclarator(declr *gts.Node, hostType string, locals map[string]bool, written map[*gts.Node]bool) {
	if declr.Type(c.l) == "init_declarator" {
		val := declr.ChildByFieldName("value", c.l)
		if val != nil && (val.Type(c.l) == "argument_list" || val.Type(c.l) == "initializer_list") {
			for j := 0; j < val.NamedChildCount(); j++ {
				markCppWriteTarget(val.NamedChild(j), c.l, written)
			}
			return
		}
		markCppWriteTarget(val, c.l, written)
		return
	}
	// Tree-sitter parses `std::lock_guard<std::mutex> lk(mu_);` as a function_declarator
	// whose parameter_declaration type holds the mutex identifier.
	params := declr.ChildByFieldName("parameters", c.l)
	for j := 0; declr.Type(c.l) == "function_declarator" && params != nil && j < params.NamedChildCount(); j++ {
		if id := lang.FieldText(params.NamedChild(j), c.l, "type", c.src); id != "" && !locals[id] && !cppIgnoreBareIdents[id] {
			c.emitBareRef(id, hostType, true)
		}
	}
}

func (c *cppScopeCollector) inferAutoPrefix(val *gts.Node, hostType string, locals map[string]bool, prefixes map[string]string) string {
	val = unwrapCppExpr(val, c.l, false)
	if val == nil {
		return ""
	}
	root, chain, isThis := cppFieldChain(val, c.l, c.src)
	if len(chain) == 0 {
		id := strings.TrimSpace(val.Text(c.src))
		if val.Type(c.l) != "identifier" {
			return ""
		}
		return resolveCppRootPrefix(id, hostType, locals, prefixes)
	}
	tail := strings.Join(chain, ".")
	if isThis && hostType != "" {
		return hostType + "." + tail
	}
	if base := resolveCppRootPrefix(root, hostType, locals, prefixes); base != "" {
		return base + "." + tail
	}
	return ""
}

func resolveCppRootPrefix(id, hostType string, locals map[string]bool, prefixes map[string]string) string {
	if pref := prefixes[id]; pref != "" {
		return pref
	}
	if hostType != "" && !locals[id] {
		return hostType + "." + id
	}
	return ""
}

func unwrapCppExpr(n *gts.Node, l *gts.Language, unwrapSubscript bool) *gts.Node {
	for n != nil {
		t := n.Type(l)
		if t == "pointer_expression" || (unwrapSubscript && t == "subscript_expression") {
			n = n.ChildByFieldName("argument", l)
		} else if t == "parenthesized_expression" && n.NamedChildCount() > 0 {
			n = n.NamedChild(0)
		} else {
			return n
		}
	}
	return nil
}

func markCppWriteTarget(n *gts.Node, l *gts.Language, written map[*gts.Node]bool) {
	if target := unwrapCppExpr(n, l, true); target != nil {
		written[target] = true
	}
}

func (c *cppScopeCollector) emitFuncRefs(root *gts.Node, hostType string, locals map[string]bool, prefixes map[string]string, written, callFuns map[*gts.Node]bool) {
	emitters := map[string]func(*gts.Node) bool{
		"declaration": func(n *gts.Node) bool {
			lang.ForEachFieldChild(n, c.l, "declarator", func(d *gts.Node) {
				if d.Type(c.l) == "init_declarator" {
					c.emitFuncRefs(d.ChildByFieldName("value", c.l), hostType, locals, prefixes, written, callFuns)
				}
			})
			return false
		},
		"field_expression": func(n *gts.Node) bool {
			c.emitFieldExprRef(n, hostType, locals, prefixes, written, callFuns)
			return false
		},
		"qualified_identifier": func(n *gts.Node) bool {
			scope := stripCppTemplateArgs(lang.FieldText(n, c.l, "scope", c.src))
			name := lang.FieldText(n, c.l, "name", c.src)
			if !callFuns[n] && scope != "" && scope != "std" && name != "" && !strings.Contains(scope, "::") {
				c.addRef(scope+"."+name, written[n])
			}
			return false
		},
		"identifier": func(n *gts.Node) bool {
			if id := strings.TrimSpace(n.Text(c.src)); !callFuns[n] && id != "" && !locals[id] && !cppIgnoreBareIdents[id] {
				c.emitBareRef(id, hostType, written[n])
			}
			return false
		},
	}
	lang.WalkNamed(root, func(n *gts.Node) bool {
		if fn := emitters[n.Type(c.l)]; fn != nil {
			return fn(n)
		}
		return true
	})
}

func (c *cppScopeCollector) emitFieldExprRef(n *gts.Node, hostType string, locals map[string]bool, prefixes map[string]string, written, callFuns map[*gts.Node]bool) {
	root, chain, isThis := cppFieldChain(n, c.l, c.src)
	write := written[n]
	if callFuns[n] && len(chain) > 0 {
		write = write || cppMutatorMethods[chain[len(chain)-1]]
		chain = chain[:len(chain)-1]
	}
	for cur := n; cur != nil && (cur.Type(c.l) == "field_expression" || cur.Type(c.l) == "subscript_expression"); cur = cur.ChildByFieldName("argument", c.l) {
		if cur.Type(c.l) == "subscript_expression" {
			c.emitFuncRefs(cur.ChildByFieldName("indices", c.l), hostType, locals, prefixes, written, callFuns)
		}
	}
	if len(chain) == 0 {
		if !isThis && root != "" && !locals[root] && !cppIgnoreBareIdents[root] {
			c.emitBareRef(root, hostType, write)
		}
		return
	}
	tail := strings.Join(chain, ".")
	if isThis && hostType != "" {
		c.addRef(hostType+"."+tail, write)
	} else if pref := prefixes[root]; pref != "" {
		c.addRef(pref+"."+tail, write)
	} else if root != "" && !locals[root] && !cppIgnoreBareIdents[root] {
		c.emitBareRef(root+"."+tail, hostType, write)
	}
}

func (c *cppScopeCollector) emitBareRef(name, hostType string, write bool) {
	if hostType != "" {
		c.addRef(hostType+"::"+name, write)
		return
	}
	base, _, _ := strings.Cut(name, ".")
	c.addRef(base, write)
}

func cppFieldChain(n *gts.Node, l *gts.Language, src []byte) (root string, chain []string, isThis bool) {
	var rev []string
	cur := unwrapCppExpr(n, l, true)
	for cur != nil && cur.Type(l) == "field_expression" {
		f := lang.FieldText(cur, l, "field", src)
		if f == "" {
			return "", nil, false
		}
		rev = append(rev, f)
		cur = unwrapCppExpr(cur.ChildByFieldName("argument", l), l, true)
	}
	if cur == nil {
		return "", nil, false
	}
	slices.Reverse(rev)
	t := cur.Type(l)
	if t == "this" || t == "identifier" {
		return strings.TrimSpace(cur.Text(src)), rev, t == "this"
	}
	return "", nil, false
}
