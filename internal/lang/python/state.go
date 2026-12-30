package python

import (
	"strings"

	gts "github.com/odvcencio/gotreesitter"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	pyRemoteStorePkgs = []string{"redis", "aioredis", "pymemcache", "etcd3", "memcache"}
	pyMutableCalls    = []string{"dict(", "set(", "defaultdict(", "OrderedDict(", "deque(", "Lock(", "RLock(", "Semaphore(", "Event("}
	pyMutatorMethods  = map[string]bool{"add": true, "update": true, "remove": true, "discard": true, "pop": true, "popitem": true, "clear": true, "setdefault": true}
	pyStaticLitTypes  = map[string]bool{"string": true, "integer": true, "float": true, "true": true, "false": true, "none": true}
	pyStaticCollTypes = map[string]bool{"list": true, "tuple": true, "set": true, "dictionary": true, "pair": true}
	pyStaticDepth     = map[string]int{"set": 1, "dict": 2}
	pyAsyncDecs       = []string{"celery", "shared_task", "task", "scheduled", "crontab", "repeat_every"}
	pyAsyncCalls      = []string{"create_task(", "threading.Thread(", "Thread("}
)

func isPyRemoteStoreImport(spec string) bool {
	return lang.MatchesPkgPrefix(spec, pyRemoteStorePkgs, ".")
}

// classifyPyContainerValue identifies module/class-scope mutable container initializers.
// Only non-empty primitive-literal dict/set initializers qualify as static lookup candidates;
// empty containers (`{}`, `set()`, `set([])`) and dynamic initializers (`dict(load_snapshot())`)
// are always counted as mutable runtime state.
func classifyPyContainerValue(val *gts.Node, l *gts.Language, src []byte) (isContainer bool, staticCandidate bool) {
	if val == nil {
		return false, false
	}
	vt := val.Type(l)
	if vt == "dictionary" || vt == "set" {
		return true, lang.IsStaticLiteralTree(val, l, pyStaticLitTypes, pyStaticCollTypes, 2)
	}
	if vt != "call" || !lang.ContainsAny(val.Text(src), pyMutableCalls) {
		return false, false
	}
	args := val.ChildByFieldName("arguments", l)
	depth := pyStaticDepth[lang.FieldText(val, l, "function", src)]
	if depth == 0 || args == nil || args.NamedChildCount() != 1 {
		return true, false
	}
	arg := args.NamedChild(0)
	return true, pyStaticCollTypes[arg.Type(l)] && lang.IsStaticLiteralTree(arg, l, pyStaticLitTypes, pyStaticCollTypes, depth)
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
