package engine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassifyCommitSubject(t *testing.T) {
	cases := []struct {
		subject string
		wantFix bool
		kind    string
		role    string
	}{
		{"fix(api): guard nil token", true, "conventional", "fix"},
		{"bugfix: handle empty body", true, "conventional", "fix"},
		{"fix(deps): bump vite to 8.5", true, "deps", "fix"},
		{"[Bugfix][KV Connector] Reconcile local hits", true, "bracket", "fix"},
		{"codec: fix dead buffer slice", true, "scoped", "fix"},
		{"promql: fixes labelset collision", true, "scoped", "fix"},
		{"Revert \"feat: risky change\"", true, "revert", "fix"},
		{"修复跨端路径解析问题", true, "cjk", "fix"},
		{"feat(ui): add dark mode", false, "", "other"},
		{"docs: fix typo in README", false, "", "other"},
		{"test: fix flaky timeout", false, "", "other"},
		{"refactor(store): slim query helpers", false, "", "refactor"},
		{"chore(health): tighten ratchet", false, "", "refactor"},
	}
	for _, tc := range cases {
		got := ClassifyCommitSubject(tc.subject)
		if got.IsFix != tc.wantFix || got.FixKind != tc.kind || got.Role != tc.role {
			t.Errorf("ClassifyCommitSubject(%q) = %+v, want fix=%v kind=%q role=%q",
				tc.subject, got, tc.wantFix, tc.kind, tc.role)
		}
	}
}

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func makeGoLines(pkg, fn string, n int, marker string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\nfunc %s(x int) int {\n\tsum := x\n", pkg, fn)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "\tsum += %d // %s-%d\n", i+1, marker, i)
	}
	b.WriteString("\treturn sum\n}\n")
	return b.String()
}

func TestProveRepoEndToEndAndMoveFilter(t *testing.T) {
	dir := t.TempDir()
	runTestGit(t, dir, "init")
	runTestGit(t, dir, "checkout", "-b", "main")

	// Commit 0 (boundary): baseline repo with go.mod + two modules.
	writeTestFile(t, dir, "go.mod", "module example.com/demo\n\ngo 1.24\n")
	writeTestFile(t, dir, "internal/alpha/a.go", makeGoLines("alpha", "InitA", 8, "initA"))
	writeTestFile(t, dir, "internal/beta/b.go", makeGoLines("beta", "InitB", 8, "initB"))
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-m", "chore: initial commit")

	// Commit 1 (mature non-fix, >=10 added lines): introduces buggy line in alpha + stable helper lines.
	alphaV1 := makeGoLines("alpha", "InitA", 8, "initA") +
		"\nfunc Compute(v int) int {\n" +
		"\ta := v + 1\n\tb := a * 2\n\tc := b + 3\n\td := c - 4\n\te := d + 5\n" +
		"\tf := e + 6\n\tg := f + 7\n\th := g + 8\n\tbugVal := h / 0\n\treturn bugVal\n}\n"
	writeTestFile(t, dir, "internal/alpha/a.go", alphaV1)
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-m", "feat(alpha): add Compute pipeline")

	// Commit 2 (mature non-fix, >=10 added lines): adds beta logic that will only be verbatim-moved later.
	betaV1 := makeGoLines("beta", "InitB", 8, "initB") +
		"\nfunc FormatErr(code int) string {\n" +
		"\tif code == 1 { return \"e1\" }\n\tif code == 2 { return \"e2\" }\n" +
		"\tif code == 3 { return \"e3\" }\n\tif code == 4 { return \"e4\" }\n" +
		"\tif code == 5 { return \"e5\" }\n\tif code == 6 { return \"e6\" }\n" +
		"\tif code == 7 { return \"e7\" }\n\tif code == 8 { return \"e8\" }\n" +
		"\treturn \"ok\"\n}\n"
	writeTestFile(t, dir, "internal/beta/b.go", betaV1)
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-m", "feat(beta): add FormatErr helper")

	// Commit 3 (bracket fix — vLLM style!): fixes real bug in alpha AND touches beta (cross-module!).
	alphaV2 := strings.Replace(alphaV1, "\tbugVal := h / 0\n", "\tbugVal := h + 1\n", 1)
	writeTestFile(t, dir, "internal/alpha/a.go", alphaV2)
	writeTestFile(t, dir, "internal/beta/extra.go", "package beta\n\nfunc Tag() string { return \"v2\" }\n")
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-m", "[Bugfix] alpha: avoid divide by zero and update beta tag")

	// Commit 4 (same-file verbatim move in a fix commit — Spring AI 023867c8 regression test!):
	// Moves a mid-function line verbatim into a new helper at EOF; must NOT blame Commit 2!
	betaMoved := strings.Replace(betaV1, "\tif code == 3 { return \"e3\" }\n", "\tif v := formatMid(code); v != \"\" { return v }\n", 1) +
		"\nfunc formatMid(code int) string {\n\tif code == 3 { return \"e3\" }\n\treturn \"\"\n}\n"
	writeTestFile(t, dir, "internal/beta/b.go", betaMoved)
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-m", "beta: fix mid formatting helper extraction")

	// Commit 5 (tail commit — inside Horizon=2, must be excluded from mature denominator).
	writeTestFile(t, dir, "internal/alpha/tail.go", makeGoLines("alpha", "TailOnly", 12, "tail"))
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-m", "feat(alpha): tail feature inside horizon")

	// Commit 6 (fix deleting extra.go to verify deleted-file parent module resolution).
	if err := os.Remove(filepath.Join(dir, "internal/beta/extra.go")); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", "-A")
	runTestGit(t, dir, "commit", "-m", "fix(beta): drop obsolete extra tag")

	rep, err := ProveRepo(dir, ProveOptions{Limit: 50, Horizon: 2, MinAdd: 10, Since: "none"})
	if err != nil {
		t.Fatalf("ProveRepo failed: %v", err)
	}

	// Verify strict right-censoring: commits 0 (boundary) and 5,6 (tail H=2) excluded.
	// Mature non-fix commits >=10 lines: Commit 1 (alpha, linked!) & Commit 2 (beta, NOT linked thanks to move filter!).
	if rep.Linkage.NonFix.Mature != 2 {
		t.Fatalf("Mature non-fix = %d, want 2 (coverage=%+v)", rep.Linkage.NonFix.Mature, rep.Coverage)
	}
	if rep.Linkage.NonFix.Linked != 1 {
		t.Fatalf("Linked non-fix = %d, want 1 (Commit 1 linked, Commit 2 protected by same-file move filter)", rep.Linkage.NonFix.Linked)
	}
	if rep.Coverage.SameFileMoveLinesFiltered < 1 {
		t.Fatalf("expected SameFileMoveLinesFiltered >= 1, got %d", rep.Coverage.SameFileMoveLinesFiltered)
	}

	// Verify bracket + scoped + conventional fix classification all landed.
	if rep.Coverage.FixKinds["bracket"] != 1 || rep.Coverage.FixKinds["scoped"] != 1 || rep.Coverage.FixKinds["conventional"] != 1 {
		t.Fatalf("unexpected FixKinds: %+v", rep.Coverage.FixKinds)
	}

	// Verify cross-module fix share using canonical FileIR.Module (including deleted file in Commit 6).
	if !rep.CrossModule.Estimable || rep.CrossModule.MappedFixes != 3 || rep.CrossModule.MultiModuleFixes != 1 {
		t.Fatalf("unexpected CrossModule: %+v (unmapped=%d)", rep.CrossModule, rep.Coverage.UnmappedModuleFixes)
	}
	if rep.Coverage.UnmappedModuleFixes != 0 {
		t.Fatalf("expected 0 unmapped fixes (deleted file should map from parent), got %d", rep.Coverage.UnmappedModuleFixes)
	}

	// Format smoke check for all 3 formats.
	for _, f := range []string{"text", "json", "markdown"} {
		out, err := FormatProveReport(rep, f)
		if err != nil || strings.TrimSpace(out) == "" {
			t.Fatalf("FormatProveReport(%q) failed: %v", f, err)
		}
	}
}

func TestCommonWeightedRates(t *testing.T) {
	// Pre: 100 small (10% linked), 10 large (50% linked) -> raw = 15/110 = 13.6%
	// Post: 10 small (10% linked), 100 large (50% linked) -> raw = 51/110 = 46.4%
	// True underlying rate per bucket is IDENTICAL! Common-weighted rate MUST be identical (30.0% vs 30.0%)!
	pre := []LinkageBucket{
		{Bucket: "10-49", Mature: 100, Linked: 10},
		{Bucket: "200+", Mature: 10, Linked: 5},
	}
	post := []LinkageBucket{
		{Bucket: "10-49", Mature: 10, Linked: 1},
		{Bucket: "200+", Mature: 100, Linked: 50},
	}
	p1, p2 := computeCommonWeightedRates(pre, post)
	if p1 == nil || p2 == nil || *p1 != 30.0 || *p2 != 30.0 {
		t.Fatalf("common-weighted rates = (%v, %v), want (30.0, 30.0)", p1, p2)
	}
}
