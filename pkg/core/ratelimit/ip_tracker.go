package ratelimit

import (
	"context"
	"log/slog"
	"net/netip"
	"sync"
	"time"

	"github.com/quill-im/quill/pkg/core/metrics"
)

// Значения по умолчанию для IPAggregateTracker (ADR-0003).
const (
	DefaultIPTrackerRate       = 200.0              // сообщений в секунду на IP
	DefaultIPTrackerBurst      = 400.0              // максимальный burst на IP
	DefaultIPTrackerIdleExpiry = 10 * time.Minute   // время до удаления неактивного bucket
)

// IPAggregateTracker ограничивает суммарный трафик со всех pubkeys одного IP.
// Защищает от Sybil-атак, когда атакующий создаёт множество идентичностей.
type IPAggregateTracker struct {
	mu               sync.Mutex
	buckets          map[netip.Addr]*TokenBucket
	rate             float64
	burst            float64
	idleExpiry       time.Duration
	securityRecorder metrics.SecurityEventRecorder
}

// IPTrackerOption — функциональная опция для настройки IPAggregateTracker.
type IPTrackerOption func(*IPAggregateTracker)

// WithRate устанавливает rate (токенов/сек) для bucket'ов.
func WithRate(rate float64) IPTrackerOption {
	return func(t *IPAggregateTracker) {
		t.rate = rate
	}
}

// WithBurst устанавливает максимальный burst для bucket'ов.
func WithBurst(burst float64) IPTrackerOption {
	return func(t *IPAggregateTracker) {
		t.burst = burst
	}
}

// WithIdleExpiry устанавливает время жизни неактивного bucket.
func WithIdleExpiry(d time.Duration) IPTrackerOption {
	return func(t *IPAggregateTracker) {
		t.idleExpiry = d
	}
}

// WithIPSecurityRecorder устанавливает рекордер security событий.
func WithIPSecurityRecorder(recorder metrics.SecurityEventRecorder) IPTrackerOption {
	return func(t *IPAggregateTracker) {
		t.securityRecorder = recorder
	}
}

// NewIPAggregateTracker создаёт tracker с указанными опциями.
func NewIPAggregateTracker(opts ...IPTrackerOption) *IPAggregateTracker {
	t := &IPAggregateTracker{
		buckets:          make(map[netip.Addr]*TokenBucket),
		rate:             DefaultIPTrackerRate,
		burst:            DefaultIPTrackerBurst,
		idleExpiry:       DefaultIPTrackerIdleExpiry,
		securityRecorder: metrics.NopSecurityRecorder{},
	}

	for _, opt := range opts {
		opt(t)
	}

	return t
}

// Allow проверяет, разрешено ли сообщение с указанного IP.
// Возвращает true если разрешено, false если rate limit превышен (DropSilent).
func (t *IPAggregateTracker) Allow(ip netip.Addr) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	bucket, exists := t.buckets[ip]
	if !exists {
		bucket = NewTokenBucket(t.rate, t.burst)
		t.buckets[ip] = bucket
	}

	allowed := bucket.Allow()
	if !allowed {
		t.securityRecorder.Record(metrics.EventRateLimitIP)
	}
	return allowed
}

// Cleanup удаляет неактивные bucket'ы.
// Возвращает количество удалённых bucket'ов.
func (t *IPAggregateTracker) Cleanup() int {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := time.Now()
	deleted := 0

	for ip, bucket := range t.buckets {
		if now.Sub(bucket.LastActivity()) > t.idleExpiry {
			delete(t.buckets, ip)
			deleted++
		}
	}

	return deleted
}

// StartCleanup запускает периодическую очистку в фоне.
// Останавливается при отмене контекста.
// Возвращает канал, который закрывается когда goroutine завершается.
func (t *IPAggregateTracker) StartCleanup(ctx context.Context, interval time.Duration) <-chan struct{} {
	done := make(chan struct{})

	go func() {
		defer close(done)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				deleted := t.Cleanup()
				if deleted > 0 {
					remaining := t.Len()
					slog.Debug("ip aggregate tracker cleanup",
						slog.Int("deleted", deleted),
						slog.Int("remaining", remaining),
					)
				}
			}
		}
	}()

	return done
}

// Len возвращает количество отслеживаемых IP-адресов.
func (t *IPAggregateTracker) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.buckets)
}

// GetBucket возвращает bucket для IP (для тестов).
// Возвращает nil если bucket не существует.
func (t *IPAggregateTracker) GetBucket(ip netip.Addr) *TokenBucket {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buckets[ip]
}
