package metrics

import "sync/atomic"

// SecurityEventType определяет тип security события.
type SecurityEventType int

const (
	// EventAuthSessionMismatch — TLS session ID mismatch (возможная MITM атака).
	EventAuthSessionMismatch SecurityEventType = iota

	// EventAuthTimestampExpired — challenge timestamp expired.
	EventAuthTimestampExpired

	// EventAuthInvalidSignature — неверный pubkey или signature.
	EventAuthInvalidSignature

	// EventAuthChallengeReused — повторное использование challenge (replay attack).
	EventAuthChallengeReused

	// EventRateLimitIP — превышен rate limit для IP (возможная Sybil атака).
	EventRateLimitIP

	// EventRateLimitConnEvent — превышен rate limit gossip событий (gossip flooding).
	EventRateLimitConnEvent

	// securityEventCount — количество типов событий (для инициализации массива).
	securityEventCount
)

// String возвращает строковое представление типа события.
func (e SecurityEventType) String() string {
	switch e {
	case EventAuthSessionMismatch:
		return "auth_session_mismatch"
	case EventAuthTimestampExpired:
		return "auth_timestamp_expired"
	case EventAuthInvalidSignature:
		return "auth_invalid_signature"
	case EventAuthChallengeReused:
		return "auth_challenge_reused"
	case EventRateLimitIP:
		return "ratelimit_ip"
	case EventRateLimitConnEvent:
		return "ratelimit_conn_event"
	default:
		return "unknown"
	}
}

// SecurityEventCollector собирает счётчики security событий.
// Low overhead через atomic counters, подходит для hot path.
//
// Использование:
//
//	collector := NewSecurityEventCollector()
//	// В hot path:
//	collector.Record(EventAuthInvalidSignature)
//	// Периодически для мониторинга:
//	snapshot := collector.Snapshot()
type SecurityEventCollector struct {
	counters [securityEventCount]atomic.Uint64
}

// NewSecurityEventCollector создаёт новый SecurityEventCollector.
func NewSecurityEventCollector() *SecurityEventCollector {
	return &SecurityEventCollector{}
}

// Record записывает security событие.
// Thread-safe, minimal overhead (atomic operations).
func (c *SecurityEventCollector) Record(eventType SecurityEventType) {
	if eventType >= 0 && eventType < securityEventCount {
		c.counters[eventType].Add(1)
	}
}

// RecordN записывает N событий указанного типа.
// Thread-safe, minimal overhead.
func (c *SecurityEventCollector) RecordN(eventType SecurityEventType, n uint64) {
	if eventType >= 0 && eventType < securityEventCount && n > 0 {
		c.counters[eventType].Add(n)
	}
}

// SecuritySnapshot содержит снимок счётчиков security событий.
type SecuritySnapshot struct {
	AuthSessionMismatch  uint64
	AuthTimestampExpired uint64
	AuthInvalidSignature uint64
	AuthChallengeReused  uint64
	RateLimitIP          uint64
	RateLimitConnEvent   uint64
}

// Total возвращает общее количество security событий.
func (s SecuritySnapshot) Total() uint64 {
	return s.AuthSessionMismatch +
		s.AuthTimestampExpired +
		s.AuthInvalidSignature +
		s.AuthChallengeReused +
		s.RateLimitIP +
		s.RateLimitConnEvent
}

// TotalAuth возвращает количество событий аутентификации.
func (s SecuritySnapshot) TotalAuth() uint64 {
	return s.AuthSessionMismatch +
		s.AuthTimestampExpired +
		s.AuthInvalidSignature +
		s.AuthChallengeReused
}

// TotalRateLimit возвращает количество rate limit событий.
func (s SecuritySnapshot) TotalRateLimit() uint64 {
	return s.RateLimitIP + s.RateLimitConnEvent
}

// Snapshot возвращает текущие значения счётчиков без сброса.
// Используется для мониторинга и экспорта метрик.
func (c *SecurityEventCollector) Snapshot() SecuritySnapshot {
	return SecuritySnapshot{
		AuthSessionMismatch:  c.counters[EventAuthSessionMismatch].Load(),
		AuthTimestampExpired: c.counters[EventAuthTimestampExpired].Load(),
		AuthInvalidSignature: c.counters[EventAuthInvalidSignature].Load(),
		AuthChallengeReused:  c.counters[EventAuthChallengeReused].Load(),
		RateLimitIP:          c.counters[EventRateLimitIP].Load(),
		RateLimitConnEvent:   c.counters[EventRateLimitConnEvent].Load(),
	}
}

// SnapshotAndReset возвращает текущие значения и сбрасывает счётчики.
// Используется для периодического сбора статистики.
func (c *SecurityEventCollector) SnapshotAndReset() SecuritySnapshot {
	return SecuritySnapshot{
		AuthSessionMismatch:  c.counters[EventAuthSessionMismatch].Swap(0),
		AuthTimestampExpired: c.counters[EventAuthTimestampExpired].Swap(0),
		AuthInvalidSignature: c.counters[EventAuthInvalidSignature].Swap(0),
		AuthChallengeReused:  c.counters[EventAuthChallengeReused].Swap(0),
		RateLimitIP:          c.counters[EventRateLimitIP].Swap(0),
		RateLimitConnEvent:   c.counters[EventRateLimitConnEvent].Swap(0),
	}
}

// Get возвращает текущее значение счётчика для указанного типа события.
func (c *SecurityEventCollector) Get(eventType SecurityEventType) uint64 {
	if eventType >= 0 && eventType < securityEventCount {
		return c.counters[eventType].Load()
	}
	return 0
}

// Reset сбрасывает все счётчики в 0.
func (c *SecurityEventCollector) Reset() {
	for i := range securityEventCount {
		c.counters[i].Store(0)
	}
}

// SecurityEventRecorder интерфейс для записи security событий.
// Позволяет внедрять коллектор через dependency injection.
type SecurityEventRecorder interface {
	Record(eventType SecurityEventType)
}

// Compile-time check: SecurityEventCollector реализует SecurityEventRecorder.
var _ SecurityEventRecorder = (*SecurityEventCollector)(nil)

// NopSecurityRecorder — no-op реализация SecurityEventRecorder.
// Используется когда метрики не нужны.
type NopSecurityRecorder struct{}

// Record — no-op.
func (NopSecurityRecorder) Record(SecurityEventType) {}

// Compile-time check.
var _ SecurityEventRecorder = NopSecurityRecorder{}
