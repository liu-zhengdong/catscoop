package graph

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

// SharedStateItem describes a single mutable state field or exported mutable binding
// touched across multiple non-test files inside the same package/module boundary.
type SharedStateItem struct {
	Key        string `json:"key"`    // "<pkg>::<symbol>"
	Pkg        string `json:"pkg"`    // package/directory or defining module file
	Module     string `json:"module"` // logical module bucket
	Lang       string `json:"lang"`
	Symbol     string `json:"symbol"` // e.g. "Engine.mu" / "Server.remoteState.groups"
	Kind       string `json:"kind"`   // "lock" | "mut" | "dep-mut"
	DeclFile   string `json:"declFile"`
	Files      int    `json:"files"`      // distinct non-test files touching this state
	WriteFiles int    `json:"writeFiles"` // distinct non-test files mutating/locking it
	Spread     int    `json:"spread"`     // max(0, Files-3) + 2*max(0, WriteFiles-2)
}

// HostSpanItem describes a single receiver type whose methods span multiple non-test files.
type HostSpanItem struct {
	Key      string `json:"key"` // "<pkg>::<type>"
	Pkg      string `json:"pkg"`
	Module   string `json:"module"`
	Lang     string `json:"lang"`
	Type     string `json:"type"`
	DeclFile string `json:"declFile"`
	Files    int    `json:"files"`
	Methods  int    `json:"methods"`
}

// StateSpreadSummary aggregates cross-file mutable state sharing and host method spans.
type StateSpreadSummary struct {
	TotalSpread   int               `json:"totalSpread"`
	MaxStateFiles int               `json:"maxStateFiles"`
	MaxHostFiles  int               `json:"maxHostFiles"`
	SharedStates  []SharedStateItem `json:"sharedStates,omitempty"`
	HostSpans     []HostSpanItem    `json:"hostSpans,omitempty"`
}

// AnalyzeStateSpread computes intra-package mutable state spread and host receiver span
// across all non-test files in files.
func AnalyzeStateSpread(files map[string]*lang.FileIR) StateSpreadSummary {
	return analyzeStateSpread(files, buildImportIndex(files))
}

type declMeta struct {
	kind     string
	declFile string
}

type stateAcc struct {
	pkg      string
	module   string
	lang     string
	owner    string
	symbol   string
	kind     string
	declFile string
	files    map[string]bool
	writers  map[string]bool
}

type hostAcc struct {
	pkg      string
	module   string
	lang     string
	typ      string
	declFile string
	files    map[string]bool
	ptrFiles map[string]bool
	methods  int
}

type goPkgSchema struct {
	structDecls    map[string]map[string]declMeta
	structDeclFile map[string]string
	pkgVars        map[string]declMeta
	stateful       map[string]bool
	lockProxies    []lang.LockProxyDecl
}

func analyzeStateSpread(files map[string]*lang.FileIR, impIdx *importIndex) StateSpreadSummary {
	var sum StateSpreadSummary
	goPkgs := map[string][]*lang.FileIR{}
	var tsFiles []*lang.FileIR
	var pyFiles []*lang.FileIR
	var cppFiles []*lang.FileIR

	for _, ir := range files {
		if ir == nil || ir.IsTest {
			continue
		}
		switch canonicalLang(ir.Lang) {
		case "go":
			pkgDir := pkgDirOf(ir.Path)
			goPkgs[pkgDir] = append(goPkgs[pkgDir], ir)
		case "ts":
			tsFiles = append(tsFiles, ir)
		case "python":
			pyFiles = append(pyFiles, ir)
		case "cpp":
			cppFiles = append(cppFiles, ir)
		}
	}

	var states []SharedStateItem
	var hosts []HostSpanItem

	for _, pkgDir := range slices.Sorted(maps.Keys(goPkgs)) {
		pkgStates, pkgHosts := analyzeGoPackageSpread(pkgDir, goPkgs[pkgDir])
		states = append(states, pkgStates...)
		hosts = append(hosts, pkgHosts...)
	}
	states = append(states, analyzeImportStateSpread("ts", tsFiles, func(from, spec string) string {
		return resolveTSImport(from, spec, impIdx.tsFiles)
	})...)
	states = append(states, analyzeImportStateSpread("python", pyFiles, func(from, spec string) string {
		return resolvePythonImport(from, spec, impIdx.pyFiles)
	})...)
	cppStates, cppHosts := analyzeCppStateSpread(cppFiles, impIdx)
	states = append(states, cppStates...)
	hosts = append(hosts, cppHosts...)

	slices.SortFunc(states, func(a, b SharedStateItem) int {
		return cmp.Or(cmp.Compare(b.Spread, a.Spread), cmp.Compare(b.Files, a.Files), cmp.Compare(b.WriteFiles, a.WriteFiles), cmp.Compare(a.Key, b.Key))
	})
	slices.SortFunc(hosts, func(a, b HostSpanItem) int {
		return cmp.Or(cmp.Compare(b.Files, a.Files), cmp.Compare(b.Methods, a.Methods), cmp.Compare(a.Key, b.Key))
	})

	for _, st := range states {
		sum.TotalSpread += st.Spread
		sum.MaxStateFiles = max(sum.MaxStateFiles, st.Files)
	}
	for _, h := range hosts {
		sum.MaxHostFiles = max(sum.MaxHostFiles, h.Files)
	}
	sum.SharedStates = states
	sum.HostSpans = hosts
	return sum
}

func pkgDirOf(p string) string {
	d := path.Dir(p)
	if d == "." || d == "" {
		return "root"
	}
	return d
}

func buildGoPkgSchema(pkgFiles []*lang.FileIR) goPkgSchema {
	sc := goPkgSchema{
		structDecls:    map[string]map[string]declMeta{},
		structDeclFile: map[string]string{},
		pkgVars:        map[string]declMeta{},
		stateful:       map[string]bool{},
	}
	for _, ir := range pkgFiles {
		if ir.StateScope == nil {
			continue
		}
		sc.lockProxies = append(sc.lockProxies, ir.StateScope.LockProxies...)
		for _, d := range ir.StateScope.Decls {
			if d.Owner == "" {
				if _, exists := sc.pkgVars[d.Name]; !exists {
					sc.pkgVars[d.Name] = declMeta{kind: d.Kind, declFile: ir.Path}
				}
				continue
			}
			if sc.structDecls[d.Owner] == nil {
				sc.structDecls[d.Owner] = map[string]declMeta{}
				sc.structDeclFile[d.Owner] = ir.Path
			}
			if _, exists := sc.structDecls[d.Owner][d.Name]; !exists {
				sc.structDecls[d.Owner][d.Name] = declMeta{kind: d.Kind, declFile: ir.Path}
			}
		}
	}
	var isStateful func(string, int) bool
	isStateful = func(typeName string, depth int) bool {
		if v, ok := sc.stateful[typeName]; ok || depth > 2 {
			return v
		}
		for _, meta := range sc.structDecls[typeName] {
			subT, isSub := strings.CutPrefix(meta.kind, "sub:")
			if meta.kind == "lock" || meta.kind == "sync" || (isSub && subT != typeName && isStateful(subT, depth+1)) {
				sc.stateful[typeName] = true
				return true
			}
		}
		sc.stateful[typeName] = false
		return false
	}
	for owner := range sc.structDecls {
		isStateful(owner, 0)
	}
	return sc
}

func (sc goPkgSchema) walkStructPrefix(parts []string) (curType, prefix, leaf string, ok bool) {
	if len(parts) < 2 {
		return "", "", "", false
	}
	curType, prefix = parts[0], parts[0]
	for _, seg := range parts[1 : len(parts)-1] {
		kind := sc.structDecls[curType][seg].kind
		if target, isPtr := strings.CutPrefix(kind, "ptr:"); isPtr && sc.structDecls[target] != nil {
			curType, prefix = target, target
		} else if subT, isSub := strings.CutPrefix(kind, "sub:"); isSub && sc.structDecls[subT] != nil {
			curType, prefix = subT, prefix+"."+seg
		} else {
			return "", "", "", false
		}
	}
	return curType, prefix, parts[len(parts)-1], true
}

// resolveFieldPath resolves dotted selector paths ("Type.f1.f2"), redirecting ptr:<Target>
// references to the true owner (e.g. turnRunner.e.mu -> Engine.mu) while keeping value-embedded
// sub:<Sub> paths under their parent (e.g. Server.remoteState.groups).
func (sc goPkgSchema) resolveFieldPath(parts []string) (owner, symbol, kind, declFile string, ok bool) {
	curType, prefix, leaf, ok := sc.walkStructPrefix(parts)
	if !ok {
		return "", "", "", "", false
	}
	meta, exists := sc.structDecls[curType][leaf]
	if !exists {
		return "", "", "", "", false
	}
	rootOwner, _, _ := strings.Cut(prefix, ".")
	return rootOwner, prefix + "." + leaf, meta.kind, meta.declFile, true
}

// buildLockProxyMap computes the transitive lock set acquired around callbacks for
// every lock-wrapper method in a Go package (bounded to 3 hops).
func (sc goPkgSchema) buildLockProxyMap() map[string]map[string]bool {
	type proxyEdge struct{ src, recvType, prefix, target string }
	direct := map[string]map[string]bool{}
	var edges []proxyEdge
	for _, lp := range sc.lockProxies {
		set := direct[lp.Method]
		if set == nil {
			set = map[string]bool{}
			direct[lp.Method] = set
		}
		for _, lk := range lp.Locks {
			set[lk] = true
		}
		for _, fwd := range lp.Forwards {
			if recvType, prefix, targetMeth, ok := sc.walkStructPrefix(strings.Split(fwd, ".")); ok {
				edges = append(edges, proxyEdge{src: lp.Method, recvType: recvType, prefix: prefix, target: recvType + "." + targetMeth})
			}
		}
	}
	for range 3 {
		for _, e := range edges {
			for lk := range direct[e.target] {
				direct[e.src][remapLockPath(lk, e.recvType, e.prefix)] = true
			}
		}
	}
	return direct
}

func remapLockPath(lockPath, recvType, prefix string) string {
	return prefix + strings.TrimPrefix(lockPath, recvType)
}

func analyzeGoPackageSpread(pkgDir string, pkgFiles []*lang.FileIR) ([]SharedStateItem, []HostSpanItem) {
	slices.SortFunc(pkgFiles, func(a, b *lang.FileIR) int { return cmp.Compare(a.Path, b.Path) })
	sc := buildGoPkgSchema(pkgFiles)
	proxyLocks := sc.buildLockProxyMap()
	modName := cmp.Or(pkgFiles[0].Module, pkgDir)

	stateMap := map[string]*stateAcc{}
	touchState := func(owner, symbol, kind, declFile, filePath string, write bool) {
		acc := stateMap[symbol]
		if acc == nil {
			acc = &stateAcc{
				pkg: pkgDir, module: modName, lang: "go", owner: owner,
				symbol: symbol, kind: kind, declFile: declFile,
				files: map[string]bool{}, writers: map[string]bool{},
			}
			stateMap[symbol] = acc
		}
		acc.files[filePath] = true
		if write {
			acc.writers[filePath] = true
		}
	}

	hostMap := map[string]*hostAcc{}
	for _, ir := range pkgFiles {
		for _, sym := range ir.RefSymbols {
			if meta, ok := sc.pkgVars[sym]; ok {
				touchState("", sym, meta.kind, meta.declFile, ir.Path, false)
			}
		}
		if ir.StateScope == nil {
			continue
		}
		for _, h := range ir.StateScope.Hosts {
			acc := hostMap[h.Type]
			if acc == nil {
				acc = &hostAcc{pkg: pkgDir, module: modName, lang: "go", typ: h.Type, declFile: cmp.Or(sc.structDeclFile[h.Type], ir.Path), files: map[string]bool{}, ptrFiles: map[string]bool{}}
				hostMap[h.Type] = acc
			}
			acc.files[ir.Path] = true
			if h.PtrMethods > 0 {
				acc.ptrFiles[ir.Path] = true
			}
			acc.methods += h.Methods
		}
		for _, ref := range ir.StateScope.Refs {
			parts := strings.Split(ref.Target, ".")
			if meta, ok := sc.pkgVars[ref.Target]; len(parts) == 1 && ok {
				touchState("", parts[0], meta.kind, meta.declFile, ir.Path, ref.Write)
			} else if owner, symbol, kind, declFile, ok := sc.resolveFieldPath(parts); ok {
				touchState(owner, symbol, kind, declFile, ir.Path, ref.Write)
			}
		}
		for _, call := range ir.StateScope.ProxyCalls {
			if recvType, prefix, meth, ok := sc.walkStructPrefix(strings.Split(call, ".")); ok {
				for lk := range proxyLocks[recvType+"."+meth] {
					remapped := remapLockPath(lk, recvType, prefix)
					if owner, symbol, kind, declFile, ok := sc.resolveFieldPath(strings.Split(remapped, ".")); ok && kind == "lock" {
						touchState(owner, symbol, kind, declFile, ir.Path, true)
					}
				}
			}
		}
	}
	return finalizeStructSpread(stateMap, hostMap, func(_, owner string) bool { return sc.stateful[owner] }, func(acc *stateAcc) string { return acc.pkg + "::" + acc.symbol }, func(acc *hostAcc) string { return acc.pkg + "::" + acc.typ })
}

func finalizeStructSpread(stateMap map[string]*stateAcc, hostMap map[string]*hostAcc, isStateful func(declFile, owner string) bool, stateKey func(*stateAcc) string, hostKey func(*hostAcc) string) ([]SharedStateItem, []HostSpanItem) {
	var states []SharedStateItem
	for _, acc := range stateMap {
		nFiles, nWriters := len(acc.files), len(acc.writers)
		if nFiles < 2 {
			continue
		}
		if acc.owner != "" && !isStateful(acc.declFile, acc.owner) {
			host := hostMap[acc.owner]
			if host == nil {
				host = hostMap[acc.declFile+"::"+acc.owner]
			}
			if host == nil || len(host.ptrFiles) < 2 || nWriters < 2 {
				continue
			}
		}
		kind := normalizeStateKind(acc.kind, nWriters)
		if kind == "" {
			continue
		}
		states = append(states, SharedStateItem{
			Key: stateKey(acc), Pkg: acc.pkg, Module: acc.module, Lang: acc.lang,
			Symbol: acc.symbol, Kind: kind, DeclFile: acc.declFile,
			Files: nFiles, WriteFiles: nWriters, Spread: calcStateSpread(nFiles, nWriters),
		})
	}

	var hosts []HostSpanItem
	for _, acc := range hostMap {
		if len(acc.files) < 2 {
			continue
		}
		hosts = append(hosts, HostSpanItem{
			Key: hostKey(acc), Pkg: acc.pkg, Module: acc.module, Lang: acc.lang,
			Type: acc.typ, DeclFile: acc.declFile, Files: len(acc.files), Methods: acc.methods,
		})
	}
	return states, hosts
}

// calcStateSpread measures excess cognitive sprawl beyond healthy local cohesion
// (<=3 touching files and <=2 writing files incur zero sprawl tax).
func calcStateSpread(files, writeFiles int) int {
	return max(0, files-3) + 2*max(0, writeFiles-2)
}

var alwaysStateKinds = map[string]string{"lock": "lock", "sync": "mut"}

func normalizeStateKind(kind string, writers int) string {
	if norm := alwaysStateKinds[kind]; norm != "" {
		return norm
	}
	if writers == 0 {
		return ""
	}
	if kind == "mut" {
		return "mut"
	}
	return "dep-mut"
}

func analyzeImportStateSpread(langTag string, modFiles []*lang.FileIR, resolve func(from, spec string) string) []SharedStateItem {
	if len(modFiles) == 0 {
		return nil
	}
	slices.SortFunc(modFiles, func(a, b *lang.FileIR) int { return cmp.Compare(a.Path, b.Path) })

	type exportKey struct{ file, name string }
	exported := map[exportKey]*stateAcc{}

	for _, ir := range modFiles {
		if ir.StateScope == nil {
			continue
		}
		for _, d := range ir.StateScope.Decls {
			if d.Owner != "" || d.Kind == "" {
				continue
			}
			k := exportKey{file: ir.Path, name: d.Name}
			if exported[k] == nil {
				exported[k] = &stateAcc{
					pkg: ir.Path, module: ir.Module, lang: langTag,
					symbol: path.Base(ir.Path) + "." + d.Name, kind: d.Kind, declFile: ir.Path,
					files: map[string]bool{ir.Path: true}, writers: map[string]bool{},
				}
			}
		}
	}
	if len(exported) == 0 {
		return nil
	}

	for _, ir := range modFiles {
		if ir.StateScope == nil {
			continue
		}
		for _, ref := range ir.StateScope.Refs {
			spec, orig, ok := strings.Cut(ref.Target, "::")
			if !ok {
				// Same-file write marker (e.g. Python `global x` mutation inside declaring file).
				if ref.Write {
					if acc := exported[exportKey{file: ir.Path, name: ref.Target}]; acc != nil {
						acc.writers[ir.Path] = true
					}
				}
				continue
			}
			dst := resolve(ir.Path, spec)
			acc := exported[exportKey{file: dst, name: orig}]
			if dst == "" || dst == ir.Path || acc == nil {
				continue
			}
			acc.files[ir.Path] = true
			if ref.Write {
				acc.writers[ir.Path] = true
			}
		}
	}

	var out []SharedStateItem
	for _, acc := range exported {
		nFiles, nWriters := len(acc.files), len(acc.writers)
		if nFiles < 2 {
			continue
		}
		kind := normalizeStateKind(acc.kind, nWriters)
		if kind == "" {
			continue
		}
		name := strings.TrimPrefix(acc.symbol, path.Base(acc.declFile)+".")
		out = append(out, SharedStateItem{
			Key: acc.declFile + "::" + name, Pkg: acc.pkg, Module: acc.module, Lang: acc.lang,
			Symbol: acc.symbol, Kind: kind, DeclFile: acc.declFile,
			Files: nFiles, WriteFiles: nWriters, Spread: calcStateSpread(nFiles, nWriters),
		})
	}
	return out
}
