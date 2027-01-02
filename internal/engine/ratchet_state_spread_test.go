package engine

import (
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/graph"
)

func TestStateSpreadRatchet_EvaluateTightenAndMerge(t *testing.T) {
	t.Parallel()
	scan := &WorkspaceScan{
		Metrics: graph.SnapshotMetrics{
			SharedStateSpread:  15,
			MaxStateFileSpread: 8,
			MaxHostFileSpread:  12,
		},
		StateSpread: graph.StateSpreadSummary{
			TotalSpread:   15,
			MaxStateFiles: 8,
			MaxHostFiles:  12,
			SharedStates: []graph.SharedStateItem{
				{Key: "internal/engine::Engine.mu", Pkg: "internal/engine", Lang: "go", Symbol: "Engine.mu", Kind: "lock", Files: 8, WriteFiles: 8, Spread: 14},
				{Key: "internal/newpkg::Mgr.mu", Pkg: "internal/newpkg", Lang: "go", Symbol: "Mgr.mu", Kind: "lock", Files: 5, WriteFiles: 2, Spread: 5},
			},
			HostSpans: []graph.HostSpanItem{
				{Key: "internal/server::Server", Pkg: "internal/server", Lang: "go", Type: "Server", Files: 12, Methods: 80},
				{Key: "internal/newpkg::Mgr", Pkg: "internal/newpkg", Lang: "go", Type: "Mgr", Files: 7, Methods: 20},
			},
		},
	}

	r := &Ratchet{
		Version: 1,
		Limits: RatchetLimits{
			NewFileMaxLOC:        800,
			NewFuncMaxLOC:        200,
			MaxSharedStateSpread: intPtr(10),
			NewStateMaxFiles:     4,
			NewHostMaxFiles:      6,
		},
		Files:        map[string]int{},
		Funcs:        map[string]int{},
		SharedStates: map[string]int{"internal/engine::Engine.mu": 9},
		HostSpans:    map[string]int{"internal/server::Server": 12},
	}

	res := EvaluateRatchet(scan, r)
	if res.Passed {
		t.Fatalf("expected ratchet violations, got passed")
	}
	wantRules := map[string]bool{
		"shared-state-spread": true,
		"new-shared-state":    true,
		"new-host-span":       true,
	}
	for _, v := range res.Violations {
		delete(wantRules, v.Rule)
	}
	if len(wantRules) != 0 {
		t.Fatalf("missing expected rules %v in violations: %+v", wantRules, res.Violations)
	}

	// Tighten monotonically lowers Engine.mu 9 -> 8 and keeps Server at 12.
	r.Limits.MaxSharedStateSpread = intPtr(20)
	next, tightened := TightenRatchet(scan, r)
	if tightened == 0 {
		t.Fatalf("expected tightening improvements")
	}
	if *next.Limits.MaxSharedStateSpread != 15 {
		t.Fatalf("MaxSharedStateSpread = %d, want 15", *next.Limits.MaxSharedStateSpread)
	}
	if next.SharedStates["internal/engine::Engine.mu"] != 8 {
		t.Fatalf("SharedStates[Engine.mu] = %d, want 8", next.SharedStates["internal/engine::Engine.mu"])
	}

	// 3-way monotonic merge picks stricter bounds concurrently.
	base := &Ratchet{
		Version: 1,
		Limits: RatchetLimits{
			MaxSharedStateSpread: intPtr(20),
			NewStateMaxFiles:     6,
			NewHostMaxFiles:      10,
		},
		SharedStates: map[string]int{"internal/engine::Engine.mu": 10},
		HostSpans:    map[string]int{"internal/server::Server": 15},
	}
	ours := cloneRatchet(*base)
	ours.Limits.MaxSharedStateSpread = intPtr(16)
	ours.SharedStates["internal/engine::Engine.mu"] = 8
	theirs := cloneRatchet(*base)
	theirs.Limits.MaxSharedStateSpread = intPtr(18)
	theirs.Limits.NewStateMaxFiles = 4
	theirs.HostSpans["internal/server::Server"] = 12

	merged, _ := MergeRatchets(base, &ours, &theirs)
	if *merged.Limits.MaxSharedStateSpread != 16 {
		t.Fatalf("merged MaxSharedStateSpread = %d, want 16", *merged.Limits.MaxSharedStateSpread)
	}
	if merged.Limits.NewStateMaxFiles != 4 {
		t.Fatalf("merged NewStateMaxFiles = %d, want 4", merged.Limits.NewStateMaxFiles)
	}
	if merged.SharedStates["internal/engine::Engine.mu"] != 8 {
		t.Fatalf("merged SharedStates[Engine.mu] = %d, want 8", merged.SharedStates["internal/engine::Engine.mu"])
	}
	if merged.HostSpans["internal/server::Server"] != 12 {
		t.Fatalf("merged HostSpans[Server] = %d, want 12", merged.HostSpans["internal/server::Server"])
	}
}

func TestStateSpreadFormulaAndHotspots(t *testing.T) {
	t.Parallel()
	vars := BuiltinSnapshotMetricMap(graph.SnapshotMetrics{
		SharedStateSpread:  42,
		MaxStateFileSpread: 11,
		MaxHostFileSpread:  19,
	}, nil)
	if vars["sharedStateSpread"] != 42 || vars["maxStateFileSpread"] != 11 || vars["maxHostFileSpread"] != 19 {
		t.Fatalf("unexpected formula vars: %+v", vars)
	}

	hot := collectStateSpreadHotspots(graph.StateSpreadSummary{
		TotalSpread:   50,
		MaxStateFiles: 12,
		MaxHostFiles:  18,
		SharedStates: []graph.SharedStateItem{
			{Key: "internal/engine::Engine.mu", Pkg: "internal/engine", Lang: "go", Symbol: "Engine.mu", Kind: "lock", DeclFile: "internal/engine/engine.go", Files: 12, WriteFiles: 12, Spread: 22},
		},
		HostSpans: []graph.HostSpanItem{
			{Key: "internal/engine::Engine", Pkg: "internal/engine", Lang: "go", Type: "Engine", DeclFile: "internal/engine/engine.go", Files: 18, Methods: 120},
		},
	}, nil)
	if len(hot) != 1 || hot[0].Kind != "state-sprawl" || hot[0].Symbol != "internal/engine" {
		t.Fatalf("unexpected state spread hotspots: %+v", hot)
	}
}
