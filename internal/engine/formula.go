package engine

import (
	"fmt"
	"maps"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

// BuiltinCommitMetricMap exposes every scalar field of CommitMetrics for formula evaluation.
func BuiltinCommitMetricMap(m store.CommitMetrics) map[string]float64 {
	vars := map[string]float64{
		"complexity":         m.Complexity,
		"surface":            float64(m.Surface),
		"routes":             float64(m.Routes),
		"tables":             float64(m.Tables),
		"branches":           float64(m.Branches),
		"depEdges":           float64(m.DepEdges),
		"bizLoc":             float64(m.BizLOC),
		"testLoc":            float64(m.TestLOC),
		"totalLoc":           float64(m.TotalLOC),
		"testCases":          float64(m.TestCases),
		"testRatio":          m.TestRatio,
		"wFileLoc":           float64(m.WeightedFileLOC),
		"bigFiles":           float64(m.MonolithFiles),
		"longFuncs":          float64(m.LongFuncs),
		"couplingEdges":      float64(m.NetCouplingEdges),
		"cycleNodes":         float64(m.CycleNodes),
		"cycleRate":          m.CycleRate,
		"hardFindings":       float64(m.HardFindings),
		"warnFindings":       float64(m.WarnFindings),
		"debtMarkers":        float64(m.DebtMarkers),
		"testSkips":          float64(m.TestSkips),
		"dupLines":           float64(m.DupLines),
		"dupRate":            m.DupRate,
		"sharedStateSpread":  float64(m.SharedStateSpread),
		"maxStateFileSpread": float64(m.MaxStateFileSpread),
		"maxHostFileSpread":  float64(m.MaxHostFileSpread),
		"bootKB":             m.BootKB,
		"wsKB":               m.WsKB,
		"cogTokK":            m.CogTokK,
		"mass20":             float64(m.Mass20),
		"churnRate":          m.ChurnRate,
		"reworkRate":         m.ReworkRate,
		"adrChanges20":       float64(m.AdrChanges20),
	}
	if m.CISec != nil {
		vars["ciSec"] = *m.CISec
	}
	for k, v := range m.Custom {
		vars[k] = v
	}
	return vars
}

// BuiltinSnapshotMetricMap exposes scalar fields from a live WorkspaceScan for check/ratchet.
func BuiltinSnapshotMetricMap(m graph.SnapshotMetrics, custom map[string]float64) map[string]float64 {
	vars := map[string]float64{
		"surface":            float64(m.Surface),
		"routes":             float64(m.Routes),
		"tables":             float64(m.Tables),
		"branches":           float64(m.Branches),
		"depEdges":           float64(m.DepEdges),
		"bizFiles":           float64(m.BizFiles),
		"testFiles":          float64(m.TestFiles),
		"bizLoc":             float64(m.BizLOC),
		"testLoc":            float64(m.TestLOC),
		"totalLoc":           float64(m.TotalLOC),
		"testCases":          float64(m.TestCases),
		"testRatio":          m.TestRatio,
		"wFileLoc":           float64(m.WeightedFileLOC),
		"bigFiles":           float64(m.MonolithFiles),
		"longFuncs":          float64(m.LongFuncs),
		"couplingEdges":      float64(m.NetCouplingEdges),
		"cycleNodes":         float64(m.CycleNodes),
		"cycleRate":          m.CycleRate,
		"layerViolations":    float64(m.LayerViolations),
		"hardFindings":       float64(m.HardFindings),
		"warnFindings":       float64(m.WarnFindings),
		"debtMarkers":        float64(m.DebtMarkers),
		"testSkips":          float64(m.TestSkips),
		"dupLines":           float64(m.DupLines),
		"dupRate":            m.DupRate,
		"sharedStateSpread":  float64(m.SharedStateSpread),
		"maxStateFileSpread": float64(m.MaxStateFileSpread),
		"maxHostFileSpread":  float64(m.MaxHostFileSpread),
	}
	for k, v := range custom {
		vars[k] = v
	}
	return vars
}

func normKey(s string) string { return strings.ToLower(strings.ReplaceAll(s, "_", "")) }

// Resolve references before evaluating any row. A window must see the complete
// input series, even when the output is declared before its dependencies.
func orderedFormulas(specs []MetricSpec) ([]MetricSpec, error) {
	byName := map[string]MetricSpec{}
	for _, m := range specs {
		if m.Key != "" && strings.TrimSpace(m.Expr) != "" {
			byName[normKey(m.Key)] = m
		}
	}
	var ordered []MetricSpec
	state := map[string]int{}
	var visit func(string) error
	visit = func(k string) error {
		m, ok := byName[k]
		if !ok || state[k] == 2 {
			return nil
		}
		if state[k] == 1 {
			return fmt.Errorf("公式循环引用 %q", m.Key)
		}
		state[k] = 1
		refs, _, err := InspectFormula(m.Expr)
		if err != nil {
			return fmt.Errorf("指标 %s: %w", m.Key, err)
		}
		for _, ref := range refs {
			if err := visit(normKey(ref)); err != nil {
				return err
			}
		}
		ordered = append(ordered, m)
		state[k] = 2
		return nil
	}
	for _, m := range specs {
		if err := visit(normKey(m.Key)); err != nil {
			return ordered, err
		}
	}
	return ordered, nil
}

func EvalDerivedMetrics(vars map[string]float64, specs []MetricSpec) map[string]float64 {
	ordered, _ := orderedFormulas(specs)
	env := maps.Clone(vars)
	if env == nil {
		env = map[string]float64{}
	}
	out := map[string]float64{}
	for _, m := range ordered {
		delete(env, m.Key)
	}
	for _, m := range ordered {
		val, err := EvalFormula(m.Expr, env)
		val = math.Round(val*1000) / 1000
		if err == nil && !math.IsNaN(val) && !math.IsInf(val, 0) {
			out[m.Key], env[m.Key] = val, val
		}
	}
	return out
}

// ApplySpecToCommits recomputes formulas from raw inputs, never stale pushed results.
func ApplySpecToCommits(commits []store.CommitRow, spec *RepoSpec) {
	if spec == nil {
		return
	}
	ordered, _ := orderedFormulas(spec.Metrics)
	if len(ordered) == 0 {
		return
	}
	series := make([]map[string]float64, len(commits))
	for i := range commits {
		for _, m := range ordered {
			delete(commits[i].Metrics.Custom, m.Key)
		}
		series[i] = BuiltinCommitMetricMap(commits[i].Metrics)
	}
	for _, m := range ordered {
		for i := range commits {
			val, err := evalFormulaWithSeries(m.Expr, series, i)
			val = math.Round(val*1000) / 1000
			if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
				continue
			}
			if commits[i].Metrics.Custom == nil {
				commits[i].Metrics.Custom = map[string]float64{}
			}
			commits[i].Metrics.Custom[m.Key], series[i][m.Key] = val, val
		}
	}
}

// EvalFormula parses and evaluates a safe arithmetic expression with variables and
// helper functions min/max/abs/round. No side effects, division by zero returns 0.
func EvalFormula(expr string, vars map[string]float64) (float64, error) {
	p := &exprParser{src: expr, vars: vars, idx: -1}
	v, err := p.parseAddSub()
	if err != nil {
		return 0, err
	}
	p.skipWS()
	if p.pos < len(p.src) {
		return 0, fmt.Errorf("unexpected token at %q", p.src[p.pos:])
	}
	return v, nil
}

func evalFormulaWithSeries(expr string, series []map[string]float64, idx int) (float64, error) {
	p := &exprParser{src: expr, vars: series[idx], series: series, idx: idx}
	v, err := p.parseAddSub()
	if err != nil {
		return 0, err
	}
	p.skipWS()
	if p.pos < len(p.src) {
		return 0, fmt.Errorf("unexpected token at %q", p.src[p.pos:])
	}
	return v, nil
}

// InspectFormula parses expr without executing it, returning referenced metric names,
// whether time-series window functions (prev/base/delta/avg) are used, and any syntax error.
func InspectFormula(expr string) (vars []string, usesWindow bool, err error) {
	p := &exprParser{src: expr, dryRun: true, seenVars: map[string]bool{}}
	if _, err = p.parseAddSub(); err != nil {
		return nil, p.usesWindow, err
	}
	p.skipWS()
	if p.pos < len(p.src) {
		return nil, p.usesWindow, fmt.Errorf("unexpected token at %q", p.src[p.pos:])
	}
	for k := range p.seenVars {
		vars = append(vars, k)
	}
	sort.Strings(vars)
	return vars, p.usesWindow, nil
}

type condClause struct {
	lhs, op, rhs string
}

var condOps = []string{">=", "<=", "!=", "==", ">", "<"}

func splitCondition(expr string) ([]condClause, error) {
	parts := strings.Split(strings.TrimSpace(expr), "&&")
	clauses := make([]condClause, 0, len(parts))
	for _, raw := range parts {
		part := strings.TrimSpace(raw)
		if part == "" {
			return nil, fmt.Errorf("条件表达式存在空子句 %q", expr)
		}
		var matched string
		idx := -1
		for _, op := range condOps {
			if i := strings.Index(part, op); i >= 0 {
				matched, idx = op, i
				break
			}
		}
		if idx < 0 {
			return nil, fmt.Errorf("条件表达式 %q 缺少比较运算符（支持 > >= < <= == !=）", part)
		}
		lhs := strings.TrimSpace(part[:idx])
		rhs := strings.TrimSpace(part[idx+len(matched):])
		if lhs == "" || rhs == "" {
			return nil, fmt.Errorf("条件表达式 %q 缺少左值或右值", part)
		}
		clauses = append(clauses, condClause{lhs: lhs, op: matched, rhs: rhs})
	}
	return clauses, nil
}

// InspectCondition validates a boolean condition expression (comparison clauses joined by &&)
// and returns referenced metric variable names and whether window functions are used.
func InspectCondition(expr string) (vars []string, usesWindow bool, err error) {
	clauses, err := splitCondition(expr)
	if err != nil {
		return nil, false, err
	}
	seen := map[string]bool{}
	for _, c := range clauses {
		for _, side := range []string{c.lhs, c.rhs} {
			vs, win, fErr := InspectFormula(side)
			if fErr != nil {
				return nil, usesWindow || win, fErr
			}
			usesWindow = usesWindow || win
			for _, v := range vs {
				seen[v] = true
			}
		}
	}
	for k := range seen {
		vars = append(vars, k)
	}
	sort.Strings(vars)
	return vars, usesWindow, nil
}

var condEvalMap = map[string]func(a, b float64) bool{
	">=": func(a, b float64) bool { return a >= b-1e-9 },
	"<=": func(a, b float64) bool { return a <= b+1e-9 },
	"!=": func(a, b float64) bool { return math.Abs(a-b) > 1e-9 },
	"==": func(a, b float64) bool { return math.Abs(a-b) <= 1e-9 },
	">":  func(a, b float64) bool { return a > b+1e-9 },
	"<":  func(a, b float64) bool { return a < b-1e-9 },
}

// EvalCondition evaluates a condition expression (e.g. "branchDensity > 15.5 && bizLoc >= 5000")
// against snapshot metric variables using the safe formula engine.
func EvalCondition(expr string, vars map[string]float64) (bool, error) {
	clauses, err := splitCondition(expr)
	if err != nil {
		return false, err
	}
	for _, c := range clauses {
		lv, err := EvalFormula(c.lhs, vars)
		if err != nil {
			return false, err
		}
		rv, err := EvalFormula(c.rhs, vars)
		if err != nil {
			return false, err
		}
		if !condEvalMap[c.op](lv, rv) {
			return false, nil
		}
	}
	return true, nil
}

type exprParser struct {
	src        string
	pos        int
	vars       map[string]float64
	series     []map[string]float64
	idx        int
	dryRun     bool
	seenVars   map[string]bool
	usesWindow bool
}

func (p *exprParser) skipWS() {
	for p.pos < len(p.src) && unicode.IsSpace(rune(p.src[p.pos])) {
		p.pos++
	}
}

func (p *exprParser) peek() byte {
	p.skipWS()
	if p.pos >= len(p.src) {
		return 0
	}
	return p.src[p.pos]
}

func (p *exprParser) parseAddSub() (float64, error) {
	left, err := p.parseMulDiv()
	if err != nil {
		return 0, err
	}
	for {
		ch := p.peek()
		if ch != '+' && ch != '-' {
			break
		}
		p.pos++
		right, err := p.parseMulDiv()
		if err != nil {
			return 0, err
		}
		if ch == '+' {
			left += right
		} else {
			left -= right
		}
	}
	return left, nil
}

func (p *exprParser) parseMulDiv() (float64, error) {
	left, err := p.parseUnary()
	if err != nil {
		return 0, err
	}
	for {
		ch := p.peek()
		if ch != '*' && ch != '/' {
			break
		}
		p.pos++
		right, err := p.parseUnary()
		if err != nil {
			return 0, err
		}
		if ch == '*' {
			left *= right
		} else if right == 0 {
			left = 0
		} else {
			left /= right
		}
	}
	return left, nil
}

func (p *exprParser) parseUnary() (float64, error) {
	ch := p.peek()
	if ch == '-' {
		p.pos++
		v, err := p.parseUnary()
		return -v, err
	}
	if ch == '+' {
		p.pos++
		return p.parseUnary()
	}
	return p.parsePrimary()
}

func (p *exprParser) parsePrimary() (float64, error) {
	ch := p.peek()
	if ch == '(' {
		p.pos++
		v, err := p.parseAddSub()
		if err != nil {
			return 0, err
		}
		if p.peek() != ')' {
			return 0, fmt.Errorf("missing closing ')'")
		}
		p.pos++
		return v, nil
	}
	if (ch >= '0' && ch <= '9') || ch == '.' {
		start := p.pos
		for p.pos < len(p.src) {
			c := p.src[p.pos]
			if (c >= '0' && c <= '9') || c == '.' {
				p.pos++
			} else {
				break
			}
		}
		return strconv.ParseFloat(p.src[start:p.pos], 64)
	}
	if isIdentStart(ch) {
		ident := p.readIdent()
		if p.peek() == '(' {
			return p.parseFuncCall(ident)
		}
		if p.dryRun {
			p.seenVars[ident] = true
			return 1, nil
		}
		if v, ok := lookupMetricVar(p.vars, ident); ok {
			return v, nil
		}
		return 0, fmt.Errorf("unknown metric %q", ident)
	}
	return 0, fmt.Errorf("unexpected character %q", ch)
}

func (p *exprParser) readIdent() string {
	p.skipWS()
	start := p.pos
	for p.pos < len(p.src) && isIdentPart(p.src[p.pos]) {
		p.pos++
	}
	return p.src[start:p.pos]
}

func (p *exprParser) parseFuncCall(name string) (float64, error) {
	p.pos++ // skip '('
	low := strings.ToLower(name)
	switch low {
	case "prev", "base", "delta", "avg":
		return p.parseWindowFunc(low)
	}

	var args []float64
	if p.peek() != ')' {
		for {
			v, err := p.parseAddSub()
			if err != nil {
				return 0, err
			}
			args = append(args, v)
			if p.peek() == ',' {
				p.pos++
				continue
			}
			break
		}
	}
	if p.peek() != ')' {
		return 0, fmt.Errorf("missing ')' in %s()", name)
	}
	p.pos++
	switch low {
	case "min":
		if len(args) == 0 {
			return 0, fmt.Errorf("min() needs >= 1 arg")
		}
		best := args[0]
		for _, a := range args[1:] {
			if a < best {
				best = a
			}
		}
		return best, nil
	case "max":
		if len(args) == 0 {
			return 0, fmt.Errorf("max() needs >= 1 arg")
		}
		best := args[0]
		for _, a := range args[1:] {
			if a > best {
				best = a
			}
		}
		return best, nil
	case "abs":
		if len(args) != 1 {
			return 0, fmt.Errorf("abs() needs 1 arg")
		}
		return math.Abs(args[0]), nil
	case "round":
		if len(args) == 1 {
			return math.Round(args[0]), nil
		}
		if len(args) == 2 {
			pow := math.Pow(10, args[1])
			return math.Round(args[0]*pow) / pow, nil
		}
		return 0, fmt.Errorf("round() needs 1 or 2 args")
	default:
		return 0, fmt.Errorf("unsupported function %q", name)
	}
}

func (p *exprParser) parseWindowFunc(name string) (float64, error) {
	p.usesWindow = true
	if !isIdentStart(p.peek()) {
		return 0, fmt.Errorf("%s() first arg must be a metric key", name)
	}
	metricKey := p.readIdent()
	if p.dryRun {
		p.seenVars[metricKey] = true
	}

	winN := 1
	hasWinArg := false
	if p.peek() == ',' {
		p.pos++
		v, err := p.parseAddSub()
		if err != nil {
			return 0, err
		}
		winN = int(v)
		if winN < 1 || float64(winN) != v {
			return 0, fmt.Errorf("%s() window must be a positive integer", name)
		}
		hasWinArg = true
	}
	if p.peek() != ')' {
		return 0, fmt.Errorf("missing ')' in %s()", name)
	}
	p.pos++

	if (name == "prev" || name == "base") && hasWinArg {
		return 0, fmt.Errorf("%s() takes 1 arg", name)
	}
	if (name == "delta" || name == "avg") && !hasWinArg {
		return 0, fmt.Errorf("%s() requires (metric, n)", name)
	}
	if p.dryRun {
		return 1, nil
	}
	if len(p.series) == 0 || p.idx < 0 || p.idx >= len(p.series) {
		return 0, fmt.Errorf("%s() requires commit history", name)
	}

	switch name {
	case "prev":
		for j := p.idx - 1; j >= 0; j-- {
			if v, ok := lookupMetricVar(p.series[j], metricKey); ok {
				return v, nil
			}
		}
		if cur, ok := lookupMetricVar(p.series[p.idx], metricKey); ok {
			return cur, nil
		}
		return 0, fmt.Errorf("unknown metric %q", metricKey)
	case "base":
		for j := 0; j <= p.idx; j++ {
			if v, ok := lookupMetricVar(p.series[j], metricKey); ok {
				return v, nil
			}
		}
		return 0, fmt.Errorf("unknown metric %q", metricKey)
	case "delta":
		cur, ok := lookupMetricVar(p.series[p.idx], metricKey)
		if !ok {
			return 0, fmt.Errorf("unknown metric %q", metricKey)
		}
		refIdx := p.idx - winN
		if refIdx < 0 {
			refIdx = 0
		}
		for j := refIdx; j <= p.idx; j++ {
			if ref, ok := lookupMetricVar(p.series[j], metricKey); ok {
				return cur - ref, nil
			}
		}
		return 0, nil
	case "avg":
		start := p.idx - winN + 1
		if start < 0 {
			start = 0
		}
		sum := 0.0
		cnt := 0
		for j := start; j <= p.idx; j++ {
			if v, ok := lookupMetricVar(p.series[j], metricKey); ok {
				sum += v
				cnt++
			}
		}
		if cnt == 0 {
			return 0, fmt.Errorf("unknown metric %q", metricKey)
		}
		return sum / float64(cnt), nil
	}
	return 0, fmt.Errorf("unsupported window function %q", name)
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9') || c == '.'
}

func lookupMetricVar(vars map[string]float64, name string) (float64, bool) {
	if v, ok := vars[name]; ok {
		return v, true
	}
	// Tolerate snake_case aliases for built-in camelCase metrics (e.g. biz_loc -> bizLoc).
	norm := normKey(name)
	var value float64
	found := false
	for k, v := range vars {
		if normKey(k) == norm {
			if found {
				return 0, false
			}
			value, found = v, true
		}
	}
	return value, found
}
