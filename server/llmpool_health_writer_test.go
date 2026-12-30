// Ported from IcebergN2026/artex-ld@f89a374 server/llmpool_health_writer_test.go
package server

import (
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

// countingHealthStore is an in-memory llmHealthStore for deterministic writer
// assertions. It never opens DB connections, so the goroutine delta only
// reflects the registry wrapper under test.
type countingHealthStore struct {
	mu     sync.Mutex
	saves  int
	clears int
}

func (s *countingHealthStore) SaveLLMHealth(db.LLMHealth) error {
	s.mu.Lock()
	s.saves++
	s.mu.Unlock()
	return nil
}

func (s *countingHealthStore) ClearLLMHealth(int64) error {
	s.mu.Lock()
	s.clears++
	s.mu.Unlock()
	return nil
}

func (s *countingHealthStore) LoadLLMHealth() ([]db.LLMHealth, error) { return nil, nil }

// TestLLMHealthRegistryBoundedWriter proves that 5000 circuit-breaker events no
// longer spawn 5000 goroutines: the registry funnels all persistence through a
// single writer with a bounded queue. Using an injected in-memory store keeps
// the assertion independent of unrelated background goroutines and lazy DB
// connection goroutines from other tests.
func TestLLMHealthRegistryBoundedWriter(t *testing.T) {
	store := &countingHealthStore{}
	before := runtime.NumGoroutine()
	reg := newLLMHealthRegistryWithStore(store)
	for range 5000 {
		reg.Trip(999999, "synthetic", true) // 每次 Trip 都触发 persist
		reg.Pass(999999)                    // 每次 Pass 都触发 forget
	}
	if delta := runtime.NumGoroutine() - before; delta > 2 {
		t.Fatalf("熔断事件导致 goroutine 无界增长: delta=%d(应为单 writer,<=2)", delta)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		store.mu.Lock()
		saves, clears := store.saves, store.clears
		store.mu.Unlock()
		if saves > 0 && clears > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("单 writer 未消费队列: saves=%d clears=%d", saves, clears)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
