package ratelimit

import (
	"time"
)

// TokenBucket — rate limiter с алгоритмом token bucket и lazy refill.
// Потокобезопасность обеспечивается внешним mutex (в IPAggregateTracker).
type TokenBucket struct {
	tokens     float64
	lastUpdate time.Time
	rate       float64 // tokens per second
	burst      float64 // max tokens
}

// NewTokenBucket создаёт bucket с указанными параметрами.
// rate — количество токенов в секунду (восстановление), должен быть > 0.
// burst — максимальное количество токенов (пиковая нагрузка), должен быть > 0.
// При невалидных параметрах используются значения по умолчанию (1.0, 1.0).
func NewTokenBucket(rate, burst float64) *TokenBucket {
	// Валидация параметров
	if rate <= 0 {
		rate = 1.0
	}
	if burst <= 0 {
		burst = 1.0
	}

	return &TokenBucket{
		tokens:     burst, // начинаем с полным bucket
		lastUpdate: time.Now(),
		rate:       rate,
		burst:      burst,
	}
}

// Allow пытается взять один токен из bucket.
// Возвращает true если токен доступен, false если rate limit превышен.
// Обновляет lastUpdate независимо от результата (для отслеживания активности).
func (b *TokenBucket) Allow() bool {
	return b.AllowN(1)
}

// AllowN пытается взять n токенов из bucket.
// Возвращает true если токены доступны, false если rate limit превышен.
// При n <= 0 возвращает false.
func (b *TokenBucket) AllowN(n float64) bool {
	if n <= 0 {
		return false
	}

	now := time.Now()
	b.refill(now)
	b.lastUpdate = now

	if b.tokens >= n {
		b.tokens -= n
		return true
	}
	return false
}

// refill добавляет токены на основе прошедшего времени.
func (b *TokenBucket) refill(now time.Time) {
	elapsed := now.Sub(b.lastUpdate).Seconds()
	if elapsed <= 0 {
		return
	}

	b.tokens += elapsed * b.rate
	if b.tokens > b.burst {
		b.tokens = b.burst
	}
}

// LastActivity возвращает время последнего обращения к bucket.
func (b *TokenBucket) LastActivity() time.Time {
	return b.lastUpdate
}

// Tokens возвращает текущее количество токенов (для тестов/мониторинга).
func (b *TokenBucket) Tokens() float64 {
	return b.tokens
}

// SetLastUpdate устанавливает время последнего обновления (для тестов).
// Позволяет симулировать прошедшее время без time.Sleep.
func (b *TokenBucket) SetLastUpdate(t time.Time) {
	b.lastUpdate = t
}

// SetTokens устанавливает количество токенов (для тестов).
func (b *TokenBucket) SetTokens(tokens float64) {
	b.tokens = tokens
}
