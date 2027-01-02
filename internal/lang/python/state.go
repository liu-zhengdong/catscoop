package python

import (
	"strings"

	gts "github.com/odvcencio/gotreesitter"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	pyRemoteStorePkgs = []string{"redis", "aioredis", "pymemcache", "etcd3", "memcache"}
	pyCallKinds       = map[string]string{
		"Lock": "lock", "RLock": "lock", "Semaphore": "lock", "BoundedSemaphore": "lock", "Condition": "lock",
		"Event": "sync", "Barrier": "sync", "Queue": "sync", "LifoQueue": "sync",
		"PriorityQueue": "sync", "SimpleQueue": "sync", "local": "sync", "ContextVar": "sync",
		"dict": "mut", "set": "mut", "defaultdict": "mut", "OrderedDict": "mut", "deque": "mut", "Counter": "mut",
	}
	pyMutatorMethods = map[string]bool{
		"add": true, "update": true, "remove": true, "discard": true, "pop": true, "popitem": true,
		"clear": true, "setdefault": true, "append": true, "extend": true, "insert": true,
		"sort": true, "reverse": true, "appendleft": true, "extendleft": true, "popleft": true,
		"acquire": true, "release": true, "put": true, "put_nowait": true,
	}
	pyStaticLitTypes = map[string]bool{
		"string": true, "concatenated_string": true, "integer": true, "float": true,
		"true": true, "false": true, "none": true,
	}
	pyStaticCollTypes = map[string]bool{"list": true, "tuple": true, "set": true, "dictionary": true, "pair": true}
	pyEmptyCtorNames  = map[string]bool{"dict": true, "set": true, "list": true}
	pyAsyncDecs       = []string{"celery", "shared_task", "task", "scheduled", "crontab", "repeat_every"}
	pyAsyncCalls      = []string{"create_task(", "threading.Thread(", "Thread("}
)

const pyStaticMaxDepth = 5

func isPyRemoteStoreImport(spec string) bool {
	return lang.MatchesPkgPrefix(spec, pyRemoteStorePkgs, ".")
}

func pyCallFuncLeaf(call *gts.Node, l *gts.Language, src []byte) string {
	fn := call.ChildByFieldName("function", l)
	if fn == nil {
		return ""
	}
	if fn.Type(l) == "attribute" {
		return lang.FieldText(fn, l, "attribute", src)
	}
	return strings.TrimSpace(fn.Text(src))
}

func hasNonCommentChild(n *gts.Node, l *gts.Language) bool {
	for i := 0; n != nil && i < n.NamedChildCount(); i++ {
		if n.NamedChild(i).Type(l) != "comment" {
			return true
		}
	}
	return false
}

func isPyStaticLiteralTree(n *gts.Node, l *gts.Language, depth int, allowEmpty bool) bool {
	if n == nil {
		return false
	}
	t := n.Type(l)
	if pyStaticLitTypes[t] {
		return true
	}
	if t == "unary_operator" {
		arg := n.ChildByFieldName("argument", l)
		return arg != nil && (arg.Type(l) == "integer" || arg.Type(l) == "float")
	}
	if depth <= 0 || !pyStaticCollTypes[t] {
		return false
	}
	items := 0
	for i := 0; i < n.NamedChildCount(); i++ {
		ch := n.NamedChild(i)
		if ch.Type(l) == "comment" {
			continue
		}
		items++
		if !isPyStaticLiteralTree(ch, l, depth-1, true) {
			return false
		}
	}
	return items > 0 || allowEmpty
}

// classifyPyContainerValue identifies module/class-scope mutable container initializers
// for single-file StateSurface accounting. Only non-empty primitive-literal dict/set
// initializers qualify as static lookup candidates; empty containers (`{}`, `set()`, `set([])`)
// and dynamic initializers (`dict(load_snapshot())`) count as mutable runtime state.
func classifyPyContainerValue(val *gts.Node, l *gts.Language, src []byte) (isContainer bool, staticCandidate bool) {
	if val == nil {
		return false, false
	}
	vt := val.Type(l)
	if vt == "dictionary" || vt == "set" {
		return true, isPyStaticLiteralTree(val, l, pyStaticMaxDepth, false)
	}
	if vt != "call" {
		return false, false
	}
	leaf := pyCallFuncLeaf(val, l, src)
	if pyCallKinds[leaf] == "" {
		return false, false
	}
	args := val.ChildByFieldName("arguments", l)
	staticCand := (leaf == "set" || leaf == "dict") && args != nil && args.NamedChildCount() == 1 &&
		pyStaticCollTypes[args.NamedChild(0).Type(l)] &&
		isPyStaticLiteralTree(args.NamedChild(0), l, pyStaticMaxDepth, false)
	return true, staticCand
}

// classifyPyTopStateKind classifies a module/class-level RHS value for cross-file StateScope.
// Empty containers (`{}`, `[]`, `set()`, `dict([])`) and sync/lock/dynamic-collection primitives
// classify as "lock" | "sync" | "mut"; non-empty populated tables and general bindings classify
// as "dep" so read-only config tables stay zero-noise while any cross-file mutation is caught.
func classifyPyTopStateKind(val *gts.Node, l *gts.Language, src []byte) string {
	if val == nil {
		return ""
	}
	vt := val.Type(l)
	if vt == "dictionary" || vt == "list" {
		if !hasNonCommentChild(val, l) {
			return "mut"
		}
		return "dep"
	}
	if vt != "call" {
		return "dep"
	}
	leaf := pyCallFuncLeaf(val, l, src)
	if pyEmptyCtorNames[leaf] {
		args := val.ChildByFieldName("arguments", l)
		if args == nil || args.NamedChildCount() == 0 ||
			(args.NamedChildCount() == 1 && pyStaticCollTypes[args.NamedChild(0).Type(l)] && !hasNonCommentChild(args.NamedChild(0), l)) {
			return "mut"
		}
		return "dep"
	}
	if kind := pyCallKinds[leaf]; kind != "" {
		return kind
	}
	return "dep"
}

func pySubscriptBaseIdent(n *gts.Node, l *gts.Language, src []byte) string {
	if n == nil || n.Type(l) != "subscript" {
		return ""
	}
	return lang.MemberLeafIdent(n.ChildByFieldName("value", l), l, "attribute", "attribute", src)
}

func isPyAsyncDecorator(decText string) bool {
	return lang.ContainsAny(strings.ToLower(decText), pyAsyncDecs)
}

func isPyAsyncSpawnCall(callText string) bool {
	return lang.ContainsAny(callText, pyAsyncCalls)
}

func countPyBoolParams(fn *gts.Node, l *gts.Language, src []byte) int {
	params := fn.ChildByFieldName("parameters", l)
	if params == nil {
		return 0
	}
	count := 0
	for i := 0; i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		pt := p.Type(l)
		if pt == "typed_parameter" || pt == "typed_default_parameter" {
			t := lang.FieldText(p, l, "type", src)
			if t == "bool" || t == "Optional[bool]" || t == "bool | None" {
				count++
			}
		} else if pt == "default_parameter" {
			if val := p.ChildByFieldName("value", l); val != nil && (val.Type(l) == "true" || val.Type(l) == "false") {
				count++
			}
		}
	}
	return count
}
