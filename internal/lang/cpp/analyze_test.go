package cpp

import (
	"slices"
	"strings"
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

func TestAnalyzeLexicalBoundariesAndQualifiers(t *testing.T) {
	t.Parallel()
	src := []byte(`#pragma once
// #include "fake_in_line_comment.h"
// continued line comment \
#include "fake_in_continued_comment.h"
/*
#include "fake_in_block_comment.h"
void fake_func() { if (a) {} }
*/
#include <cstdint>
#include <vector>
#include "a5kit/align.h"
#include "local_helper.h"

#define A5KIT_INLINE __aicore__ inline
#define MULTILINE_MACRO(x) \
    do { \
        if (x) { break; } \
    } while (0)

const char* raw_sql = R"delim(
#include "fake_in_raw_string.h"
void not_a_func() { if (1) {} }
)delim";

namespace a5kit {

struct alignas(64) UbArena {
    uint32_t offset = 0;
    uint32_t capacity = 0;
    uint16_t h, w_in, rows;
    static constexpr uint32_t kAlign = 32;
    static_assert(kAlign == 32);

    A5KIT_INLINE constexpr explicit UbArena(uint32_t cap) : offset(0), capacity(cap) {}

    template <uint32_t Align = 32>
    A5KIT_INLINE constexpr uint32_t AllocBytes(uint32_t bytes) {
        const uint32_t mask = 1'000'000u;
        return bytes > mask ? bytes : (offset + bytes);
    }

    ~UbArena() {}
    uint32_t operator()(uint32_t x) const noexcept { return x; }
};

struct Node* make_node(int n, bool a, bool b, bool c) {
    if (n > 0) {
        for (int i = 0; i < n; ++i) {
            if (a && b && c) return nullptr;
        }
    }
    return nullptr;
}

template <typename T>
__simd_vf__ inline void HotVecKernel(
    __ubuf__ T* dst,
    __gm__ const T* src,
    __cbuf__ float* workspace,
    bool f1, bool f2, bool f3,
    int n)
{
#ifdef FAST_PATH
    if (n > 64) {
#else
    if (n > 32) {
#endif
        for (int i = 0; i < n; ++i) {
            dst[i] = src[i];
        }
    }
}

extern "C" __global__ __aicore__ void LaunchEntry(GM_ADDR x, GM_ADDR y) {
    if (x != nullptr) {
        HotVecKernel<float>(nullptr, nullptr, nullptr, true, false, true, 128);
    }
}

__host__ auto LaunchCuda(int grid, int block) -> int {
    LaunchEntry<<<grid, block>>>(nullptr, nullptr);
    return grid > 0 ? block : 0;
}

} // namespace a5kit
`)

	ir := AnalyzeWithTag("common/a5kit/demo.asc", src, "ascendc", false)
	if ir.Module != "common/a5kit" {
		t.Fatalf("Module = %q, want common/a5kit", ir.Module)
	}
	if ir.ParseError != "" {
		t.Fatalf("unexpected ParseError: %s", ir.ParseError)
	}

	// Verify include extraction: real system vs local only, zero comment/raw-string leaks.
	wantSpecs := []string{"<cstdint>", "<vector>", "a5kit/align.h", "local_helper.h"}
	var gotSpecs []string
	for _, imp := range ir.Imports {
		gotSpecs = append(gotSpecs, imp.Spec)
		if strings.HasPrefix(imp.Spec, "<") && imp.Runtime {
			t.Errorf("system include %q must have Runtime=false", imp.Spec)
		}
		if !strings.HasPrefix(imp.Spec, "<") && !imp.Runtime {
			t.Errorf("local include %q must have Runtime=true", imp.Spec)
		}
	}
	if !slices.Equal(gotSpecs, wantSpecs) {
		t.Fatalf("imports = %v, want %v", gotSpecs, wantSpecs)
	}

	// Verify extracted functions, kernel tagging, and branch counts.
	byName := map[string]lang.FuncInfo{}
	for _, fn := range ir.Functions {
		byName[fn.DisplayName] = fn
	}
	for _, fake := range []string{"fake_func", "not_a_func"} {
		if _, ok := byName[fake]; ok {
			t.Errorf("comment/raw-string function %q must not be parsed", fake)
		}
	}
	wantFuncs := []struct {
		disp     string
		kernel   bool
		minBr    int
	}{
		{"UbArena::UbArena", true, 0},
		{"UbArena::AllocBytes", true, 1},
		{"UbArena::~UbArena", false, 0},
		{"UbArena::operator()", false, 0},
		{"make_node", false, 3},
		{"HotVecKernel", true, 2},
		{"LaunchEntry", true, 1},
		{"LaunchCuda", false, 1},
	}
	for _, tc := range wantFuncs {
		fn, ok := byName[tc.disp]
		if !ok {
			t.Errorf("missing function %q in %+v", tc.disp, ir.Functions)
			continue
		}
		if fn.Kernel != tc.kernel {
			t.Errorf("%s: Kernel=%v, want %v", tc.disp, fn.Kernel, tc.kernel)
		}
		if fn.Branches < tc.minBr {
			t.Errorf("%s: Branches=%d, want >=%d", tc.disp, fn.Branches, tc.minBr)
		}
	}

	// Only non-kernel make_node should trigger cpp/flag-explosion; HotVecKernel must be exempt.
	flagHits := 0
	for _, f := range ir.Findings {
		if f.Rule == "cpp/flag-explosion" {
			flagHits++
			if f.Symbol != "make_node" {
				t.Errorf("unexpected cpp/flag-explosion on %q", f.Symbol)
			}
		}
	}
	if flagHits != 1 {
		t.Errorf("expected 1 cpp/flag-explosion finding, got %d (%+v)", flagHits, ir.Findings)
	}
}

func TestWideStructAndTestMacros(t *testing.T) {
	t.Parallel()
	var sb strings.Builder
	sb.WriteString("struct HugeState {\n")
	for i := 0; i < 30; i++ {
		sb.WriteString("    int f" + strings.Repeat("x", 1) + ";\n")
	}
	sb.WriteString("};\n")
	sb.WriteString("// catscoop:allow hardware descriptor\nstruct AllowedDesc {\n")
	for i := 0; i < 32; i++ {
		sb.WriteString("    uint32_t d;\n")
	}
	sb.WriteString("};\n")

	ir := Analyze("src/core/state.h", []byte(sb.String()), false)
	if len(ir.ClassFields) != 2 || ir.ClassFields[0].Fields != 30 || ir.ClassFields[1].Fields != 32 {
		t.Fatalf("unexpected ClassFields: %+v", ir.ClassFields)
	}
	wideHits := 0
	for _, f := range ir.Findings {
		if f.Rule == "cpp/wide-struct" {
			wideHits++
			if f.Symbol != "HugeState" {
				t.Errorf("unexpected cpp/wide-struct symbol %q", f.Symbol)
			}
		}
	}
	if wideHits != 1 {
		t.Errorf("expected 1 cpp/wide-struct (AllowedDesc suppressed), got %d", wideHits)
	}

	testSrc := []byte("#include <gtest/gtest.h>\n" +
		"TEST(AlignSuite, PowerOfTwo) {\n" +
		"    ASSERT_EQ(32, 32);\n" +
		"}\n" +
		"TEST_F(ArenaFixture, SkipCase) {\n" +
		"    GTEST_" + "SKIP() << \"no npu\";\n" +
		"}\n" +
		"TEST_CASE(\"catch2 case\") {\n" +
		"    REQUIRE(true);\n" +
		"}\n")
	irTest := Analyze("tests/align_test.cpp", testSrc, true)
	if !irTest.IsTest || irTest.TestCases != 3 || irTest.TestSkips != 1 {
		t.Fatalf("unexpected C++ test metrics: isTest=%v cases=%d skips=%d", irTest.IsTest, irTest.TestCases, irTest.TestSkips)
	}
}

func TestPreprocStringsSplitFuncHeadersAndBraceCtor(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		src       string
		wantImps  int
		wantFuncs []string
		wantMinL  int
	}{
		{
			name: "macro-string-with-slash-star",
			src: "#define GLOB \"dir/*\"\n#include \"private.h\"\nvoid host(int n) {\n    ++n;\n    ++n;\n}\nvoid tail() {}\n",
			wantImps:  1,
			wantFuncs: []string{"host", "tail"},
			wantMinL:  4,
		},
		{
			name: "split-func-header-across-if-else",
			src: "#if defined(FAST)\nvoid host(int n) {\n#else\nvoid host(long n) {\n#endif\n    ++n;\n    ++n;\n}\nvoid tail() {}\n",
			wantImps:  0,
			wantFuncs: []string{"host", "tail"},
			wantMinL:  5,
		},
		{
			name: "brace-ctor-member-initializer",
			src: "struct Task {\n    int x;\n    Task(int n) : x{n} {\n        ++n;\n        ++n;\n        ++n;\n    }\n};\n",
			wantImps:  0,
			wantFuncs: []string{"Task::Task"},
			wantMinL:  5,
		},
		{
			name: "alignas-derived-struct-with-method",
			src: "struct Base {};\nstruct alignas(64) Task : public Base {\n    void host(int n) {\n        ++n;\n        ++n;\n        ++n;\n    }\n};\n",
			wantImps:  0,
			wantFuncs: []string{"Task::host"},
			wantMinL:  5,
		},
		{
			name: "ascendc-unparenthesized-if-macro",
			src: "__global__ __aicore__ void mix_k(int n) {\n    if ASCEND_IS_AIV {\n        ++n;\n    }\n    if ASCEND_IS_AIC {\n        --n;\n    }\n}\n",
			wantImps:  0,
			wantFuncs: []string{"mix_k"},
			wantMinL:  8,
		},
	}
	for _, tc := range cases {
		ir := Analyze("op.cpp", []byte(tc.src), false)
		if len(ir.Imports) != tc.wantImps {
			t.Errorf("%s: imports=%d, want %d (%+v)", tc.name, len(ir.Imports), tc.wantImps, ir.Imports)
		}
		var got []string
		maxLOC := 0
		for _, fn := range ir.Functions {
			got = append(got, fn.DisplayName)
			maxLOC = max(maxLOC, fn.LOC)
		}
		if !slices.Equal(got, tc.wantFuncs) || maxLOC < tc.wantMinL {
			t.Errorf("%s: funcs=%v maxLOC=%d, want funcs=%v maxLOC>=%d", tc.name, got, maxLOC, tc.wantFuncs, tc.wantMinL)
		}
	}
}
