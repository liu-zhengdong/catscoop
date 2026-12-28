package python

import (
	"strings"

	gts "github.com/odvcencio/gotreesitter"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	pyRemoteStorePkgs = []string{"redis", "aioredis", "pymemcache", "etcd3", "memcache"}
	pyMutableCalls    = []string{"dict(", "set(", "defaultdict(", "OrderedDict(", "deque(", "Lock(", "RLock(", "Semaphore(", "Event("}
	pyAsyncDecs       = []string{"celery", "shared_task", "task", "scheduled", "crontab", "repeat_every"}
	pyAsyncCalls      = []string{"create_task(", "threading.Thread(", "Thread("}
)

func isPyRemoteStoreImport(spec string) bool {
	return lang.MatchesPkgPrefix(spec, pyRemoteStorePkgs, ".")
}

func isPyMutableValue(val *gts.Node, l *gts.Language, src []byte) bool {
	if val == nil {
		return false
	}
	vt := val.Type(l)
	return vt == "dictionary" || vt == "set" || (vt == "call" && lang.ContainsAny(val.Text(src), pyMutableCalls))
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
