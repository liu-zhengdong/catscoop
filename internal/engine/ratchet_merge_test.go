package engine

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func intPtr(v int) *int { return &v }

func TestMergeRatchetsCommutativeAndMonotonic(t *testing.T) {
	t.Parallel()
	base := &Ratchet{
		Version: 1,
		Limits: RatchetLimits{
			NewFileMaxLOC: 800, FileBuffer: 50, NewFuncMaxLOC: 200, FuncBuffer: 20,
			MaxCouplingEdges: 14, MaxDupLines: 676, MaxGoSerialTests: intPtr(192),
		},
		Files: map[string]int{
			"a.go": 950,
			"b.go": 880,
			"c.go": 840,
		},
		FileBytesKB: map[string]float64{"big.tsx": 37.6},
		Funcs:       map[string]int{},
		WebStates:   map[string]int{"App.tsx": 31},
		Custom: map[string]CustomRatchetCap{
			"agentsMdKB":  {Direction: "lower", Limit: 13.4, Buffer: 0.6},
			"testDensity": {Direction: "higher", Limit: 44.0, Buffer: 1.0},
		},
	}

	// Branch A slims a.go (graduated), shrinks c.go (840->815), drops dupLines 676->660, improves testDensity 44->46.5
	ours := &Ratchet{
		Version: 1,
		Limits: RatchetLimits{
			NewFileMaxLOC: 800, FileBuffer: 50, NewFuncMaxLOC: 200, FuncBuffer: 20,
			MaxCouplingEdges: 14, MaxDupLines: 660, MaxGoSerialTests: intPtr(185),
		},
		Files: map[string]int{
			"b.go": 880,
			"c.go": 815,
		},
		FileBytesKB: map[string]float64{"big.tsx": 37.6},
		Funcs:       map[string]int{},
		WebStates:   map[string]int{"App.tsx": 28},
		Custom: map[string]CustomRatchetCap{
			"agentsMdKB":  {Direction: "lower", Limit: 13.1, Buffer: 0.6},
			"testDensity": {Direction: "higher", Limit: 46.5, Buffer: 1.0},
		},
	}

	// Branch B slims b.go (graduated), shrinks c.go (840->810), drops dupLines 676->665, drops coupling 14->12, improves testDensity 44->45.2
	theirs := &Ratchet{
		Version: 1,
		Limits: RatchetLimits{
			NewFileMaxLOC: 800, FileBuffer: 50, NewFuncMaxLOC: 200, FuncBuffer: 20,
			MaxCouplingEdges: 12, MaxDupLines: 665, MaxGoSerialTests: intPtr(190),
		},
		Files: map[string]int{
			"a.go": 950,
			"c.go": 810,
		},
		FileBytesKB: map[string]float64{},
		Funcs:       map[string]int{},
		WebStates:   map[string]int{"App.tsx": 31},
		Custom: map[string]CustomRatchetCap{
			"agentsMdKB":  {Direction: "lower", Limit: 13.2, Buffer: 0.6},
			"testDensity": {Direction: "higher", Limit: 45.2, Buffer: 1.0},
		},
	}

	ab, notesAB := MergeRatchets(base, ours, theirs)
	ba, _ := MergeRatchets(base, theirs, ours)

	if !reflect.DeepEqual(ab, ba) {
		t.Fatalf("merge must be commutative:\nAB=%+v\nBA=%+v", ab, ba)
	}
	if ab.Limits.MaxDupLines != 660 {
		t.Fatalf("expected maxDupLines=660, got %d", ab.Limits.MaxDupLines)
	}
	if ab.Limits.MaxCouplingEdges != 12 {
		t.Fatalf("expected maxCouplingEdges=12, got %d", ab.Limits.MaxCouplingEdges)
	}
	if ab.Limits.MaxGoSerialTests == nil || *ab.Limits.MaxGoSerialTests != 185 {
		t.Fatalf("expected maxGoSerialTests=185, got %v", ab.Limits.MaxGoSerialTests)
	}
	if len(ab.Files) != 1 || ab.Files["c.go"] != 810 {
		t.Fatalf("expected only c.go=810 after both graduations, got %+v", ab.Files)
	}
	if len(ab.FileBytesKB) != 0 {
		t.Fatalf("expected big.tsx graduated, got %+v", ab.FileBytesKB)
	}
	if ab.WebStates["App.tsx"] != 28 {
		t.Fatalf("expected App.tsx=28, got %+v", ab.WebStates)
	}
	if ab.Custom["agentsMdKB"].Limit != 13.1 {
		t.Fatalf("expected lower-is-better agentsMdKB=13.1, got %+v", ab.Custom["agentsMdKB"])
	}
	if ab.Custom["testDensity"].Limit != 46.5 {
		t.Fatalf("expected higher-is-better testDensity=46.5, got %+v", ab.Custom["testDensity"])
	}
	if len(notesAB) == 0 {
		t.Fatalf("expected conflict resolution notes for concurrent tightenings")
	}
}

func TestMergeRatchetsPreservesSingleSidedPolicyEditAndNilBase(t *testing.T) {
	t.Parallel()
	base := &Ratchet{
		Version: 1,
		Limits:  RatchetLimits{NewFileMaxLOC: 800, FileBuffer: 50, MaxDupLines: 100},
		Files:   map[string]int{},
		Funcs:   map[string]int{},
	}
	ours := &Ratchet{
		Version: 1,
		Limits:  RatchetLimits{NewFileMaxLOC: 900, FileBuffer: 50, MaxDupLines: 100},
		Files:   map[string]int{},
		Funcs:   map[string]int{},
	}
	theirs := &Ratchet{
		Version: 1,
		Limits:  RatchetLimits{NewFileMaxLOC: 800, FileBuffer: 50, MaxDupLines: 80},
		Files:   map[string]int{},
		Funcs:   map[string]int{},
	}
	merged, _ := MergeRatchets(base, ours, theirs)
	if merged.Limits.NewFileMaxLOC != 900 || merged.Limits.MaxDupLines != 80 {
		t.Fatalf("expected single-sided policy change (900) + single-sided tighten (80), got %+v", merged.Limits)
	}

	// Nil base (both branches ran --init independently)
	initA := &Ratchet{Version: 1, Limits: RatchetLimits{MaxDupLines: 50}, Files: map[string]int{"x.go": 900}, Funcs: map[string]int{}}
	initB := &Ratchet{Version: 1, Limits: RatchetLimits{MaxDupLines: 40}, Files: map[string]int{"x.go": 850, "y.go": 820}, Funcs: map[string]int{}}
	bothInit, _ := MergeRatchets(nil, initA, initB)
	if bothInit.Limits.MaxDupLines != 40 || bothInit.Files["x.go"] != 850 || bothInit.Files["y.go"] != 820 {
		t.Fatalf("unexpected nil-base merge: %+v", bothInit)
	}
}

// TestRatchetMergeDriverHelper acts as an in-process merge driver subprocess for TestGitMergeWithRatchetDriver.
func TestRatchetMergeDriverHelper(t *testing.T) {
	if os.Getenv("CATSCOOP_MERGE_HELPER") != "1" {
		return
	}
	args := os.Args
	idx := -1
	for i, a := range args {
		if a == "--" {
			idx = i + 1
			break
		}
	}
	if idx < 0 || idx+3 > len(args) {
		t.Fatalf("expected 3 file paths after --, got %v", args)
	}
	if _, err := MergeRatchetFiles(args[idx], args[idx+1], args[idx+2], ""); err != nil {
		t.Fatal(err)
	}
}

func TestGitMergeWithRatchetDriverZeroConflict(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=tester", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=tester", "GIT_COMMITTER_EMAIL=t@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}

	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("/.catscoop.ratchet.json merge=catscoop-ratchet\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	selfBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	driverCmd := "CATSCOOP_MERGE_HELPER=1 '" + selfBin + "' -test.run=^TestRatchetMergeDriverHelper$ -- %O %A %B"
	runGit("config", "merge.catscoop-ratchet.name", "CatScoop test merge driver")
	runGit("config", "merge.catscoop-ratchet.driver", driverCmd)

	rPath := filepath.Join(dir, DefaultRatchetFile)
	writeR := func(r Ratchet) {
		t.Helper()
		if err := SaveRatchet(rPath, r); err != nil {
			t.Fatal(err)
		}
	}

	writeR(Ratchet{
		Version: 1,
		Limits:  RatchetLimits{NewFileMaxLOC: 800, FileBuffer: 50, MaxDupLines: 676, MaxCouplingEdges: 14},
		Files:   map[string]int{"a.go": 900, "b.go": 860},
		Funcs:   map[string]int{},
	})
	runGit("add", ".gitattributes", DefaultRatchetFile)
	runGit("commit", "-m", "base")

	// Branch A tightens dupLines 676 -> 660 and graduates a.go
	runGit("checkout", "-b", "branch-a")
	writeR(Ratchet{
		Version: 1,
		Limits:  RatchetLimits{NewFileMaxLOC: 800, FileBuffer: 50, MaxDupLines: 660, MaxCouplingEdges: 14},
		Files:   map[string]int{"b.go": 860},
		Funcs:   map[string]int{},
	})
	runGit("commit", "-am", "branch-a tighten")

	// Branch B tightens dupLines 676 -> 665 (same line!), coupling 14 -> 12, and graduates b.go
	runGit("checkout", "main")
	runGit("checkout", "-b", "branch-b")
	writeR(Ratchet{
		Version: 1,
		Limits:  RatchetLimits{NewFileMaxLOC: 800, FileBuffer: 50, MaxDupLines: 665, MaxCouplingEdges: 12},
		Files:   map[string]int{"a.go": 900},
		Funcs:   map[string]int{},
	})
	runGit("commit", "-am", "branch-b tighten")

	// Real git merge — would normally conflict on maxDupLines and files!
	runGit("checkout", "branch-a")
	runGit("merge", "--no-edit", "branch-b")

	raw, err := os.ReadFile(rPath)
	if err != nil {
		t.Fatal(err)
	}
	var got Ratchet
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("merged file invalid JSON: %v\n%s", err, raw)
	}
	if got.Limits.MaxDupLines != 660 || got.Limits.MaxCouplingEdges != 12 || len(got.Files) != 0 {
		t.Fatalf("unexpected git merge result: %+v", got)
	}
}

func TestKernelFunctionRatchetExemptionAndOptionalCap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// 250-line __simd_vf__ device kernel + 250-line plain host C++ function.
	makeBody := func(n int) string {
		var sb strings.Builder
		for i := 0; i < n; i++ {
			sb.WriteString("    acc += i;\n")
		}
		return sb.String()
	}
	src := "__simd_vf__ inline void HotKernel(__ubuf__ float* x, int n) {\n    int acc = 0;\n" +
		makeBody(245) + "}\n\n" +
		"void HostHelper(int n) {\n    int acc = 0;\n" +
		makeBody(245) + "}\n"
	if err := os.WriteFile(filepath.Join(dir, "op.asc"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	scan, err := ScanWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	// LongFuncs counts only non-kernel HostHelper, not HotKernel.
	if scan.Metrics.LongFuncs != 1 {
		t.Fatalf("LongFuncs = %d, want 1 (kernel must not be counted)", scan.Metrics.LongFuncs)
	}
	// Even under a strict business threshold (newFuncMaxLoc=80), default newKernelFuncMaxLoc=0 exempts HotKernel.
	strictRatchet := &Ratchet{
		Version: 1,
		Limits:  RatchetLimits{NewFileMaxLOC: 800, FileBuffer: 50, NewFuncMaxLOC: 80, FuncBuffer: 10},
		Files:   map[string]int{},
		Funcs:   map[string]int{},
	}
	res := EvaluateRatchet(scan, strictRatchet)
	longFuncViolations := 0
	for _, v := range res.Violations {
		if v.Rule == "new-long-func" {
			longFuncViolations++
			if strings.Contains(v.Message, "HotKernel") {
				t.Errorf("device kernel must be exempt when newKernelFuncMaxLoc==0: %+v", v)
			}
		}
	}
	if longFuncViolations != 1 {
		t.Errorf("expected exactly 1 new-long-func (HostHelper only), got %d (%+v)", longFuncViolations, res.Violations)
	}

	// Opt-in kernel cap: 300 allows 250-line HotKernel; 200 catches it.
	strictRatchet.Limits.NewKernelFuncMaxLOC = 300
	res300 := EvaluateRatchet(scan, strictRatchet)
	for _, v := range res300.Violations {
		if strings.Contains(v.Message, "HotKernel") {
			t.Errorf("250-line kernel must pass newKernelFuncMaxLoc=300: %+v", v)
		}
	}
	strictRatchet.Limits.NewKernelFuncMaxLOC = 200
	res200 := EvaluateRatchet(scan, strictRatchet)
	caughtKernel := false
	for _, v := range res200.Violations {
		if v.Rule == "new-long-func" && strings.Contains(v.Message, "HotKernel") {
			caughtKernel = true
		}
	}
	if !caughtKernel {
		t.Errorf("expected HotKernel to be caught when newKernelFuncMaxLoc=200, got %+v", res200.Violations)
	}

	// 3-way merge of newKernelFuncMaxLoc: 0 (exempt) vs 600 (enabled) must keep 600 (stricter), not 0!
	merged, _ := MergeRatchets(nil,
		&Ratchet{Version: 1, Limits: RatchetLimits{NewKernelFuncMaxLOC: 0}},
		&Ratchet{Version: 1, Limits: RatchetLimits{NewKernelFuncMaxLOC: 600}},
	)
	if merged.Limits.NewKernelFuncMaxLOC != 600 {
		t.Errorf("MergeRatchets(0 vs 600) = %d, want 600", merged.Limits.NewKernelFuncMaxLOC)
	}

	// Verify dep_guard preserves source dialect (c/cuda/ascendc) alongside family filter (cpp).
	specJSON := `{
  "version": 1,
  "probes": [
    {
      "id": "no-sdk-in-a5kit",
      "kind": "dep_guard",
      "metric": "a5kitSdkLeak",
      "lang": "cpp",
      "from": ["common/a5kit/**"],
      "forbid": ["kernel_operator.h", "<torch/**>"]
    },
    {
      "id": "deny-ascendc-private",
      "kind": "dep_guard",
      "metric": "denyAscendc",
      "lang": "ascendc",
      "forbid": ["private.h"]
    },
    {
      "id": "deny-cuda-private",
      "kind": "dep_guard",
      "metric": "denyCuda",
      "lang": "cuda",
      "forbid": ["private.h"]
    },
    {
      "id": "deny-c-private",
      "kind": "dep_guard",
      "metric": "denyC",
      "lang": "c",
      "forbid": ["private.h"]
    },
    {
      "id": "asc-files",
      "kind": "ir_query",
      "metric": "ascFiles",
      "lang": "ascendc",
      "field": "files",
      "agg": "sum"
    }
  ]
}`
	if err := os.MkdirAll(filepath.Join(dir, "common", "a5kit"), 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, content := range map[string]string{
		"common/a5kit/bad.h": "#include \"kernel_operator.h\"\n#include <torch/extension.h>\n",
		"private.h":          "#pragma once\n",
		"d.c":                "#include \"private.h\"\n",
		"d.cu":               "#include \"private.h\"\n",
		"d.asc":              "#include \"private.h\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, DefaultSpecFile), []byte(specJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	scan2, err := ScanWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyWorkspaceSpec(scan2, true, "local"); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]float64{"a5kitSdkLeak": 2, "denyAscendc": 1, "denyCuda": 1, "denyC": 1, "ascFiles": 2} {
		if scan2.CustomMetrics[k] != want {
			t.Errorf("%s = %v, want %v", k, scan2.CustomMetrics[k], want)
		}
	}
}
