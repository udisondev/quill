package core

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestConnEventLimiter_Allow(t *testing.T) {
	limiter := NewConnEventLimiter(100, 200)

	// First request should be allowed
	if !limiter.Allow("node-1") {
		t.Error("first request should be allowed")
	}

	// Check that bucket was created
	if limiter.Size() != 1 {
		t.Errorf("Size: got %d, want 1", limiter.Size())
	}
}

func TestConnEventLimiter_AllowN(t *testing.T) {
	limiter := NewConnEventLimiter(100, 200)

	// Request 50 tokens - should be allowed (burst = 200)
	if !limiter.AllowN("node-1", 50) {
		t.Error("AllowN(50) should be allowed with burst=200")
	}

	// Request another 100 - should be allowed (150 total from 200 burst)
	if !limiter.AllowN("node-1", 100) {
		t.Error("AllowN(100) should be allowed")
	}

	// Request 100 more - should be denied (would need 250 total from 200 burst)
	if limiter.AllowN("node-1", 100) {
		t.Error("AllowN(100) should be denied when only 50 tokens left")
	}
}

func TestConnEventLimiter_RateLimit(t *testing.T) {
	// Low rate for testing
	limiter := NewConnEventLimiter(10, 10)

	// Exhaust the bucket
	for range 10 {
		if !limiter.Allow("node-1") {
			t.Error("should allow first 10 requests")
		}
	}

	// Next request should be denied
	if limiter.Allow("node-1") {
		t.Error("should deny request when bucket is empty")
	}
}

func TestConnEventLimiter_Burst(t *testing.T) {
	limiter := NewConnEventLimiter(100, 50)

	// Should allow burst of 50 requests
	allowed := 0
	for range 100 {
		if limiter.Allow("node-1") {
			allowed++
		}
	}

	if allowed != 50 {
		t.Errorf("allowed: got %d, want 50 (burst limit)", allowed)
	}
}

func TestConnEventLimiter_MultipleNodes(t *testing.T) {
	limiter := NewConnEventLimiter(10, 10)

	// Each node has its own bucket
	for i := range 5 {
		nodeID := fmt.Sprintf("node-%d", i)
		if !limiter.Allow(nodeID) {
			t.Errorf("first request from %s should be allowed", nodeID)
		}
	}

	if limiter.Size() != 5 {
		t.Errorf("Size: got %d, want 5", limiter.Size())
	}

	// Exhaust one node's bucket
	for range 9 {
		limiter.Allow("node-0")
	}

	// node-0 should be denied
	if limiter.Allow("node-0") {
		t.Error("node-0 should be denied after exhausting bucket")
	}

	// Other nodes should still be allowed
	for i := 1; i < 5; i++ {
		nodeID := fmt.Sprintf("node-%d", i)
		if !limiter.Allow(nodeID) {
			t.Errorf("%s should still be allowed", nodeID)
		}
	}
}

func TestConnEventLimiter_Cleanup(t *testing.T) {
	limiter := NewConnEventLimiter(100, 200)

	// Create buckets
	limiter.Allow("node-1")
	limiter.Allow("node-2")
	limiter.Allow("node-3")

	if limiter.Size() != 3 {
		t.Fatalf("Size: got %d, want 3", limiter.Size())
	}

	// Simulate time passing for node-1 and node-2
	limiter.mu.Lock()
	limiter.buckets["node-1"].SetLastUpdate(time.Now().Add(-15 * time.Minute))
	limiter.buckets["node-2"].SetLastUpdate(time.Now().Add(-15 * time.Minute))
	limiter.mu.Unlock()

	// Cleanup with 10 minute idle threshold
	removed := limiter.Cleanup(10 * time.Minute)

	if removed != 2 {
		t.Errorf("removed: got %d, want 2", removed)
	}

	if limiter.Size() != 1 {
		t.Errorf("Size after cleanup: got %d, want 1", limiter.Size())
	}

	// node-3 should still exist
	limiter.mu.RLock()
	_, exists := limiter.buckets["node-3"]
	limiter.mu.RUnlock()

	if !exists {
		t.Error("node-3 bucket should still exist")
	}
}

func TestConnEventLimiter_Remove(t *testing.T) {
	limiter := NewConnEventLimiter(100, 200)

	limiter.Allow("node-1")
	limiter.Allow("node-2")

	if limiter.Size() != 2 {
		t.Fatalf("Size: got %d, want 2", limiter.Size())
	}

	limiter.Remove("node-1")

	if limiter.Size() != 1 {
		t.Errorf("Size after remove: got %d, want 1", limiter.Size())
	}

	// Remove non-existent node should not panic
	limiter.Remove("node-999")
}

func TestConnEventLimiter_Reset(t *testing.T) {
	limiter := NewConnEventLimiter(100, 200)

	for i := range 10 {
		limiter.Allow(fmt.Sprintf("node-%d", i))
	}

	if limiter.Size() != 10 {
		t.Fatalf("Size: got %d, want 10", limiter.Size())
	}

	limiter.Reset()

	if limiter.Size() != 0 {
		t.Errorf("Size after reset: got %d, want 0", limiter.Size())
	}
}

func TestNewDefaultConnEventLimiter(t *testing.T) {
	limiter := NewDefaultConnEventLimiter()

	// Should use default values: rate=100, burst=200
	// Exhaust burst
	allowed := 0
	for range 300 {
		if limiter.Allow("node-1") {
			allowed++
		}
	}

	// Should allow exactly 200 (burst limit)
	if allowed != 200 {
		t.Errorf("allowed: got %d, want 200 (default burst)", allowed)
	}
}

func TestConnEventLimiter_Concurrent(t *testing.T) {
	limiter := NewConnEventLimiter(1000, 1000)

	var wg sync.WaitGroup
	allowed := make([]int, 10)

	// 10 goroutines, each making 100 requests for different nodes
	for i := range 10 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			nodeID := fmt.Sprintf("node-%d", idx)
			for range 100 {
				if limiter.Allow(nodeID) {
					allowed[idx]++
				}
			}
		}(i)
	}

	wg.Wait()

	// Each node should have allowed ~100 requests (burst=1000)
	for i, count := range allowed {
		if count != 100 {
			t.Errorf("node-%d allowed: got %d, want 100", i, count)
		}
	}

	if limiter.Size() != 10 {
		t.Errorf("Size: got %d, want 10", limiter.Size())
	}
}

func TestConnEventLimiter_ConcurrentSameNode(t *testing.T) {
	limiter := NewConnEventLimiter(100, 100)

	var wg sync.WaitGroup
	var mu sync.Mutex
	totalAllowed := 0

	// 10 goroutines, each making 50 requests for the SAME node
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if limiter.Allow("node-shared") {
					mu.Lock()
					totalAllowed++
					mu.Unlock()
				}
			}
		}()
	}

	wg.Wait()

	// Total allowed should be exactly 100 (burst limit)
	if totalAllowed != 100 {
		t.Errorf("totalAllowed: got %d, want 100 (burst limit)", totalAllowed)
	}
}

func TestConnEventLimiter_Refill(t *testing.T) {
	// Very low rate for testing refill
	limiter := NewConnEventLimiter(10, 10)

	// Exhaust the bucket
	for range 10 {
		limiter.Allow("node-1")
	}

	// Should be denied
	if limiter.Allow("node-1") {
		t.Error("should be denied when bucket is empty")
	}

	// Simulate time passing (1 second = 10 tokens refilled)
	limiter.mu.Lock()
	limiter.buckets["node-1"].SetLastUpdate(time.Now().Add(-1 * time.Second))
	limiter.mu.Unlock()

	// Now should be allowed (tokens refilled)
	if !limiter.Allow("node-1") {
		t.Error("should be allowed after refill")
	}
}
