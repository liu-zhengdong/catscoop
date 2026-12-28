package java

import (
	"fmt"
	"strings"

	gts "github.com/odvcencio/gotreesitter"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	javaMutableTypeTokens = []string{
		"ConcurrentHashMap", "ConcurrentSkipListMap", "ConcurrentSkipListSet",
		"CopyOnWriteArrayList", "CopyOnWriteArraySet", "BlockingQueue", "ConcurrentLinkedQueue",
		"AtomicBoolean", "AtomicInteger", "AtomicLong", "AtomicReference",
		"ReentrantLock", "ReentrantReadWriteLock", "Semaphore",
	}
	javaMutableInitTokens = []string{
		"ConcurrentHashMap", "newKeySet(", "synchronizedMap(", "synchronizedSet(",
		"new HashMap", "new LinkedHashMap", "new HashSet",
	}
	javaRemoteStoreTokens = []string{
		"StringRedisTemplate", "RedisTemplate", "RedissonClient", "DefaultRedisScript",
		"RedisOperations", "MemcachedClient",
	}
	javaBroadCatchTokens = []string{"RuntimeException", "Exception", "Throwable"}
	javaAsyncAnnos       = map[string]bool{
		"Scheduled": true, "Async": true, "EventListener": true,
		"TransactionalEventListener": true, "KafkaListener": true,
		"RabbitListener": true, "RocketMQMessageListener": true,
	}
)

func classifyJavaField(n *gts.Node, l *gts.Language, src []byte) (mutable bool, remote bool) {
	txt := n.Text(src)
	if lang.ContainsAny(txt, javaRemoteStoreTokens) {
		return false, true
	}
	if isStaticFinalField(n, l, src) {
		return false, false
	}
	if strings.Contains(txt, "volatile ") {
		return true, false
	}
	typeTxt := lang.FieldText(n, l, "type", src)
	if lang.ContainsAny(typeTxt, javaMutableTypeTokens) {
		return true, false
	}
	isMapOrSet := strings.HasPrefix(typeTxt, "Map<") || strings.HasPrefix(typeTxt, "Set<") || typeTxt == "Map" || typeTxt == "Set"
	return isMapOrSet && lang.ContainsAny(txt, javaMutableInitTokens), false
}

func countJavaBoolParams(n *gts.Node, l *gts.Language, src []byte) int {
	params := n.ChildByFieldName("parameters", l)
	if params == nil {
		return 0
	}
	count := 0
	for i := 0; i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		t := lang.FieldText(p, l, "type", src)
		if p.Type(l) == "formal_parameter" && (t == "boolean" || t == "Boolean") {
			count++
		}
	}
	return count
}

// inspectUnguardedClaim flags methods that claim an in-flight Set slot (`!set.add(k)`)
// and submit to an Executor (`execute`/`submit`) without a RuntimeException/Exception/Throwable
// catch block around the submission to release the slot on unexpected errors.
func (w *javaWalker) inspectUnguardedClaim(body *gts.Node, display string) {
	if body == nil || w.isTest {
		return
	}
	claimSet := findGuardAddReceiver(body, w.l, w.src)
	submitNode := findExecutorSubmit(body, w.l, w.src)
	if claimSet == "" || submitNode == nil {
		return
	}
	ln := int(submitNode.StartPoint().Row) + 1
	if lang.IsAllowedLine(w.allowed, ln) || hasBroadCatchWrapping(submitNode, body, w.l, w.src) {
		return
	}
	w.ir.Findings = append(w.ir.Findings, lang.Finding{
		Rule:     "java/unguarded-claim",
		Severity: lang.SeverityWarn,
		Lang:     "java",
		File:     w.relPath,
		Line:     ln,
		Symbol:   display,
		Detail: fmt.Sprintf(
			"方法 %s() 使用 %s.add() 占位后异步提交任务，但提交处缺少 RuntimeException/Throwable 兜底清理，异常时可能永久泄漏占位",
			display, claimSet),
	})
}

func findGuardAddReceiver(n *gts.Node, l *gts.Language, src []byte) string {
	if n == nil {
		return ""
	}
	if n.Type(l) == "unary_expression" && strings.HasPrefix(strings.TrimSpace(n.Text(src)), "!") {
		if call := findFirstNodeType(n, l, "method_invocation"); call != nil && lang.FieldText(call, l, "name", src) == "add" {
			return lang.FieldText(call, l, "object", src)
		}
	}
	for i := 0; i < n.ChildCount(); i++ {
		if r := findGuardAddReceiver(n.Child(i), l, src); r != "" {
			return r
		}
	}
	return ""
}

func findFirstNodeType(n *gts.Node, l *gts.Language, kind string) *gts.Node {
	if n == nil || n.Type(l) == kind {
		return n
	}
	for i := 0; i < n.ChildCount(); i++ {
		if hit := findFirstNodeType(n.Child(i), l, kind); hit != nil {
			return hit
		}
	}
	return nil
}

func findExecutorSubmit(n *gts.Node, l *gts.Language, src []byte) *gts.Node {
	if n == nil || n.Type(l) == "lambda_expression" || n.Type(l) == "anonymous_class_declaration" {
		return nil
	}
	if n.Type(l) == "method_invocation" {
		mn := lang.FieldText(n, l, "name", src)
		on := strings.ToLower(lang.FieldText(n, l, "object", src))
		if (mn == "execute" || mn == "submit") && (strings.Contains(on, "executor") || strings.Contains(on, "pool")) {
			return n
		}
	}
	for i := 0; i < n.ChildCount(); i++ {
		if hit := findExecutorSubmit(n.Child(i), l, src); hit != nil {
			return hit
		}
	}
	return nil
}

func hasBroadCatchWrapping(target, limit *gts.Node, l *gts.Language, src []byte) bool {
	for cur := target.Parent(); cur != nil && !sameSpan(cur, limit); cur = cur.Parent() {
		if cur.Type(l) != "try_statement" {
			continue
		}
		if tryHasBroadCleanup(cur, l, src) {
			return true
		}
	}
	return false
}

func tryHasBroadCleanup(tryNode *gts.Node, l *gts.Language, src []byte) bool {
	for i := 0; i < tryNode.NamedChildCount(); i++ {
		ch := tryNode.NamedChild(i)
		if ch.Type(l) == "finally_clause" {
			return true
		}
		if ch.Type(l) != "catch_clause" {
			continue
		}
		if fp := findFirstNodeType(ch, l, "catch_formal_parameter"); fp != nil {
			pt := fp.Text(src)
			if lang.ContainsAny(pt, javaBroadCatchTokens) && (!strings.Contains(pt, "RejectedExecutionException") || strings.Contains(pt, "|")) {
				return true
			}
		}
	}
	return false
}
