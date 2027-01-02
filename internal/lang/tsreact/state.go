package tsreact

import (
	"strings"

	gts "github.com/odvcencio/gotreesitter"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	tsRemoteStorePkgs = []string{"ioredis", "redis", "@upstash/redis", "memcached", "etcd3"}
	tsMutableCtors    = map[string]bool{"Map": true, "Set": true, "WeakMap": true, "WeakSet": true}
	tsMutatorMethods  = map[string]bool{"set": true, "add": true, "delete": true, "clear": true, "push": true, "pop": true, "splice": true, "shift": true, "unshift": true}
	tsStaticLitTypes  = map[string]bool{"string": true, "number": true, "true": true, "false": true, "null": true}
	tsStaticCollTypes = map[string]bool{"array": true}
	tsStaticDepth     = map[string]int{"Set": 1, "Map": 2}
	tsBindParentTypes = map[string]bool{"variable_declarator": true, "public_field_definition": true, "property_definition": true}
	tsAsyncSignals    = map[string]bool{"setInterval": true, "addEventListener": true}
)

func isLocalImportSpec(spec string) bool {
	return strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "@/") || strings.HasPrefix(spec, "~/")
}

func isExportedDeclNode(n *gts.Node, l *gts.Language) bool {
	for cur := n.Parent(); cur != nil; cur = cur.Parent() {
		ct := cur.Type(l)
		if ct == "export_statement" {
			return true
		}
		if ct == "program" || funcNodeTypes[ct] {
			return false
		}
	}
	return false
}

func rootIdentText(n *gts.Node, l *gts.Language, src []byte) string {
	for n != nil {
		nt := n.Type(l)
		if nt == "identifier" {
			return n.Text(src)
		}
		if nt == "member_expression" || nt == "subscript_expression" {
			n = n.ChildByFieldName("object", l)
			continue
		}
		if nt == "parenthesized_expression" && n.NamedChildCount() > 0 {
			n = n.NamedChild(0)
			continue
		}
		return ""
	}
	return ""
}

func isTSRemoteStoreImport(spec string) bool {
	return lang.MatchesPkgPrefix(spec, tsRemoteStorePkgs, "/")
}

func countTSBoolParams(fn *gts.Node, l *gts.Language, src []byte) int {
	params := fn.ChildByFieldName("parameters", l)
	if params == nil {
		return 0
	}
	count := 0
	for i := 0; i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		pt := p.Type(l)
		if (pt == "required_parameter" || pt == "optional_parameter") && isTSBoolParam(p, l, src) {
			count++
		}
	}
	return count
}

func isTSBoolParam(p *gts.Node, l *gts.Language, src []byte) bool {
	if ta := p.ChildByFieldName("type", l); ta != nil {
		txt := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ta.Text(src)), ":"))
		if txt == "boolean" || txt == "boolean | undefined" || txt == "boolean | null" {
			return true
		}
	}
	val := p.ChildByFieldName("value", l)
	return val != nil && (val.Type(l) == "true" || val.Type(l) == "false")
}

// classifyTSContainerAlloc identifies module/class-scope Map/Set/WeakMap/WeakSet allocations.
// Only non-empty primitive-literal Set/Map initializers (e.g. `new Set(["png", "jpg"])`) qualify
// as static lookup candidates; empty containers, explicit `[]`, and dynamic initializers like
// `new Map(loadSnapshot())` are always counted as mutable runtime state.
func classifyTSContainerAlloc(n *gts.Node, l *gts.Language, src []byte) (isContainer bool, staticCandidate bool) {
	ctor := lang.FieldText(n, l, "constructor", src)
	if !tsMutableCtors[ctor] {
		return false, false
	}
	args := n.ChildByFieldName("arguments", l)
	depth := tsStaticDepth[ctor]
	if depth == 0 || args == nil || args.NamedChildCount() != 1 {
		return true, false
	}
	arg := args.NamedChild(0)
	return true, arg.Type(l) == "array" && lang.IsStaticLiteralTree(arg, l, tsStaticLitTypes, tsStaticCollTypes, depth)
}

func tsContainerBindingName(n *gts.Node, l *gts.Language, src []byte) string {
	p := n.Parent()
	if p == nil || !tsBindParentTypes[p.Type(l)] {
		return ""
	}
	return lang.FieldText(p, l, "name", src)
}

func isTSModuleOrClassScope(n *gts.Node, l *gts.Language) bool {
	for cur := n.Parent(); cur != nil; cur = cur.Parent() {
		ct := cur.Type(l)
		if funcNodeTypes[ct] {
			return false
		}
		if ct == "program" || ct == "class_body" {
			return true
		}
	}
	return false
}
