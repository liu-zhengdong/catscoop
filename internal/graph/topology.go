package graph

import (
	"math"
	"path"
	"sort"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

type ModuleNode struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Lang       string `json:"lang"`
	FanIn      int    `json:"fanIn"`
	FanOut     int    `json:"fanOut"`
	NetIn      int    `json:"netIn"`
	NetOut     int    `json:"netOut"`
	Files      int    `json:"files"`
	LOC        int    `json:"loc"`
	InnerWarn  int    `json:"innerWarn"`
	AllCycles  int    `json:"allCycles"`
	InCycle    bool   `json:"inCycle"`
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
	BizFiles           int                `json:"bizFiles"`
	TestFiles          int                `json:"testFiles"`
	BizLOC             int                `json:"bizLoc"`
	TestLOC            int                `json:"testLoc"`
	TotalLOC           int                `json:"totalLoc"`
	WeightedFileLOC    int                `json:"wFileLoc"`
	MonolithFiles      int                `json:"bigFiles"`
	Branches           int                `json:"branches"`
	DepEdges           int                `json:"depEdges"`
	Routes             int                `json:"routes"`
	Tables             int                `json:"tables"`
	Surface            int                `json:"surface"`
	LongFuncs          int                `json:"longFuncs"`
	NetCouplingEdges   int                `json:"couplingEdges"`
	TotalCouplingEdges int                `json:"totalCouplingEdges"`
	MaxChainDepth      int                `json:"maxChainDepth"`
	CycleNodes         int                `json:"cycleNodes"`
	CycleRate          float64            `json:"cycleRate"`
	LayerViolations    int                `json:"layerViolations"`
	HardFindings       int                `json:"hardFindings"`
	WarnFindings       int                `json:"warnFindings"`
	InfoFindings       int                `json:"infoFindings"`
	DebtMarkers        int                `json:"debtMarkers"`
	TestSkips          int                `json:"testSkips"`
	DupLines           int                `json:"dupLines"`
	DupRate            float64            `json:"dupRate"`
	LangLOC            map[string]int     `json:"langLoc"`
}

// FindSCC returns strongly connected components of size > 1 (cycles).
func FindSCC(edges [][2]string) ([][]string, int) {
	adj := map[string][]string{}
	nodeSet := map[string]bool{}
	for _, e := range edges {
		if e[0] == "" || e[1] == "" {
			continue
		}
		adj[e[0]] = append(adj[e[0]], e[1])
		nodeSet[e[0]] = true
		nodeSet[e[1]] = true
	}
	nodes := make([]string, 0, len(nodeSet))
	for n := range nodeSet {
		nodes = append(nodes, n)
		sort.Strings(adj[n])
	}
	sort.Strings(nodes)

	nextIdx := 0
	var stack []string
	onStack := map[string]bool{}
	index := map[string]int{}
	lowlink := map[string]int{}
	var cycles [][]string

	var sc func(v string)
	sc = func(v string) {
		index[v] = nextIdx
		lowlink[v] = nextIdx
		nextIdx++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range adj[v] {
			if _, ok := index[w]; !ok {
				sc(w)
				if lowlink[w] < lowlink[v] {
					lowlink[v] = lowlink[w]
				}
			} else if onStack[w] {
				if index[w] < lowlink[v] {
					lowlink[v] = index[w]
				}
			}
		}
		if lowlink[v] == index[v] {
			var comp []string
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				comp = append(comp, w)
				if w == v {
					break
				}
			}
			if len(comp) > 1 {
				sort.Strings(comp)
				cycles = append(cycles, comp)
			}
		}
	}
	for _, n := range nodes {
		if _, ok := index[n]; !ok {
			sc(n)
		}
	}
	sort.Slice(cycles, func(i, j int) bool {
		if len(cycles[i]) != len(cycles[j]) {
			return len(cycles[i]) > len(cycles[j])
		}
		return cycles[i][0] < cycles[j][0]
	})
	total := 0
	for _, c := range cycles {
		total += len(c)
	}
	return cycles, total
}

func longestDAGChain(edges [][2]string) []string {
	adj := map[string][]string{}
	nodeSet := map[string]bool{}
	for _, e := range edges {
		adj[e[0]] = append(adj[e[0]], e[1])
		nodeSet[e[0]] = true
		nodeSet[e[1]] = true
	}
	nodes := make([]string, 0, len(nodeSet))
	for n := range nodeSet {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)
	memo := map[string][]string{}
	visiting := map[string]bool{}
	var dfs func(u string) []string
	dfs = func(u string) []string {
		if c, ok := memo[u]; ok {
			return c
		}
		if visiting[u] {
			return []string{u}
		}
		visiting[u] = true
		best := []string{u}
		for _, v := range adj[u] {
			cand := append([]string{u}, dfs(v)...)
			if len(cand) > len(best) {
				best = cand
			}
		}
		visiting[u] = false
		memo[u] = best
		return best
	}
	var longest []string
	for _, n := range nodes {
		c := dfs(n)
		if len(c) > len(longest) {
			longest = c
		}
	}
	return longest
}

func isAssemblyMod(mod, l string) bool {
	low := strings.ToLower(mod)
	switch l {
	case "go":
		return strings.HasPrefix(low, "cmd/") || low == "internal/server" || strings.HasSuffix(low, "/server") || low == "root"
	case "ts":
		return low == "web/src" || low == "src" || strings.HasSuffix(low, "/app") || strings.HasSuffix(low, "/pages")
	case "java":
		return strings.Contains(low, ".controller") || strings.HasSuffix(low, ".web") || strings.HasSuffix(low, ".api")
	}
	return false
}

func isFoundationMod(mod, l string) bool {
	low := strings.ToLower(mod)
	switch l {
	case "go":
		for _, suf := range []string{"/store", "/runtime", "/procutil", "/sqliteutil", "/applog", "/i18n", "/util", "/common", "/pkg", "/lang", "/graph"} {
			if strings.HasSuffix(low, suf) {
				return true
			}
		}
	case "ts":
		for _, suf := range []string{"/lib", "/ui", "/components/ui", "/utils", "/types", "/styles"} {
			if strings.HasSuffix(low, suf) {
				return true
			}
		}
	case "java":
		for _, tok := range []string{".model", ".entity", ".domain", ".common", ".util", ".config", ".mapper", ".dao", ".repository", ".dto", ".vo"} {
			if strings.Contains(low, tok) {
				return true
			}
		}
	}
	return false
}

func isHealthyEdge(src, dst, l string) bool {
	if isAssemblyMod(src, l) {
		return true
	}
	if !isFoundationMod(src, l) && isFoundationMod(dst, l) {
		return true
	}
	// UI foundation depending on lib foundation is healthy
	if l == "ts" && (strings.HasSuffix(src, "/ui") || strings.HasSuffix(src, "/components/ui")) && strings.HasSuffix(dst, "/lib") {
		return true
	}
	// Java mapper/dao depending on model/entity/common is healthy
	if l == "java" && (strings.Contains(src, ".mapper") || strings.Contains(src, ".dao") || strings.Contains(src, ".repository")) &&
		(strings.Contains(dst, ".model") || strings.Contains(dst, ".entity") || strings.Contains(dst, ".common") || strings.Contains(dst, ".domain")) {
		return true
	}
	return false
}

func resolveTSImport(fromFile, spec string, knownFiles map[string]*lang.FileIR) string {
	if spec == "" {
		return ""
	}
	var base string
	if strings.HasPrefix(spec, ".") {
		base = path.Clean(path.Join(path.Dir(fromFile), spec))
	} else if strings.HasPrefix(spec, "@/") {
		// Find `src/` root of fromFile
		srcRoot := "src"
		if idx := strings.Index(fromFile, "/src/"); idx >= 0 {
			srcRoot = fromFile[:idx+4]
		}
		base = path.Clean(path.Join(srcRoot, strings.TrimPrefix(spec, "@/")))
	} else {
		return ""
	}
	candidates := []string{base}
	ext := strings.ToLower(path.Ext(base))
	switch ext {
	case ".js", ".jsx", ".mjs", ".cjs":
		stem := strings.TrimSuffix(base, ext)
		candidates = append(candidates, stem+".ts", stem+".tsx", stem+".mts", stem+".cts")
	case "":
		candidates = append(candidates, base+".ts", base+".tsx", base+".mts", base+".cts", base+"/index.ts", base+"/index.tsx")
	}
	for _, c := range candidates {
		if _, ok := knownFiles[c]; ok {
			return c
		}
	}
	return ""
}

func resolveGoImportMod(impSpec string, knownGoMods map[string]bool) string {
	for _, anchor := range []string{"/internal/", "/pkg/", "/cmd/"} {
		if _, rest, ok := strings.Cut(impSpec, anchor); ok {
			seg := strings.SplitN(rest, "/", 2)[0]
			cand := strings.TrimPrefix(anchor, "/") + seg
			if knownGoMods[cand] {
				return cand
			}
		}
	}
	// Fallback: match longest suffix against knownGoMods
	for mod := range knownGoMods {
		if mod != "root" && (impSpec == mod || strings.HasSuffix(impSpec, "/"+mod)) {
			return mod
		}
	}
	return ""
}

func commonJavaPrefix(mods []string) string {
	if len(mods) < 2 {
		return ""
	}
	prefix := strings.Split(mods[0], ".")
	for _, m := range mods[1:] {
		parts := strings.Split(m, ".")
		n := len(prefix)
		if len(parts) < n {
			n = len(parts)
		}
		k := 0
		for k < n && prefix[k] == parts[k] {
			k++
		}
		prefix = prefix[:k]
		if len(prefix) == 0 {
			return ""
		}
	}
	if len(prefix) >= 2 {
		return strings.Join(prefix, ".") + "."
	}
	return ""
}

func canonicalLang(l string) string {
	if l == "tsx" {
		return "ts"
	}
	return l
}

// BuildSnapshot computes unified metrics, outer topology, and optional per-module inner topologies.
func BuildSnapshot(files map[string]*lang.FileIR, dup *DuplicationTracker, buildInner bool) (SnapshotMetrics, OuterTopology, map[string]InnerTopology) {
	m := SnapshotMetrics{LangLOC: map[string]int{}}
	routeSet := map[string]bool{}
	tableSet := map[string]bool{}

	knownGoMods := map[string]bool{}
	knownJavaMods := map[string]bool{}
	knownTSFiles := map[string]*lang.FileIR{}
	modLang := map[string]string{}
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
			if fn.LOC >= 200 {
				m.LongFuncs++
			}
		}
		for _, r := range ir.Routes {
			routeSet[r] = true
		}
		for _, t := range ir.Tables {
			tableSet[ir.Module+"::"+t] = true
		}
		modLang[ir.Module] = cl
		modFiles[ir.Module] = append(modFiles[ir.Module], ir)
		modLOC[ir.Module] += ir.LOC
		switch cl {
		case "go":
			knownGoMods[ir.Module] = true
		case "java":
			knownJavaMods[ir.Module] = true
		case "ts":
			knownTSFiles[ir.Path] = ir
		}
	}
	m.TotalLOC = m.BizLOC + m.TestLOC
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
	seenViol := map[string]bool{}
	depEdges := 0

	for _, ir := range files {
		if ir.IsTest {
			continue
		}
		cl := canonicalLang(ir.Lang)
		switch cl {
		case "go":
			seenDst := map[string]bool{}
			for _, imp := range ir.Imports {
				dst := resolveGoImportMod(imp.Spec, knownGoMods)
				if dst != "" && dst != ir.Module && !seenDst[dst] {
					seenDst[dst] = true
					depEdges++
					outerEdgeSet[edgeKey{ir.Module, dst, "go"}] = true
				}
			}
		case "ts":
			seenTarget := map[string]bool{}
			for _, imp := range ir.Imports {
				resolved := resolveTSImport(ir.Path, imp.Spec, knownTSFiles)
				if resolved == "" || resolved == ir.Path {
					continue
				}
				if !seenTarget[resolved] {
					seenTarget[resolved] = true
					depEdges++
				}
				dstMod := knownTSFiles[resolved].Module
				if dstMod == ir.Module {
					continue
				}
				outerEdgeSet[edgeKey{ir.Module, dstMod, "ts"}] = true
				if isFoundationMod(ir.Module, "ts") && !isHealthyEdge(ir.Module, dstMod, "ts") {
					vk := ir.Path + "->" + resolved
					if !seenViol[vk] {
						seenViol[vk] = true
						layerViolations = append(layerViolations, LayerViolation{
							SrcMod: ir.Module, DstMod: dstMod, FromFile: ir.Path, ToFile: resolved,
						})
					}
				}
			}
		case "java":
			seenDst := map[string]bool{}
			for _, imp := range ir.Imports {
				pkg := imp.Spec
				if idx := strings.LastIndex(pkg, "."); idx > 0 {
					pkg = pkg[:idx]
				}
				if strings.HasSuffix(pkg, ".impl") {
					pkg = strings.TrimSuffix(pkg, ".impl")
				}
				if !knownJavaMods[pkg] || pkg == ir.Module {
					continue
				}
				if !seenDst[pkg] {
					seenDst[pkg] = true
					depEdges++
					outerEdgeSet[edgeKey{ir.Module, pkg, "java"}] = true
				}
			}
		}
	}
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

	javaMods := make([]string, 0, len(knownJavaMods))
	for jm := range knownJavaMods {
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
		} else if !isHealthyEdge(ek.src, ek.dst, ek.l) {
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
		return tmpEdges[i].dst < tmpEdges[j].dst
	})

	// Optional inner topologies (only built for HEAD snapshot, not every historical commit!)
	var inners map[string]InnerTopology
	if buildInner {
		inners = make(map[string]InnerTopology, len(modFiles))
		for mod, flist := range modFiles {
			l := modLang[mod]
			it := buildInnerTopology(mod, l, flist, knownTSFiles)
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

func buildInnerTopology(mod, l string, flist []*lang.FileIR, knownTSFiles map[string]*lang.FileIR) InnerTopology {
	sorted := make([]*lang.FileIR, len(flist))
	copy(sorted, flist)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })

	nodes := make([]InnerFileNode, len(sorted))
	idxOf := make(map[string]int, len(sorted))
	for i, f := range sorted {
		lbl := path.Base(f.Path)
		if l == "ts" && strings.HasPrefix(f.Path, mod+"/") {
			lbl = strings.TrimPrefix(f.Path, mod+"/")
		}
		nodes[i] = InnerFileNode{Label: lbl, Path: f.Path, LOC: f.LOC}
		idxOf[f.Path] = i
	}

	var edges []InnerFileEdge
	var rtPairs, allPairs [][2]string

	if l == "ts" {
		type ek struct{ s, d int }
		seen := map[ek]int{}
		for _, f := range sorted {
			si := idxOf[f.Path]
			for _, imp := range f.Imports {
				dst := resolveTSImport(f.Path, imp.Spec, knownTSFiles)
				if dst == "" || dst == f.Path {
					continue
				}
				di, ok := idxOf[dst]
				if !ok {
					continue
				}
				k := ek{si, di}
				if ei, exists := seen[k]; exists {
					if imp.Runtime {
						edges[ei].Runtime = true
					}
				} else {
					seen[k] = len(edges)
					edges = append(edges, InnerFileEdge{Src: si, Dst: di, Runtime: imp.Runtime})
				}
			}
		}
		for _, e := range edges {
			pair := [2]string{nodes[e.Src].Path, nodes[e.Dst].Path}
			allPairs = append(allPairs, pair)
			if e.Runtime {
				rtPairs = append(rtPairs, pair)
			}
		}
	} else {
		// Go & Java intra-module symbol reference graph
		declOwner := map[string]string{}
		for _, f := range sorted {
			for _, sym := range f.TopSymbols {
				declOwner[sym] = f.Path
			}
		}
		for _, f := range sorted {
			si := idxOf[f.Path]
			byDst := map[string][]string{}
			for _, ref := range f.RefSymbols {
				owner := declOwner[ref]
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
				edges = append(edges, InnerFileEdge{Src: si, Dst: idxOf[d], Runtime: true, Symbols: syms})
				pair := [2]string{f.Path, d}
				allPairs = append(allPairs, pair)
				rtPairs = append(rtPairs, pair)
			}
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
