package graph

import (
	"path"
	"sort"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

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

// TopologyConfig lets repositories declare shared foundation/assembly modules in .catscoop.json.
type TopologyConfig struct {
	FoundationModules []string `json:"foundationModules,omitempty"`
	AssemblyModules   []string `json:"assemblyModules,omitempty"`
}

func matchesModList(mod string, patterns []string) bool {
	if len(patterns) == 0 {
		return false
	}
	low := strings.ToLower(mod)
	for _, p := range patterns {
		q := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(p), "/"))
		if q == "" {
			continue
		}
		if low == q || strings.HasPrefix(low, q+"/") {
			return true
		}
	}
	return false
}

func isHealthyEdgeWithConfig(src, dst, l string, cfg *TopologyConfig) bool {
	if isAssemblyMod(src, l) || (cfg != nil && matchesModList(src, cfg.AssemblyModules)) {
		return true
	}
	srcFound := isFoundationMod(src, l) || (cfg != nil && matchesModList(src, cfg.FoundationModules))
	dstFound := isFoundationMod(dst, l) || (cfg != nil && matchesModList(dst, cfg.FoundationModules))
	if !srcFound && dstFound {
		return true
	}
	return isHealthyEdge(src, dst, l)
}

func isHealthyEdge(src, dst, l string) bool {
	if isAssemblyMod(src, l) {
		return true
	}
	if !isFoundationMod(src, l) && isFoundationMod(dst, l) {
		return true
	}
	if l == "ts" && (strings.HasSuffix(src, "/ui") || strings.HasSuffix(src, "/components/ui")) && strings.HasSuffix(dst, "/lib") {
		return true
	}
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
	} else if strings.HasPrefix(spec, "@/") || strings.HasPrefix(spec, "~/") {
		srcRoot := "src"
		if idx := strings.Index(fromFile, "/src/"); idx >= 0 {
			srcRoot = fromFile[:idx+4]
		}
		base = path.Clean(path.Join(srcRoot, spec[2:]))
	} else {
		return ""
	}
	candidates := []string{base}
	ext := strings.ToLower(path.Ext(base))
	switch ext {
	case ".js", ".jsx", ".mjs", ".cjs":
		stem := strings.TrimSuffix(base, ext)
		candidates = append(candidates, stem+".ts", stem+".tsx", stem+".mts", stem+".cts", stem+".vue")
	case "":
		candidates = append(candidates,
			base+".ts", base+".tsx", base+".vue", base+".js", base+".jsx", base+".mts", base+".cts",
			base+"/index.ts", base+"/index.tsx", base+"/index.vue", base+"/index.js", base+"/index.jsx",
		)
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
	// Try longest suffix first, independent of map iteration order.
	for rest := impSpec; rest != ""; {
		if rest != "root" && knownGoMods[rest] {
			return rest
		}
		_, rest, _ = strings.Cut(rest, "/")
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
	return lang.CanonicalLang(l)
}

// FileImportEdge is a resolved or raw import edge extracted from FileIR for topology and dep_guard rules.
type FileImportEdge struct {
	FromFile  string `json:"fromFile"`
	FromMod   string `json:"fromMod"`
	ToFile    string `json:"toFile,omitempty"`
	ToMod     string `json:"toMod,omitempty"`
	RawImport string `json:"rawImport"`
	Lang      string `json:"lang"`
	Line      int    `json:"line"`
	IsTest    bool   `json:"isTest"`
}

// CollectFileImportEdges resolves Go, TS/React, and Java imports from already-parsed FileIRs.
func CollectFileImportEdges(files map[string]*lang.FileIR) []FileImportEdge {
	knownGoMods := map[string]bool{}
	knownJavaMods := map[string]bool{}
	knownTSFiles := map[string]*lang.FileIR{}
	paths := make([]string, 0, len(files))
	for p, ir := range files {
		if ir == nil {
			continue
		}
		paths = append(paths, p)
		switch canonicalLang(ir.Lang) {
		case "go":
			if !ir.IsTest {
				knownGoMods[ir.Module] = true
			}
		case "java":
			if !ir.IsTest {
				knownJavaMods[ir.Module] = true
			}
		case "ts":
			knownTSFiles[ir.Path] = ir
		}
	}
	sort.Strings(paths)

	var edges []FileImportEdge
	for _, p := range paths {
		ir := files[p]
		for _, imp := range ir.Imports {
			edges = append(edges, resolveImport(ir, imp, knownGoMods, knownJavaMods, knownTSFiles))
		}
	}
	return edges
}

func resolveImport(ir *lang.FileIR, imp lang.ImportRef, goMods, javaMods map[string]bool, tsFiles map[string]*lang.FileIR) FileImportEdge {
	e := FileImportEdge{FromFile: ir.Path, FromMod: ir.Module, Lang: canonicalLang(ir.Lang), RawImport: imp.Spec, Line: imp.Line, IsTest: ir.IsTest}
	switch e.Lang {
	case "go":
		e.ToMod = resolveGoImportMod(imp.Spec, goMods)
	case "ts":
		if target := resolveTSImport(ir.Path, imp.Spec, tsFiles); target != "" && target != ir.Path {
			e.ToFile, e.ToMod = target, tsFiles[target].Module
		}
	case "java":
		pkg := imp.Spec
		if idx := strings.LastIndex(pkg, "."); idx > 0 {
			pkg = pkg[:idx]
		}
		pkg = strings.TrimSuffix(pkg, ".impl")
		if javaMods[pkg] {
			e.ToMod = pkg
		}
	}
	return e
}
