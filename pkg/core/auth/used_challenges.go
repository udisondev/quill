package auth

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// ChallengeID — одноразовый идентификатор challenge (8 bytes).
type ChallengeID [8]byte

// UsedChallenges хранит использованные challenge_id для защиты от replay атак.
// Challenge_id хранятся с TTL и автоматически удаляются по истечении.
type UsedChallenges struct {
	mu   sync.RWMutex
	used map[ChallengeID]time.Time // challenge_id → expiry time
	ttl  time.Duration
}

// NewUsedChallenges создаёт хранилище с указанным TTL.
// Рекомендуемый TTL: 10 секунд (при окне timestamp ±5 сек).
func NewUsedChallenges(ttl time.Duration) *UsedChallenges {
	return &UsedChallenges{
		used: make(map[ChallengeID]time.Time),
		ttl:  ttl,
	}
}

// IsUsed проверяет, был ли challenge_id уже использован.
// Предназначен для тестов и мониторинга.
// Для атомарной проверки и пометки используй MarkUsed — он гарантирует
// отсутствие race condition между проверкой и записью.
func (u *UsedChallenges) IsUsed(id ChallengeID) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()

	expiry, exists := u.used[id]
	if !exists {
		return false
	}

	// Если запись истекла — считаем неиспользованной
	return time.Now().Before(expiry)
}

// MarkUsed помечает challenge_id как использованный.
// Возвращает false если challenge_id уже был использован (replay attack).
func (u *UsedChallenges) MarkUsed(id ChallengeID) bool {
	u.mu.Lock()
	defer u.mu.Unlock()

	now := time.Now()

	// Проверяем, не использован ли уже
	if expiry, exists := u.used[id]; exists && now.Before(expiry) {
		return false
	}

	u.used[id] = now.Add(u.ttl)
	return true
}

// Cleanup удаляет истекшие записи.
func (u *UsedChallenges) Cleanup() int {
	u.mu.Lock()
	defer u.mu.Unlock()

	now := time.Now()
	deleted := 0

	for id, expiry := range u.used {
		if now.After(expiry) {
			delete(u.used, id)
			deleted++
		}
	}

	return deleted
}

// Len возвращает количество записей (включая истекшие).
func (u *UsedChallenges) Len() int {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return len(u.used)
}

// StartCleanup запускает периодическую очистку в фоне.
// Останавливается при отмене контекста.
// Возвращает канал, который закрывается когда goroutine завершается.
func (u *UsedChallenges) StartCleanup(ctx context.Context, interval time.Duration) <-chan struct{} {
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
				deleted := u.Cleanup()
				if deleted > 0 {
					// Сохраняем remaining до логирования чтобы избежать
					// вызова Len() с другим lock внутри цикла cleanup
					remaining := u.Len()
					slog.Debug("used challenges cleanup",
						slog.Int("deleted", deleted),
						slog.Int("remaining", remaining),
					)
				}
			}
		}
	}()

	return done
}
