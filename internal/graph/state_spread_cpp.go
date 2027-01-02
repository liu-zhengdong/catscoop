package graph

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

type cppTypeKey struct {
	declFile string
	name     string
}

type cppSpreadIndex struct {
	byPath      map[string]*lang.FileIR
	dirFiles    map[string][]*lang.FileIR
	incHeaders  map[string][]string
	fileStructs map[string]map[string]map[string]declMeta
	fileGlobals map[string]map[string]declMeta
	dirHdrType  map[string]map[string]string
	stateful    map[cppTypeKey]bool
}

var (
	cppKindPriority = map[string]int{"dep": 1, "mut": 2, "sync": 3, "lock": 4}
	cppHdrExts      = map[string]bool{".h": true, ".hh": true, ".hpp": true, ".hxx": true, ".cuh": true}
)

func analyzeCppStateSpread(cppFiles []*lang.FileIR, impIdx *importIndex) ([]SharedStateItem, []HostSpanItem) {
	if len(cppFiles) == 0 {
		return nil, nil
	}
	slices.SortFunc(cppFiles, func(a, b *lang.FileIR) int { return cmp.Compare(a.Path, b.Path) })
	idx := buildCppSpreadIndex(cppFiles, impIdx)

	stateMap := map[string]*stateAcc{}
	touchState := func(scopeKey, pkg, module, owner, symbol, kind, declFile, filePath string, write bool) {
		acc := stateMap[scopeKey]
		if acc == nil {
			acc = &stateAcc{
				pkg: pkg, module: module, lang: "cpp", owner: owner,
				symbol: symbol, kind: kind, declFile: declFile,
				files: map[string]bool{}, writers: map[string]bool{},
			}
			stateMap[scopeKey] = acc
		} else if cppKindPriority[kind] > cppKindPriority[acc.kind] {
			acc.kind = kind
		}
		acc.files[filePath] = true
		if write {
			acc.writers[filePath] = true
		}
	}

	hostMap := map[string]*hostAcc{}
	for _, ir := range cppFiles {
		if ir.StateScope == nil {
			continue
		}
		for _, h := range ir.StateScope.Hosts {
			tk, ok := idx.resolveType(ir.Path, h.Type)
			if !ok {
				continue
			}
			hKey := tk.declFile + "::" + tk.name
			acc := hostMap[hKey]
			if acc == nil {
				acc = &hostAcc{
					pkg: pkgDirOf(tk.declFile), module: idx.moduleOf(tk.declFile), lang: "cpp", typ: tk.name,
					declFile: tk.declFile, files: map[string]bool{}, ptrFiles: map[string]bool{},
				}
				hostMap[hKey] = acc
			}
			acc.files[ir.Path] = true
			if h.PtrMethods > 0 {
				acc.ptrFiles[ir.Path] = true
			}
			acc.methods += h.Methods
		}
		for _, ref := range ir.StateScope.Refs {
			idx.applyRef(ir, ref, touchState)
		}
	}

	return finalizeStructSpread(
		stateMap, hostMap,
		func(declFile, owner string) bool { return idx.isStateful(cppTypeKey{declFile: declFile, name: owner}, 0) },
		func(acc *stateAcc) string { return acc.pkg + "::" + acc.symbol },
		func(acc *hostAcc) string { return acc.pkg + "::" + acc.typ },
	)
}

func buildCppSpreadIndex(cppFiles []*lang.FileIR, impIdx *importIndex) *cppSpreadIndex {
	idx := &cppSpreadIndex{
		byPath:      make(map[string]*lang.FileIR, len(cppFiles)),
		dirFiles:    map[string][]*lang.FileIR{},
		incHeaders:  make(map[string][]string, len(cppFiles)),
		fileStructs: map[string]map[string]map[string]declMeta{},
		fileGlobals: map[string]map[string]declMeta{},
		dirHdrType:  map[string]map[string]string{},
		stateful:    map[cppTypeKey]bool{},
	}
	for _, ir := range cppFiles {
		idx.byPath[ir.Path] = ir
		dir := pkgDirOf(ir.Path)
		idx.dirFiles[dir] = append(idx.dirFiles[dir], ir)
		idx.indexFileDecls(ir, dir)
	}
	for _, ir := range cppFiles {
		idx.incHeaders[ir.Path] = collectCppIncludeClosure(ir.Path, idx.byPath, impIdx)
	}
	return idx
}

func (idx *cppSpreadIndex) indexFileDecls(ir *lang.FileIR, dir string) {
	if ir.StateScope == nil {
		return
	}
	isHdr := cppHdrExts[strings.ToLower(path.Ext(ir.Path))]
	for _, d := range ir.StateScope.Decls {
		meta := declMeta{kind: d.Kind, declFile: ir.Path}
		if d.Owner == "" {
			putDeclIfAbsent(ensureDeclMap(idx.fileGlobals, ir.Path), d.Name, meta)
			continue
		}
		if idx.fileStructs[ir.Path] == nil {
			idx.fileStructs[ir.Path] = map[string]map[string]declMeta{}
		}
		putDeclIfAbsent(ensureDeclMap(idx.fileStructs[ir.Path], d.Owner), d.Name, meta)
		// Under C++ ODR, only header definitions can be shared across sibling TUs without #include;
		// two .cpp files defining same-named classes in separate TUs remain distinct types.
		if isHdr {
			hdrs := idx.dirHdrType[dir]
			if hdrs == nil {
				hdrs = map[string]string{}
				idx.dirHdrType[dir] = hdrs
			}
			if hdrs[d.Owner] == "" {
				hdrs[d.Owner] = ir.Path
			}
		}
	}
}

func ensureDeclMap(m map[string]map[string]declMeta, key string) map[string]declMeta {
	sub := m[key]
	if sub == nil {
		sub = map[string]declMeta{}
		m[key] = sub
	}
	return sub
}

func putDeclIfAbsent(m map[string]declMeta, name string, meta declMeta) {
	if _, exists := m[name]; !exists {
		m[name] = meta
	}
}

func collectCppIncludeClosure(start string, byPath map[string]*lang.FileIR, impIdx *importIndex) []string {
	seen := map[string]bool{start: true}
	var hdrs []string
	for queue := []string{start}; len(queue) > 0; queue = queue[1:] {
		cur := queue[0]
		curIR := byPath[cur]
		for i := 0; curIR != nil && i < len(curIR.Imports); i++ {
			dst := resolveCppImport(cur, curIR.Imports[i].Spec, impIdx.cppFiles, impIdx.cppByBase)
			if dst != "" && !seen[dst] {
				seen[dst] = true
				hdrs = append(hdrs, dst)
				queue = append(queue, dst)
			}
		}
	}
	return hdrs
}

func (idx *cppSpreadIndex) resolveType(fromFile, typeName string) (cppTypeKey, bool) {
	for _, f := range append([]string{fromFile}, idx.incHeaders[fromFile]...) {
		if idx.fileStructs[f][typeName] != nil {
			return cppTypeKey{declFile: f, name: typeName}, true
		}
	}
	if df := idx.dirHdrType[pkgDirOf(fromFile)][typeName]; df != "" {
		return cppTypeKey{declFile: df, name: typeName}, true
	}
	return cppTypeKey{}, false
}

func (idx *cppSpreadIndex) resolveGlobal(fromFile, varName string) (pkg, module string, meta declMeta, ok bool) {
	cands := make([]string, 0, len(idx.incHeaders[fromFile])+1+len(idx.dirFiles[pkgDirOf(fromFile)]))
	cands = append(cands, idx.incHeaders[fromFile]...)
	cands = append(cands, fromFile)
	for _, sib := range idx.dirFiles[pkgDirOf(fromFile)] {
		cands = append(cands, sib.Path)
	}
	for _, f := range cands {
		if m, exists := idx.fileGlobals[f][varName]; exists {
			return pkgDirOf(f), idx.moduleOf(f), m, true
		}
	}
	return "", "", declMeta{}, false
}

func (idx *cppSpreadIndex) moduleOf(p string) string {
	if ir := idx.byPath[p]; ir != nil && ir.Module != "" {
		return ir.Module
	}
	return pkgDirOf(p)
}

func (idx *cppSpreadIndex) isStateful(tk cppTypeKey, depth int) bool {
	if v, ok := idx.stateful[tk]; ok || depth > 2 {
		return v
	}
	for _, meta := range idx.fileStructs[tk.declFile][tk.name] {
		subT, isSub := strings.CutPrefix(meta.kind, "sub:")
		subKey, ok := idx.resolveType(tk.declFile, subT)
		if meta.kind == "lock" || meta.kind == "sync" || (isSub && ok && subKey != tk && idx.isStateful(subKey, depth+1)) {
			idx.stateful[tk] = true
			return true
		}
	}
	idx.stateful[tk] = false
	return false
}

func (idx *cppSpreadIndex) resolveFieldPath(fromFile string, parts []string) (scopeKey, pkg, module, owner, symbol, kind, declFile string, ok bool) {
	curKey, found := idx.resolveType(fromFile, parts[0])
	if !found {
		return "", "", "", "", "", "", "", false
	}
	rootDecl, rootOwner, segs := curKey.declFile, curKey.name, []string{curKey.name}
	for i := 1; i < len(parts); i++ {
		meta, exists := idx.fileStructs[curKey.declFile][curKey.name][parts[i]]
		if !exists {
			return "", "", "", "", "", "", "", false
		}
		if i < len(parts)-1 {
			prefixKind, target, hasRel := strings.Cut(meta.kind, ":")
			if hasRel && (prefixKind == "ptr" || prefixKind == "sub") {
				if nextKey, ok2 := idx.resolveType(curKey.declFile, target); ok2 {
					curKey = nextKey
					if prefixKind == "ptr" {
						rootDecl, rootOwner, segs = nextKey.declFile, nextKey.name, []string{nextKey.name}
					} else {
						segs = append(segs, parts[i])
					}
					continue
				}
			}
		}
		sym := strings.Join(append(segs, parts[i]), ".")
		return rootDecl + "::" + sym, pkgDirOf(rootDecl), idx.moduleOf(rootDecl), rootOwner, sym, meta.kind, rootDecl, true
	}
	return "", "", "", "", "", "", "", false
}

func (idx *cppSpreadIndex) applyRef(ir *lang.FileIR, ref lang.StateRef, touch func(scopeKey, pkg, module, owner, symbol, kind, declFile, filePath string, write bool)) {
	var fieldParts []string
	var globalCand string
	if hostType, rest, isBare := strings.Cut(ref.Target, "::"); isBare {
		fieldParts = append([]string{hostType}, strings.Split(rest, ".")...)
		globalCand, _, _ = strings.Cut(rest, ".")
	} else if strings.Contains(ref.Target, ".") {
		fieldParts = strings.Split(ref.Target, ".")
	} else {
		globalCand = ref.Target
	}
	if len(fieldParts) >= 2 {
		if sk, pkg, mod, owner, sym, kind, df, ok := idx.resolveFieldPath(ir.Path, fieldParts); ok {
			touch(sk, pkg, mod, owner, sym, kind, df, ir.Path, ref.Write)
			return
		}
	}
	if globalCand != "" {
		if pkg, mod, meta, ok := idx.resolveGlobal(ir.Path, globalCand); ok {
			touch(pkg+"::"+globalCand, pkg, mod, "", globalCand, meta.kind, meta.declFile, ir.Path, ref.Write)
		}
	}
}
