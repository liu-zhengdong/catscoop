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

// MemberLeafIdent extracts the leaf identifier name from `foo` or `this.foo` / `self.foo`.
func MemberLeafIdent(n *gts.Node, l *gts.Language, memberType, propField string, src []byte) string {
	if n == nil {
		return ""
	}
	if n.Type(l) == memberType {
		return FieldText(n, l, propField, src)
	}
	if n.Type(l) == "identifier" {
		return n.Text(src)
	}
	return ""
}

// MutatedReceiverIdent returns the receiver identifier when fn is a mutator method call
// (e.g. `cache.set(...)` or `self.pending.add(...)`).
func MutatedReceiverIdent(fn *gts.Node, l *gts.Language, memberType, propField string, methods map[string]bool, src []byte) string {
	if fn == nil || fn.Type(l) != memberType || !methods[FieldText(fn, l, propField, src)] {
		return ""
	}
	return MemberLeafIdent(fn.ChildByFieldName("object", l), l, memberType, propField, src)
}

// IsStaticLiteralTree reports whether n is a non-empty static literal tree
// (up to depth nested collection nodes in colls wrapping primitive literals in lits).
func IsStaticLiteralTree(n *gts.Node, l *gts.Language, lits, colls map[string]bool, depth int) bool {
	if n == nil {
		return false
	}
	t := n.Type(l)
	if lits[t] {
		return true
	}
	if depth <= 0 || !colls[t] || n.NamedChildCount() == 0 {
		return false
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		if !IsStaticLiteralTree(n.NamedChild(i), l, lits, colls, depth-1) {
			return false
		}
	}
	return true
}

// WalkNamed performs a pre-order traversal of named AST nodes, descending into a node's
// named children only when visit returns true (mirroring go/ast.Inspect).
func WalkNamed(n *gts.Node, visit func(*gts.Node) bool) {
	if n == nil || !visit(n) {
		return
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		WalkNamed(n.NamedChild(i), visit)
	}
}

// ForEachFieldChild invokes fn for every direct child of n attached under the given grammar field.
func ForEachFieldChild(n *gts.Node, l *gts.Language, field string, fn func(*gts.Node)) {
	for i := 0; n != nil && i < n.ChildCount(); i++ {
		if n.FieldNameForChild(i, l) == field {
			fn(n.Child(i))
		}
	}
}
