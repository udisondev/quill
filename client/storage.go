// Package client предоставляет клиентскую логику Quill.
package client

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Storage обеспечивает персистентность клиентских данных.
// Реализует AccessStore для контроля доступа.
// Миграции выполняются отдельно через goose.
type Storage struct {
	db *sql.DB
}

// NewStorage создаёт новый Storage.
// Миграции должны быть выполнены до вызова этой функции.
func NewStorage(db *sql.DB) *Storage {
	return &Storage{db: db}
}

// DB возвращает underlying sql.DB для расширения.
func (s *Storage) DB() *sql.DB {
	return s.db
}

// --- AccessStore implementation ---

// GetMode возвращает текущий режим доступа из таблицы account.
func (s *Storage) GetMode(ctx context.Context) (AccessMode, error) {
	var mode int
	err := s.db.QueryRowContext(ctx, "SELECT access_mode FROM account WHERE id = 1").Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return AccessModeOpen, nil
	}
	if err != nil {
		return AccessModeOpen, fmt.Errorf("query access_mode: %w", err)
	}
	return AccessMode(mode), nil
}

// SetMode устанавливает режим доступа в таблице account.
func (s *Storage) SetMode(ctx context.Context, mode AccessMode) error {
	result, err := s.db.ExecContext(ctx,
		"UPDATE account SET access_mode = ?, updated_at = ? WHERE id = 1",
		int(mode), time.Now().UnixMicro())
	if err != nil {
		return fmt.Errorf("update access_mode: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return errors.New("account not found")
	}
	return nil
}

// IsBlacklisted проверяет наличие pubkey в blacklist.
func (s *Storage) IsBlacklisted(ctx context.Context, pubkey Pubkey) (bool, error) {
	var exists int
	err := s.db.QueryRowContext(ctx,
		"SELECT 1 FROM blacklist WHERE pubkey = ?", pubkey[:]).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("query blacklist: %w", err)
	}
	return true, nil
}

// AddBlacklist добавляет pubkey в blacklist.
// Использует INSERT ... ON CONFLICT для атомарной операции и избежания TOCTOU race.
func (s *Storage) AddBlacklist(ctx context.Context, pubkey Pubkey) error {
	result, err := s.db.ExecContext(ctx,
		"INSERT INTO blacklist (pubkey, added_at) VALUES (?, ?) ON CONFLICT (pubkey) DO NOTHING",
		pubkey[:], time.Now().UnixMicro())
	if err != nil {
		return fmt.Errorf("insert blacklist: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrAlreadyInBlacklist
	}
	return nil
}

// RemoveBlacklist удаляет pubkey из blacklist.
func (s *Storage) RemoveBlacklist(ctx context.Context, pubkey Pubkey) error {
	result, err := s.db.ExecContext(ctx,
		"DELETE FROM blacklist WHERE pubkey = ?", pubkey[:])
	if err != nil {
		return fmt.Errorf("delete blacklist: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrNotInBlacklist
	}
	return nil
}

// ListBlacklist возвращает все pubkey из blacklist.
func (s *Storage) ListBlacklist(ctx context.Context) ([]Pubkey, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT pubkey FROM blacklist ORDER BY added_at DESC")
	if err != nil {
		return nil, fmt.Errorf("query blacklist: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			slog.Error("close blacklist rows", slog.String("error", err.Error()))
		}
	}()

	var result []Pubkey
	for rows.Next() {
		var blob []byte
		if err := rows.Scan(&blob); err != nil {
			return nil, fmt.Errorf("scan pubkey: %w", err)
		}
		pk, err := PubkeyFromBytes(blob)
		if err != nil {
			return nil, fmt.Errorf("parse pubkey: %w", err)
		}
		result = append(result, pk)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rows: %w", err)
	}
	return result, nil
}

// IsWhitelisted проверяет наличие pubkey в whitelist.
func (s *Storage) IsWhitelisted(ctx context.Context, pubkey Pubkey) (bool, error) {
	var exists int
	err := s.db.QueryRowContext(ctx,
		"SELECT 1 FROM whitelist WHERE pubkey = ?", pubkey[:]).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("query whitelist: %w", err)
	}
	return true, nil
}

// AddWhitelist добавляет pubkey в whitelist.
// Использует INSERT ... ON CONFLICT для атомарной операции и избежания TOCTOU race.
func (s *Storage) AddWhitelist(ctx context.Context, pubkey Pubkey) error {
	result, err := s.db.ExecContext(ctx,
		"INSERT INTO whitelist (pubkey, added_at) VALUES (?, ?) ON CONFLICT (pubkey) DO NOTHING",
		pubkey[:], time.Now().UnixMicro())
	if err != nil {
		return fmt.Errorf("insert whitelist: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrAlreadyInWhitelist
	}
	return nil
}

// RemoveWhitelist удаляет pubkey из whitelist.
func (s *Storage) RemoveWhitelist(ctx context.Context, pubkey Pubkey) error {
	result, err := s.db.ExecContext(ctx,
		"DELETE FROM whitelist WHERE pubkey = ?", pubkey[:])
	if err != nil {
		return fmt.Errorf("delete whitelist: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrNotInWhitelist
	}
	return nil
}

// ListWhitelist возвращает все pubkey из whitelist.
func (s *Storage) ListWhitelist(ctx context.Context) ([]Pubkey, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT pubkey FROM whitelist ORDER BY added_at DESC")
	if err != nil {
		return nil, fmt.Errorf("query whitelist: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			slog.Error("close whitelist rows", slog.String("error", err.Error()))
		}
	}()

	var result []Pubkey
	for rows.Next() {
		var blob []byte
		if err := rows.Scan(&blob); err != nil {
			return nil, fmt.Errorf("scan pubkey: %w", err)
		}
		pk, err := PubkeyFromBytes(blob)
		if err != nil {
			return nil, fmt.Errorf("parse pubkey: %w", err)
		}
		result = append(result, pk)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rows: %w", err)
	}
	return result, nil
}
