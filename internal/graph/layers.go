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

var (
	assemblySuffixes = map[string][]string{
		"go":     {"/server"},
		"ts":     {"/app", "/pages"},
		"java":   {".web", ".api"},
		"python": {"/cli", "/api", "/server", "/app"},
		"rust":   {"/src"},
		"swift":  {"/app"},
		"cpp":    {"/app", "/cmd", "/cli", "/bin", "/main"},
	}
	assemblyExacts = map[string]map[string]bool{
		"go":     {"internal/server": true, "root": true},
		"ts":     {"web/src": true, "src": true},
		"python": {"root": true},
		"rust":   {"src": true},
		"swift":  {"app": true},
		"cpp":    {"root": true},
	}
	foundationSuffixes = map[string][]string{
		"go":     {"/store", "/runtime", "/procutil", "/sqliteutil", "/applog", "/i18n", "/util", "/common", "/pkg", "/lang", "/graph"},
		"ts":     {"/lib", "/ui", "/components/ui", "/utils", "/types", "/styles"},
		"python": {"/common", "/shared", "/util", "/utils", "/types", "/models", "/config", "/core", "/foundation"},
		"rust":   {"/common", "/shared", "/util", "/utils", "/types", "/models", "/config", "/core"},
		"swift":  {"/common", "/shared", "/util", "/utils", "/types", "/models", "/config", "/core"},
		"cpp":    {"/common", "/shared", "/util", "/utils", "/include", "/types", "/core"},
	}
	javaFoundationTokens = []string{".model", ".entity", ".domain", ".common", ".util", ".config", ".mapper", ".dao", ".repository", ".dto", ".vo"}
)

func hasAnySuffix(s string, suffixes []string) bool {
	for _, suf := range suffixes {
		if strings.HasSuffix(s, suf) || s == strings.TrimPrefix(suf, "/") {
			return true
		}
	}
	return false
}

func isAssemblyMod(mod, l string) bool {
	low := strings.ToLower(mod)
	if assemblyExacts[l][low] || hasAnySuffix(low, assemblySuffixes[l]) {
		return true
	}
	return ((l == "go" || l == "rust") && strings.HasPrefix(low, "cmd/")) ||
		(l == "java" && strings.Contains(low, ".controller"))
}

func isFoundationMod(mod, l string) bool {
	low := strings.ToLower(mod)
	if l == "java" {
		for _, tok := range javaFoundationTokens {
			if strings.Contains(low, tok) {
				return true
			}
		}
		return false
	}
	if l == "cpp" && (strings.HasPrefix(low, "common/") || strings.HasPrefix(low, "include/") ||
		strings.Contains(low, "/common/") || strings.Contains(low, "/include/")) {
		return true
	}
	return hasAnySuffix(low, foundationSuffixes[l])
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
		candidates = append(candidates, stem+".ts", stem+".tsx", stem+".mts", stem+".cts", stem+".vue", stem+".ets")
	case "":
		candidates = append(candidates,
			base+".ts", base+".tsx", base+".vue", base+".ets", base+".js", base+".jsx", base+".mts", base+".cts",
			base+"/index.ts", base+"/index.tsx", base+"/index.vue", base+"/index.ets", base+"/index.js", base+"/index.jsx",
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

// importIndex holds pre-indexed module/file lookups shared by BuildSnapshot and CollectFileImportEdges.
type importIndex struct {
	goMods    map[string]bool
	javaMods  map[string]bool
	tsFiles   map[string]*lang.FileIR
	pyFiles   map[string]*lang.FileIR
	rustMods  map[string]bool
	swiftMods map[string]bool
	cppFiles  map[string]*lang.FileIR
	cppByBase map[string][]string
}

func buildImportIndex(files map[string]*lang.FileIR) *importIndex {
	idx := &importIndex{
		goMods:    map[string]bool{},
		javaMods:  map[string]bool{},
		tsFiles:   map[string]*lang.FileIR{},
		pyFiles:   map[string]*lang.FileIR{},
		rustMods:  map[string]bool{},
		swiftMods: map[string]bool{},
		cppFiles:  map[string]*lang.FileIR{},
		cppByBase: map[string][]string{},
	}
	for _, ir := range files {
		if ir == nil {
			continue
		}
		switch canonicalLang(ir.Lang) {
		case "go":
			if !ir.IsTest {
				idx.goMods[ir.Module] = true
			}
		case "java":
			if !ir.IsTest {
				idx.javaMods[ir.Module] = true
			}
		case "ts":
			idx.tsFiles[ir.Path] = ir
		case "python":
			idx.pyFiles[ir.Path] = ir
		case "rust":
			if !ir.IsTest {
				idx.rustMods[ir.Module] = true
			}
		case "swift":
			if !ir.IsTest {
				idx.swiftMods[ir.Module] = true
			}
		case "cpp":
			idx.cppFiles[ir.Path] = ir
			base := path.Base(ir.Path)
			idx.cppByBase[base] = append(idx.cppByBase[base], ir.Path)
		}
	}
	for base := range idx.cppByBase {
		sort.Strings(idx.cppByBase[base])
	}
	return idx
}

func resolvePythonImport(fromFile, spec string, knownPy map[string]*lang.FileIR) string {
	if spec == "" {
		return ""
	}
	tryBase := func(base string) string {
		if base == "" || base == "." {
			return ""
		}
		for _, cand := range []string{base + ".py", base + "/__init__.py"} {
			if _, ok := knownPy[cand]; ok {
				return cand
			}
		}
		return ""
	}
	if strings.HasPrefix(spec, ".") {
		dots := 0
		for dots < len(spec) && spec[dots] == '.' {
			dots++
		}
		dir := path.Dir(fromFile)
		for i := 1; i < dots && dir != "." && dir != "/"; i++ {
			dir = path.Dir(dir)
		}
		rest := strings.ReplaceAll(spec[dots:], ".", "/")
		base := dir
		if rest != "" {
			if base == "." {
				base = rest
			} else {
				base = path.Clean(path.Join(base, rest))
			}
		}
		return tryBase(base)
	}
	rel := strings.ReplaceAll(spec, ".", "/")
	if hit := tryBase(rel); hit != "" {
		return hit
	}
	// Try resolving relative to ancestor directories (supports monorepo sub-apps & src/ layouts).
	for dir := path.Dir(fromFile); dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
		if hit := tryBase(path.Clean(path.Join(dir, rel))); hit != "" {
			return hit
		}
	}
	return ""
}

func resolveRustImportMod(fromFile, spec string, knownRustMods map[string]bool) string {
	if spec == "" {
		return ""
	}
	parts := strings.Split(spec, "::")
	if len(parts) < 2 {
		return ""
	}
	crateSrc := "src"
	if idx := strings.Index(fromFile, "/src/"); idx >= 0 {
		crateSrc = fromFile[:idx+4]
	} else if !strings.HasPrefix(fromFile, "src/") {
		crateSrc = path.Dir(fromFile)
	}
	switch parts[0] {
	case "crate":
		cand := path.Clean(path.Join(crateSrc, parts[1]))
		if knownRustMods[cand] {
			return cand
		}
		if knownRustMods[crateSrc] {
			return crateSrc
		}
	case "super":
		parent := path.Dir(path.Dir(fromFile))
		if parent == "." || parent == "" {
			return ""
		}
		cand := path.Clean(path.Join(parent, parts[1]))
		if knownRustMods[cand] {
			return cand
		}
		if knownRustMods[parent] {
			return parent
		}
	}
	return ""
}

func resolveSwiftImportMod(spec string, knownSwiftMods map[string]bool) string {
	if spec == "" {
		return ""
	}
	if knownSwiftMods[spec] {
		return spec
	}
	suffix := "/" + spec
	for mod := range knownSwiftMods {
		if strings.HasSuffix(mod, suffix) {
			return mod
		}
	}
	return ""
}

func resolveCppImport(fromFile, spec string, cppFiles map[string]*lang.FileIR, cppByBase map[string][]string) string {
	if spec == "" || strings.HasPrefix(spec, "<") {
		return ""
	}
	cleanSpec := strings.TrimPrefix(path.Clean(strings.ReplaceAll(spec, "\\", "/")), "./")
	if cleanSpec == "" || cleanSpec == "." {
		return ""
	}
	// 1. Relative to the including file's directory.
	if cand := path.Clean(path.Join(path.Dir(fromFile), cleanSpec)); cppFiles[cand] != nil {
		return cand
	}
	// 2. Relative to repository root.
	if cppFiles[cleanSpec] != nil {
		return cleanSpec
	}
	// 3. Relative to ancestor directories (handles subproject include roots like `common/` or `csrc/`).
	for dir := path.Dir(fromFile); dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
		if cand := path.Clean(path.Join(dir, cleanSpec)); cppFiles[cand] != nil {
			return cand
		}
	}
	// 4. Unique repo-wide suffix match (e.g. `#include "a5kit/align.h"` -> `common/a5kit/align.h`).
	cands := cppByBase[path.Base(cleanSpec)]
	if len(cands) == 0 {
		return ""
	}
	suffix := "/" + cleanSpec
	var matches []string
	for _, c := range cands {
		if c == cleanSpec || strings.HasSuffix(c, suffix) {
			matches = append(matches, c)
		}
	}
	if len(matches) == 1 {
		return matches[0]
	}
	// Disambiguate multi-segment include paths by unique deepest shared directory prefix with fromFile.
	if len(matches) > 1 && strings.Contains(cleanSpec, "/") {
		bestDepth := -1
		best := ""
		tied := false
		for _, m := range matches {
			d := sharedDirDepth(fromFile, m)
			if d > bestDepth {
				bestDepth = d
				best = m
				tied = false
			} else if d == bestDepth {
				tied = true
			}
		}
		if bestDepth > 0 && !tied {
			return best
		}
	}
	return ""
}

func sharedDirDepth(a, b string) int {
	pa := strings.Split(path.Dir(a), "/")
	pb := strings.Split(path.Dir(b), "/")
	n := min(len(pa), len(pb))
	d := 0
	for i := 0; i < n && pa[i] == pb[i]; i++ {
		if pa[i] != "." && pa[i] != "" {
			d++
		}
	}
	return d
}

// CollectFileImportEdges resolves all supported language imports from already-parsed FileIRs.
func CollectFileImportEdges(files map[string]*lang.FileIR) []FileImportEdge {
	idx := buildImportIndex(files)
	paths := make([]string, 0, len(files))
	for p, ir := range files {
		if ir != nil {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)

	var edges []FileImportEdge
	for _, p := range paths {
		ir := files[p]
		for _, imp := range ir.Imports {
			edges = append(edges, resolveImport(ir, imp, idx))
		}
	}
	return edges
}

func resolveImport(ir *lang.FileIR, imp lang.ImportRef, idx *importIndex) FileImportEdge {
	e := FileImportEdge{FromFile: ir.Path, FromMod: ir.Module, Lang: ir.Lang, RawImport: imp.Spec, Line: imp.Line, IsTest: ir.IsTest}
	switch canonicalLang(e.Lang) {
	case "go":
		e.ToMod = resolveGoImportMod(imp.Spec, idx.goMods)
	case "ts":
		if target := resolveTSImport(ir.Path, imp.Spec, idx.tsFiles); target != "" && target != ir.Path {
			e.ToFile, e.ToMod = target, idx.tsFiles[target].Module
		}
	case "java":
		pkg := imp.Spec
		if i := strings.LastIndex(pkg, "."); i > 0 {
			pkg = pkg[:i]
		}
		pkg = strings.TrimSuffix(pkg, ".impl")
		if idx.javaMods[pkg] {
			e.ToMod = pkg
		}
	case "python":
		if target := resolvePythonImport(ir.Path, imp.Spec, idx.pyFiles); target != "" && target != ir.Path {
			e.ToFile, e.ToMod = target, idx.pyFiles[target].Module
		}
	case "rust":
		e.ToMod = resolveRustImportMod(ir.Path, imp.Spec, idx.rustMods)
	case "swift":
		e.ToMod = resolveSwiftImportMod(imp.Spec, idx.swiftMods)
	case "cpp":
		if target := resolveCppImport(ir.Path, imp.Spec, idx.cppFiles, idx.cppByBase); target != "" && target != ir.Path {
			e.ToFile, e.ToMod = target, idx.cppFiles[target].Module
		}
	}
	return e
}
