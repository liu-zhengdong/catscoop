package graph

import (
	"math"
	"path"
	"sort"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

type ModuleNode struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Lang      string `json:"lang"`
	FanIn     int    `json:"fanIn"`
	FanOut    int    `json:"fanOut"`
	NetIn     int    `json:"netIn"`
	NetOut    int    `json:"netOut"`
	Files     int    `json:"files"`
	LOC       int    `json:"loc"`
	InnerWarn int    `json:"innerWarn"`
	AllCycles int    `json:"allCycles"`
	InCycle   bool   `json:"inCycle"`
}

type ModuleEdge struct {
	Src  int `json:"src"`
	Dst  int `json:"dst"`
	Kind int `json:"kind"` // 0=healthy, 1=net-coupling, 2=cycle
}

type LayerViolation struct {
	SrcMod   string `json:"srcMod"`
	DstMod   string `json:"dstMod"`
	FromFile string `json:"fromFile"`
	ToFile   string `json:"toFile"`
}

type OuterTopology struct {
	Modules         []ModuleNode     `json:"modules"`
	Edges           []ModuleEdge     `json:"edges"`
	TotalEdges      int              `json:"totalEdges"`
	NetEdges        int              `json:"netEdges"`
	CycleNodes      int              `json:"cycleNodes"`
	CycleRate       float64          `json:"cycleRate"`
	MaxChainDepth   int              `json:"maxChainDepth"`
	LongestChain    []string         `json:"longestChain,omitempty"`
	Cycles          [][]string       `json:"cycles,omitempty"`
	LayerViolations []LayerViolation `json:"layerViolations,omitempty"`
}

type InnerFileNode struct {
	Label string `json:"label"`
	Path  string `json:"path"`
	LOC   int    `json:"loc"`
}

type InnerFileEdge struct {
	Src     int      `json:"src"`
	Dst     int      `json:"dst"`
	Runtime bool     `json:"runtime"`
	Symbols []string `json:"symbols,omitempty"`
}

type InnerTopology struct {
	Module        string          `json:"module"`
	Lang          string          `json:"lang"`
	Nodes         []InnerFileNode `json:"nodes"`
	Edges         []InnerFileEdge `json:"edges"`
	RuntimeCycles [][]int         `json:"runtimeCycles,omitempty"`
	AllCycles     [][]int         `json:"allCycles,omitempty"`
}

type SnapshotMetrics struct {
	BizFiles           int            `json:"bizFiles"`
	TestFiles          int            `json:"testFiles"`
	TestCases          int            `json:"testCases"`
	TestRatio          float64        `json:"testRatio"`
	BizLOC             int            `json:"bizLoc"`
	TestLOC            int            `json:"testLoc"`
	TotalLOC           int            `json:"totalLoc"`
	WeightedFileLOC    int            `json:"wFileLoc"`
	MonolithFiles      int            `json:"bigFiles"`
	Branches           int            `json:"branches"`
	DepEdges           int            `json:"depEdges"`
	Routes             int            `json:"routes"`
	Tables             int            `json:"tables"`
	Surface            int            `json:"surface"`
	LongFuncs          int            `json:"longFuncs"`
	NetCouplingEdges   int            `json:"couplingEdges"`
	TotalCouplingEdges int            `json:"totalCouplingEdges"`
	MaxChainDepth      int            `json:"maxChainDepth"`
	CycleNodes         int            `json:"cycleNodes"`
	CycleRate          float64        `json:"cycleRate"`
	LayerViolations    int            `json:"layerViolations"`
	HardFindings       int            `json:"hardFindings"`
	WarnFindings       int            `json:"warnFindings"`
	InfoFindings       int            `json:"infoFindings"`
	DebtMarkers        int            `json:"debtMarkers"`
	TestSkips          int            `json:"testSkips"`
	DupLines           int            `json:"dupLines"`
	DupRate            float64        `json:"dupRate"`
	SharedStateSpread  int            `json:"sharedStateSpread,omitempty"`
	MaxStateFileSpread int            `json:"maxStateFileSpread,omitempty"`
	MaxHostFileSpread  int            `json:"maxHostFileSpread,omitempty"`
	LangLOC            map[string]int `json:"langLoc"`
	LangTests          map[string]int `json:"langTests"`
}

// BuildSnapshot computes unified metrics, outer topology, and optional per-module inner topologies.
func BuildSnapshot(files map[string]*lang.FileIR, dup *DuplicationTracker, buildInner bool, cfgs ...*TopologyConfig) (SnapshotMetrics, OuterTopology, map[string]InnerTopology) {
	var cfg *TopologyConfig
	if len(cfgs) > 0 {
		cfg = cfgs[0]
	}
	m := SnapshotMetrics{LangLOC: map[string]int{}, LangTests: map[string]int{}}
	routeSet := map[string]bool{}
	tableSet := map[string]bool{}

	impIdx := buildImportIndex(files)
	modLang := map[string]string{}
	modLangLOC := map[string]map[string]int{}
	modFiles := map[string][]*lang.FileIR{}
	modLOC := map[string]int{}

	var locSqSum int64
	for _, ir := range files {
		cl := canonicalLang(ir.Lang)
		m.DebtMarkers += ir.DebtMarkers
		m.TestSkips += ir.TestSkips
		for _, f := range ir.Findings {
			switch f.Severity {
			case lang.SeverityHard:
				m.HardFindings++
			case lang.SeverityWarn:
				m.WarnFindings++
			default:
				m.InfoFindings++
			}
		}
		if ir.IsTest {
			m.TestFiles++
			m.TestLOC += ir.LOC
			m.TestCases += ir.TestCases
			m.LangTests[cl] += ir.TestCases
			continue
		}
		if lang.IsStylesheetLang(cl) {
			m.LangLOC[cl] += ir.LOC
			if ir.LOC >= 1000 {
				m.MonolithFiles++
			}
			continue
		}
		m.BizFiles++
		m.BizLOC += ir.LOC
		m.LangLOC[cl] += ir.LOC
		locSqSum += int64(ir.LOC) * int64(ir.LOC)
		if ir.LOC >= 1000 {
			m.MonolithFiles++
		}
		m.Branches += ir.Branches
		for _, fn := range ir.Functions {
			if !fn.Kernel && fn.LOC >= 200 {
				m.LongFuncs++
			}
		}
		for _, r := range ir.Routes {
			routeSet[r] = true
		}
		for _, t := range ir.Tables {
			tableSet[ir.Module+"::"+t] = true
		}
		if modLangLOC[ir.Module] == nil {
			modLangLOC[ir.Module] = map[string]int{}
		}
		modLangLOC[ir.Module][cl] += ir.LOC
		modFiles[ir.Module] = append(modFiles[ir.Module], ir)
		modLOC[ir.Module] += ir.LOC
	}
	for mod, langMap := range modLangLOC {
		bestLang, bestLOC := "", -1
		for cl, loc := range langMap {
			if loc > bestLOC || (loc == bestLOC && (bestLang == "" || cl < bestLang)) {
				bestLang, bestLOC = cl, loc
			}
		}
		modLang[mod] = bestLang
	}
	m.TotalLOC = m.BizLOC + m.TestLOC
	if m.TotalLOC > 0 {
		m.TestRatio = math.Round(float64(m.TestLOC)/float64(m.TotalLOC)*1000) / 10
	}
	if m.BizLOC > 0 {
		m.WeightedFileLOC = int(math.Round(float64(locSqSum) / float64(m.BizLOC)))
	}
	m.Routes = len(routeSet)
	m.Tables = len(tableSet)
	m.Surface = m.Routes + m.Tables
	if dup != nil {
		m.DupLines, _, m.DupRate = dup.Summary()
	}

	// Build outer module edges & detect foundation reverse-dependencies
	type edgeKey struct{ src, dst, l string }
	outerEdgeSet := map[edgeKey]bool{}
	var layerViolations []LayerViolation

	depEdges := 0

	for _, ir := range files {
		if ir.IsTest {
			continue
		}
		seen := map[string]bool{}
		for _, imp := range ir.Imports {
			e := resolveImport(ir, imp, impIdx)
			target := e.ToFile
			if target == "" {
				if e.ToMod == "" || e.ToMod == ir.Module {
					continue
				}
				target = e.ToMod
			}
			if seen[target] {
				continue
			}
			seen[target] = true
			depEdges++
			if e.ToMod == ir.Module {
				continue
			}
			edgeLang := canonicalLang(e.Lang)
			outerEdgeSet[edgeKey{ir.Module, e.ToMod, edgeLang}] = true
			if edgeLang == "ts" && isFoundationMod(ir.Module, "ts") && !isHealthyEdge(ir.Module, e.ToMod, "ts") {
				layerViolations = append(layerViolations, LayerViolation{SrcMod: ir.Module, DstMod: e.ToMod, FromFile: ir.Path, ToFile: e.ToFile})
			}
		}
	}
	sort.Slice(layerViolations, func(i, j int) bool {
		a, b := layerViolations[i], layerViolations[j]
		if a.FromFile != b.FromFile {
			return a.FromFile < b.FromFile
		}
		return a.ToFile < b.ToFile
	})
	m.DepEdges = depEdges
	m.LayerViolations = len(layerViolations)

	// Collect cycles and chains across outer edges
	rawPairs := make([][2]string, 0, len(outerEdgeSet))
	for ek := range outerEdgeSet {
		rawPairs = append(rawPairs, [2]string{ek.src, ek.dst})
	}
	sort.Slice(rawPairs, func(i, j int) bool {
		if rawPairs[i][0] != rawPairs[j][0] {
			return rawPairs[i][0] < rawPairs[j][0]
		}
		return rawPairs[i][1] < rawPairs[j][1]
	})
	cycles, cycleNodes := FindSCC(rawPairs)
	cycSCC := map[string]int{}
	for ci, c := range cycles {
		for _, mod := range c {
			cycSCC[mod] = ci
		}
	}
	longestChain := longestDAGChain(rawPairs)

	javaMods := make([]string, 0, len(impIdx.javaMods))
	for jm := range impIdx.javaMods {
		javaMods = append(javaMods, jm)
	}
	sort.Strings(javaMods)
	javaPrefix := commonJavaPrefix(javaMods)

	modNodesMap := map[string]*ModuleNode{}
	ensureNode := func(id, l string) *ModuleNode {
		if n, ok := modNodesMap[id]; ok {
			return n
		}
		lbl := id
		if l == "java" && javaPrefix != "" && strings.HasPrefix(id, javaPrefix) {
			lbl = strings.TrimPrefix(id, javaPrefix)
		}
		_, inCyc := cycSCC[id]
		n := &ModuleNode{
			ID:      id,
			Label:   lbl,
			Lang:    l,
			Files:   len(modFiles[id]),
			LOC:     modLOC[id],
			InCycle: inCyc,
		}
		modNodesMap[id] = n
		return n
	}
	for mod, l := range modLang {
		ensureNode(mod, l)
	}

	netCount := 0
	type tmpEdge struct {
		src, dst string
		kind     int
	}
	var tmpEdges []tmpEdge
	for ek := range outerEdgeSet {
		a := ensureNode(ek.src, ek.l)
		b := ensureNode(ek.dst, ek.l)
		ciA, okA := cycSCC[ek.src]
		ciB, okB := cycSCC[ek.dst]
		isCyc := okA && okB && ciA == ciB
		kind := 0
		if isCyc {
			kind = 2
		} else if !isHealthyEdgeWithConfig(ek.src, ek.dst, ek.l, cfg) {
			kind = 1
			netCount++
			a.NetOut++
			b.NetIn++
		}
		a.FanOut++
		b.FanIn++
		tmpEdges = append(tmpEdges, tmpEdge{ek.src, ek.dst, kind})
	}
	sort.Slice(tmpEdges, func(i, j int) bool {
		if tmpEdges[i].src != tmpEdges[j].src {
			return tmpEdges[i].src < tmpEdges[j].src
		}
		if tmpEdges[i].dst != tmpEdges[j].dst {
			return tmpEdges[i].dst < tmpEdges[j].dst
		}
		return tmpEdges[i].kind < tmpEdges[j].kind
	})

	// Optional inner topologies (only built for HEAD snapshot, not every historical commit!)
	var inners map[string]InnerTopology
	if buildInner {
		inners = make(map[string]InnerTopology, len(modFiles))
		for mod, flist := range modFiles {
			l := modLang[mod]
			it := buildInnerTopology(mod, l, flist, impIdx)
			inners[mod] = it
			if node := modNodesMap[mod]; node != nil {
				if l == "ts" {
					rc := 0
					for _, c := range it.RuntimeCycles {
						rc += len(c)
					}
					ac := 0
					for _, c := range it.AllCycles {
						ac += len(c)
					}
					node.InnerWarn = rc
					node.AllCycles = ac
				} else if len(it.AllCycles) > 0 {
					node.InnerWarn = len(it.AllCycles[0])
					for _, c := range it.AllCycles {
						node.AllCycles += len(c)
					}
				}
			}
		}
	}

	ordered := make([]ModuleNode, 0, len(modNodesMap))
	for _, n := range modNodesMap {
		ordered = append(ordered, *n)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Lang != ordered[j].Lang {
			return ordered[i].Lang < ordered[j].Lang
		}
		ti, tj := ordered[i].FanIn+ordered[i].FanOut, ordered[j].FanIn+ordered[j].FanOut
		if ti != tj {
			return ti > tj
		}
		return ordered[i].ID < ordered[j].ID
	})
	idxOf := make(map[string]int, len(ordered))
	for i, n := range ordered {
		idxOf[n.ID] = i
	}
	edges := make([]ModuleEdge, 0, len(tmpEdges))
	for _, te := range tmpEdges {
		edges = append(edges, ModuleEdge{Src: idxOf[te.src], Dst: idxOf[te.dst], Kind: te.kind})
	}

	cycleRate := 0.0
	if len(ordered) > 0 {
		cycleRate = math.Round((float64(cycleNodes)/float64(len(ordered)))*1000) / 10
	}

	m.TotalCouplingEdges = len(edges)
	m.NetCouplingEdges = netCount
	m.MaxChainDepth = len(longestChain)
	m.CycleNodes = cycleNodes
	m.CycleRate = cycleRate
	ss := analyzeStateSpread(files, impIdx)
	m.SharedStateSpread = ss.TotalSpread
	m.MaxStateFileSpread = ss.MaxStateFiles
	m.MaxHostFileSpread = ss.MaxHostFiles

	outer := OuterTopology{
		Modules:         ordered,
		Edges:           edges,
		TotalEdges:      len(edges),
		NetEdges:        netCount,
		CycleNodes:      cycleNodes,
		CycleRate:       cycleRate,
		MaxChainDepth:   len(longestChain),
		LongestChain:    longestChain,
		Cycles:          cycles,
		LayerViolations: layerViolations,
	}
	return m, outer, inners
}

func buildInnerTopology(mod, l string, flist []*lang.FileIR, impIdx *importIndex) InnerTopology {
	sorted := make([]*lang.FileIR, len(flist))
	copy(sorted, flist)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })

	nodes := make([]InnerFileNode, len(sorted))
	idxOf := make(map[string]int, len(sorted))
	for i, f := range sorted {
		lbl := path.Base(f.Path)
		if (l == "ts" || l == "python") && strings.HasPrefix(f.Path, mod+"/") {
			lbl = strings.TrimPrefix(f.Path, mod+"/")
		}
		nodes[i] = InnerFileNode{Label: lbl, Path: f.Path, LOC: f.LOC}
		idxOf[f.Path] = i
	}

	var edges []InnerFileEdge
	var rtPairs, allPairs [][2]string
	type ek struct{ s, d int }
	seen := map[ek]int{}

	addEdge := func(si, di int, runtime bool, syms []string) {
		k := ek{si, di}
		if ei, exists := seen[k]; exists {
			edges[ei].Runtime = edges[ei].Runtime || runtime
			if len(edges[ei].Symbols) == 0 && len(syms) > 0 {
				edges[ei].Symbols = syms
			}
			return
		}
		seen[k] = len(edges)
		edges = append(edges, InnerFileEdge{Src: si, Dst: di, Runtime: runtime, Symbols: syms})
	}

	// Build per-language symbol owners for symbol-reference languages (Go, Java, Swift, ...).
	type symKey struct{ lang, sym string }
	declOwner := map[symKey]string{}
	for _, f := range sorted {
		fl := canonicalLang(f.Lang)
		if fl == "ts" || fl == "python" || fl == "cpp" {
			continue
		}
		for _, sym := range f.TopSymbols {
			declOwner[symKey{fl, sym}] = f.Path
		}
	}

	// Resolve each file according to its own language so mixed-language directories
	// (e.g. Go + C/H) preserve every language's intra-module edges and cycles.
	for _, f := range sorted {
		si := idxOf[f.Path]
		fl := canonicalLang(f.Lang)
		if fl == "ts" || fl == "python" || fl == "cpp" {
			for _, imp := range f.Imports {
				var dst string
				switch fl {
				case "python":
					dst = resolvePythonImport(f.Path, imp.Spec, impIdx.pyFiles)
				case "cpp":
					dst = resolveCppImport(f.Path, imp.Spec, impIdx.cppFiles, impIdx.cppByBase)
				default:
					dst = resolveTSImport(f.Path, imp.Spec, impIdx.tsFiles)
				}
				if dst == "" || dst == f.Path {
					continue
				}
				if di, ok := idxOf[dst]; ok {
					addEdge(si, di, imp.Runtime, nil)
				}
			}
			continue
		}
		byDst := map[string][]string{}
		for _, ref := range f.RefSymbols {
			owner := declOwner[symKey{fl, ref}]
			if owner != "" && owner != f.Path {
				byDst[owner] = append(byDst[owner], ref)
			}
		}
		dstKeys := make([]string, 0, len(byDst))
		for d := range byDst {
			dstKeys = append(dstKeys, d)
		}
		sort.Strings(dstKeys)
		for _, d := range dstKeys {
			syms := byDst[d]
			sort.Strings(syms)
			if len(syms) > 4 {
				syms = syms[:4]
			}
			addEdge(si, idxOf[d], true, syms)
		}
	}
	for _, e := range edges {
		pair := [2]string{nodes[e.Src].Path, nodes[e.Dst].Path}
		allPairs = append(allPairs, pair)
		if e.Runtime {
			rtPairs = append(rtPairs, pair)
		}
	}

	toIdxCycles := func(strCycles [][]string) [][]int {
		if len(strCycles) == 0 {
			return nil
		}
		out := make([][]int, 0, len(strCycles))
		for _, c := range strCycles {
			row := make([]int, 0, len(c))
			for _, p := range c {
				row = append(row, idxOf[p])
			}
			out = append(out, row)
		}
		return out
	}

	rtCyc, _ := FindSCC(rtPairs)
	allCyc, _ := FindSCC(allPairs)

	return InnerTopology{
		Module:        mod,
		Lang:          l,
		Nodes:         nodes,
		Edges:         edges,
		RuntimeCycles: toIdxCycles(rtCyc),
		AllCycles:     toIdxCycles(allCyc),
	}
}
