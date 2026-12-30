package registry_test

import (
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
