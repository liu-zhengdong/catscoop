package graph

import (
	"strings"
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

func TestDupCoverageAcrossSkippedWindows(t *testing.T) {
	t.Parallel()
	// Two shared runs separated by short lines whose windows fall below the size filter.
	run := strings.Repeat("sharedLongFunction();\n", 12)
	dt := NewDuplicationTracker()
	for path, gap := range map[string]string{"a.js": strings.Repeat("a;\n", 12), "b.js": strings.Repeat("b;\n", 24)} {
		dt.UpdateFile(path, "js", lang.ExtractDupFingerprint([]byte(run+gap+run)))
	}
	dup, total, _ := dt.Summary()
	pairs := dt.TopPairs(1)
	if dup != 48 || total != 84 || len(pairs) != 1 || pairs[0].DupLines != 24 || pairs[0].ShortFilePct != 67 {
		t.Fatalf("covered %d/%d, pairs %+v", dup, total, pairs)
	}
}
