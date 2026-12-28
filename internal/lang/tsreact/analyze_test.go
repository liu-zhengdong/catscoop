package tsreact

import (
	"testing"
)

func TestAnalyzeExportTypeStarAndSpecifiers(t *testing.T) {
	t.Parallel()

	t.Run("type-only star re-exports do not trigger barrel-star-reexport or runtime edges", func(t *testing.T) {
		t.Parallel()
		src := []byte(`
export type * from "./a.ts";
export type * from "./b.ts";
export type * from "./c.ts";
export type * as NS from "./d.ts";
export type { Foo } from "./e.ts";
export { type Bar, type Baz } from "./f.ts";
export { val } from "./g.ts";
`)
		ir := Analyze("web/src/lib/api.ts", src, false, false)
		for _, f := range ir.Findings {
			if f.Rule == "ts/barrel-star-reexport" {
				t.Fatalf("unexpected ts/barrel-star-reexport finding for type-only star re-exports: %+v", f)
			}
		}
		runtimeBySpec := map[string]bool{}
		for _, imp := range ir.Imports {
			runtimeBySpec[imp.Spec] = imp.Runtime
		}
		for _, spec := range []string{"./a.ts", "./b.ts", "./c.ts", "./d.ts", "./e.ts", "./f.ts"} {
			if rt, ok := runtimeBySpec[spec]; !ok {
				t.Errorf("missing import ref for %s", spec)
			} else if rt {
				t.Errorf("import %s should be type-only (Runtime=false), got Runtime=true", spec)
			}
		}
		if !runtimeBySpec["./g.ts"] {
			t.Errorf("import ./g.ts should be runtime (Runtime=true)")
		}
	})

	t.Run("runtime star re-exports still trigger barrel-star-reexport", func(t *testing.T) {
		t.Parallel()
		src := []byte(`
export * from "./a.ts";
export * from "./b.ts";
export * from "./c.ts";
export { type OnlyType, runtimeVal } from "./d.ts";
`)
		ir := Analyze("web/src/lib/barrel.ts", src, false, false)
		found := false
		for _, f := range ir.Findings {
			if f.Rule == "ts/barrel-star-reexport" {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected ts/barrel-star-reexport finding, got %+v", ir.Findings)
		}
		for _, imp := range ir.Imports {
			if !imp.Runtime {
				t.Errorf("import %s should be runtime (Runtime=true)", imp.Spec)
			}
		}
	})
}
