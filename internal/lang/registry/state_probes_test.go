package registry_test

import (
	"testing"

	"github.com/liu-zhengdong/catscoop/internal/lang/registry"
)

func TestJavaStateMachineProbes(t *testing.T) {
	t.Parallel()
	src := []byte(`package com.demo.collab;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.Executor;
import java.util.concurrent.RejectedExecutionException;
import org.springframework.data.redis.core.StringRedisTemplate;
import org.springframework.scheduling.annotation.Scheduled;

public class DeliveryStore {
    private final StringRedisTemplate redisTemplate;
    private final Set<String> delivering = ConcurrentHashMap.newKeySet();
    private final Map<String, Object> pendingEdits = new ConcurrentHashMap<>();
    private final Set<String> restoring = ConcurrentHashMap.newKeySet();
    private Executor restoreExecutor;

    @Scheduled(fixedDelay = 30000)
    public void recheck() {}

    public void runComplex(String id, boolean interrupted, boolean fromRecovery, boolean silentIm) {
    }

    public void okTwoFlags(String id, boolean a, boolean b) {}

    public void leakyLaunch(String id) {
        if (!restoring.add(id)) {
            return;
        }
        try {
            restoreExecutor.execute(() -> restoring.remove(id));
        } catch (RejectedExecutionException e) {
            restoring.remove(id);
        }
    }

    public void safeLaunch(String id) {
        if (!restoring.add(id)) {
            return;
        }
        try {
            restoreExecutor.execute(() -> restoring.remove(id));
        } catch (RuntimeException e) {
            restoring.remove(id);
        }
    }
}
`)
	ir, ok := registry.Analyze("impl/src/main/java/com/demo/collab/DeliveryStore.java", src)
	if !ok {
		t.Fatal("expected java detection")
	}
	if ir.StateSurface == nil || ir.StateSurface.MutableFields < 3 || ir.StateSurface.RemoteStores != 1 || ir.StateSurface.AsyncEntries != 1 {
		t.Fatalf("unexpected Java StateSurface: %+v", ir.StateSurface)
	}
	if !hasRule(ir.Findings, "java/dual-state-fallback") {
		t.Errorf("missing java/dual-state-fallback in %+v", ir.Findings)
	}
	if !hasRule(ir.Findings, "java/flag-explosion") {
		t.Errorf("missing java/flag-explosion in %+v", ir.Findings)
	}
	claimCnt := 0
	for _, f := range ir.Findings {
		if f.Rule == "java/unguarded-claim" {
			claimCnt++
		}
	}
	if claimCnt != 1 {
		t.Errorf("expected exactly 1 java/unguarded-claim (leakyLaunch only, not safeLaunch), got %d (%+v)", claimCnt, ir.Findings)
	}
}

func TestGoStateMachineProbes(t *testing.T) {
	t.Parallel()
	src := []byte(`package worker
import "sync"
type RedisClient interface{}
type Coordinator struct {
	mu      sync.Mutex
	pending map[string]int
	client  *redis.Client
}
func (c *Coordinator) Dispatch(id string, force, silent, retry bool) {
	go func() {}()
}
func (c *Coordinator) LeakyUpdate(id string) bool {
	c.mu.Lock()
	if id == "" {
		return false
	}
	c.pending[id] = 1
	c.mu.Unlock()
	return true
}
func (c *Coordinator) SafeUpdate(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id == "" {
		return false
	}
	c.pending[id] = 1
	return true
}
`)
	ir, ok := registry.Analyze("internal/worker/coord.go", src)
	if !ok {
		t.Fatal("expected go detection")
	}
	if ir.StateSurface == nil || ir.StateSurface.MutableFields < 2 || ir.StateSurface.RemoteStores != 1 || ir.StateSurface.AsyncEntries != 1 {
		t.Fatalf("unexpected Go StateSurface: %+v", ir.StateSurface)
	}
	if !hasRule(ir.Findings, "go/dual-state-fallback") {
		t.Errorf("missing go/dual-state-fallback in %+v", ir.Findings)
	}
	if !hasRule(ir.Findings, "go/flag-explosion") {
		t.Errorf("missing go/flag-explosion in %+v", ir.Findings)
	}
	claimCnt := 0
	for _, f := range ir.Findings {
		if f.Rule == "go/unguarded-claim" {
			claimCnt++
		}
	}
	if claimCnt != 1 {
		t.Errorf("expected 1 go/unguarded-claim (LeakyUpdate only), got %d (%+v)", claimCnt, ir.Findings)
	}
}

func TestPolyglotStateMachineProbes(t *testing.T) {
	t.Parallel()

	// TypeScript
	tsSrc := []byte(`import Redis from "ioredis";
const cache = new Map<string, string>();
const inFlight = new Set<string>();
setInterval(() => {}, 5000);
export function dispatch(id: string, force: boolean, silent: boolean, retry = false) {}
`)
	irTS, ok := registry.Analyze("src/queue/dispatcher.ts", tsSrc)
	if !ok {
		t.Fatal("expected ts detection")
	}
	if !hasRule(irTS.Findings, "ts/dual-state-fallback") || !hasRule(irTS.Findings, "ts/flag-explosion") {
		t.Errorf("expected ts state findings, got %+v", irTS.Findings)
	}

	// Python
	pySrc := []byte(`import redis
pending = {}
active = set()

@shared_task
def run_job(job_id: str, force: bool, dry_run: bool, silent=False):
    pass
`)
	irPy, ok := registry.Analyze("src/jobs/runner.py", pySrc)
	if !ok {
		t.Fatal("expected python detection")
	}
	if !hasRule(irPy.Findings, "python/dual-state-fallback") || !hasRule(irPy.Findings, "python/flag-explosion") {
		t.Errorf("expected python state findings, got %+v (ss=%+v)", irPy.Findings, irPy.StateSurface)
	}

	// Rust
	rsSrc := []byte(`use redis::Client;
use std::sync::Mutex;
use std::collections::HashMap;
pub struct Broker {
    locks: Mutex<HashMap<String, i32>>,
    seen: Mutex<Vec<String>>,
}
impl Broker {
    pub fn schedule(&self, force: bool, retry: bool, silent: bool) {
        tokio::spawn(async {});
    }
}
`)
	irRs, ok := registry.Analyze("src/broker/mod.rs", rsSrc)
	if !ok {
		t.Fatal("expected rust detection")
	}
	if !hasRule(irRs.Findings, "rust/dual-state-fallback") || !hasRule(irRs.Findings, "rust/flag-explosion") {
		t.Errorf("expected rust state findings, got %+v (ss=%+v)", irRs.Findings, irRs.StateSurface)
	}

	// Swift
	swSrc := []byte(`import RediStack
class SyncStore {
    @Published var items: [String: Int] = [:]
    var pending: Set<String> = []
    func sync(force: Bool, silent: Bool, retry: Bool = false) {
        Timer.scheduledTimer(withTimeInterval: 5, repeats: true) { _ in }
    }
}
`)
	irSw, ok := registry.Analyze("Sources/Sync/SyncStore.swift", swSrc)
	if !ok {
		t.Fatal("expected swift detection")
	}
	if !hasRule(irSw.Findings, "swift/dual-state-fallback") || !hasRule(irSw.Findings, "swift/flag-explosion") {
		t.Errorf("expected swift state findings, got %+v (ss=%+v)", irSw.Findings, irSw.StateSurface)
	}
}

func TestStaticLookupContainersNotCountedAsMutableState(t *testing.T) {
	t.Parallel()

	tsSrc := []byte(`
const IMAGE_EXT = new Set(["png", "jpg", "webp"]);
const MIME_MAP = new Map<string, string>([["png", "image/png"]]);
const liveCache = new Map<string, number>();
const liveSeen = new Set<string>();
`)
	irTS, ok := registry.Analyze("web/src/lib/workFileKind.ts", tsSrc)
	if !ok {
		t.Fatal("expected ts detection")
	}
	if irTS.StateSurface == nil || irTS.StateSurface.MutableFields != 2 {
		t.Fatalf("expected 2 empty mutable TS containers (excluding pre-populated Set/Map constants), got %+v", irTS.StateSurface)
	}

	pySrc := []byte(`
ALLOWED_EXT = {"png", "jpg"}
MIME_MAP = {"png": "image/png"}
STATIC_SET = set(["a", "b"])
STATIC_DICT = dict([("a", 1)])
live_cache = {}
live_seen = set()
`)
	irPy, ok := registry.Analyze("src/lib/kinds.py", pySrc)
	if !ok {
		t.Fatal("expected python detection")
	}
	if irPy.StateSurface == nil || irPy.StateSurface.MutableFields != 2 {
		t.Fatalf("expected 2 empty mutable Python containers (excluding static lookup literals), got %+v", irPy.StateSurface)
	}
}
