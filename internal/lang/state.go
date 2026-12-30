package lang

import (
	"fmt"
	"path"
	"strings"
)

// ContainsAny reports whether s contains any substring in tokens.
func ContainsAny(s string, tokens []string) bool {
	for _, tok := range tokens {
		if strings.Contains(s, tok) {
			return true
		}
	}
	return false
}

// MatchesPkgPrefix reports whether spec equals or starts with any pkg + sep prefix (case-insensitive).
func MatchesPkgPrefix(spec string, pkgs []string, sep string) bool {
	low := strings.ToLower(spec)
	for _, p := range pkgs {
		if low == p || strings.HasPrefix(low, p+sep) {
			return true
		}
	}
	return false
}

// AddField increments MutableFields / RemoteStores on s without duplicating branch checks per language.
func (s *StateSurface) AddField(mut, rem bool) {
	if mut {
		s.MutableFields++
	}
	if rem {
		s.RemoteStores++
	}
}

// ContainerTracker counts module/class-scope mutable containers while deferring static literal
// lookup candidates until file end so containers visibly mutated in the same file still count.
type ContainerTracker struct {
	Mutable int
	static  []string
	mutated map[string]bool
}

func (c *ContainerTracker) Record(name string, staticCandidate bool) {
	if staticCandidate && name != "" {
		c.static = append(c.static, name)
		return
	}
	c.Mutable++
}

func (c *ContainerTracker) MarkMutated(name string) {
	if name == "" {
		return
	}
	if c.mutated == nil {
		c.mutated = map[string]bool{}
	}
	c.mutated[name] = true
}

func (c *ContainerTracker) Count() int {
	n := c.Mutable
	for _, name := range c.static {
		if c.mutated[name] {
			n++
		}
	}
	return n
}

// RecordStateSurface attaches non-zero runtime state-machine surface counts to FileIR.
func RecordStateSurface(ir *FileIR, mutableFields, remoteStores, asyncEntries int) {
	if mutableFields+remoteStores+asyncEntries <= 0 {
		return
	}
	ir.StateSurface = &StateSurface{
		MutableFields: mutableFields,
		RemoteStores:  remoteStores,
		AsyncEntries:  asyncEntries,
	}
}

// EmitDualStateFinding flags files combining distributed remote state (e.g. Redis/KV)
// with multiple in-memory mutable concurrent containers, a classic source of split-brain
// and lock-recovery races.
func EmitDualStateFinding(ir *FileIR, langTag, rule, relPath string, allowed map[int]bool) {
	if ir.IsTest || ir.StateSurface == nil || IsAllowedLine(allowed, 1) {
		return
	}
	ss := ir.StateSurface
	if ss.RemoteStores < 1 || ss.MutableFields < 2 {
		return
	}
	ir.Findings = append(ir.Findings, Finding{
		Rule:     rule,
		Severity: SeverityWarn,
		Lang:     langTag,
		File:     relPath,
		Line:     1,
		Symbol:   path.Base(relPath),
		Detail: fmt.Sprintf(
			"同时维护 %d 处远端状态（如 Redis/Lua）与 %d 个本地可变状态容器，存在双写漂移与恢复窗口双持锁风险",
			ss.RemoteStores, ss.MutableFields),
	})
}

// EmitFlagExplosion flags functions taking >=3 boolean parameters, which usually indicate
// an implicit state machine packed into positional flags.
func EmitFlagExplosion(ir *FileIR, langTag, rule, relPath, symbol string, line, boolParams int, allowed map[int]bool) {
	if ir.IsTest || boolParams < 3 || IsAllowedLine(allowed, line) {
		return
	}
	ir.Findings = append(ir.Findings, Finding{
		Rule:     rule,
		Severity: SeverityWarn,
		Lang:     langTag,
		File:     relPath,
		Line:     line,
		Symbol:   symbol,
		Detail:   fmt.Sprintf("函数 %s() 含 %d 个布尔开关参数（≥3），疑似隐式状态机爆炸，建议收敛为显式模式枚举或选项对象", symbol, boolParams),
	})
}
