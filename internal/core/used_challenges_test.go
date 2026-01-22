package core

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestUsedChallenges_IsUsed(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(*UsedChallenges)
		id       ChallengeID
		wantUsed bool
	}{
		{
			name:     "not used",
			setup:    func(_ *UsedChallenges) {},
			id:       ChallengeID{1, 2, 3, 4, 5, 6, 7, 8},
			wantUsed: false,
		},
		{
			name: "marked as used",
			setup: func(u *UsedChallenges) {
				u.MarkUsed(ChallengeID{1, 2, 3, 4, 5, 6, 7, 8})
			},
			id:       ChallengeID{1, 2, 3, 4, 5, 6, 7, 8},
			wantUsed: true,
		},
		{
			name: "different id not affected",
			setup: func(u *UsedChallenges) {
				u.MarkUsed(ChallengeID{1, 2, 3, 4, 5, 6, 7, 8})
			},
			id:       ChallengeID{8, 7, 6, 5, 4, 3, 2, 1},
			wantUsed: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := NewUsedChallenges(10 * time.Second)
			tt.setup(u)

			got := u.IsUsed(tt.id)
			if got != tt.wantUsed {
				t.Errorf("IsUsed() = %v, want %v", got, tt.wantUsed)
			}
		})
	}
}

func TestUsedChallenges_MarkUsed(t *testing.T) {
	tests := []struct {
		name       string
		markTwice  bool
		wantFirst  bool
		wantSecond bool
	}{
		{
			name:      "first mark succeeds",
			markTwice: false,
			wantFirst: true,
		},
		{
			name:       "second mark fails (replay)",
			markTwice:  true,
			wantFirst:  true,
			wantSecond: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := NewUsedChallenges(10 * time.Second)
			id := ChallengeID{1, 2, 3, 4, 5, 6, 7, 8}

			first := u.MarkUsed(id)
			if first != tt.wantFirst {
				t.Errorf("first MarkUsed() = %v, want %v", first, tt.wantFirst)
			}

			if tt.markTwice {
				second := u.MarkUsed(id)
				if second != tt.wantSecond {
					t.Errorf("second MarkUsed() = %v, want %v", second, tt.wantSecond)
				}
			}
		})
	}
}

func TestUsedChallenges_Cleanup(t *testing.T) {
	u := NewUsedChallenges(50 * time.Millisecond)

	// Добавляем записи
	u.MarkUsed(ChallengeID{1})
	u.MarkUsed(ChallengeID{2})
	u.MarkUsed(ChallengeID{3})

	if u.Len() != 3 {
		t.Errorf("Len() = %d, want 3", u.Len())
	}

	// Ждём истечения TTL
	time.Sleep(100 * time.Millisecond)

	deleted := u.Cleanup()
	if deleted != 3 {
		t.Errorf("Cleanup() = %d, want 3", deleted)
	}

	if u.Len() != 0 {
		t.Errorf("Len() after cleanup = %d, want 0", u.Len())
	}
}

func TestUsedChallenges_ExpiredNotConsideredUsed(t *testing.T) {
	u := NewUsedChallenges(50 * time.Millisecond)
	id := ChallengeID{1, 2, 3, 4, 5, 6, 7, 8}

	// Помечаем как использованный
	if !u.MarkUsed(id) {
		t.Fatal("first MarkUsed should succeed")
	}

	// Сразу после — использован
	if !u.IsUsed(id) {
		t.Error("should be used immediately after mark")
	}

	// Ждём истечения TTL
	time.Sleep(100 * time.Millisecond)

	// После истечения — не считается использованным
	if u.IsUsed(id) {
		t.Error("should not be used after TTL expiry")
	}

	// Можно использовать снова
	if !u.MarkUsed(id) {
		t.Error("should be able to mark again after expiry")
	}
}

func TestUsedChallenges_StartCleanup(t *testing.T) {
	u := NewUsedChallenges(50 * time.Millisecond)

	u.StartCleanup(t.Context(), 30*time.Millisecond)

	// Добавляем записи
	u.MarkUsed(ChallengeID{1})
	u.MarkUsed(ChallengeID{2})

	if u.Len() != 2 {
		t.Errorf("Len() = %d, want 2", u.Len())
	}

	// Ждём автоматической очистки
	time.Sleep(150 * time.Millisecond)

	if u.Len() != 0 {
		t.Errorf("Len() after auto cleanup = %d, want 0", u.Len())
	}
}

func TestUsedChallenges_ConcurrentAccess(t *testing.T) {
	u := NewUsedChallenges(10 * time.Second)

	done := make(chan struct{})
	var counter atomic.Uint64

	// Запускаем горутины для конкурентного доступа
	for range 10 {
		go func() {
			for range 100 {
				n := counter.Add(1)
				id := ChallengeID{byte(n % 256)}
				u.MarkUsed(id)
				u.IsUsed(id)
				u.Len()
			}
			done <- struct{}{}
		}()
	}

	// Ждём завершения всех горутин
	for range 10 {
		<-done
	}

	// Проверяем, что Cleanup работает после конкурентного доступа
	u.Cleanup()
}
