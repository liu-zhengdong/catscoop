package engine

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/store"
)

// BuiltinCommitMetricMap exposes every scalar field of CommitMetrics for formula evaluation.
func BuiltinCommitMetricMap(m store.CommitMetrics) map[string]float64 {
	vars := map[string]float64{
		"complexity":    m.Complexity,
		"surface":       float64(m.Surface),
		"routes":        float64(m.Routes),
		"tables":        float64(m.Tables),
		"branches":      float64(m.Branches),
		"depEdges":      float64(m.DepEdges),
		"bizLoc":        float64(m.BizLOC),
		"testLoc":       float64(m.TestLOC),
		"totalLoc":      float64(m.TotalLOC),
		"testCases":     float64(m.TestCases),
		"testRatio":     m.TestRatio,
		"wFileLoc":      float64(m.WeightedFileLOC),
		"bigFiles":      float64(m.MonolithFiles),
		"longFuncs":     float64(m.LongFuncs),
		"couplingEdges": float64(m.NetCouplingEdges),
		"cycleNodes":    float64(m.CycleNodes),
		"cycleRate":     m.CycleRate,
		"hardFindings":  float64(m.HardFindings),
		"warnFindings":  float64(m.WarnFindings),
		"debtMarkers":   float64(m.DebtMarkers),
		"testSkips":     float64(m.TestSkips),
		"dupLines":      float64(m.DupLines),
		"dupRate":       m.DupRate,
		"bootKB":        m.BootKB,
		"wsKB":          m.WsKB,
		"cogTokK":       m.CogTokK,
		"mass20":        float64(m.Mass20),
		"churnRate":     m.ChurnRate,
		"reworkRate":    m.ReworkRate,
		"adrChanges20":  float64(m.AdrChanges20),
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
		"surface":         float64(m.Surface),
		"routes":          float64(m.Routes),
		"tables":          float64(m.Tables),
		"branches":        float64(m.Branches),
		"depEdges":        float64(m.DepEdges),
		"bizFiles":        float64(m.BizFiles),
		"testFiles":       float64(m.TestFiles),
		"bizLoc":          float64(m.BizLOC),
		"testLoc":         float64(m.TestLOC),
		"totalLoc":        float64(m.TotalLOC),
		"testCases":       float64(m.TestCases),
		"testRatio":       m.TestRatio,
		"wFileLoc":        float64(m.WeightedFileLOC),
		"bigFiles":        float64(m.MonolithFiles),
		"longFuncs":       float64(m.LongFuncs),
		"couplingEdges":   float64(m.NetCouplingEdges),
		"cycleNodes":      float64(m.CycleNodes),
		"cycleRate":       m.CycleRate,
		"layerViolations": float64(m.LayerViolations),
		"hardFindings":    float64(m.HardFindings),
		"warnFindings":    float64(m.WarnFindings),
		"debtMarkers":     float64(m.DebtMarkers),
		"testSkips":       float64(m.TestSkips),
		"dupLines":        float64(m.DupLines),
		"dupRate":         m.DupRate,
	}
	for k, v := range custom {
		vars[k] = v
	}
	return vars
}

// EvalDerivedMetrics evaluates all formula-backed MetricSpecs (up to 4 passes for chained refs)
// and returns the computed key->value map.
func EvalDerivedMetrics(vars map[string]float64, specs []MetricSpec) map[string]float64 {
	if len(specs) == 0 {
		return nil
	}
	env := make(map[string]float64, len(vars)+len(specs))
	for k, v := range vars {
		env[k] = v
	}
	out := map[string]float64{}
	for pass := 0; pass < 4; pass++ {
		progressed := false
		for _, ms := range specs {
			if ms.Key == "" || strings.TrimSpace(ms.Expr) == "" {
				continue
			}
			if _, done := out[ms.Key]; done {
				continue
			}
			val, err := EvalFormula(ms.Expr, env)
			if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
				continue
			}
			val = math.Round(val*1000) / 1000
			out[ms.Key] = val
			env[ms.Key] = val
			progressed = true
		}
		if !progressed {
			break
		}
	}
	return out
}

// ApplySpecToCommits overlays derived formula metrics onto every commit row.
func ApplySpecToCommits(commits []store.CommitRow, spec *RepoSpec) {
	if spec == nil || len(spec.Metrics) == 0 {
		return
	}
	hasExpr := false
	for _, ms := range spec.Metrics {
		if strings.TrimSpace(ms.Expr) != "" {
			hasExpr = true
			break
		}
	}
	if !hasExpr {
		return
	}
	for i := range commits {
		vars := BuiltinCommitMetricMap(commits[i].Metrics)
		derived := EvalDerivedMetrics(vars, spec.Metrics)
		if len(derived) == 0 {
			continue
		}
		if commits[i].Metrics.Custom == nil {
			commits[i].Metrics.Custom = make(map[string]float64, len(derived))
		}
		for k, v := range derived {
			if _, exists := commits[i].Metrics.Custom[k]; !exists {
				commits[i].Metrics.Custom[k] = v
			}
		}
	}
}

// EvalFormula parses and evaluates a safe arithmetic expression with variables and
// helper functions min/max/abs/round. No side effects, division by zero returns 0.
func EvalFormula(expr string, vars map[string]float64) (float64, error) {
	p := &exprParser{src: expr, vars: vars}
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

type exprParser struct {
	src  string
	pos  int
	vars map[string]float64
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
		start := p.pos
		for p.pos < len(p.src) && isIdentPart(p.src[p.pos]) {
			p.pos++
		}
		ident := p.src[start:p.pos]
		if p.peek() == '(' {
			return p.parseFuncCall(ident)
		}
		if v, ok := lookupMetricVar(p.vars, ident); ok {
			return v, nil
		}
		return 0, fmt.Errorf("unknown metric %q", ident)
	}
	return 0, fmt.Errorf("unexpected character %q", ch)
}

func (p *exprParser) parseFuncCall(name string) (float64, error) {
	p.pos++ // skip '('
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
	switch strings.ToLower(name) {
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
	norm := strings.ToLower(strings.ReplaceAll(name, "_", ""))
	for k, v := range vars {
		if strings.ToLower(strings.ReplaceAll(k, "_", "")) == norm {
			return v, true
		}
	}
	return 0, false
}
