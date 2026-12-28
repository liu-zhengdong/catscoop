package java

import (
	"fmt"
	"path"
	"strings"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
	gtsjava "github.com/odvcencio/gotreesitter/grammars/java"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	initOnce sync.Once
	javaPool *gts.ParserPool
)

func getPool() *gts.ParserPool {
	initOnce.Do(func() {
		javaPool = gts.NewParserPool(gtsjava.Language())
	})
	return javaPool
}

var (
	branchNodes = map[string]bool{
		"if_statement": true, "for_statement": true, "enhanced_for_statement": true,
		"while_statement": true, "do_statement": true, "switch_expression": true,
		"switch_block_statement_group": true, "switch_rule": true, "catch_clause": true,
		"ternary_expression": true,
	}
	loopNodes = map[string]bool{
		"for_statement": true, "enhanced_for_statement": true,
		"while_statement": true, "do_statement": true,
	}
	routeAnnos = map[string]string{
		"RequestMapping": "ANY",
		"GetMapping":     "GET",
		"PostMapping":    "POST",
		"PutMapping":     "PUT",
		"DeleteMapping":  "DELETE",
		"PatchMapping":   "PATCH",
	}
	daoSuffixes       = []string{"Mapper", "Repository", "Dao", "DAO"}
	externalPkgPrefix = []string{"java.", "javax.", "jakarta.", "org.springframework.", "org.slf4j.", "org.apache.", "com.fasterxml.", "lombok.", "io.swagger.", "cn.hutool."}
)

func isExternalJavaImport(imp string) bool {
	for _, p := range externalPkgPrefix {
		if strings.HasPrefix(imp, p) {
			return true
		}
	}
	return false
}

func isDAOReceiver(name string) bool {
	for _, suf := range daoSuffixes {
		if strings.HasSuffix(name, suf) && len(name) > len(suf) {
			return true
		}
	}
	return false
}

// ModuleFromPackage normalizes Java package names to concise architectural modules
// (e.g. "com.macro.mall.service.impl" -> "com.macro.mall.service", falling back to path dir).
func ModuleFromPackage(pkg, relPath string) string {
	if pkg == "" {
		dir := path.Dir(relPath)
		if dir == "." || dir == "" {
			return "root"
		}
		return dir
	}
	// Group `.impl` subpackages into their owning service/domain package to keep topology clear.
	if strings.HasSuffix(pkg, ".impl") {
		return strings.TrimSuffix(pkg, ".impl")
	}
	return pkg
}

func firstStringLit(n *gts.Node, l *gts.Language, src []byte) string {
	if n == nil {
		return ""
	}
	if n.Type(l) == "string_literal" {
		return strings.Trim(n.Text(src), `"`)
	}
	for i := 0; i < n.ChildCount(); i++ {
		if s := firstStringLit(n.Child(i), l, src); s != "" {
			return s
		}
	}
	return ""
}

func Analyze(relPath string, src []byte, isTest bool) lang.FileIR {
	ir := lang.FileIR{
		Path:   relPath,
		Lang:   "java",
		Module: ModuleFromPackage("", relPath),
		IsTest: isTest,
		LOC:    lang.CountLOC(src),
		Bytes:  len(src),
	}
	ir.DebtMarkers, ir.TestSkips = lang.CountDebtMarkers(src, isTest)
	if !isTest {
		ir.Dup = lang.ExtractDupFingerprint(src)
	}

	pp := getPool()
	l := pp.Language()
	tree, err := pp.ParseStrict(src)
	if err != nil {
		ir.ParseError = err.Error()
		return ir
	}
	defer tree.Release()

	root := tree.RootNode()
	if root == nil {
		return ir
	}
	if root.HasError() {
		ir.ParseError = "syntax error in AST"
	}

	allowed := lang.AllowLines(src)
	var imports []string
	pkgName := ""
	isController := false
	classRoutePrefix := ""
	seenRef := map[string]bool{}

	var countSubBranches func(n *gts.Node) int
	countSubBranches = func(n *gts.Node) int {
		if n == nil {
			return 0
		}
		c := 0
		if branchNodes[n.Type(l)] {
			c = 1
		}
		for i := 0; i < n.ChildCount(); i++ {
			c += countSubBranches(n.Child(i))
		}
		return c
	}

	var walk func(n *gts.Node, loopDepth int, inInterface bool, curClass string)
	walk = func(n *gts.Node, loopDepth int, inInterface bool, curClass string) {
		if n == nil {
			return
		}
		t := n.Type(l)
		if branchNodes[t] {
			ir.Branches++
		}
		switch t {
		case "package_declaration":
			for i := 0; i < n.NamedChildCount(); i++ {
				c := n.NamedChild(i)
				if c.Type(l) == "scoped_identifier" || c.Type(l) == "identifier" {
					pkgName = c.Text(src)
					ir.Package = pkgName
					ir.Module = ModuleFromPackage(pkgName, relPath)
					if strings.Contains(strings.ToLower(pkgName), ".controller") {
						isController = true
					}
				}
			}
		case "import_declaration":
			txt := strings.TrimSpace(n.Text(src))
			txt = strings.TrimPrefix(txt, "import ")
			txt = strings.TrimPrefix(txt, "static ")
			txt = strings.TrimSuffix(txt, ";")
			txt = strings.TrimSpace(txt)
			if txt != "" {
				imports = append(imports, txt)
				ir.Imports = append(ir.Imports, lang.ImportRef{Spec: txt, Runtime: true})
			}
		case "type_identifier":
			name := n.Text(src)
			if len(name) > 1 && !seenRef[name] {
				seenRef[name] = true
				ir.RefSymbols = append(ir.RefSymbols, name)
			}
		case "interface_declaration":
			if nn := n.ChildByFieldName("name", l); nn != nil {
				ir.TopSymbols = append(ir.TopSymbols, nn.Text(src))
			}
			for i := 0; i < n.ChildCount(); i++ {
				walk(n.Child(i), loopDepth, true, curClass)
			}
			return
		case "enum_declaration", "record_declaration":
			if nn := n.ChildByFieldName("name", l); nn != nil {
				ir.TopSymbols = append(ir.TopSymbols, nn.Text(src))
			}
		case "class_declaration":
			clsName := ""
			if nn := n.ChildByFieldName("name", l); nn != nil {
				clsName = nn.Text(src)
				ir.TopSymbols = append(ir.TopSymbols, clsName)
			}
			localPrefix := ""
			for i := 0; i < n.ChildCount(); i++ {
				c := n.Child(i)
				if c.Type(l) == "modifiers" {
					for j := 0; j < c.NamedChildCount(); j++ {
						mc := c.NamedChild(j)
						if mc.Type(l) == "marker_annotation" || mc.Type(l) == "annotation" {
							an := ""
							if anNode := mc.ChildByFieldName("name", l); anNode != nil {
								an = anNode.Text(src)
								if idx := strings.LastIndex(an, "."); idx >= 0 {
									an = an[idx+1:]
								}
							}
							if an == "Controller" || an == "RestController" {
								isController = true
							}
							if an == "RequestMapping" {
								localPrefix = firstStringLit(mc, l, src)
							}
							if an == "Table" || an == "Entity" {
								tbl := firstStringLit(mc, l, src)
								if tbl == "" {
									tbl = clsName
								}
								if tbl != "" {
									ir.Tables = append(ir.Tables, tbl)
								}
							}
						}
					}
				}
			}
			if body := n.ChildByFieldName("body", l); body != nil {
				fields := 0
				for i := 0; i < body.NamedChildCount(); i++ {
					if body.NamedChild(i).Type(l) == "field_declaration" {
						fields++
					}
				}
				if fields >= 20 {
					ir.ClassFields = append(ir.ClassFields, lang.ClassInfo{
						Name: clsName, Fields: fields, Line: int(n.StartPoint().Row) + 1,
					})
				}
				if !isTest && fields >= 30 && !lang.IsAllowedLine(allowed, int(n.StartPoint().Row)+1) {
					ir.Findings = append(ir.Findings, lang.Finding{
						Rule:     "java/wide-class",
						Severity: lang.SeverityWarn,
						Lang:     "java",
						File:     relPath,
						Line:     int(n.StartPoint().Row) + 1,
						Symbol:   clsName,
						Detail:   fmt.Sprintf("类 %s 含 %d 个字段（≥30），疑似超宽实体或 God DTO", clsName, fields),
					})
				}
			}
			prevPrefix := classRoutePrefix
			if localPrefix != "" {
				classRoutePrefix = localPrefix
			}
			for i := 0; i < n.ChildCount(); i++ {
				walk(n.Child(i), loopDepth, false, clsName)
			}
			classRoutePrefix = prevPrefix
			return
		case "method_declaration":
			startLn := int(n.StartPoint().Row) + 1
			endLn := int(n.EndPoint().Row) + 1
			mLOC := endLn - startLn + 1
			mName := ""
			if nn := n.ChildByFieldName("name", l); nn != nil {
				mName = nn.Text(src)
			}
			display := mName
			if curClass != "" {
				display = curClass + "." + mName
			}
			if !isTest && mLOC >= lang.MinTrackedFuncLOC {
				body := n.ChildByFieldName("body", l)
				ir.Functions = append(ir.Functions, lang.FuncInfo{
					Name: mName, DisplayName: display, Line: startLn, EndLine: endLn, LOC: mLOC, Branches: countSubBranches(body),
				})
			}
			// Inspect method annotations: routes & @Transactional
			hasTx := false
			hasPublic := false
			txRollback := false
			for i := 0; i < n.ChildCount(); i++ {
				c := n.Child(i)
				if c.Type(l) != "modifiers" {
					continue
				}
				for j := 0; j < c.ChildCount(); j++ {
					if c.Child(j).Text(src) == "public" {
						hasPublic = true
					}
				}
				for j := 0; j < c.NamedChildCount(); j++ {
					mc := c.NamedChild(j)
					if mc.Type(l) != "marker_annotation" && mc.Type(l) != "annotation" {
						continue
					}
					an := ""
					if anNode := mc.ChildByFieldName("name", l); anNode != nil {
						an = anNode.Text(src)
						if idx := strings.LastIndex(an, "."); idx >= 0 {
							an = an[idx+1:]
						}
					}
					if an == "Test" || an == "ParameterizedTest" || an == "RepeatedTest" {
						ir.TestCases++
					}
					if method, ok := routeAnnos[an]; ok && !isTest {
						sub := firstStringLit(mc, l, src)
						full := strings.TrimRight(classRoutePrefix, "/") + "/" + strings.TrimLeft(sub, "/")
						if full == "/" && classRoutePrefix == "" && sub == "" {
							full = "/" + mName
						}
						ir.Routes = append(ir.Routes, method+" "+full)
					}
					if an == "Transactional" {
						hasTx = true
						if strings.Contains(mc.Text(src), "rollbackFor") {
							txRollback = true
						}
					}
				}
			}
			// Only inspect @Transactional on concrete class methods in production code (never interfaces/tests!).
			if hasTx && !inInterface && !isTest && !lang.IsAllowedLine(allowed, startLn) {
				if !hasPublic {
					ir.Findings = append(ir.Findings, lang.Finding{
						Rule:     "java/tx-non-public",
						Severity: lang.SeverityHard,
						Lang:     "java",
						File:     relPath,
						Line:     startLn,
						Symbol:   display,
						Detail:   fmt.Sprintf("@Transactional 标在非 public 方法 %s() 上，Spring AOP 代理将静默失效", display),
					})
				} else if !txRollback {
					ir.Findings = append(ir.Findings, lang.Finding{
						Rule:     "java/tx-no-rollback",
						Severity: lang.SeverityWarn,
						Lang:     "java",
						File:     relPath,
						Line:     startLn,
						Symbol:   display,
						Detail:   fmt.Sprintf("@Transactional 未显式声明 rollbackFor（受检异常不会自动回滚）"),
					})
				}
			}
		case "catch_clause":
			if !isTest {
				body := n.ChildByFieldName("body", l)
				if body != nil && body.NamedChildCount() == 0 && !lang.IsAllowedLine(allowed, int(n.StartPoint().Row)+1) {
					ir.Findings = append(ir.Findings, lang.Finding{
						Rule:     "java/empty-catch",
						Severity: lang.SeverityWarn,
						Lang:     "java",
						File:     relPath,
						Line:     int(n.StartPoint().Row) + 1,
						Symbol:   curClass,
						Detail:   "空 catch 块静默吞掉异常，易掩盖线上故障",
					})
				}
			}
		case "method_invocation":
			if !isTest && loopDepth > 0 {
				obj := n.ChildByFieldName("object", l)
				meth := n.ChildByFieldName("name", l)
				if obj != nil && meth != nil {
					recv := obj.Text(src)
					if idx := strings.LastIndex(recv, "."); idx >= 0 {
						recv = recv[idx+1:]
					}
					ln := int(n.StartPoint().Row) + 1
					if isDAOReceiver(recv) && !lang.IsAllowedLine(allowed, ln) {
						ir.Findings = append(ir.Findings, lang.Finding{
							Rule:     "java/loop-dao-call",
							Severity: lang.SeverityHard,
							Lang:     "java",
							File:     relPath,
							Line:     ln,
							Symbol:   recv + "." + meth.Text(src),
							Detail:   fmt.Sprintf("循环内调用 %s.%s()（N+1 数据库读写放大风险，建议改用批量操作）", recv, meth.Text(src)),
						})
					}
				}
			}
		}

		nextDepth := loopDepth
		if loopNodes[t] {
			nextDepth++
		}
		for i := 0; i < n.ChildCount(); i++ {
			walk(n.Child(i), nextDepth, inInterface, curClass)
		}
	}
	walk(root, 0, false, "")

	if isController && !isTest && !lang.IsAllowedLine(allowed, 1) {
		for _, imp := range imports {
			if isExternalJavaImport(imp) {
				continue
			}
			low := strings.ToLower(imp)
			if strings.Contains(low, ".mapper.") || strings.Contains(low, ".dao.") || strings.Contains(low, ".repository.") {
				ir.Findings = append(ir.Findings, lang.Finding{
					Rule:     "java/controller-direct-dao",
					Severity: lang.SeverityHard,
					Lang:     "java",
					File:     relPath,
					Line:     1,
					Symbol:   path.Base(relPath),
					Detail:   fmt.Sprintf("Controller 直接依赖持久层 %s，越过 Service 分层边界", imp),
				})
			}
		}
	}

	return ir
}
