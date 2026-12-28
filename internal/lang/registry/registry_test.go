package registry_test

import (
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/lang/registry"
)

func hasRule(findings []lang.Finding, rule string) bool {
	for _, f := range findings {
		if f.Rule == rule {
			return true
		}
	}
	return false
}

func TestGoASTProbes(t *testing.T) {
	t.Parallel()
	src := []byte(`package demo
import (
	"regexp"
	"time"
	"database/sql"
)
func Bad(db *sql.DB, items []string) string {
	tk := time.NewTicker(time.Second)
	_ = tk
	out := ""
	for _, s := range items {
		_ = regexp.MustCompile(s)
		_, _ = db.Query("SELECT 1")
		out += s
	}
	return out
}
func Good(items []string) {
	tk := time.NewTicker(time.Second)
	defer tk.Stop()
	for _, s := range items {
		// catscoop:allow intentional test
		_ = regexp.MustCompile(s)
		// Loop-local O(1) string formatting must NOT trigger go/loop-string-concat
		label := s
		if label != "" {
			label += "!"
		}
		_ = label
	}
}
func NestedBad(lines []string) string {
	for i, m := range lines {
		full := m
		for j := i + 1; j < len(lines); j++ {
			full += lines[j]
		}
		_ = full
	}
	return ""
}
var precompiled = func() []*regexp.Regexp {
	var out []*regexp.Regexp
	for _, p := range []string{"^a$", "^b$"} {
		out = append(out, regexp.MustCompile(p))
	}
	return out
}()
func init() {
	for _, p := range []string{"^c$"} {
		_ = regexp.MustCompile(p)
	}
}
`)
	ir, ok := registry.Analyze("internal/demo/bad.go", src)
	if !ok {
		t.Fatal("expected go detection")
	}
	if !hasRule(ir.Findings, "go/ticker-no-stop") {
		t.Errorf("missing go/ticker-no-stop in %+v", ir.Findings)
	}
	if !hasRule(ir.Findings, "go/loop-regexp-compile") {
		t.Errorf("missing go/loop-regexp-compile in %+v", ir.Findings)
	}
	if !hasRule(ir.Findings, "go/loop-sql-query") {
		t.Errorf("missing go/loop-sql-query in %+v", ir.Findings)
	}
	if !hasRule(ir.Findings, "go/loop-string-concat") {
		t.Errorf("missing go/loop-string-concat in %+v", ir.Findings)
	}
	// Good() regexp compile is suppressed by catscoop:allow -> exactly 1 loop-regexp-compile
	reCount := 0
	for _, f := range ir.Findings {
		if f.Rule == "go/loop-regexp-compile" {
			reCount++
		}
	}
	if reCount != 1 {
		t.Errorf("expected 1 loop-regexp-compile (Good suppressed), got %d", reCount)
	}
	// Bad() + NestedBad() = 2 loop-string-concat (Good() loop-local label += must NOT fire)
	concatCount := 0
	for _, f := range ir.Findings {
		if f.Rule == "go/loop-string-concat" {
			concatCount++
		}
	}
	if concatCount != 2 {
		t.Errorf("expected 2 loop-string-concat (outer + nested, excluding loop-local), got %d (%+v)", concatCount, ir.Findings)
	}
}

func TestTSReactASTImportsAndEffectCleanup(t *testing.T) {
	t.Parallel()
	src := []byte(`import type { Agent } from "./api";
import { useEffect, useState as myState } from "react";
type Member = import("./api").Agent;
export function Widget() {
  const [x] = myState(0);
  useEffect(() => {
    window.addEventListener("resize", () => {});
  }, []);
  useEffect(() => {
    const h = () => {};
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  }, []);
  return <div>{x}</div>;
}
`)
	ir, ok := registry.Analyze("web/src/components/chat/Widget.tsx", src)
	if !ok {
		t.Fatal("expected tsx detection")
	}
	if ir.HookStates != 1 || ir.HookEffects != 2 {
		t.Errorf("hooks got states=%d effects=%d, want 1, 2", ir.HookStates, ir.HookEffects)
	}
	// ./api must be type-only (Runtime=false), even with `type Member = import("./api").Agent`!
	for _, imp := range ir.Imports {
		if imp.Spec == "./api" && imp.Runtime {
			t.Errorf("expected ./api to be type-only, got runtime=true")
		}
	}
	// Exactly 1 effect-no-cleanup finding (first useEffect only)
	leaks := 0
	for _, f := range ir.Findings {
		if f.Rule == "react/effect-no-cleanup" {
			leaks++
		}
	}
	if leaks != 1 {
		t.Errorf("expected 1 react/effect-no-cleanup, got %d (%+v)", leaks, ir.Findings)
	}
}

func TestJavaASTProbesAndAntiFalsePositives(t *testing.T) {
	t.Parallel()
	// 1. Interface @Transactional must NOT trigger tx-non-public
	iface := []byte(`package com.demo.service;
import org.springframework.transaction.annotation.Transactional;
public interface OrderService {
    @Transactional
    int close(Long id);
}
`)
	irIface, _ := registry.Analyze("src/main/java/com/demo/service/OrderService.java", iface)
	if hasRule(irIface.Findings, "java/tx-non-public") {
		t.Errorf("interface method must not trigger java/tx-non-public: %+v", irIface.Findings)
	}

	// 2. Controller importing Spring's org.springframework.dao.* must NOT trigger controller-direct-dao,
	//    while importing project com.demo.mapper.OrderMapper MUST trigger it.
	ctrl := []byte(`package com.demo.controller;
import org.springframework.dao.DataIntegrityViolationException;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.RestController;
import com.demo.mapper.OrderMapper;
@RestController
public class OrderController {
    @GetMapping("/orders")
    public void list() {}
}
`)
	irCtrl, _ := registry.Analyze("src/main/java/com/demo/controller/OrderController.java", ctrl)
	ctrlDaoCount := 0
	for _, f := range irCtrl.Findings {
		if f.Rule == "java/controller-direct-dao" {
			ctrlDaoCount++
		}
	}
	if ctrlDaoCount != 1 {
		t.Errorf("expected 1 controller-direct-dao (ignoring springframework.dao), got %d: %+v", ctrlDaoCount, irCtrl.Findings)
	}
	if len(irCtrl.Routes) != 1 {
		t.Errorf("expected 1 route, got %v", irCtrl.Routes)
	}

	// 3. Concrete service class with loop DAO call, private @Transactional, and empty catch
	svc := []byte(`package com.demo.service.impl;
import org.springframework.transaction.annotation.Transactional;
public class OrderServiceImpl {
    @Transactional
    private void syncAll(java.util.List<Object> list) {
        for (Object item : list) {
            orderMapper.insert(item);
        }
        try {
            work();
        } catch (Exception e) {
        }
    }
}
`)
	irSvc, _ := registry.Analyze("src/main/java/com/demo/service/impl/OrderServiceImpl.java", svc)
	if !hasRule(irSvc.Findings, "java/loop-dao-call") {
		t.Errorf("expected java/loop-dao-call in %+v", irSvc.Findings)
	}
	if !hasRule(irSvc.Findings, "java/tx-non-public") {
		t.Errorf("expected java/tx-non-public in %+v", irSvc.Findings)
	}
	if !hasRule(irSvc.Findings, "java/empty-catch") {
		t.Errorf("expected java/empty-catch in %+v", irSvc.Findings)
	}

	// 4. Enhanced-for header DAO call runs once (NOT N+1), while nested loop header or body DAO call MUST trigger;
	//    static final constants must NOT count toward java/wide-class.
	antiFP := []byte(`package com.demo.service;
import java.util.List;
public class CleanBatchService {
    private static final String C1 = "1";
    private static final String C2 = "2";
    private static final String C3 = "3";
    private static final String C4 = "4";
    private static final String C5 = "5";
    private static final String C6 = "6";
    private static final String C7 = "7";
    private static final String C8 = "8";
    private static final String C9 = "9";
    private static final String C10 = "10";
    private static final String C11 = "11";
    private static final String C12 = "12";
    private static final String C13 = "13";
    private static final String C14 = "14";
    private static final String C15 = "15";
    private static final String C16 = "16";
    private static final String C17 = "17";
    private static final String C18 = "18";
    private static final String C19 = "19";
    private static final String C20 = "20";
    private static final String C21 = "21";
    private static final String C22 = "22";
    private static final String C23 = "23";
    private static final String C24 = "24";
    private static final String C25 = "25";
    private static final String C26 = "26";
    private static final String C27 = "27";
    private static final String C28 = "28";
    private static final String C29 = "29";
    private static final String C30 = "30";
    private final Object orderMapper = null;

    public void batchReadOnce(List<Long> ids) {
        for (Object row : orderMapper.findByIds(ids)) {
            row.toString();
        }
        for (int i = orderMapper.countAll(); i > 0; i--) {
            String.valueOf(i);
        }
    }

    public void nestedLoopHeaderIsStillNPlusOne(List<Long> parents) {
        for (Long p : parents) {
            for (Object child : orderMapper.findByParent(p)) {
                child.toString();
            }
        }
    }
}
`)
	irAnti, _ := registry.Analyze("src/main/java/com/demo/service/CleanBatchService.java", antiFP)
	if hasRule(irAnti.Findings, "java/wide-class") {
		t.Errorf("static final constants must not trigger java/wide-class: %+v", irAnti.Findings)
	}
	daoHits := 0
	for _, f := range irAnti.Findings {
		if f.Rule == "java/loop-dao-call" {
			daoHits++
		}
	}
	if daoHits != 1 {
		t.Errorf("expected exactly 1 java/loop-dao-call (nested loop only), got %d: %+v", daoHits, irAnti.Findings)
	}
}
