//go:build goexperiment.synctest

package ratelimit

import (
	"context"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"
)

func TestIPAggregateTracker_StartCleanup_Synctest(t *testing.T) {
	synctest.Run(func() {
		tracker := NewIPAggregateTracker(
			WithRate(10),
			WithBurst(10),
			WithIdleExpiry(10*time.Millisecond),
		)

		ip := netip.MustParseAddr("192.168.1.1")
		tracker.Allow(ip)

		if tracker.Len() != 1 {
			t.Fatalf("Len() = %d, want 1", tracker.Len())
		}

		// Запускаем cleanup горутину
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		tracker.StartCleanup(ctx, 5*time.Millisecond)

		// В synctest bubble time.Sleep выполняется мгновенно
		// Ждём достаточно времени для срабатывания cleanup
		time.Sleep(20 * time.Millisecond)
		synctest.Wait()

		if tracker.Len() != 0 {
			t.Errorf("Len() after cleanup = %d, want 0", tracker.Len())
		}
	})
}

func TestIPAggregateTracker_Cleanup_Synctest(t *testing.T) {
	synctest.Run(func() {
		tracker := NewIPAggregateTracker(
			WithRate(10),
			WithBurst(10),
			WithIdleExpiry(50*time.Millisecond),
		)

		ip1 := netip.MustParseAddr("192.168.1.1")
		ip2 := netip.MustParseAddr("192.168.1.2")

		tracker.Allow(ip1)
		tracker.Allow(ip2)

		if tracker.Len() != 2 {
			t.Fatalf("Len() = %d, want 2", tracker.Len())
		}

		// Ждём истечения idle expiry
		time.Sleep(60 * time.Millisecond)
		synctest.Wait()

		deleted := tracker.Cleanup()
		if deleted != 2 {
			t.Errorf("Cleanup() = %d, want 2", deleted)
		}

		if tracker.Len() != 0 {
			t.Errorf("Len() after cleanup = %d, want 0", tracker.Len())
		}
	})
}

func TestIPAggregateTracker_RateLimitRecovery_Synctest(t *testing.T) {
	synctest.Run(func() {
		tracker := NewIPAggregateTracker(
			WithRate(100), // 100 токенов/сек
			WithBurst(10),
		)

		ip := netip.MustParseAddr("192.168.1.1")

		// Исчерпать burst
		for range 10 {
			tracker.Allow(ip)
		}

		// Должен быть заблокирован
		if tracker.Allow(ip) {
			t.Error("should be rate limited after burst exhausted")
		}

		// Ждём восстановления токенов: 50ms при rate=100 = 5 токенов
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()

		// Должен быть разрешён после восстановления
		if !tracker.Allow(ip) {
			t.Error("should be allowed after token recovery")
		}
	})
}
