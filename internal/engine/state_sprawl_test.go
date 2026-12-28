package engine

import (
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/lang"
)

func TestCollectStateSprawlHotspotsSurvivesFileSplitting(t *testing.T) {
	t.Parallel()
	// Even after splitting one giant stateful class into 3 small files in the same module,
	// module-level aggregation must still surface the state-sprawl hotspot.
	files := map[string]*lang.FileIR{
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

	hotspots := collectStateSprawlHotspots(files)
	if len(hotspots) != 1 {
		t.Fatalf("expected 1 module state-sprawl hotspot, got %d: %+v", len(hotspots), hotspots)
	}
	h := hotspots[0]
	if h.Kind != "state-sprawl" || h.Symbol != "com.demo.collab" || h.Path != "impl/src/main/java/com/demo/collab/Store.java" {
		t.Errorf("unexpected hotspot: %+v", h)
	}
	if h.Score != 5*12+2*15+3*10+40 {
		t.Errorf("unexpected score %d, want %d", h.Score, 5*12+2*15+3*10+40)
	}
}
