package ratelimit

import (
	"sync"
	"time"

	"github.com/quill-im/quill/pkg/core/metrics"
)

const (
	// DefaultConnEventRate — базовая скорость для ConnEvent rate limiting.
	// 100 событий в секунду на ноду согласно ADR-0003.
	DefaultConnEventRate = 100.0

	// DefaultConnEventBurst — максимальный burst для ConnEvent.
	// 200 событий согласно ADR-0003.
	DefaultConnEventBurst = 200.0

	// DefaultConnEventCleanupInterval — интервал очистки неактивных buckets.
	DefaultConnEventCleanupInterval = 5 * time.Minute

	// DefaultConnEventMaxIdle — максимальное время неактивности bucket.
	DefaultConnEventMaxIdle = 10 * time.Minute
)

// ConnEventLimiter ограничивает скорость ConnEvent от каждой ноды.
// Использует TokenBucket для каждой ноды отдельно.
// Защита от gossip flooding: нода не может отправлять больше 100 ConnEvent/sec.
type ConnEventLimiter struct {
	mu               sync.RWMutex
	buckets          map[string]*TokenBucket
	rate             float64
	burst            float64
	securityRecorder metrics.SecurityEventRecorder
}

// ConnEventLimiterOption настраивает ConnEventLimiter.
type ConnEventLimiterOption func(*ConnEventLimiter)

// WithConnEventSecurityRecorder устанавливает рекордер security событий.
func WithConnEventSecurityRecorder(recorder metrics.SecurityEventRecorder) ConnEventLimiterOption {
	return func(l *ConnEventLimiter) {
		l.securityRecorder = recorder
	}
}

// NewConnEventLimiter создаёт новый limiter с указанными параметрами.
func NewConnEventLimiter(rate, burst float64, opts ...ConnEventLimiterOption) *ConnEventLimiter {
	l := &ConnEventLimiter{
		buckets:          make(map[string]*TokenBucket),
		rate:             rate,
		burst:            burst,
		securityRecorder: metrics.NopSecurityRecorder{},
	}

	for _, opt := range opts {
		opt(l)
	}

	return l
}

// NewDefaultConnEventLimiter создаёт limiter с параметрами по умолчанию.
// rate = 100 events/sec, burst = 200.
func NewDefaultConnEventLimiter(opts ...ConnEventLimiterOption) *ConnEventLimiter {
	return NewConnEventLimiter(DefaultConnEventRate, DefaultConnEventBurst, opts...)
}

// Allow проверяет, может ли нода отправить ConnEvent.
// Возвращает true если rate limit не превышен, false если превышен.
func (l *ConnEventLimiter) Allow(nodeID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	bucket, ok := l.buckets[nodeID]
	if !ok {
		bucket = NewTokenBucket(l.rate, l.burst)
		l.buckets[nodeID] = bucket
	}

	allowed := bucket.Allow()
	if !allowed {
		l.securityRecorder.Record(metrics.EventRateLimitConnEvent)
	}
	return allowed
}

// AllowN проверяет, может ли нода отправить n ConnEvent.
func (l *ConnEventLimiter) AllowN(nodeID string, n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	bucket, ok := l.buckets[nodeID]
	if !ok {
		bucket = NewTokenBucket(l.rate, l.burst)
		l.buckets[nodeID] = bucket
	}

	allowed := bucket.AllowN(float64(n))
	if !allowed {
		l.securityRecorder.Record(metrics.EventRateLimitConnEvent)
	}
	return allowed
}

// Cleanup удаляет неактивные buckets для освобождения памяти.
// Bucket удаляется если он не использовался дольше maxIdle.
func (l *ConnEventLimiter) Cleanup(maxIdle time.Duration) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	removed := 0

	for nodeID, bucket := range l.buckets {
		if now.Sub(bucket.LastActivity()) > maxIdle {
			delete(l.buckets, nodeID)
			removed++
		}
	}

	return removed
}

// Size возвращает текущее количество отслеживаемых нод.
func (l *ConnEventLimiter) Size() int {
	l.mu.RLock()
	defer l.mu.RUnlock()

	return len(l.buckets)
}

// Remove удаляет bucket для указанной ноды.
// Используется при отключении ноды от кластера.
func (l *ConnEventLimiter) Remove(nodeID string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	delete(l.buckets, nodeID)
}

// Reset сбрасывает все buckets.
// Используется в тестах.
func (l *ConnEventLimiter) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.buckets = make(map[string]*TokenBucket)
}

// GetBucket возвращает bucket для nodeID (для тестов).
// Возвращает nil если bucket не существует.
func (l *ConnEventLimiter) GetBucket(nodeID string) *TokenBucket {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.buckets[nodeID]
}
