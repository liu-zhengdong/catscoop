package css

import (
	"strings"
	"testing"
)

func TestAnalyzeCSS(t *testing.T) {
	t.Parallel()
	src := []byte(strings.Join([]string{
		"/* TODO: collapse legacy banner spacing */",
		".card {",
		"  display: flex;",
		"  flex-direction: column;",
		"  gap: 8px;",
		"  padding: 12px 16px;",
		"  border: 1px solid var(--hairline);",
		"  border-radius: var(--r-md);",
		"  background: var(--card);",
		"  color: var(--ink);",
		"  box-shadow: var(--card-shadow);",
		"  transition: background 120ms ease;",
		"  min-width: 0;",
		"  overflow: hidden;",
		"}",
		"",
	}, "\n"))

	ir := Analyze("web/src/components/Card.css", src, false)
	if ir.Lang != "css" {
		t.Fatalf("Lang = %q, want css", ir.Lang)
	}
	if ir.Module != "web/src/components" {
		t.Fatalf("Module = %q, want web/src/components", ir.Module)
	}
	if ir.LOC != 15 {
		t.Fatalf("LOC = %d, want 15", ir.LOC)
	}
	if ir.Branches != 0 || len(ir.Functions) != 0 || len(ir.Imports) != 0 {
		t.Fatalf("expected declarative stylesheet IR, got branches=%d funcs=%d imports=%d", ir.Branches, len(ir.Functions), len(ir.Imports))
	}
	if ir.DebtMarkers != 1 {
		t.Fatalf("DebtMarkers = %d, want 1", ir.DebtMarkers)
	}
	if ir.Dup == nil || ir.Dup.NormLines < 12 || len(ir.Dup.Windows) == 0 {
		t.Fatalf("expected non-empty DupFingerprint, got %+v", ir.Dup)
	}
}
