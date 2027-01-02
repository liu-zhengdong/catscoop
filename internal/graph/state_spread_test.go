package graph_test

import (
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/graph"
	"github.com/liu-zhengdong/catscoop/internal/lang"
	"github.com/liu-zhengdong/catscoop/internal/lang/cpp"
	"github.com/liu-zhengdong/catscoop/internal/lang/golang"
	"github.com/liu-zhengdong/catscoop/internal/lang/python"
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
	// Excess sprawl tax: max(0, 3-3) + 2*max(0, 3-2) = 2.
	mu, ok := byKey["internal/engine::Engine.mu"]
	if !ok {
		t.Fatalf("expected Engine.mu in shared states, got %+v", sum.SharedStates)
	}
	if mu.Files != 3 || mu.WriteFiles != 3 || mu.Spread != 2 {
		t.Fatalf("Engine.mu = %+v, want files=3 writeFiles=3 spread=2", mu)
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
export const derivedKeys = new Set(["a", "b"].map((x) => x.toUpperCase()));
export let activeTopicId = "";
export function setActiveTopic(id: string) {
  activeTopicId = id;
}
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
	if tc.Files != 3 || tc.WriteFiles != 2 || tc.Spread != 0 {
		t.Fatalf("topicCache = %+v, want files=3 writeFiles=2 spread=0", tc)
	}
	if act, ok := byKey["web/src/lib/cache.ts::activeTopicId"]; !ok || act.Files != 2 || act.WriteFiles != 1 {
		t.Fatalf("expected exported let activeTopicId with decl-file write, got %+v (ok=%v)", act, ok)
	}
	if _, bad := byKey["web/src/lib/cache.ts::staticKinds"]; bad {
		t.Fatalf("unmutated static lookup Set staticKinds should not be reported")
	}
	if _, bad := byKey["web/src/lib/cache.ts::derivedKeys"]; bad {
		t.Fatalf("unmutated derived readonly Set derivedKeys should not be reported")
	}
}

func TestAnalyzeStateSpread_PythonMutableGlobalClassAndReadonlyTables(t *testing.T) {
	t.Parallel()
	pyFiles := map[string]string{
		"pkg/state.py": `
from dataclasses import dataclass
from enum import Enum
from pathlib import Path
import re
import threading
from typing import Optional

topic_cache: dict[str, int] = {}
state_lock = threading.Lock()
_GATE_SHA: Optional[str] = None
_LOCAL_ONLY: Optional[str] = None
PATCHED_TABLE = {"a": 1}

# Read-only nested lookup tables & immutable bindings must stay zero-noise.
MACHINE_DEFAULTS = {"200": (8, [-1, 2, 3])}
ARMS_CFG = {"full": {}, "static": {"use_growth": False}}
COMMENTED_CASES = [
    # section A
    ("W01", 8, [3, 3], (-2, 2)),
]
ALLOWED_EXT = {"png", "jpg"}
NAMES = ["alpha", "beta"]
FROZEN = frozenset(["x", "y"])
PATTERN = re.compile(r"^[a-z]+$")
CFG_PATH = Path("/tmp/cfg.json")
OFFSET_VAL = offset(16)

@dataclass
class JobSpec:
    name: str = ""

class Status(Enum):
    OK = 1

class Registry:
    items = {}

def set_gate(v: str) -> None:
    global _GATE_SHA, _LOCAL_ONLY
    _GATE_SHA = v
    _LOCAL_ONLY = v

def shadow_local() -> None:
    ALLOWED_EXT = {"tmp"}
    ALLOWED_EXT.add("local")
`,
		"pkg/worker.py": `
from typing import TYPE_CHECKING
from pkg.state import (
    topic_cache,
    state_lock,
    _GATE_SHA,
    PATCHED_TABLE,
    MACHINE_DEFAULTS,
    ARMS_CFG,
    COMMENTED_CASES,
    ALLOWED_EXT,
    NAMES,
    FROZEN,
    PATTERN,
    CFG_PATH,
    OFFSET_VAL,
    Registry,
)

if TYPE_CHECKING:
    from pkg.state import _LOCAL_ONLY

def run(k: str) -> int:
    with state_lock:
        topic_cache[k] = 1
        PATCHED_TABLE["b"] = 2
        Registry.items[k] = True
    return len(MACHINE_DEFAULTS) + len(ARMS_CFG) + len(COMMENTED_CASES) + len(ALLOWED_EXT) + len(NAMES) + len(FROZEN) + (1 if _GATE_SHA and PATTERN and CFG_PATH and OFFSET_VAL else 0)
`,
		"pkg/api.py": `
import pkg.state as st
from . import state as rel_state

def clear_item(k: str) -> None:
    with st.state_lock:
        st.topic_cache.pop(k, None)
        rel_state.Registry.items.pop(k, None)
    _ = st.MACHINE_DEFAULTS.get("200")
`,
		"pkg/reader.py": `
from pkg.state import topic_cache as tc, ALLOWED_EXT

def has_item(k: str) -> bool:
    return k in tc and "png" in ALLOWED_EXT
`,
	}

	irMap := make(map[string]*lang.FileIR, len(pyFiles))
	for p, src := range pyFiles {
		ir := python.Analyze(p, []byte(src), false)
		irMap[p] = &ir
	}

	sum := graph.AnalyzeStateSpread(irMap)
	byKey := map[string]graph.SharedStateItem{}
	for _, st := range sum.SharedStates {
		byKey[st.Key] = st
	}

	tc, ok := byKey["pkg/state.py::topic_cache"]
	if !ok || tc.Files != 4 || tc.WriteFiles != 2 || tc.Kind != "mut" {
		t.Fatalf("topic_cache = %+v (ok=%v), want files=4 writeFiles=2 kind=mut", tc, ok)
	}
	lk, ok := byKey["pkg/state.py::state_lock"]
	if !ok || lk.Files != 3 || lk.WriteFiles != 2 || lk.Kind != "lock" {
		t.Fatalf("state_lock = %+v (ok=%v), want files=3 writeFiles=2 kind=lock", lk, ok)
	}
	gate, ok := byKey["pkg/state.py::_GATE_SHA"]
	if !ok || gate.Files != 2 || gate.WriteFiles != 1 {
		t.Fatalf("_GATE_SHA = %+v (ok=%v), want files=2 writeFiles=1", gate, ok)
	}
	pt, ok := byKey["pkg/state.py::PATCHED_TABLE"]
	if !ok || pt.Files != 2 || pt.WriteFiles != 1 || pt.Kind != "dep-mut" {
		t.Fatalf("PATCHED_TABLE = %+v (ok=%v), want files=2 writeFiles=1 kind=dep-mut", pt, ok)
	}
	reg, ok := byKey["pkg/state.py::Registry.items"]
	if !ok || reg.Files != 3 || reg.WriteFiles != 2 {
		t.Fatalf("Registry.items = %+v (ok=%v), want files=3 writeFiles=2", reg, ok)
	}

	for _, clean := range []string{
		"pkg/state.py::_LOCAL_ONLY",
		"pkg/state.py::MACHINE_DEFAULTS",
		"pkg/state.py::ARMS_CFG",
		"pkg/state.py::COMMENTED_CASES",
		"pkg/state.py::ALLOWED_EXT",
		"pkg/state.py::NAMES",
		"pkg/state.py::FROZEN",
		"pkg/state.py::PATTERN",
		"pkg/state.py::CFG_PATH",
		"pkg/state.py::OFFSET_VAL",
	} {
		if bad, exists := byKey[clean]; exists {
			t.Fatalf("read-only/local Python symbol %s must not be reported: %+v", clean, bad)
		}
	}
}

func TestAnalyzeStateSpread_CppGlobalsClassHostAndZeroFalsePositives(t *testing.T) {
	t.Parallel()
	cppFiles := map[string]struct {
		tag string
		src string
	}{
		// 1. Stateful class + nested sub-struct + ptr redirect + multi-file host methods.
		"src/engine/engine.h": {tag: "cpp", src: `
#pragma once
#include <atomic>
#include <mutex>
#include <unordered_map>

struct SubState {
    std::atomic<uint64_t> epoch_{0};
};

class Engine {
public:
    mutable std::mutex mu_;
    std::unordered_map<int, int> slots_;
    SubState sub_;
    Engine* peer_ = nullptr;

    void TouchInline() {
        std::lock_guard<std::mutex> lk(mu_);
        slots_[0] = 1;
        sub_.epoch_.fetch_add(1);
    }
    void Init();
    void Run(Engine* other);
};

// Lock-free stateful host split across files with multi-file writes.
struct Pipeline {
    int stage_ = 0;
    void StepA();
    void StepB();
};

// Single-consumer extern must NOT be flagged.
extern int g_single_only;
`},
		"src/engine/engine_init.cpp": {tag: "cpp", src: `
#include "engine.h"
int g_single_only = 0;
static int file_private = 0;
namespace { int anon_private = 0; }

void Engine::Init() {
    std::unique_lock<std::mutex> lk(this->mu_);
    slots_.emplace(1, 2);
    g_single_only = 1;
    file_private++;
    anon_private++;
}

void Pipeline::StepA() {
    stage_ = 1;
}
`},
		"src/engine/engine_run.cpp": {tag: "cpp", src: `
#include "engine.h"
static int file_private = 0;
namespace { int anon_private = 0; }

void Engine::Run(Engine* other) {
    other->mu_.lock();
    auto* p = other->peer_;
    p->slots_.clear();
    sub_.epoch_.store(2);
    other->mu_.unlock();
    file_private += 2;
    anon_private += 2;
}

void Pipeline::StepB() {
    stage_ = 2;
}
`},
		// 2. Cross-directory mutable globals via shared header.
		"include/shared_state.h": {tag: "cpp", src: `
#pragma once
#include <atomic>
extern int g_mode;
inline std::atomic<int> g_inflight{0};
static int g_hdr_leak = 0;
inline constexpr uint32_t kStatSlotMain = 0U;
static constexpr int kEvtStatsRead = 6;
const char* const kTag = "v1";
`},
		"src/worker/w1.cpp": {tag: "cpp", src: `
#include "shared_state.h"
int g_mode = 0;
int runW1() {
    g_mode = 1;
    g_inflight.fetch_add(1);
    g_hdr_leak++;
    return int(kStatSlotMain) + kEvtStatsRead + int(kTag[0]);
}
`},
		"src/worker/w2.cpp": {tag: "cpp", src: `
#include "shared_state.h"
int runW2() {
    return g_mode + g_inflight.load() + g_hdr_leak + int(kStatSlotMain) + kEvtStatsRead;
}
`},
		// 3. Zero-overhead a5kit headers + AscendC POD DTOs + namespace free functions -> ZERO noise.
		"common/a5kit/host_workspace.h": {tag: "cpp", src: `
#pragma once
#include <atomic>
#include <mutex>
#include <vector>
namespace a5kit {
inline constexpr uint32_t kAlign = 32U;
struct UbArena {
    uint32_t offset = 0;
    __aicore__ inline constexpr uint32_t Alloc(uint32_t n) { offset += n; return offset; }
};
template <typename T>
class HostWorkspaceCache {
public:
    void* GetPtr(int dev) {
        std::lock_guard<std::mutex> lk(mu_);
        return entries_.empty() ? nullptr : &entries_[0];
    }
private:
    struct TlsSlot { int dev = -1; };
    static TlsSlot& tlsSlot() { static thread_local TlsSlot slot; return slot; }
    mutable std::mutex mu_;
    std::atomic<uint64_t> epoch_{1};
    std::vector<T> entries_;
};
} // namespace a5kit
`},
		"src/op_kernel/scan_launch.h": {tag: "ascendc", src: `
#pragma once
#include <cstdint>
struct SelScanShape {
    int64_t batch;
    int64_t length;
    int64_t dim;
    int64_t state;
};
namespace {
inline constexpr uint32_t kSlotAux = 64U;
}
`},
		"src/op_kernel/scan_v3.cpp": {tag: "ascendc", src: `
#include "scan_launch.h"
#include "a5kit/host_workspace.h"
__global__ __aicore__ void launchV3(SelScanShape sh) {
    static const int cores = 32;
    auto x = sh.batch + sh.length + int64_t(kSlotAux) + cores + a5kit::kAlign;
    (void)x;
}
`},
		"src/op_plugin/scan_plugin.cpp": {tag: "cpp", src: `
#include "../op_kernel/scan_launch.h"
#include "a5kit/host_workspace.h"
void* dispatchOp(SelScanShape sh) {
    static a5kit::HostWorkspaceCache<int> wsCache;
    if (sh.dim <= 0) return nullptr;
    return wsCache.GetPtr(int(sh.batch));
}
`},
		// 4. Separate TUs with same-named local classes & AscendC SIMT/VEC_SCOPE macros -> ZERO noise.
		"src/simt/k1.asc": {tag: "ascendc", src: `
#define LAUNCH_BOUND(x) __launch_bounds__(x)
class LocalTile {
public:
    int slot_ = 0;
    void Step() { slot_++; }
};
__simt_vf__ __aicore__ LAUNCH_BOUND(512) void simtA(int n) {
    __VEC_SCOPE__ {
        int cap = n;
        cap++;
    }
}
`},
		"src/simt/k2.asc": {tag: "ascendc", src: `
#define LAUNCH_BOUND(x) __launch_bounds__(x)
class LocalTile {
public:
    int slot_ = 0;
    void Step() { slot_ += 2; }
};
__simt_vf__ __aicore__ LAUNCH_BOUND(512) void simtB(int n) {
    __VEC_SCOPE__ {
        int cap = n;
        cap += 2;
    }
}
`},
	}

	irMap := make(map[string]*lang.FileIR, len(cppFiles))
	for p, item := range cppFiles {
		ir := cpp.AnalyzeWithTag(p, []byte(item.src), item.tag, false)
		irMap[p] = &ir
	}

	sum := graph.AnalyzeStateSpread(irMap)
	byState := map[string]graph.SharedStateItem{}
	for _, st := range sum.SharedStates {
		byState[st.Key] = st
	}
	byHost := map[string]graph.HostSpanItem{}
	for _, h := range sum.HostSpans {
		byHost[h.Key] = h
	}

	if mu, ok := byState["src/engine::Engine.mu_"]; !ok || mu.Files != 3 || mu.WriteFiles != 3 || mu.Kind != "lock" {
		t.Fatalf("Engine.mu_ = %+v (ok=%v), want files=3 writeFiles=3 kind=lock", mu, ok)
	}
	if slots, ok := byState["src/engine::Engine.slots_"]; !ok || slots.Files != 3 || slots.WriteFiles != 3 {
		t.Fatalf("Engine.slots_ = %+v (ok=%v), want files=3 writeFiles=3", slots, ok)
	}
	if ep, ok := byState["src/engine::Engine.sub_.epoch_"]; !ok || ep.Files != 2 || ep.WriteFiles != 2 {
		t.Fatalf("Engine.sub_.epoch_ = %+v (ok=%v), want files=2 writeFiles=2", ep, ok)
	}
	if st, ok := byState["src/engine::Pipeline.stage_"]; !ok || st.Files != 2 || st.WriteFiles != 2 {
		t.Fatalf("Pipeline.stage_ = %+v (ok=%v), want files=2 writeFiles=2", st, ok)
	}
	if h, ok := byHost["src/engine::Engine"]; !ok || h.Files != 3 || h.Methods != 3 {
		t.Fatalf("HostSpan Engine = %+v (ok=%v), want files=3 methods=3", h, ok)
	}
	if h, ok := byHost["src/engine::Pipeline"]; !ok || h.Files != 2 || h.Methods != 2 {
		t.Fatalf("HostSpan Pipeline = %+v (ok=%v), want files=2 methods=2", h, ok)
	}
	for _, wantGlobal := range []struct {
		key        string
		writeFiles int
	}{
		{"include::g_mode", 1},
		{"include::g_inflight", 1},
		{"include::g_hdr_leak", 1},
	} {
		g, ok := byState[wantGlobal.key]
		if !ok || g.Files != 2 || g.WriteFiles != wantGlobal.writeFiles {
			t.Fatalf("%s = %+v (ok=%v), want files=2 writeFiles=%d", wantGlobal.key, g, ok, wantGlobal.writeFiles)
		}
	}

	// Verify strict zero false positives on const/constexpr, .cpp internal linkage, POD DTOs, and a5kit.
	for _, forbidden := range []string{
		"src/engine::g_single_only",
		"src/engine::file_private",
		"src/engine::anon_private",
		"include::kStatSlotMain",
		"include::kEvtStatsRead",
		"include::kTag",
		"common/a5kit::kAlign",
		"common/a5kit::UbArena.offset",
		"common/a5kit::HostWorkspaceCache.mu_",
		"src/op_kernel::SelScanShape.batch",
		"src/op_kernel::kSlotAux",
		"src/simt::LocalTile.slot_",
		"src/simt::LAUNCH_BOUND",
		"src/simt::cap",
	} {
		if bad, exists := byState[forbidden]; exists {
			t.Fatalf("forbidden C++ symbol %s must not be reported: %+v", forbidden, bad)
		}
	}
	for _, forbiddenHost := range []string{
		"common/a5kit::a5kit",
		"common/a5kit::UbArena",
		"common/a5kit::HostWorkspaceCache",
		"src/simt::LocalTile",
	} {
		if bad, exists := byHost[forbiddenHost]; exists {
			t.Fatalf("forbidden C++ host %s must not be reported: %+v", forbiddenHost, bad)
		}
	}
}

func TestAnalyzeStateSpread_CalibratedZeroNoiseAndValueDTO(t *testing.T) {
	t.Parallel()
	files := analyzeGoMap(map[string]string{
		// 1. Immutable config field (zero writes) and constructor-only dep on a stateful struct
		// must be excluded, while cross-file runtime mutations beyond healthy local window count.
		"internal/svc/mgr.go": `package svc
import "sync"
type DB struct{}
type Manager struct {
	mu      sync.Mutex
	dir     string
	db      *DB
	counter int
}
func NewManager(dir string, db *DB) *Manager {
	m := &Manager{dir: dir}
	m.db = db
	return m
}
func (m *Manager) Dir() string { return m.dir }
func (m *Manager) Ping() { _ = m.db }
`,
		"internal/svc/a.go": `package svc
func (m *Manager) StepA() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.counter++
	_ = m.db
	return m.dir
}
`,
		"internal/svc/b.go": `package svc
func (m *Manager) StepB() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.counter++
	_ = m.db
	return m.dir
}
`,
		"internal/svc/c.go": `package svc
func (m *Manager) StepC() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.counter++
	_ = m.db
	return m.dir
}
`,
		// 2. Pure value-receiver DTO normalized by value across files must have ZERO noise.
		"internal/dto/types.go": `package dto
type ServerCfg struct {
	URL  string
	Args []string
}
func (c ServerCfg) IsRemote() bool { return c.URL != "" }
`,
		"internal/dto/norm.go": `package dto
func (c ServerCfg) Clean() ServerCfg {
	c.URL = "https://example.com"
	c.Args = nil
	return c
}
`,
		"internal/dto/format.go": `package dto
func Normalize(c ServerCfg) ServerCfg {
	c.URL = "https://fmt.example.com"
	c.Args = []string{"--ok"}
	return c
}
`,
	})

	sum := graph.AnalyzeStateSpread(files)
	byKey := map[string]graph.SharedStateItem{}
	for _, st := range sum.SharedStates {
		byKey[st.Key] = st
	}

	for _, cleanKey := range []string{
		"internal/svc::Manager.dir",
		"internal/svc::Manager.db",
		"internal/dto::ServerCfg.URL",
		"internal/dto::ServerCfg.Args",
	} {
		if bad, exists := byKey[cleanKey]; exists {
			t.Fatalf("immutable/constructor-only/value-DTO %s must be excluded: %+v", cleanKey, bad)
		}
	}

	// Manager.counter is written in a.go, b.go, c.go => files=3, wf=3, spread=max(0,3-3)+2*max(0,3-2)=2.
	cnt, ok := byKey["internal/svc::Manager.counter"]
	if !ok || cnt.Files != 3 || cnt.WriteFiles != 3 || cnt.Spread != 2 {
		t.Fatalf("Manager.counter = %+v (ok=%v), want files=3 writeFiles=3 spread=2", cnt, ok)
	}
	// Manager.mu spans a.go, b.go, c.go (3 files, 3 writes) => spread = 2.
	mu, ok := byKey["internal/svc::Manager.mu"]
	if !ok || mu.Files != 3 || mu.WriteFiles != 3 || mu.Spread != 2 {
		t.Fatalf("Manager.mu = %+v (ok=%v), want files=3 writeFiles=3 spread=2", mu, ok)
	}
	if sum.TotalSpread != 4 {
		t.Fatalf("TotalSpread = %d, want 4", sum.TotalSpread)
	}
}

func TestAnalyzeStateSpread_GoLockProxyPropagation(t *testing.T) {
	t.Parallel()
	files := analyzeGoMap(map[string]string{
		"internal/svc/manager.go": `package svc
import "sync"
type subState struct {
	mu sync.Mutex
}
func (s *subState) withSubLock(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn()
}
type Manager struct {
	mu  sync.Mutex
	sub subState
	cb  func()
}
func (m *Manager) withLock(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fn()
}
func (m *Manager) withLockChecked(ok bool, fn func() error) error {
	m.mu.Lock()
	if !ok {
		m.mu.Unlock()
		return nil
	}
	err := fn()
	m.mu.Unlock()
	return err
}
func (m *Manager) withForwardedLock(fn func()) {
	m.withLock(fn)
}
func (m *Manager) withWrappedForwardLock(fn func() error) error {
	var err error
	m.withLock(func() { err = fn() })
	return err
}
// Negative cases: must NOT attribute Manager.mu to callers.
func (m *Manager) RegisterCallback(fn func()) {
	m.mu.Lock()
	m.cb = fn
	m.mu.Unlock()
}
func (m *Manager) RunAfterUnlock(fn func()) {
	m.mu.Lock()
	m.mu.Unlock()
	fn()
}
func (m *Manager) SpawnAsync(fn func()) {
	m.mu.Lock()
	go fn()
	m.mu.Unlock()
}
func (m *Manager) ForEachNoLock(fn func()) {
	fn()
}
`,
		"internal/svc/caller1.go": `package svc
func (m *Manager) A() {
	m.withLock(func() {})
	m.sub.withSubLock(func() {})
}
`,
		"internal/svc/caller2.go": `package svc
func (m *Manager) noop() {}
func (m *Manager) B() {
	m.withLock(m.noop)
	m.sub.withSubLock(m.noop)
}
`,
		"internal/svc/caller3.go": `package svc
func (m *Manager) C() {
	_ = m.withLockChecked(true, func() error { return nil })
	m.sub.withSubLock(func() {})
}
`,
		"internal/svc/caller4.go": `package svc
func (m *Manager) D() {
	m.withForwardedLock(func() {})
}
`,
		"internal/svc/caller5.go": `package svc
func (m *Manager) E() {
	_ = m.withWrappedForwardLock(func() error { return nil })
}
`,
		// Caller using only negative-case methods must NOT be counted as holding Manager.mu.
		"internal/svc/clean_caller.go": `package svc
func (m *Manager) Clean() {
	m.RegisterCallback(func() {})
	m.RunAfterUnlock(func() {})
	m.SpawnAsync(func() {})
	m.ForEachNoLock(func() {})
}
`,
	})

	sum := graph.AnalyzeStateSpread(files)
	byKey := map[string]graph.SharedStateItem{}
	for _, st := range sum.SharedStates {
		byKey[st.Key] = st
	}

	// Manager.mu: manager.go + caller1..caller5 = 6 files / 6 writeFiles (clean_caller.go excluded!)
	mu, ok := byKey["internal/svc::Manager.mu"]
	if !ok || mu.Files != 6 || mu.WriteFiles != 6 || mu.Spread != 11 {
		t.Fatalf("Manager.mu = %+v (ok=%v), want files=6 writeFiles=6 spread=11", mu, ok)
	}
	// Manager.sub.mu: caller1..caller3 = 3 files / 3 writeFiles => spread = (3-3) + 2*(3-2) = 2.
	subMu, ok := byKey["internal/svc::Manager.sub.mu"]
	if !ok || subMu.Files != 3 || subMu.WriteFiles != 3 || subMu.Spread != 2 {
		t.Fatalf("Manager.sub.mu = %+v (ok=%v), want files=3 writeFiles=3 spread=2", subMu, ok)
	}
}
