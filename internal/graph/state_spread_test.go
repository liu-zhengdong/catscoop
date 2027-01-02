package graph_test

import (
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/lang/golang"
	"github.com/liu-zhengdong/catscoop/internal/lang/tsreact"
)

func analyzeGoMap(files map[string]string) map[string]*lang.FileIR {
	out := make(map[string]*lang.FileIR, len(files))
	for p, src := range files {
		ir := golang.Analyze(p, []byte(src), false)
		out[p] = &ir
	}
	return out
}

func TestAnalyzeStateSpread_GoMutableVsReadonlyAndDTO(t *testing.T) {
	t.Parallel()
	files := analyzeGoMap(map[string]string{
		"internal/engine/engine.go": `package engine
import "sync"
type Store struct{}
type Engine struct {
	mu    sync.Mutex
	store *Store
	slots map[string]int
}
func (e *Engine) Start() {
	e.mu.Lock()
	e.slots["a"] = 1
	e.mu.Unlock()
	_ = e.store
}
`,
		"internal/engine/steer.go": `package engine
func (e *Engine) Steer() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.slots["b"] = 2
	_ = e.store
}
`,
		"internal/engine/runner.go": `package engine
type turnRunner struct {
	e *Engine
}
func (tr *turnRunner) Finish() {
	tr.e.mu.Lock()
	defer tr.e.mu.Unlock()
	e := tr.e
	delete(e.slots, "a")
}
`,
		// Plain DTO struct read across files must NOT trigger shared state noise.
		"internal/accounts/types.go": `package accounts
type Account struct {
	ID   string
	Auth string
}
func (a Account) Label() string { return a.ID + a.Auth }
`,
		"internal/accounts/view.go": `package accounts
func Render(a Account) string { return a.Auth }
`,
		// Read-only injected dependency (Store.db) across files must NOT trigger noise.
		"internal/store/store.go": `package store
import "database/sql"
type Store struct { db *sql.DB }
func (s *Store) Ping() error { return s.db.Ping() }
`,
		"internal/store/query.go": `package store
func (s *Store) Query() { _ = s.db.Stats() }
`,
	})

	sum := graph.AnalyzeStateSpread(files)
	byKey := map[string]graph.SharedStateItem{}
	for _, st := range sum.SharedStates {
		byKey[st.Key] = st
	}

	// Engine.mu must include runner.go via ptr:Engine redirect (tr.e.mu.Lock()).
	mu, ok := byKey["internal/engine::Engine.mu"]
	if !ok {
		t.Fatalf("expected Engine.mu in shared states, got %+v", sum.SharedStates)
	}
	if mu.Files != 3 || mu.WriteFiles != 3 || mu.Spread != 4 {
		t.Fatalf("Engine.mu = %+v, want files=3 writeFiles=3 spread=4", mu)
	}

	// Engine.slots must include runner.go via local alias (e := tr.e; delete(e.slots, ...)).
	slots, ok := byKey["internal/engine::Engine.slots"]
	if !ok {
		t.Fatalf("expected Engine.slots in shared states, got %+v", sum.SharedStates)
	}
	if slots.Files != 3 || slots.WriteFiles != 3 {
		t.Fatalf("Engine.slots = %+v, want files=3 writeFiles=3", slots)
	}

	// Plain DTO Account.Auth and read-only Store.db must be excluded.
	if _, bad := byKey["internal/accounts::Account.Auth"]; bad {
		t.Fatalf("plain DTO Account.Auth should not be reported: %+v", byKey["internal/accounts::Account.Auth"])
	}
	if _, bad := byKey["internal/store::Store.db"]; bad {
		t.Fatalf("read-only injected dep Store.db should not be reported: %+v", byKey["internal/store::Store.db"])
	}
}

func TestAnalyzeStateSpread_GoSubStructUnrollAndSubPackageIsolation(t *testing.T) {
	t.Parallel()
	files := analyzeGoMap(map[string]string{
		"internal/server/server.go": `package server
import "sync"
type serverRemoteState struct {
	mu     sync.Mutex
	groups map[string]string
}
type Server struct {
	remoteState serverRemoteState
}
func (s *Server) Init() {
	s.remoteState.mu.Lock()
	s.remoteState.groups["g1"] = "ok"
	s.remoteState.mu.Unlock()
}
`,
		"internal/server/friends.go": `package server
func (s *Server) AddFriend() {
	s.remoteState.mu.Lock()
	defer s.remoteState.mu.Unlock()
	_ = s.remoteState.groups["g1"]
}
`,
		// Separate sub-package under internal/server/isolated has its own package boundary.
		"internal/server/isolated/handler.go": `package isolated
import "sync"
type Handler struct { mu sync.Mutex }
func (h *Handler) Handle() { h.mu.Lock(); h.mu.Unlock() }
`,
	})

	sum := graph.AnalyzeStateSpread(files)
	byKey := map[string]graph.SharedStateItem{}
	for _, st := range sum.SharedStates {
		byKey[st.Key] = st
	}
	if st, ok := byKey["internal/server::Server.remoteState.mu"]; !ok || st.Files != 2 || st.WriteFiles != 2 {
		t.Fatalf("expected unrolled Server.remoteState.mu across 2 files, got %+v", byKey)
	}
	if st, ok := byKey["internal/server::Server.remoteState.groups"]; !ok || st.Files != 2 {
		t.Fatalf("expected unrolled Server.remoteState.groups across 2 files, got %+v", byKey)
	}
	if _, ok := byKey["internal/server/isolated::Handler.mu"]; ok {
		t.Fatalf("single-file isolated subpackage should have zero shared state spread")
	}
}

func TestAnalyzeStateSpread_TSExportedMutableVsStaticLookup(t *testing.T) {
	t.Parallel()
	tsFiles := map[string]string{
		"web/src/lib/cache.ts": `
export const topicCache = new Map<string, string>();
export const staticKinds = new Set(["pdf", "png"]);
export let activeTopicId = "";
`,
		"web/src/components/Chat.tsx": `
import { topicCache, staticKinds, activeTopicId } from "../lib/cache";
export function useChat() {
  topicCache.set("a", activeTopicId);
  return staticKinds.has("pdf");
}
`,
		"web/src/components/Sidebar.tsx": `
import { topicCache as cache } from "../lib/cache";
export function clearSidebar() {
  cache.delete("a");
}
`,
	}
	irMap := map[string]*lang.FileIR{}
	for p, src := range tsFiles {
		ir := tsreact.Analyze(p, []byte(src), p[len(p)-1] == 'x', false)
		irMap[p] = &ir
	}

	sum := graph.AnalyzeStateSpread(irMap)
	byKey := map[string]graph.SharedStateItem{}
	for _, st := range sum.SharedStates {
		byKey[st.Key] = st
	}

	tc, ok := byKey["web/src/lib/cache.ts::topicCache"]
	if !ok {
		t.Fatalf("expected exported mutable Map topicCache in shared states, got %+v", sum.SharedStates)
	}
	if tc.Files != 3 || tc.WriteFiles != 2 {
		t.Fatalf("topicCache = %+v, want files=3 writeFiles=2", tc)
	}
	if _, ok := byKey["web/src/lib/cache.ts::activeTopicId"]; !ok {
		t.Fatalf("expected exported let activeTopicId in shared states, got %+v", sum.SharedStates)
	}
	if _, bad := byKey["web/src/lib/cache.ts::staticKinds"]; bad {
		t.Fatalf("unmutated static lookup Set staticKinds should not be reported")
	}
}
