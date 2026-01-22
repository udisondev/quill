package core

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
)

// EncryptionKeySize — размер ключа для AES-256-GCM (32 bytes).
const EncryptionKeySize = 32

const (
	// keyDisplayPrefixLen — количество байт для отображения в начале ключа при логировании.
	keyDisplayPrefixLen = 2

	// keyDisplaySuffixIdx — индекс начала суффикса для отображения при логировании.
	keyDisplaySuffixIdx = EncryptionKeySize - keyDisplayPrefixLen
)

// EncryptionKey представляет 32-байтовый ключ для шифрования memberlist gossip.
type EncryptionKey [EncryptionKeySize]byte

// IsZero возвращает true если ключ пустой (все нули).
func (k EncryptionKey) IsZero() bool {
	for _, b := range k {
		if b != 0 {
			return false
		}
	}
	return true
}

// String возвращает маскированное представление ключа для логирования.
func (k EncryptionKey) String() string {
	if k.IsZero() {
		return "<empty>"
	}
	return fmt.Sprintf("%x...%x", k[:keyDisplayPrefixLen], k[keyDisplaySuffixIdx:])
}

var (
	// ErrEmptyEncryptionKey возвращается когда primary ключ не задан.
	ErrEmptyEncryptionKey = errors.New("encryption key is empty")

	// ErrKeyAlreadyExists возвращается при попытке добавить существующий ключ.
	ErrKeyAlreadyExists = errors.New("encryption key already exists")

	// ErrKeyNotFound возвращается при попытке удалить несуществующий ключ.
	ErrKeyNotFound = errors.New("encryption key not found")

	// ErrCannotRemovePrimaryKey возвращается при попытке удалить primary ключ.
	ErrCannotRemovePrimaryKey = errors.New("cannot remove primary encryption key")

	// ErrNilTLSProvider возвращается когда TLS provider не задан.
	ErrNilTLSProvider = errors.New("TLS provider is required")
)

// MemberlistEncryption управляет ключами шифрования для memberlist gossip.
// Поддерживает ротацию ключей: сначала добавляется новый ключ, потом удаляется старый.
// Thread-safe.
type MemberlistEncryption struct {
	mu          sync.RWMutex
	primaryKey  EncryptionKey   // основной ключ для шифрования исходящих
	secondaryKeys []EncryptionKey // дополнительные ключи для расшифровки (ротация)
	tlsProvider TLSProvider
}

// MemberlistEncryptionOption — functional option для конфигурации.
type MemberlistEncryptionOption func(*MemberlistEncryption)

// WithSecondaryKey добавляет secondary ключ для ротации.
func WithSecondaryKey(key EncryptionKey) MemberlistEncryptionOption {
	return func(m *MemberlistEncryption) {
		if !key.IsZero() {
			m.secondaryKeys = append(m.secondaryKeys, key)
		}
	}
}

// NewMemberlistEncryption создаёт конфигурацию шифрования для memberlist.
// primaryKey используется для шифрования исходящих сообщений.
// tlsProvider используется для node-to-node mTLS (QUIC transport).
func NewMemberlistEncryption(
	primaryKey EncryptionKey,
	tlsProvider TLSProvider,
	opts ...MemberlistEncryptionOption,
) (*MemberlistEncryption, error) {
	if primaryKey.IsZero() {
		return nil, ErrEmptyEncryptionKey
	}

	if tlsProvider == nil {
		return nil, ErrNilTLSProvider
	}

	m := &MemberlistEncryption{
		primaryKey:  primaryKey,
		tlsProvider: tlsProvider,
	}

	for _, opt := range opts {
		opt(m)
	}

	slog.Info("memberlist encryption initialized",
		slog.String("node_id", tlsProvider.NodeID()),
		slog.String("primary_key", primaryKey.String()),
		slog.Int("secondary_keys", len(m.secondaryKeys)),
	)

	return m, nil
}

// PrimaryKey возвращает основной ключ шифрования.
func (m *MemberlistEncryption) PrimaryKey() EncryptionKey {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.primaryKey
}

// AllKeys возвращает все ключи: primary первым, затем secondary.
// Memberlist использует первый ключ для шифрования, остальные для расшифровки.
func (m *MemberlistEncryption) AllKeys() [][]byte {
	m.mu.RLock()
	defer m.mu.RUnlock()

	keys := make([][]byte, 0, 1+len(m.secondaryKeys))
	keys = append(keys, m.primaryKey[:])

	for _, k := range m.secondaryKeys {
		keys = append(keys, k[:])
	}

	return keys
}

// TLSProvider возвращает TLS провайдер для node-to-node соединений.
func (m *MemberlistEncryption) TLSProvider() TLSProvider {
	return m.tlsProvider
}

// NodeID возвращает идентификатор ноды.
func (m *MemberlistEncryption) NodeID() string {
	return m.tlsProvider.NodeID()
}

// AddKey добавляет новый ключ в список secondary.
// Используется при ротации: сначала добавляем новый ключ, потом RotateKey делает его primary.
func (m *MemberlistEncryption) AddKey(key EncryptionKey) error {
	if key.IsZero() {
		return ErrEmptyEncryptionKey
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// Проверяем что ключ не существует
	if key == m.primaryKey {
		return ErrKeyAlreadyExists
	}

	if slices.Contains(m.secondaryKeys, key) {
		return ErrKeyAlreadyExists
	}

	m.secondaryKeys = append(m.secondaryKeys, key)

	slog.Info("memberlist encryption key added",
		slog.String("node_id", m.tlsProvider.NodeID()),
		slog.String("key", key.String()),
		slog.Int("total_keys", 1+len(m.secondaryKeys)),
	)

	return nil
}

// RemoveKey удаляет ключ из списка secondary.
// Primary ключ удалить нельзя — сначала нужно сделать RotateKey.
func (m *MemberlistEncryption) RemoveKey(key EncryptionKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if key == m.primaryKey {
		return ErrCannotRemovePrimaryKey
	}

	for i, k := range m.secondaryKeys {
		if k == key {
			m.secondaryKeys = slices.Delete(m.secondaryKeys, i, i+1)

			slog.Info("memberlist encryption key removed",
				slog.String("node_id", m.tlsProvider.NodeID()),
				slog.String("key", key.String()),
				slog.Int("total_keys", 1+len(m.secondaryKeys)),
			)

			return nil
		}
	}

	return ErrKeyNotFound
}

// RotateKey делает указанный secondary ключ primary.
// Старый primary становится secondary (для расшифровки in-flight сообщений).
func (m *MemberlistEncryption) RotateKey(newPrimary EncryptionKey) error {
	if newPrimary.IsZero() {
		return ErrEmptyEncryptionKey
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// Ищем новый ключ в secondary
	found := false
	var newSecondary []EncryptionKey

	for _, k := range m.secondaryKeys {
		if k == newPrimary {
			found = true
		} else {
			newSecondary = append(newSecondary, k)
		}
	}

	if !found {
		return ErrKeyNotFound
	}

	oldPrimary := m.primaryKey
	m.primaryKey = newPrimary
	m.secondaryKeys = append([]EncryptionKey{oldPrimary}, newSecondary...)

	slog.Info("memberlist encryption key rotated",
		slog.String("node_id", m.tlsProvider.NodeID()),
		slog.String("old_primary", oldPrimary.String()),
		slog.String("new_primary", newPrimary.String()),
	)

	return nil
}

// GenerateEncryptionKey генерирует криптографически случайный ключ.
func GenerateEncryptionKey() (EncryptionKey, error) {
	var key EncryptionKey

	if _, err := rand.Read(key[:]); err != nil {
		return EncryptionKey{}, fmt.Errorf("generate encryption key: %w", err)
	}

	return key, nil
}

// ParseEncryptionKey парсит ключ из байтового слайса.
func ParseEncryptionKey(data []byte) (EncryptionKey, error) {
	if len(data) != EncryptionKeySize {
		return EncryptionKey{}, fmt.Errorf("invalid key size: got %d, want %d", len(data), EncryptionKeySize)
	}

	var key EncryptionKey
	copy(key[:], data)

	return key, nil
}
