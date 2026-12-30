package lang

import (
	"path"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
)

// InitFileIR constructs the base FileIR metadata shared by every tree-sitter analyzer.
func InitFileIR(relPath, langTag, module string, src []byte, isTest bool) FileIR {
	ir := FileIR{
		Path:   relPath,
		Lang:   langTag,
		Module: module,
		IsTest: isTest,
		LOC:    CountLOC(src),
		Bytes:  LFByteLen(src),
	}
	ir.DebtMarkers, ir.TestSkips = CountDebtMarkers(src, isTest)
	if !isTest && !IsLocaleDataPath(relPath) {
		ir.Dup = ExtractDupFingerprint(src)
	}
	return ir
}

// SrcAnchorModule derives a module bucket anchored at a `src/` segment (e.g. `app/src/auth`),
// falling back to the containing directory when no `src/` segment exists.
func SrcAnchorModule(relPath string) string {
	parts := strings.Split(relPath, "/")
	for i, p := range parts {
		if p == "src" && i+1 < len(parts) {
			prefix := strings.Join(parts[:i+1], "/")
			if i+2 >= len(parts) {
				return prefix
			}
			return prefix + "/" + parts[i+1]
		}
	}
	dir := path.Dir(relPath)
	if dir == "." || dir == "" {
		return "root"
	}
	return dir
}

// CountSubBranches counts AST nodes within subtree n whose type is present in branchNodes.
func CountSubBranches(n *gts.Node, l *gts.Language, branchNodes map[string]bool) int {
	if n == nil {
		return 0
	}
	c := 0
	if branchNodes[n.Type(l)] {
		c = 1
	}
	for i := 0; i < n.ChildCount(); i++ {
		c += CountSubBranches(n.Child(i), l, branchNodes)
	}
	return c
}

// FieldText returns trimmed text of a named child field, or "" if absent.
func FieldText(n *gts.Node, l *gts.Language, field string, src []byte) string {
	if n == nil {
		return ""
	}
	if ch := n.ChildByFieldName(field, l); ch != nil {
		return strings.TrimSpace(ch.Text(src))
	}
	return ""
}
