package tsreact

import (
	"strings"

	gts "github.com/odvcencio/gotreesitter"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	tsRemoteStorePkgs = []string{"ioredis", "redis", "@upstash/redis", "memcached", "etcd3"}
	tsMutableCtors    = map[string]bool{"Map": true, "Set": true, "WeakMap": true, "WeakSet": true}
	tsAsyncSignals    = map[string]bool{"setInterval": true, "addEventListener": true}
)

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

func isTSContainerAlloc(n *gts.Node, l *gts.Language, src []byte) bool {
	if n == nil || n.Type(l) != "new_expression" || !tsMutableCtors[lang.FieldText(n, l, "constructor", src)] {
		return false
	}
	// Pre-populated `new Set([...])` / `new Map([...])` at module scope are almost always
	// static read-only lookup tables; only empty containers are allocated for runtime mutation
	// (matching Go's len(cl.Elts) == 0 rule).
	args := n.ChildByFieldName("arguments", l)
	return args == nil || args.NamedChildCount() == 0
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
