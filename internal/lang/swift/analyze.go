package swift

import (
	"fmt"
	"path"
	"strings"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
	gtsswift "github.com/odvcencio/gotreesitter/grammars/swift"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

var (
	initOnce  sync.Once
	swiftPool *gts.ParserPool
)

func getPool() *gts.ParserPool {
	initOnce.Do(func() {
		swiftPool = gts.NewParserPool(gtsswift.Language())
	})
	return swiftPool
}

var (
	branchNodes = map[string]bool{
		"if_statement":           true,
		"guard_statement":        true,
		"for_statement":          true,
		"while_statement":        true,
		"repeat_while_statement": true,
		"switch_statement":       true,
		"switch_entry":           true,
		"catch_block":            true,
		"ternary_expression":     true,
	}
	typeDeclNodes = map[string]bool{
		"class_declaration":    true,
		"protocol_declaration": true,
	}
)

// ModuleOf derives a logical Swift module bucket from directory layout.
func ModuleOf(relPath string) string {
	dir := path.Dir(relPath)
	if dir == "." || dir == "" {
		return "root"
	}
	return dir
}

type swiftWalker struct {
	ir      *lang.FileIR
	l       *gts.Language
	src     []byte
	relPath string
	isTest  bool
	allowed map[int]bool
	seenRef map[string]bool
	state   lang.StateSurface
}

func (w *swiftWalker) walk(n *gts.Node, curType string) {
	if n == nil {
		return
	}
	t := n.Type(w.l)
	if branchNodes[t] {
		w.ir.Branches++
	}
	switch t {
	case "import_declaration":
		w.collectImport(n)
		return
	case "class_declaration", "protocol_declaration":
		w.walkTypeDecl(n)
		return
	case "function_declaration", "init_declaration":
		w.inspectFunction(n, curType)
	case "catch_block":
		if !w.isTest {
			w.inspectCatch(n, curType)
		}
	case "try_expression":
		if !w.isTest {
			w.inspectForceTry(n, curType)
		}
	case "property_declaration":
		if !w.isTest {
			w.state.AddField(classifySwiftProperty(n.Text(w.src)))
		}
	case "call_expression":
		if !w.isTest && isSwiftAsyncTrigger(n.Text(w.src)) {
			w.state.AsyncEntries++
		}
	case "type_identifier":
		name := n.Text(w.src)
		if len(name) > 1 && !w.seenRef[name] {
			w.seenRef[name] = true
			w.ir.RefSymbols = append(w.ir.RefSymbols, name)
		}
	}
	for i := 0; i < n.ChildCount(); i++ {
		w.walk(n.Child(i), curType)
	}
}

func (w *swiftWalker) collectImport(n *gts.Node) {
	ln := int(n.StartPoint().Row) + 1
	for i := 0; i < n.NamedChildCount(); i++ {
		ch := n.NamedChild(i)
		if ch.Type(w.l) == "identifier" {
			if mod := strings.TrimSpace(ch.Text(w.src)); mod != "" {
				w.ir.Imports = append(w.ir.Imports, lang.ImportRef{Line: ln, Spec: mod, Runtime: true})
				if !w.isTest {
					_, rem := classifySwiftProperty(mod)
					w.state.AddField(false, rem)
				}
			}
			return
		}
	}
}

func (w *swiftWalker) walkTypeDecl(n *gts.Node) {
	typeName := ""
	if nn := n.ChildByFieldName("name", w.l); nn != nil {
		typeName = strings.TrimSpace(nn.Text(w.src))
	} else {
		for i := 0; i < n.NamedChildCount(); i++ {
			ch := n.NamedChild(i)
			if ch.Type(w.l) == "type_identifier" || ch.Type(w.l) == "user_type" {
				typeName = strings.TrimSpace(ch.Text(w.src))
				break
			}
		}
	}
	isExt := strings.HasPrefix(strings.TrimSpace(n.Text(w.src)), "extension ")
	if typeName != "" && !isExt {
		w.ir.TopSymbols = append(w.ir.TopSymbols, typeName)
	}
	if body := n.ChildByFieldName("body", w.l); body != nil {
		if !isExt && n.Type(w.l) == "class_declaration" {
			fields := countStoredProperties(body, w.l)
			ln := int(n.StartPoint().Row) + 1
			if fields >= 20 {
				w.ir.ClassFields = append(w.ir.ClassFields, lang.ClassInfo{
					Name: typeName, Fields: fields, Line: ln,
				})
			}
			if !w.isTest && fields >= 30 && !lang.IsAllowedLine(w.allowed, ln) {
				w.ir.Findings = append(w.ir.Findings, lang.Finding{
					Rule:     "swift/wide-type",
					Severity: lang.SeverityWarn,
					Lang:     "swift",
					File:     w.relPath,
					Line:     ln,
					Symbol:   typeName,
					Detail:   fmt.Sprintf("类型 %s 含 %d 个存储属性（≥30），疑似超宽视图控制器或 God Type", typeName, fields),
				})
			}
		}
		for i := 0; i < body.ChildCount(); i++ {
			w.walk(body.Child(i), typeName)
		}
		return
	}
	for i := 0; i < n.ChildCount(); i++ {
		w.walk(n.Child(i), typeName)
	}
}

func countStoredProperties(body *gts.Node, l *gts.Language) int {
	count := 0
	for i := 0; i < body.NamedChildCount(); i++ {
		ch := body.NamedChild(i)
		if ch.Type(l) != "property_declaration" {
			continue
		}
		computed := false
		for j := 0; j < ch.NamedChildCount(); j++ {
			if ch.NamedChild(j).Type(l) == "computed_property" {
				computed = true
				break
			}
		}
		if !computed {
			count++
		}
	}
	return count
}

func (w *swiftWalker) inspectFunction(n *gts.Node, curType string) {
	fnName := "init"
	if n.Type(w.l) == "function_declaration" {
		if nn := n.ChildByFieldName("name", w.l); nn != nil {
			fnName = strings.TrimSpace(nn.Text(w.src))
		} else {
			for i := 0; i < n.NamedChildCount(); i++ {
				if n.NamedChild(i).Type(w.l) == "simple_identifier" {
					fnName = strings.TrimSpace(n.NamedChild(i).Text(w.src))
					break
				}
			}
		}
	}
	if curType == "" && fnName != "" && fnName != "init" {
		w.ir.TopSymbols = append(w.ir.TopSymbols, fnName)
	}
	if w.isTest && (strings.HasPrefix(fnName, "test") || hasSwiftTestAttr(n, w.l, w.src)) {
		w.ir.TestCases++
	}
	startLn := int(n.StartPoint().Row) + 1
	endLn := int(n.EndPoint().Row) + 1
	fLOC := endLn - startLn + 1
	display := fnName
	if curType != "" {
		display = curType + "." + fnName
	}
	if !w.isTest {
		body := n.ChildByFieldName("body", w.l)
		w.ir.Functions = append(w.ir.Functions, lang.FuncInfo{
			Name: fnName, DisplayName: display, Line: startLn, EndLine: endLn, LOC: fLOC, Branches: lang.CountSubBranches(body, w.l, branchNodes),
		})
		lang.EmitFlagExplosion(w.ir, "swift", "swift/flag-explosion", w.relPath, display, startLn, countSwiftBoolParams(n, w.l, w.src), w.allowed)
	}
}

func hasSwiftTestAttr(n *gts.Node, l *gts.Language, src []byte) bool {
	for i := 0; i < n.NamedChildCount(); i++ {
		ch := n.NamedChild(i)
		if ch.Type(l) == "modifiers" && strings.Contains(ch.Text(src), "@Test") {
			return true
		}
	}
	return false
}

func (w *swiftWalker) inspectCatch(n *gts.Node, curType string) {
	ln := int(n.StartPoint().Row) + 1
	if lang.IsAllowedLine(w.allowed, ln) {
		return
	}
	if hasCatchStatements(n, w.l) {
		return
	}
	w.ir.Findings = append(w.ir.Findings, lang.Finding{
		Rule:     "swift/empty-catch",
		Severity: lang.SeverityWarn,
		Lang:     "swift",
		File:     w.relPath,
		Line:     ln,
		Symbol:   curType,
		Detail:   "空 catch 块静默吞掉异常，易掩盖线上故障",
	})
}

func hasCatchStatements(n *gts.Node, l *gts.Language) bool {
	for i := 0; i < n.NamedChildCount(); i++ {
		ch := n.NamedChild(i)
		ct := ch.Type(l)
		if ct == "statements" {
			for j := 0; j < ch.NamedChildCount(); j++ {
				st := ch.NamedChild(j).Type(l)
				if st != "comment" && st != "multiline_comment" {
					return true
				}
			}
			return false
		}
		if ct != "catch_keyword" && ct != "catch_pattern" && ct != "comment" && ct != "multiline_comment" {
			return true
		}
	}
	return false
}

func (w *swiftWalker) inspectForceTry(n *gts.Node, curType string) {
	txt := strings.TrimSpace(n.Text(w.src))
	if !strings.HasPrefix(txt, "try!") {
		return
	}
	ln := int(n.StartPoint().Row) + 1
	if lang.IsAllowedLine(w.allowed, ln) {
		return
	}
	w.ir.Findings = append(w.ir.Findings, lang.Finding{
		Rule:     "swift/force-try",
		Severity: lang.SeverityWarn,
		Lang:     "swift",
		File:     w.relPath,
		Line:     ln,
		Symbol:   curType,
		Detail:   "生产代码使用 try! 强制解包异常，失败将直接导致进程崩溃",
	})
}

// Analyze parses a Swift source file into canonical FileIR.
func Analyze(relPath string, src []byte, isTest bool) lang.FileIR {
	ir := lang.InitFileIR(relPath, "swift", ModuleOf(relPath), src, isTest)
	tree, err := getPool().Parse(src)
	if err != nil || tree == nil {
		if err != nil {
			ir.ParseError = err.Error()
		}
		return ir
	}
	defer tree.Release()

	w := &swiftWalker{ir: &ir, l: tree.Language(), src: src, relPath: relPath, isTest: isTest, allowed: lang.AllowLines(src), seenRef: map[string]bool{}}
	w.walk(tree.RootNode(), "")
	lang.RecordStateSurface(&ir, w.state.MutableFields, w.state.RemoteStores, w.state.AsyncEntries)
	lang.EmitDualStateFinding(&ir, "swift", "swift/dual-state-fallback", relPath, w.allowed)
	return ir
}
