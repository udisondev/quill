package metrics

import (
	"sync"
	"testing"
)

func TestSecurityEventType_String(t *testing.T) {
	tests := []struct {
		eventType SecurityEventType
		want      string
	}{
		{EventAuthSessionMismatch, "auth_session_mismatch"},
		{EventAuthTimestampExpired, "auth_timestamp_expired"},
		{EventAuthInvalidSignature, "auth_invalid_signature"},
		{EventAuthChallengeReused, "auth_challenge_reused"},
		{EventRateLimitIP, "ratelimit_ip"},
		{EventRateLimitConnEvent, "ratelimit_conn_event"},
		{SecurityEventType(-1), "unknown"},
		{SecurityEventType(100), "unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := tt.eventType.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSecurityEventCollector_Record(t *testing.T) {
	c := NewSecurityEventCollector()

	c.Record(EventAuthSessionMismatch)
	c.Record(EventAuthSessionMismatch)
	c.Record(EventAuthInvalidSignature)

	if got := c.Get(EventAuthSessionMismatch); got != 2 {
		t.Errorf("Get(EventAuthSessionMismatch) = %d, want 2", got)
	}
	if got := c.Get(EventAuthInvalidSignature); got != 1 {
		t.Errorf("Get(EventAuthInvalidSignature) = %d, want 1", got)
	}
	if got := c.Get(EventAuthTimestampExpired); got != 0 {
		t.Errorf("Get(EventAuthTimestampExpired) = %d, want 0", got)
	}
}

func TestSecurityEventCollector_RecordN(t *testing.T) {
	c := NewSecurityEventCollector()

	c.RecordN(EventRateLimitIP, 5)
	c.RecordN(EventRateLimitIP, 3)

	if got := c.Get(EventRateLimitIP); got != 8 {
		t.Errorf("Get(EventRateLimitIP) = %d, want 8", got)
	}
}

func TestSecurityEventCollector_RecordN_Zero(t *testing.T) {
	c := NewSecurityEventCollector()

	c.RecordN(EventRateLimitIP, 0)

	if got := c.Get(EventRateLimitIP); got != 0 {
		t.Errorf("Get(EventRateLimitIP) = %d, want 0", got)
	}
}

func TestSecurityEventCollector_Record_InvalidType(t *testing.T) {
	c := NewSecurityEventCollector()

	// Не должно паниковать
	c.Record(SecurityEventType(-1))
	c.Record(SecurityEventType(100))

	// Get для невалидных типов возвращает 0
	if got := c.Get(SecurityEventType(-1)); got != 0 {
		t.Errorf("Get(-1) = %d, want 0", got)
	}
}

func TestSecurityEventCollector_Snapshot(t *testing.T) {
	c := NewSecurityEventCollector()

	c.Record(EventAuthSessionMismatch)
	c.Record(EventAuthTimestampExpired)
	c.Record(EventAuthTimestampExpired)
	c.Record(EventAuthInvalidSignature)
	c.Record(EventAuthChallengeReused)
	c.Record(EventRateLimitIP)
	c.Record(EventRateLimitConnEvent)

	snap := c.Snapshot()

	if snap.AuthSessionMismatch != 1 {
		t.Errorf("AuthSessionMismatch = %d, want 1", snap.AuthSessionMismatch)
	}
	if snap.AuthTimestampExpired != 2 {
		t.Errorf("AuthTimestampExpired = %d, want 2", snap.AuthTimestampExpired)
	}
	if snap.AuthInvalidSignature != 1 {
		t.Errorf("AuthInvalidSignature = %d, want 1", snap.AuthInvalidSignature)
	}
	if snap.AuthChallengeReused != 1 {
		t.Errorf("AuthChallengeReused = %d, want 1", snap.AuthChallengeReused)
	}
	if snap.RateLimitIP != 1 {
		t.Errorf("RateLimitIP = %d, want 1", snap.RateLimitIP)
	}
	if snap.RateLimitConnEvent != 1 {
		t.Errorf("RateLimitConnEvent = %d, want 1", snap.RateLimitConnEvent)
	}

	// Snapshot не сбрасывает счётчики
	snap2 := c.Snapshot()
	if snap2.Total() != snap.Total() {
		t.Errorf("Snapshot изменил счётчики: got %d, want %d", snap2.Total(), snap.Total())
	}
}

func TestSecurityEventCollector_SnapshotAndReset(t *testing.T) {
	c := NewSecurityEventCollector()

	c.Record(EventAuthSessionMismatch)
	c.Record(EventAuthInvalidSignature)
	c.Record(EventRateLimitIP)

	snap := c.SnapshotAndReset()

	if snap.Total() != 3 {
		t.Errorf("Total() = %d, want 3", snap.Total())
	}

	// После SnapshotAndReset счётчики должны быть 0
	snap2 := c.Snapshot()
	if snap2.Total() != 0 {
		t.Errorf("After reset Total() = %d, want 0", snap2.Total())
	}
}

func TestSecurityEventCollector_Reset(t *testing.T) {
	c := NewSecurityEventCollector()

	c.Record(EventAuthSessionMismatch)
	c.Record(EventRateLimitIP)

	c.Reset()

	snap := c.Snapshot()
	if snap.Total() != 0 {
		t.Errorf("After Reset() Total() = %d, want 0", snap.Total())
	}
}

func TestSecuritySnapshot_Total(t *testing.T) {
	snap := SecuritySnapshot{
		AuthSessionMismatch:  1,
		AuthTimestampExpired: 2,
		AuthInvalidSignature: 3,
		AuthChallengeReused:  4,
		RateLimitIP:          5,
		RateLimitConnEvent:   6,
	}

	if got := snap.Total(); got != 21 {
		t.Errorf("Total() = %d, want 21", got)
	}
}

func TestSecuritySnapshot_TotalAuth(t *testing.T) {
	snap := SecuritySnapshot{
		AuthSessionMismatch:  1,
		AuthTimestampExpired: 2,
		AuthInvalidSignature: 3,
		AuthChallengeReused:  4,
		RateLimitIP:          100,
		RateLimitConnEvent:   200,
	}

	if got := snap.TotalAuth(); got != 10 {
		t.Errorf("TotalAuth() = %d, want 10", got)
	}
}

func TestSecuritySnapshot_TotalRateLimit(t *testing.T) {
	snap := SecuritySnapshot{
		AuthSessionMismatch:  100,
		AuthTimestampExpired: 200,
		AuthInvalidSignature: 300,
		AuthChallengeReused:  400,
		RateLimitIP:          5,
		RateLimitConnEvent:   6,
	}

	if got := snap.TotalRateLimit(); got != 11 {
		t.Errorf("TotalRateLimit() = %d, want 11", got)
	}
}

func TestSecurityEventCollector_Concurrent(t *testing.T) {
	c := NewSecurityEventCollector()

	const goroutines = 100
	const recordsPerGoroutine = 1000

	var wg sync.WaitGroup
	wg.Add(goroutines)

	for range goroutines {
		go func() {
			defer wg.Done()
			for range recordsPerGoroutine {
				c.Record(EventAuthInvalidSignature)
			}
		}()
	}

	wg.Wait()

	expected := uint64(goroutines * recordsPerGoroutine)
	if got := c.Get(EventAuthInvalidSignature); got != expected {
		t.Errorf("Concurrent Get() = %d, want %d", got, expected)
	}
}

func TestNopSecurityRecorder(t *testing.T) {
	var recorder SecurityEventRecorder = NopSecurityRecorder{}

	// Не должно паниковать
	recorder.Record(EventAuthSessionMismatch)
	recorder.Record(EventRateLimitIP)
}

func BenchmarkSecurityEventCollector_Record(b *testing.B) {
	c := NewSecurityEventCollector()

	for b.Loop() {
		c.Record(EventAuthInvalidSignature)
	}
}

func BenchmarkSecurityEventCollector_Record_Parallel(b *testing.B) {
	c := NewSecurityEventCollector()

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			c.Record(EventAuthInvalidSignature)
		}
	})
}

func BenchmarkSecurityEventCollector_Snapshot(b *testing.B) {
	c := NewSecurityEventCollector()
	c.Record(EventAuthSessionMismatch)
	c.Record(EventAuthInvalidSignature)
	c.Record(EventRateLimitIP)

	for b.Loop() {
		_ = c.Snapshot()
	}
}
