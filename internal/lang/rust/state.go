package rust

import (
	gts "github.com/odvcencio/gotreesitter"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	rustMutableTokens = []string{
		"Mutex<", "RwLock<", "DashMap<", "HashMap<", "HashSet<", "BTreeMap<",
		"RefCell<", "OnceLock<", "LazyLock<", "AtomicBool", "AtomicUsize",
		"AtomicI64", "AtomicU64", "AtomicI32", "AtomicU32",
	}
	rustRemoteStoreTokens = []string{
		"redis::", "deadpool_redis", "bb8_redis", "fred::", "etcd_client",
	}
	rustAsyncCalls = []string{"tokio::spawn(", "tokio::time::interval(", "thread::spawn(", "task::spawn("}
)

func classifyRustTypeText(txt string) (mutable bool, remote bool) {
	if lang.ContainsAny(txt, rustRemoteStoreTokens) {
		return false, true
	}
	return lang.ContainsAny(txt, rustMutableTokens), false
}

func isRustAsyncSpawn(callText string) bool {
	return lang.ContainsAny(callText, rustAsyncCalls)
}

func countRustBoolParams(fn *gts.Node, l *gts.Language, src []byte) int {
	params := fn.ChildByFieldName("parameters", l)
	if params == nil {
		return 0
	}
	count := 0
	for i := 0; i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		t := lang.FieldText(p, l, "type", src)
		if p.Type(l) == "parameter" && (t == "bool" || t == "Option<bool>") {
			count++
		}
	}
	return count
}
