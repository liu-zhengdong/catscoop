package engine

import (
	"fmt"
	"strings"
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

func TestCollectStateSprawlHotspotsSurvivesFileSplitting(t *testing.T) {
	t.Parallel()
	// Even after splitting one giant stateful class into 3 small files in the same module,
	// module-level density must stay invariant and still surface the state-sprawl hotspot.
	single := map[string]*lang.FileIR{
		"impl/src/main/java/com/demo/collab/GodStore.java": {
			Path: "impl/src/main/java/com/demo/collab/GodStore.java", Lang: "java", Module: "com.demo.collab", LOC: 530,
			StateSurface: &lang.StateSurface{MutableFields: 5, RemoteStores: 2, AsyncEntries: 3},
		},
	}
	split := map[string]*lang.FileIR{
		"impl/src/main/java/com/demo/collab/Store.java": {
			Path: "impl/src/main/java/com/demo/collab/Store.java", Lang: "java", Module: "com.demo.collab", LOC: 200,
			StateSurface: &lang.StateSurface{MutableFields: 3, RemoteStores: 2},
		},
		"impl/src/main/java/com/demo/collab/Wake.java": {
			Path: "impl/src/main/java/com/demo/collab/Wake.java", Lang: "java", Module: "com.demo.collab", LOC: 180,
			StateSurface: &lang.StateSurface{MutableFields: 2, AsyncEntries: 2},
		},
		"impl/src/main/java/com/demo/collab/Facade.java": {
			Path: "impl/src/main/java/com/demo/collab/Facade.java", Lang: "java", Module: "com.demo.collab", LOC: 150,
			StateSurface: &lang.StateSurface{AsyncEntries: 1},
		},
		"impl/src/main/java/com/demo/clean/Dto.java": {
			Path: "impl/src/main/java/com/demo/clean/Dto.java", Lang: "java", Module: "com.demo.clean", LOC: 90,
			StateSurface: &lang.StateSurface{MutableFields: 1},
		},
	}

	singleHotspots := collectStateSprawlHotspots(single)
	splitHotspots := collectStateSprawlHotspots(split)
	if len(splitHotspots) != 1 || len(singleHotspots) != 1 {
		t.Fatalf("expected 1 module state-sprawl hotspot, got single=%d split=%d", len(singleHotspots), len(splitHotspots))
	}
	h := splitHotspots[0]
	if h.Kind != "state-sprawl" || h.Symbol != "com.demo.collab" || h.Path != "impl/src/main/java/com/demo/collab/Store.java" {
		t.Errorf("unexpected hotspot: %+v", h)
	}
	// raw = 5*12 + 2*15 + 3*10 + 40 = 160; density = round(160 / 0.53) = 302 (invariant under split).
	if h.Score != 302 || singleHotspots[0].Score != h.Score {
		t.Errorf("expected split-invariant score 302, got single=%d split=%d", singleHotspots[0].Score, h.Score)
	}
	if !strings.Contains(h.Metric, "模块密度 302/kL") {
		t.Errorf("expected density label in metric, got %q", h.Metric)
	}
}

func TestCollectStateSprawlSkipsSparseUtilityBucketAndFlagsHeavyPeakFile(t *testing.T) {
	t.Parallel()
	files := map[string]*lang.FileIR{}
	// 30 independent utility files in web/src/lib, each lightly stateful (1 mut + 1 async in 300 LOC):
	// raw sum would be 660, but density is 73/kL and topWeight is 22 -> must NOT spam radar.
	for i := range 30 {
		p := fmt.Sprintf("web/src/lib/util_%02d.ts", i)
		files[p] = &lang.FileIR{
			Path: p, Lang: "ts", Module: "web/src/lib", LOC: 300,
			StateSurface: &lang.StateSurface{MutableFields: 1, AsyncEntries: 1},
		}
	}
	// Large Go package with 15 clean files + 1 genuinely heavy state-machine file (15 mut = topWeight 180).
	for i := range 15 {
		p := fmt.Sprintf("internal/server/handler_%02d.go", i)
		files[p] = &lang.FileIR{Path: p, Lang: "go", Module: "internal/server", LOC: 400}
	}
	files["internal/server/server.go"] = &lang.FileIR{
		Path: "internal/server/server.go", Lang: "go", Module: "internal/server", LOC: 600,
		StateSurface: &lang.StateSurface{MutableFields: 15},
	}

	hotspots := collectStateSprawlHotspots(files)
	if len(hotspots) != 1 {
		t.Fatalf("expected only heavy peak-file module, got %d: %+v", len(hotspots), hotspots)
	}
	h := hotspots[0]
	if h.Symbol != "internal/server" || h.Path != "internal/server/server.go" || h.Score != 180 {
		t.Errorf("unexpected hotspot: %+v", h)
	}
	if !strings.Contains(h.Metric, "峰值文件 15 可变态") {
		t.Errorf("expected peak-file label in metric, got %q", h.Metric)
	}
}
