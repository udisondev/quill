package ratelimit

import (
	"net/netip"
	"sync"
	"testing"
	"time"
)

func TestIPAggregateTracker_Allow(t *testing.T) {
	tests := []struct {
		name      string
		rate      float64
		burst     float64
		requests  int  // сколько запросов сделать перед проверкой
		wantAllow bool
	}{
		{
			name:      "first request allowed",
			rate:      10,
			burst:     10,
			requests:  0,
			wantAllow: true,
		},
		{
			name:      "within burst allowed",
			rate:      10,
			burst:     10,
			requests:  5,
			wantAllow: true,
		},
		{
			name:      "burst exhausted denied",
			rate:      10,
			burst:     10,
			requests:  10,
			wantAllow: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tracker := NewIPAggregateTracker(
				WithRate(tt.rate),
				WithBurst(tt.burst),
			)
			ip := netip.MustParseAddr("192.168.1.1")

			for range tt.requests {
				tracker.Allow(ip)
			}

			got := tracker.Allow(ip)
			if got != tt.wantAllow {
				t.Errorf("Allow() = %v, want %v", got, tt.wantAllow)
			}
		})
	}
}

func TestIPAggregateTracker_DifferentIPs(t *testing.T) {
	tracker := NewIPAggregateTracker(
		WithRate(10),
		WithBurst(5),
	)

	ip1 := netip.MustParseAddr("192.168.1.1")
	ip2 := netip.MustParseAddr("192.168.1.2")

	// Исчерпать лимит для ip1
	for range 5 {
		tracker.Allow(ip1)
	}

	// ip1 должен быть заблокирован
	if tracker.Allow(ip1) {
		t.Error("ip1 should be rate limited")
	}

	// ip2 должен быть разрешён (отдельный bucket)
	if !tracker.Allow(ip2) {
		t.Error("ip2 should be allowed (separate bucket)")
	}
}

func TestIPAggregateTracker_IPv4AndIPv6(t *testing.T) {
	tracker := NewIPAggregateTracker(
		WithRate(10),
		WithBurst(5),
	)

	ipv4 := netip.MustParseAddr("192.168.1.1")
	ipv6 := netip.MustParseAddr("2001:db8::1")

	// Исчерпать лимит для IPv4
	for range 5 {
		tracker.Allow(ipv4)
	}

	// IPv4 заблокирован
	if tracker.Allow(ipv4) {
		t.Error("IPv4 should be rate limited")
	}

	// IPv6 разрешён (отдельный bucket)
	if !tracker.Allow(ipv6) {
		t.Error("IPv6 should be allowed")
	}

	// Проверяем что оба IP отслеживаются
	if tracker.Len() != 2 {
		t.Errorf("Len() = %d, want 2", tracker.Len())
	}
}

func TestIPAggregateTracker_Cleanup(t *testing.T) {
	tracker := NewIPAggregateTracker(
		WithRate(10),
		WithBurst(10),
		WithIdleExpiry(50*time.Millisecond),
	)

	ip1 := netip.MustParseAddr("192.168.1.1")
	ip2 := netip.MustParseAddr("192.168.1.2")

	// Создаём bucket'ы
	tracker.Allow(ip1)
	tracker.Allow(ip2)

	if tracker.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", tracker.Len())
	}

	// Устанавливаем lastUpdate в прошлое для обоих bucket'ов
	pastTime := time.Now().Add(-100 * time.Millisecond)
	tracker.GetBucket(ip1).SetLastUpdate(pastTime)
	tracker.GetBucket(ip2).SetLastUpdate(pastTime)

	deleted := tracker.Cleanup()
	if deleted != 2 {
		t.Errorf("Cleanup() = %d, want 2", deleted)
	}

	if tracker.Len() != 0 {
		t.Errorf("Len() after cleanup = %d, want 0", tracker.Len())
	}
}

func TestIPAggregateTracker_CleanupKeepsActive(t *testing.T) {
	tracker := NewIPAggregateTracker(
		WithRate(10),
		WithBurst(10),
		WithIdleExpiry(100*time.Millisecond),
	)

	ip1 := netip.MustParseAddr("192.168.1.1")
	ip2 := netip.MustParseAddr("192.168.1.2")

	// Создаём bucket'ы
	tracker.Allow(ip1)
	tracker.Allow(ip2)

	// ip1 — активен (недавнее время)
	// ip2 — неактивен (время в прошлом > idleExpiry)
	tracker.GetBucket(ip2).SetLastUpdate(time.Now().Add(-200 * time.Millisecond))

	deleted := tracker.Cleanup()
	if deleted != 1 {
		t.Errorf("Cleanup() = %d, want 1", deleted)
	}

	if tracker.Len() != 1 {
		t.Errorf("Len() after cleanup = %d, want 1", tracker.Len())
	}
}

func TestIPAggregateTracker_StartCleanup(t *testing.T) {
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

	// Устанавливаем lastUpdate в прошлое ДО запуска cleanup горутины
	tracker.GetBucket(ip).SetLastUpdate(time.Now().Add(-50 * time.Millisecond))

	// Теперь запускаем cleanup
	tracker.StartCleanup(t.Context(), 5*time.Millisecond)

	// Polling: ждём автоматической очистки
	if !waitForCondition(t, 100*time.Millisecond, func() bool {
		return tracker.Len() == 0
	}) {
		t.Errorf("Len() after auto cleanup = %d, want 0", tracker.Len())
	}
}

func TestIPAggregateTracker_ConcurrentAccess(t *testing.T) {
	tracker := NewIPAggregateTracker(
		WithRate(1000),
		WithBurst(1000),
	)

	var wg sync.WaitGroup
	ips := []netip.Addr{
		netip.MustParseAddr("192.168.1.1"),
		netip.MustParseAddr("192.168.1.2"),
		netip.MustParseAddr("192.168.1.3"),
		netip.MustParseAddr("2001:db8::1"),
		netip.MustParseAddr("2001:db8::2"),
	}

	// Запускаем горутины для конкурентного доступа
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				for _, ip := range ips {
					tracker.Allow(ip)
				}
				tracker.Len()
			}
		}()
	}

	wg.Wait()

	// Проверяем что все IP отслеживаются
	if tracker.Len() != len(ips) {
		t.Errorf("Len() = %d, want %d", tracker.Len(), len(ips))
	}

	// Cleanup должен работать после конкурентного доступа
	tracker.Cleanup()
}

func TestIPAggregateTracker_DefaultValues(t *testing.T) {
	tracker := NewIPAggregateTracker()

	// Проверяем что значения по умолчанию применены
	// Делаем burst + 1 запросов — последний должен быть отклонён
	ip := netip.MustParseAddr("192.168.1.1")

	allowed := 0
	for range int(DefaultIPTrackerBurst) + 1 {
		if tracker.Allow(ip) {
			allowed++
		}
	}

	if allowed != int(DefaultIPTrackerBurst) {
		t.Errorf("allowed %d requests, want %d (default burst)", allowed, int(DefaultIPTrackerBurst))
	}
}

func TestIPAggregateTracker_RateLimitRecovery(t *testing.T) {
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

	// Симулируем прошедшее время: 50ms назад = 5 токенов при rate=100
	bucket := tracker.GetBucket(ip)
	bucket.SetLastUpdate(time.Now().Add(-50 * time.Millisecond))

	// Должен быть разрешён после восстановления
	if !tracker.Allow(ip) {
		t.Error("should be allowed after token recovery")
	}
}

func TestIPAggregateTracker_FunctionalOptions(t *testing.T) {
	customRate := 50.0
	customBurst := 100.0
	customExpiry := 5 * time.Minute

	tracker := NewIPAggregateTracker(
		WithRate(customRate),
		WithBurst(customBurst),
		WithIdleExpiry(customExpiry),
	)

	ip := netip.MustParseAddr("192.168.1.1")

	// Проверяем burst
	allowed := 0
	for range int(customBurst) + 1 {
		if tracker.Allow(ip) {
			allowed++
		}
	}

	if allowed != int(customBurst) {
		t.Errorf("allowed %d requests, want %d (custom burst)", allowed, int(customBurst))
	}
}

// waitForCondition — polling helper для асинхронных тестов.
func waitForCondition(t *testing.T, timeout time.Duration, condition func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}
