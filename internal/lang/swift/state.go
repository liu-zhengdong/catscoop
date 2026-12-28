package swift

import (
	"strings"

	gts "github.com/odvcencio/gotreesitter"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	swiftMutableTokens = []string{
		"@Published", "@State", "@StateObject", "@ObservedObject",
		"NSLock", "NSRecursiveLock", "OSAllocatedUnfairLock", "DispatchQueue",
		"Set<", "Dictionary<",
	}
	swiftRemoteStoreTokens = []string{"RediStack", "RedisClient", "RedisConnection", "URLCache"}
	swiftAsyncCallTokens   = []string{
		"Timer.scheduledTimer", "DispatchSource.makeTimerSource",
		"NotificationCenter.default.addObserver", "Task.detached",
	}
)

func classifySwiftProperty(propText string) (mutable bool, remote bool) {
	if lang.ContainsAny(propText, swiftRemoteStoreTokens) {
		return false, true
	}
	return lang.ContainsAny(propText, swiftMutableTokens) || (strings.Contains(propText, "var ") && strings.Contains(propText, "[:]")), false
}

func isSwiftAsyncTrigger(txt string) bool {
	return lang.ContainsAny(txt, swiftAsyncCallTokens)
}

func countSwiftBoolParams(fn *gts.Node, l *gts.Language, src []byte) int {
	count := 0
	for i := 0; i < fn.NamedChildCount(); i++ {
		ch := fn.NamedChild(i)
		if ch.Type(l) != "parameter" {
			continue
		}
		txt := ch.Text(src)
		idx := strings.LastIndex(txt, ":")
		if idx < 0 {
			continue
		}
		typePart := strings.TrimSpace(strings.Split(txt[idx+1:], "=")[0])
		if typePart == "Bool" || typePart == "Bool?" {
			count++
		}
	}
	return count
}
