package ratelimit

import (
	"sync"
	"time"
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
	mu      sync.RWMutex
	buckets map[string]*TokenBucket
	rate    float64
	burst   float64
}

// NewConnEventLimiter создаёт новый limiter с указанными параметрами.
func NewConnEventLimiter(rate, burst float64) *ConnEventLimiter {
	return &ConnEventLimiter{
		buckets: make(map[string]*TokenBucket),
		rate:    rate,
		burst:   burst,
	}
}

// NewDefaultConnEventLimiter создаёт limiter с параметрами по умолчанию.
// rate = 100 events/sec, burst = 200.
func NewDefaultConnEventLimiter() *ConnEventLimiter {
	return NewConnEventLimiter(DefaultConnEventRate, DefaultConnEventBurst)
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

	return bucket.Allow()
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

	return bucket.AllowN(float64(n))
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
