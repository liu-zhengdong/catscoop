package registry_test

import (
	"strings"
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/lang/registry"
)

func TestPythonASTAndTopology(t *testing.T) {
	t.Parallel()
	appSrc := []byte(`from cases.helper import run_job
import os

@app.get("/v1/health")
def health(items=[]):
    try:
        return run_job(items)
    except ValueError:
        pass
    except:
        return None
`)
	helperSrc := []byte(`from . import common
def run_job(items):
    if items:
        return len(items)
    return 0
`)
	testSrc := []byte(`import pytest

@pytest.mark.skip(reason="wip")
def test_skip():
    pass

def test_ok():
    assert True
`)
	irApp, ok := registry.Analyze("platform/api.py", appSrc)
	if !ok || irApp.Lang != "python" || irApp.ParseError != "" {
		t.Fatalf("python analyze failed: ok=%v ir=%+v", ok, irApp)
	}
	if !hasRule(irApp.Findings, "python/mutable-default-arg") {
		t.Errorf("missing python/mutable-default-arg in %+v", irApp.Findings)
	}
	if !hasRule(irApp.Findings, "python/empty-except") {
		t.Errorf("missing python/empty-except in %+v", irApp.Findings)
	}
	if !hasRule(irApp.Findings, "python/bare-except") {
		t.Errorf("missing python/bare-except in %+v", irApp.Findings)
	}
	if len(irApp.Routes) != 1 || irApp.Routes[0] != "GET /v1/health" {
		t.Errorf("unexpected routes: %+v", irApp.Routes)
	}

	irHelper, _ := registry.Analyze("cases/helper.py", helperSrc)
	irTest, _ := registry.Analyze("tests/test_api.py", testSrc)
	if !irTest.IsTest || irTest.TestCases != 2 || irTest.TestSkips != 1 {
		t.Errorf("unexpected python test stats: isTest=%v cases=%d skips=%d", irTest.IsTest, irTest.TestCases, irTest.TestSkips)
	}

	m, topo, _ := graph.BuildSnapshot(map[string]*lang.FileIR{
		irApp.Path:    &irApp,
		irHelper.Path: &irHelper,
		irTest.Path:   &irTest,
	}, nil, false)
	if m.DepEdges != 1 || len(topo.Edges) != 1 {
		t.Errorf("expected 1 python dep edge platform->cases, got depEdges=%d topoEdges=%d", m.DepEdges, len(topo.Edges))
	}

	// PEP 517 src/<pkg>/<layer>/... keeps layer buckets separate, ignores third_party,
	// and excludes test-file lint/debt markers from production DebtMarkers.
	if got := registry.DetectLanguage("third_party/vendored/mod.py"); got != "" {
		t.Errorf("expected third_party/ to be ignored, got %q", got)
	}
	pyApp, _ := registry.Analyze("src/demoapp/app/main.py", []byte("from demoapp.service.core import run\nfrom demoapp.app.helper import fmt\n# "+"TO"+"DO: prod debt\n"))
	pyAppHelper, _ := registry.Analyze("src/demoapp/app/helper.py", []byte("def fmt(): return 'ok'\n"))
	pySvc, _ := registry.Analyze("src/demoapp/service/core.py", []byte("from demoapp.foundation.cfg import CFG\ndef run(): return CFG\n"))
	pyFound, _ := registry.Analyze("src/demoapp/foundation/cfg.py", []byte("from typing import TYPE_CHECKING\nif TYPE_CHECKING:\n    from demoapp.service.core import run\nCFG = 1\n"))
	pyTestDebt, _ := registry.Analyze("tests/test_debt.py", []byte("def test_x(): # "+"no"+"qa: E501\n    # "+"TO"+"DO: test only\n    assert True # "+"type: "+"ignore\n"))
	if pyApp.Module != "src/demoapp/app" || pySvc.Module != "src/demoapp/service" || pyFound.Module != "src/demoapp/foundation" {
		t.Fatalf("unexpected python src-layout modules: app=%q svc=%q found=%q", pyApp.Module, pySvc.Module, pyFound.Module)
	}
	if pyTestDebt.DebtMarkers != 0 {
		t.Errorf("expected test file DebtMarkers=0, got %d", pyTestDebt.DebtMarkers)
	}
	m2, topo2, inners2 := graph.BuildSnapshot(map[string]*lang.FileIR{
		pyApp.Path:       &pyApp,
		pyAppHelper.Path: &pyAppHelper,
		pySvc.Path:       &pySvc,
		pyFound.Path:     &pyFound,
		pyTestDebt.Path:  &pyTestDebt,
	}, nil, true)
	if m2.DebtMarkers != 1 {
		t.Errorf("expected prod-only DebtMarkers=1, got %d", m2.DebtMarkers)
	}
	if topo2.TotalEdges != 2 || topo2.NetEdges != 0 {
		t.Errorf("expected 2 healthy cross-layer python edges (app->service->foundation), got total=%d net=%d", topo2.TotalEdges, topo2.NetEdges)
	}
	if appInner := inners2["src/demoapp/app"]; len(appInner.Edges) != 1 {
		t.Errorf("expected 1 intra-module edge inside src/demoapp/app, got %+v", appInner.Edges)
	}
}

func TestRustASTAndTopology(t *testing.T) {
	t.Parallel()
	aSrc := []byte(`use crate::b::{helper, Value};

#[tauri::command]
pub fn invoke_task(flag: bool) -> i32 {
    if flag {
        todo!()
    } else {
        helper()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn inline_unit() {
        let _ = todo!();
    }
    #[tokio::test]
    async fn inline_async() {}
}
`)
	bSrc := []byte(`use crate::a::invoke_task;
pub struct Value { pub id: i32 }
pub fn helper() -> i32 { invoke_task(false) }
`)
	irA, ok := registry.Analyze("src-tauri/src/a/mod.rs", aSrc)
	if !ok || irA.Lang != "rust" || irA.ParseError != "" {
		t.Fatalf("rust analyze failed: ok=%v ir=%+v", ok, irA)
	}
	if len(irA.Routes) != 1 || irA.Routes[0] != "CMD invoke_task" {
		t.Errorf("expected tauri command route, got %+v", irA.Routes)
	}
	if irA.TestCases != 2 {
		t.Errorf("expected 2 inline #[test] cases, got %d", irA.TestCases)
	}
	// Only production todo!() should fire; inline #[cfg(test)] todo!() must be ignored.
	todoCount := 0
	for _, f := range irA.Findings {
		if f.Rule == "rust/todo-macro" {
			todoCount++
		}
	}
	if todoCount != 1 {
		t.Errorf("expected 1 rust/todo-macro (prod only), got %d (%+v)", todoCount, irA.Findings)
	}

	irB, _ := registry.Analyze("src-tauri/src/b/mod.rs", bSrc)
	m, topo, _ := graph.BuildSnapshot(map[string]*lang.FileIR{
		irA.Path: &irA,
		irB.Path: &irB,
	}, nil, false)
	if m.CycleNodes != 2 || len(topo.Cycles) != 1 {
		t.Errorf("expected 2-node rust cycle a<->b, got cycleNodes=%d cycles=%+v", m.CycleNodes, topo.Cycles)
	}
}

func TestSwiftASTAndArkTS(t *testing.T) {
	t.Parallel()
	swiftSrc := []byte(`import Foundation
import Shared

final class DemoController {
    func load(flag: Bool) {
        if flag {
            let _ = try! risky()
        }
        do {
            try risky()
        } catch {
        }
    }
}
`)
	sharedSrc := []byte(`public struct SharedConfig { public let url: String }`)
	swiftTestSrc := []byte(`import XCTest
final class DemoTests: XCTestCase {
    func testExample() throws {
        throw XCTSkip("skip")
    }
}
`)
	irApp, ok := registry.Analyze("mobile/ios/App/DemoController.swift", swiftSrc)
	if !ok || irApp.Lang != "swift" || irApp.ParseError != "" {
		t.Fatalf("swift analyze failed: ok=%v ir=%+v", ok, irApp)
	}
	if !hasRule(irApp.Findings, "swift/empty-catch") {
		t.Errorf("missing swift/empty-catch in %+v", irApp.Findings)
	}
	if !hasRule(irApp.Findings, "swift/force-try") {
		t.Errorf("missing swift/force-try in %+v", irApp.Findings)
	}
	irShared, _ := registry.Analyze("mobile/ios/Shared/SharedConfig.swift", sharedSrc)
	irTest, _ := registry.Analyze("mobile/ios/CoLinkTests/DemoTests.swift", swiftTestSrc)
	if !irTest.IsTest || irTest.TestCases != 1 || irTest.TestSkips != 1 {
		t.Errorf("unexpected swift test stats: isTest=%v cases=%d skips=%d", irTest.IsTest, irTest.TestCases, irTest.TestSkips)
	}
	m, _, _ := graph.BuildSnapshot(map[string]*lang.FileIR{
		irApp.Path:    &irApp,
		irShared.Path: &irShared,
		irTest.Path:   &irTest,
	}, nil, false)
	if m.DepEdges != 1 {
		t.Errorf("expected 1 swift dep edge App->Shared, got %d", m.DepEdges)
	}

	// ArkTS (.ets) unifies into "ts" family and resolves relative .ets imports; .d.mts is ignored.
	if got := registry.DetectLanguage("sdk/types.d.mts"); got != "" {
		t.Errorf("expected .d.mts to be ignored, got %q", got)
	}
	etsA, ok := registry.Analyze("entry/src/main/ets/browser/A.ets", []byte(`import { B } from '../air/B'; export class A { run() { return B; } }`))
	etsB, _ := registry.Analyze("entry/src/main/ets/air/B.ets", []byte(`export const B = 1;`))
	if !ok || lang.CanonicalLang(etsA.Lang) != "ts" || etsA.ParseError != "" {
		t.Fatalf("ets analyze failed: ok=%v ir=%+v", ok, etsA)
	}
	edges := graph.CollectFileImportEdges(map[string]*lang.FileIR{
		etsA.Path: &etsA,
		etsB.Path: &etsB,
	})
	if len(edges) != 1 || edges[0].ToFile != etsB.Path {
		t.Errorf("expected .ets import resolution to %s, got %+v", etsB.Path, edges)
	}
}

func TestCppCudaAscendCTopologyAndDup(t *testing.T) {
	t.Parallel()
	for ext, want := range map[string]string{
		"a.c": "c", "a.cc": "cpp", "a.cpp": "cpp", "a.cxx": "cpp",
		"a.h": "cpp", "a.hh": "cpp", "a.hpp": "cpp", "a.hxx": "cpp",
		"a.cu": "cuda", "a.cuh": "cuda", "a.asc": "ascendc",
	} {
		got := registry.DetectLanguage("src/" + ext)
		if got != want || lang.CanonicalLang(got) != "cpp" {
			t.Errorf("DetectLanguage(%s) = %q (canonical=%q), want %q/cpp", ext, got, lang.CanonicalLang(got), want)
		}
	}
	if !registry.IsTestFile("src/align_test.cpp") || !registry.IsTestFile("src/kernel_test.cu") || registry.IsTestFile("src/dwconv2d.asc") {
		t.Errorf("unexpected C/C++ IsTestFile classification")
	}

	// Shared foundation header + two kernels with copy-pasted body + intra-module include cycle + system header trap.
	sharedH := []byte(`#pragma once
#include <cstdint>
namespace a5kit {
__aicore__ inline uint32_t Align32(uint32_t x) { return (x + 31u) & ~31u; }
}
`)
	// A local file named `vector` must NOT be falsely linked from `#include <vector>`.
	fakeSysH := []byte(`#pragma once
struct LocalVector {};
`)
	dupBody := `
template <typename T>
__simd_vf__ inline void CopyPastedReduce(__ubuf__ T* dst, __ubuf__ const T* src, int count) {
    float acc0 = 0.0f;
    float acc1 = 0.0f;
    float acc2 = 0.0f;
    float acc3 = 0.0f;
    for (int idx = 0; idx < count; idx += 4) {
        acc0 += static_cast<float>(src[idx + 0]) * 1.25f + 0.5f;
        acc1 += static_cast<float>(src[idx + 1]) * 1.25f + 0.5f;
        acc2 += static_cast<float>(src[idx + 2]) * 1.25f + 0.5f;
        acc3 += static_cast<float>(src[idx + 3]) * 1.25f + 0.5f;
        dst[idx + 0] = static_cast<T>(acc0 + acc1);
        dst[idx + 1] = static_cast<T>(acc1 + acc2);
        dst[idx + 2] = static_cast<T>(acc2 + acc3);
        dst[idx + 3] = static_cast<T>(acc3 + acc0);
    }
    dst[0] = static_cast<T>(acc0 + acc1 + acc2 + acc3);
}
`
	k1 := []byte("#include <vector>\n#include \"a5kit/align.h\"\n#include \"k2.h\"\n" + dupBody)
	k2 := []byte("#include \"k1.asc\"\n" + dupBody)

	irShared, _ := registry.Analyze("common/a5kit/align.h", sharedH)
	irFakeSys, _ := registry.Analyze("ops/dw2d/vector.h", fakeSysH)
	irK1, _ := registry.Analyze("ops/dw2d/k1.asc", k1)
	irK2, _ := registry.Analyze("ops/dw2d/k2.h", k2)

	dup := graph.NewDuplicationTracker()
	files := map[string]*lang.FileIR{
		irShared.Path:  &irShared,
		irFakeSys.Path: &irFakeSys,
		irK1.Path:      &irK1,
		irK2.Path:      &irK2,
	}
	for _, ir := range files {
		if ir.Dup != nil {
			dup.UpdateFile(ir.Path, ir.Lang, ir.Dup)
		}
	}
	m, outer, inners := graph.BuildSnapshot(files, dup, true)
	if m.DupLines < lang.DupWindowSize {
		t.Errorf("expected cross-file dupLines >= %d between k1.asc and k2.h, got %d", lang.DupWindowSize, m.DupLines)
	}
	// Outer edge ops/dw2d -> common/a5kit is healthy (foundation module), so NetCouplingEdges == 0 and TotalEdges == 1.
	if outer.TotalEdges != 1 || outer.NetEdges != 0 {
		t.Errorf("expected 1 healthy outer edge ops/dw2d -> common/a5kit, got total=%d net=%d (%+v)", outer.TotalEdges, outer.NetEdges, outer.Edges)
	}
	// Intra-module include cycle k1.asc <-> k2.h must be detected in InnerTopology.
	dwInner := inners["ops/dw2d"]
	if len(dwInner.AllCycles) != 1 || len(dwInner.AllCycles[0]) != 2 {
		t.Errorf("expected intra-module include cycle k1.asc<->k2.h, got %+v", dwInner)
	}
	// `#include <vector>` must never resolve to local files.
	for _, e := range graph.CollectFileImportEdges(files) {
		if e.RawImport == "<vector>" && (e.ToFile != "" || e.ToMod != "") {
			t.Errorf("system include <vector> must not resolve locally: %+v", e)
		}
	}

	// Mixed-language directory (Go + native.h) must preserve Go symbol edges and cycles.
	goA, _ := registry.Analyze("pkg/native/a.go", []byte("package native\nfunc Alpha() { Beta() }\n"))
	goB, _ := registry.Analyze("pkg/native/b.go", []byte("package native\nfunc Beta() { Alpha() }\n"))
	cHdr, _ := registry.Analyze("pkg/native/native.h", []byte("void c_helper(void);\n"))
	_, _, mixedInners := graph.BuildSnapshot(map[string]*lang.FileIR{
		goA.Path:  &goA,
		goB.Path:  &goB,
		cHdr.Path: &cHdr,
	}, nil, true)
	nativeInner := mixedInners["pkg/native"]
	if len(nativeInner.Edges) != 2 || len(nativeInner.AllCycles) != 1 || len(nativeInner.AllCycles[0]) != 2 {
		t.Errorf("mixed Go+H dir lost Go inner edges/cycles: %+v", nativeInner)
	}
}

func TestCSSDetectionAndBizLOCIsolation(t *testing.T) {
	t.Parallel()
	if got := registry.DetectLanguage("web/src/components/Card.css"); got != "css" {
		t.Fatalf("DetectLanguage(Card.css) = %q, want css", got)
	}
	for _, ignored := range []string{"web/dist/app.min.css", "web/vendor/theme.bundle.css"} {
		if got := registry.DetectLanguage(ignored); got != "" {
			t.Fatalf("expected %s to be ignored, got %q", ignored, got)
		}
	}

	var repeated strings.Builder
	for i := 0; i < 16; i++ {
		repeated.WriteString("  padding: 12px 16px; border: 1px solid var(--hairline); background: var(--card);\n")
	}
	cssA, okA := registry.Analyze("web/src/components/A.css", []byte(".a {\n"+repeated.String()+"}\n"))
	cssB, okB := registry.Analyze("web/src/components/B.css", []byte(".b {\n"+repeated.String()+"}\n"))
	if !okA || !okB || cssA.Lang != "css" || cssB.Lang != "css" {
		t.Fatalf("expected CSS analyze ok, got okA=%v okB=%v", okA, okB)
	}
	goBiz, _ := registry.Analyze("internal/app/main.go", []byte("package app\nfunc Run(x int) int {\n\tif x > 0 {\n\t\treturn 1\n\t}\n\treturn 0\n}\n"))
	goTest, _ := registry.Analyze("internal/app/main_test.go", []byte("package app\nimport \"testing\"\nfunc TestRun(t *testing.T) {}\n"))

	dup := graph.NewDuplicationTracker()
	files := map[string]*lang.FileIR{
		cssA.Path:   &cssA,
		cssB.Path:   &cssB,
		goBiz.Path:  &goBiz,
		goTest.Path: &goTest,
	}
	for _, ir := range files {
		if ir.Dup != nil {
			dup.UpdateFile(ir.Path, ir.Lang, ir.Dup)
		}
	}
	m, _, _ := graph.BuildSnapshot(files, dup, false)
	if m.LangLOC["css"] != cssA.LOC+cssB.LOC {
		t.Errorf("LangLOC[css] = %d, want %d", m.LangLOC["css"], cssA.LOC+cssB.LOC)
	}
	if m.BizFiles != 1 || m.BizLOC != goBiz.LOC {
		t.Errorf("CSS polluted BizFiles/BizLOC: got files=%d loc=%d, want files=1 loc=%d", m.BizFiles, m.BizLOC, goBiz.LOC)
	}
	if m.DupLines < lang.DupWindowSize {
		t.Errorf("expected CSS cross-file dupLines >= %d, got %d", lang.DupWindowSize, m.DupLines)
	}
}
