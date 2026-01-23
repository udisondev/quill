package ratelimit

import (
	"testing"
	"time"
)

func TestTokenBucket_Allow(t *testing.T) {
	tests := []struct {
		name      string
		rate      float64
		burst     float64
		consume   int     // сколько токенов потратить перед проверкой
		wantAllow bool
	}{
		{
			name:      "full bucket allows",
			rate:      10,
			burst:     10,
			consume:   0,
			wantAllow: true,
		},
		{
			name:      "empty bucket denies",
			rate:      10,
			burst:     10,
			consume:   10, // потратить все токены
			wantAllow: false,
		},
		{
			name:      "partial bucket allows",
			rate:      10,
			burst:     10,
			consume:   5,
			wantAllow: true,
		},
		{
			name:      "last token allows",
			rate:      10,
			burst:     10,
			consume:   9,
			wantAllow: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := NewTokenBucket(tt.rate, tt.burst)

			// Потратить указанное количество токенов
			for range tt.consume {
				b.Allow()
			}

			got := b.Allow()
			if got != tt.wantAllow {
				t.Errorf("Allow() = %v, want %v", got, tt.wantAllow)
			}
		})
	}
}

func TestTokenBucket_AllowN(t *testing.T) {
	tests := []struct {
		name      string
		burst     float64
		requestN  float64
		wantAllow bool
	}{
		{
			name:      "request within burst",
			burst:     10,
			requestN:  5,
			wantAllow: true,
		},
		{
			name:      "request exactly burst",
			burst:     10,
			requestN:  10,
			wantAllow: true,
		},
		{
			name:      "request exceeds burst",
			burst:     10,
			requestN:  11,
			wantAllow: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := NewTokenBucket(10, tt.burst)

			got := b.AllowN(tt.requestN)
			if got != tt.wantAllow {
				t.Errorf("AllowN(%v) = %v, want %v", tt.requestN, got, tt.wantAllow)
			}
		})
	}
}

func TestTokenBucket_Refill(t *testing.T) {
	rate := 100.0  // 100 токенов/сек
	burst := 100.0

	b := NewTokenBucket(rate, burst)

	// Устанавливаем 0 токенов и фиксированное время
	b.SetTokens(0)
	pastTime := time.Now().Add(-50 * time.Millisecond)
	b.SetLastUpdate(pastTime)

	// Вызываем Allow — это триггерит refill
	// 50ms * 100 tokens/sec = 5 токенов, минус 1 за Allow = ~4
	b.Allow()

	tokens := b.Tokens()
	// Допуск на небольшую разницу во времени между SetLastUpdate и Allow
	if tokens < 3.9 || tokens > 4.1 {
		t.Errorf("expected ~4 tokens after refill, got %v", tokens)
	}
}

func TestTokenBucket_BurstLimit(t *testing.T) {
	rate := 1000.0 // высокий rate
	burst := 10.0

	b := NewTokenBucket(rate, burst)

	// Устанавливаем 0 токенов и время в прошлом (1 секунда назад)
	// При rate=1000, за 1 сек должно восстановиться 1000 токенов,
	// но burst=10 ограничивает максимум
	b.SetTokens(0)
	b.SetLastUpdate(time.Now().Add(-1 * time.Second))

	// Триггерим refill
	b.Allow()

	// Токены должны быть burst - 1 (за Allow)
	if b.Tokens() != burst-1 {
		t.Errorf("tokens %v, expected %v (burst-1)", b.Tokens(), burst-1)
	}
}

func TestTokenBucket_LastActivity(t *testing.T) {
	b := NewTokenBucket(10, 10)

	// Устанавливаем время в прошлом
	pastTime := time.Now().Add(-1 * time.Hour)
	b.SetLastUpdate(pastTime)

	before := b.LastActivity()

	b.Allow()

	after := b.LastActivity()
	if !after.After(before) {
		t.Errorf("LastActivity not updated: before=%v, after=%v", before, after)
	}
}

func TestTokenBucket_LastActivityUpdatedOnDeny(t *testing.T) {
	b := NewTokenBucket(0.001, 10) // очень низкий rate: 0.001 токен/сек

	// Устанавливаем 0 токенов и время 1мс назад
	// При rate=0.001, за 1мс восстановится 0.000001 токена — недостаточно для Allow
	b.SetTokens(0)
	pastTime := time.Now().Add(-1 * time.Millisecond)
	b.SetLastUpdate(pastTime)

	before := b.LastActivity()

	// Allow должен вернуть false, но обновить LastActivity
	if b.Allow() {
		t.Fatal("expected Allow to return false")
	}

	after := b.LastActivity()
	if !after.After(before) {
		t.Errorf("LastActivity not updated on deny: before=%v, after=%v", before, after)
	}
}

func TestTokenBucket_ZeroTokensAfterBurst(t *testing.T) {
	b := NewTokenBucket(10, 5)

	// Потратить все токены (burst = 5)
	for i := range 5 {
		if !b.Allow() {
			t.Errorf("Allow() failed on attempt %d", i)
		}
	}

	// 6-й вызов должен отклониться
	if b.Allow() {
		t.Error("Allow() should fail when bucket is empty")
	}
}

func TestNewTokenBucket_StartsWithFullBucket(t *testing.T) {
	b := NewTokenBucket(10, 100)

	if b.Tokens() != 100 {
		t.Errorf("new bucket should have burst tokens, got %v", b.Tokens())
	}
}
