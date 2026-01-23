package client

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/quill-im/quill/migrations"
	_ "modernc.org/sqlite"
)

func newTestStorage(t *testing.T) *Storage {
	t.Helper()

	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close db: %v", err)
		}
	})

	// Apply migrations
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatalf("set dialect: %v", err)
	}
	if err := goose.Up(db, "."); err != nil {
		t.Fatalf("goose up: %v", err)
	}

	// Create test account
	now := time.Now().UnixMicro()
	_, err = db.Exec(
		"INSERT INTO account (id, pubkey, private_key, access_mode, created_at, updated_at) VALUES (1, ?, ?, 0, ?, ?)",
		make([]byte, 32), make([]byte, 64), now, now)
	if err != nil {
		t.Fatalf("insert account: %v", err)
	}

	return NewStorage(db)
}

func TestStorage_Mode(t *testing.T) {
	storage := newTestStorage(t)
	ctx := context.Background()

	// По умолчанию Open
	mode, err := storage.GetMode(ctx)
	if err != nil {
		t.Fatalf("GetMode: %v", err)
	}
	if mode != AccessModeOpen {
		t.Errorf("expected AccessModeOpen, got %v", mode)
	}

	// Меняем на WhitelistOnly
	if err := storage.SetMode(ctx, AccessModeWhitelistOnly); err != nil {
		t.Fatalf("SetMode: %v", err)
	}

	mode, err = storage.GetMode(ctx)
	if err != nil {
		t.Fatalf("GetMode: %v", err)
	}
	if mode != AccessModeWhitelistOnly {
		t.Errorf("expected AccessModeWhitelistOnly, got %v", mode)
	}

	// Меняем на DND
	if err := storage.SetMode(ctx, AccessModeDoNotDisturb); err != nil {
		t.Fatalf("SetMode: %v", err)
	}

	mode, err = storage.GetMode(ctx)
	if err != nil {
		t.Fatalf("GetMode: %v", err)
	}
	if mode != AccessModeDoNotDisturb {
		t.Errorf("expected AccessModeDoNotDisturb, got %v", mode)
	}
}

func TestStorage_Blacklist(t *testing.T) {
	storage := newTestStorage(t)
	ctx := context.Background()
	pk := testPubkey(1)

	// Изначально не в blacklist
	exists, err := storage.IsBlacklisted(ctx, pk)
	if err != nil {
		t.Fatalf("IsBlacklisted: %v", err)
	}
	if exists {
		t.Error("expected not blacklisted")
	}

	// Добавляем
	if err := storage.AddBlacklist(ctx, pk); err != nil {
		t.Fatalf("AddBlacklist: %v", err)
	}

	// Теперь в blacklist
	exists, err = storage.IsBlacklisted(ctx, pk)
	if err != nil {
		t.Fatalf("IsBlacklisted: %v", err)
	}
	if !exists {
		t.Error("expected blacklisted")
	}

	// Повторное добавление — ошибка
	if err := storage.AddBlacklist(ctx, pk); !errors.Is(err, ErrAlreadyInBlacklist) {
		t.Errorf("expected ErrAlreadyInBlacklist, got %v", err)
	}

	// Список содержит pubkey
	list, err := storage.ListBlacklist(ctx)
	if err != nil {
		t.Fatalf("ListBlacklist: %v", err)
	}
	if len(list) != 1 || list[0] != pk {
		t.Errorf("unexpected blacklist: %v", list)
	}

	// Удаляем
	if err := storage.RemoveBlacklist(ctx, pk); err != nil {
		t.Fatalf("RemoveBlacklist: %v", err)
	}

	// Больше не в blacklist
	exists, err = storage.IsBlacklisted(ctx, pk)
	if err != nil {
		t.Fatalf("IsBlacklisted: %v", err)
	}
	if exists {
		t.Error("expected not blacklisted after remove")
	}

	// Повторное удаление — ошибка
	if err := storage.RemoveBlacklist(ctx, pk); !errors.Is(err, ErrNotInBlacklist) {
		t.Errorf("expected ErrNotInBlacklist, got %v", err)
	}
}

func TestStorage_Whitelist(t *testing.T) {
	storage := newTestStorage(t)
	ctx := context.Background()
	pk := testPubkey(2)

	// Изначально не в whitelist
	exists, err := storage.IsWhitelisted(ctx, pk)
	if err != nil {
		t.Fatalf("IsWhitelisted: %v", err)
	}
	if exists {
		t.Error("expected not whitelisted")
	}

	// Добавляем
	if err := storage.AddWhitelist(ctx, pk); err != nil {
		t.Fatalf("AddWhitelist: %v", err)
	}

	// Теперь в whitelist
	exists, err = storage.IsWhitelisted(ctx, pk)
	if err != nil {
		t.Fatalf("IsWhitelisted: %v", err)
	}
	if !exists {
		t.Error("expected whitelisted")
	}

	// Повторное добавление — ошибка
	if err := storage.AddWhitelist(ctx, pk); !errors.Is(err, ErrAlreadyInWhitelist) {
		t.Errorf("expected ErrAlreadyInWhitelist, got %v", err)
	}

	// Список содержит pubkey
	list, err := storage.ListWhitelist(ctx)
	if err != nil {
		t.Fatalf("ListWhitelist: %v", err)
	}
	if len(list) != 1 || list[0] != pk {
		t.Errorf("unexpected whitelist: %v", list)
	}

	// Удаляем
	if err := storage.RemoveWhitelist(ctx, pk); err != nil {
		t.Fatalf("RemoveWhitelist: %v", err)
	}

	// Больше не в whitelist
	exists, err = storage.IsWhitelisted(ctx, pk)
	if err != nil {
		t.Fatalf("IsWhitelisted: %v", err)
	}
	if exists {
		t.Error("expected not whitelisted after remove")
	}

	// Повторное удаление — ошибка
	if err := storage.RemoveWhitelist(ctx, pk); !errors.Is(err, ErrNotInWhitelist) {
		t.Errorf("expected ErrNotInWhitelist, got %v", err)
	}
}

func TestStorage_ListOrder(t *testing.T) {
	storage := newTestStorage(t)
	ctx := context.Background()

	pk1 := testPubkey(1)
	pk2 := testPubkey(2)
	pk3 := testPubkey(3)

	// Добавляем в порядке 1, 2, 3
	for _, pk := range []Pubkey{pk1, pk2, pk3} {
		if err := storage.AddBlacklist(ctx, pk); err != nil {
			t.Fatalf("AddBlacklist: %v", err)
		}
	}

	// Список должен быть в обратном порядке (последний добавленный первый)
	list, err := storage.ListBlacklist(ctx)
	if err != nil {
		t.Fatalf("ListBlacklist: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("expected 3 items, got %d", len(list))
	}
	if list[0] != pk3 {
		t.Errorf("expected pk3 first, got %v", list[0])
	}
}

func TestStorage_ImplementsAccessStore(t *testing.T) {
	storage := newTestStorage(t)

	// Compile-time проверка что Storage реализует AccessStore
	var _ AccessStore = storage
}

func TestStorage_Integration_WithAccessController(t *testing.T) {
	storage := newTestStorage(t)
	ctx := context.Background()

	// Создаём AccessController с Storage
	ctrl, err := NewAccessController(storage)
	if err != nil {
		t.Fatalf("NewAccessController: %v", err)
	}

	pk := testPubkey(1)

	// В режиме Open все разрешены
	if !ctrl.CanConnect(ctx, pk) {
		t.Error("expected CanConnect=true in ModeOpen")
	}

	// Добавляем в blacklist через controller
	if err := ctrl.AddToBlacklist(ctx, pk); err != nil {
		t.Fatalf("AddToBlacklist: %v", err)
	}

	// Проверяем что сохранилось в storage
	exists, err := storage.IsBlacklisted(ctx, pk)
	if err != nil {
		t.Fatalf("IsBlacklisted: %v", err)
	}
	if !exists {
		t.Error("expected pubkey persisted in storage")
	}

	// Controller видит блокировку
	if ctrl.CanConnect(ctx, pk) {
		t.Error("expected CanConnect=false after blacklist")
	}
}

// TestStorage_Persistence проверяет что данные сохраняются между "перезапусками".
// Симулирует перезапуск созданием нового Storage на том же DB.
func TestStorage_Persistence(t *testing.T) {
	// Создаём DB в файле для persistence
	tmpFile := t.TempDir() + "/test.db"
	db, err := sql.Open("sqlite", tmpFile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	// Apply migrations
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatalf("set dialect: %v", err)
	}
	if err := goose.Up(db, "."); err != nil {
		t.Fatalf("goose up: %v", err)
	}

	// Create test account
	now := time.Now().UnixMicro()
	_, err = db.Exec(
		"INSERT INTO account (id, pubkey, private_key, access_mode, created_at, updated_at) VALUES (1, ?, ?, 0, ?, ?)",
		make([]byte, 32), make([]byte, 64), now, now)
	if err != nil {
		t.Fatalf("insert account: %v", err)
	}

	ctx := context.Background()
	pk1 := testPubkey(1)
	pk2 := testPubkey(2)

	// Первая "сессия": добавляем данные
	{
		storage := NewStorage(db)
		ctrl, err := NewAccessController(storage)
		if err != nil {
			t.Fatalf("NewAccessController: %v", err)
		}

		// Устанавливаем режим и добавляем в списки
		if err := ctrl.SetMode(ctx, AccessModeWhitelistOnly); err != nil {
			t.Fatalf("SetMode: %v", err)
		}
		if err := ctrl.AddToBlacklist(ctx, pk1); err != nil {
			t.Fatalf("AddToBlacklist: %v", err)
		}
		if err := ctrl.AddToWhitelist(ctx, pk2); err != nil {
			t.Fatalf("AddToWhitelist: %v", err)
		}
	}

	// Закрываем DB и открываем заново (симуляция перезапуска)
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	db2, err := sql.Open("sqlite", tmpFile)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	t.Cleanup(func() {
		if err := db2.Close(); err != nil {
			t.Errorf("close db2: %v", err)
		}
	})

	// Вторая "сессия": проверяем что данные сохранились
	{
		storage := NewStorage(db2)
		ctrl, err := NewAccessController(storage)
		if err != nil {
			t.Fatalf("NewAccessController: %v", err)
		}

		// Режим должен быть WhitelistOnly
		if ctrl.Mode() != AccessModeWhitelistOnly {
			t.Errorf("expected WhitelistOnly mode after restart, got %v", ctrl.Mode())
		}

		// pk1 должен быть в blacklist
		if ctrl.CanConnect(ctx, pk1) {
			t.Error("expected pk1 blocked after restart")
		}

		// pk2 должен быть в whitelist и разрешён
		if !ctrl.CanConnect(ctx, pk2) {
			t.Error("expected pk2 allowed after restart")
		}

		// Новый pk3 должен быть заблокирован (не в whitelist)
		pk3 := testPubkey(3)
		if ctrl.CanConnect(ctx, pk3) {
			t.Error("expected pk3 blocked (not in whitelist)")
		}

		// Проверяем списки
		blacklist, err := ctrl.ListBlacklist(ctx)
		if err != nil {
			t.Fatalf("ListBlacklist: %v", err)
		}
		if len(blacklist) != 1 || blacklist[0] != pk1 {
			t.Errorf("unexpected blacklist after restart: %v", blacklist)
		}

		whitelist, err := ctrl.ListWhitelist(ctx)
		if err != nil {
			t.Fatalf("ListWhitelist: %v", err)
		}
		if len(whitelist) != 1 || whitelist[0] != pk2 {
			t.Errorf("unexpected whitelist after restart: %v", whitelist)
		}
	}
}
