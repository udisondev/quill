package testing

import (
	"context"
	"sync"

	"github.com/quill-im/quill/pkg/protocol"
)

// AccessMode определяет режим контроля доступа.
type AccessMode int

const (
	// AccessModeOpen разрешает всех кроме blacklist.
	AccessModeOpen AccessMode = iota

	// AccessModeWhitelistOnly разрешает только из whitelist.
	AccessModeWhitelistOnly

	// AccessModeDoNotDisturb блокирует всех.
	AccessModeDoNotDisturb
)

// MockAccessChecker реализует p2p.AccessChecker для тестов.
type MockAccessChecker struct {
	mu           sync.RWMutex
	allowed      map[protocol.Pubkey]bool
	defaultAllow bool
}

// NewMockAccessChecker создаёт MockAccessChecker.
// По умолчанию разрешает все соединения.
func NewMockAccessChecker() *MockAccessChecker {
	return &MockAccessChecker{
		allowed:      make(map[protocol.Pubkey]bool),
		defaultAllow: true,
	}
}

// NewStrictMockAccessChecker создаёт MockAccessChecker который
// запрещает все соединения по умолчанию.
func NewStrictMockAccessChecker() *MockAccessChecker {
	return &MockAccessChecker{
		allowed:      make(map[protocol.Pubkey]bool),
		defaultAllow: false,
	}
}

// Allow разрешает соединение с pubkey.
func (m *MockAccessChecker) Allow(pubkey protocol.Pubkey) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.allowed[pubkey] = true
}

// Deny запрещает соединение с pubkey.
func (m *MockAccessChecker) Deny(pubkey protocol.Pubkey) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.allowed[pubkey] = false
}

// CanConnect проверяет разрешение на соединение.
func (m *MockAccessChecker) CanConnect(ctx context.Context, pubkey protocol.Pubkey) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	allowed, exists := m.allowed[pubkey]
	if !exists {
		return m.defaultAllow
	}
	return allowed
}

// MockAccessStore реализует client.AccessStore для тестов.
type MockAccessStore struct {
	mu        sync.RWMutex
	mode      AccessMode
	blacklist map[protocol.Pubkey]bool
	whitelist map[protocol.Pubkey]bool
}

// NewMockAccessStore создаёт MockAccessStore с режимом Open.
func NewMockAccessStore() *MockAccessStore {
	return &MockAccessStore{
		mode:      AccessModeOpen,
		blacklist: make(map[protocol.Pubkey]bool),
		whitelist: make(map[protocol.Pubkey]bool),
	}
}

// GetMode возвращает текущий режим.
func (m *MockAccessStore) GetMode(ctx context.Context) (AccessMode, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.mode, nil
}

// SetMode устанавливает режим.
func (m *MockAccessStore) SetMode(ctx context.Context, mode AccessMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mode = mode
	return nil
}

// IsBlacklisted проверяет наличие в blacklist.
func (m *MockAccessStore) IsBlacklisted(ctx context.Context, pubkey protocol.Pubkey) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.blacklist[pubkey], nil
}

// AddBlacklist добавляет в blacklist.
func (m *MockAccessStore) AddBlacklist(ctx context.Context, pubkey protocol.Pubkey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.blacklist[pubkey] = true
	return nil
}

// RemoveBlacklist удаляет из blacklist.
func (m *MockAccessStore) RemoveBlacklist(ctx context.Context, pubkey protocol.Pubkey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.blacklist, pubkey)
	return nil
}

// ListBlacklist возвращает все pubkeys из blacklist.
func (m *MockAccessStore) ListBlacklist(ctx context.Context) ([]protocol.Pubkey, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]protocol.Pubkey, 0, len(m.blacklist))
	for pk := range m.blacklist {
		result = append(result, pk)
	}
	return result, nil
}

// IsWhitelisted проверяет наличие в whitelist.
func (m *MockAccessStore) IsWhitelisted(ctx context.Context, pubkey protocol.Pubkey) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.whitelist[pubkey], nil
}

// AddWhitelist добавляет в whitelist.
func (m *MockAccessStore) AddWhitelist(ctx context.Context, pubkey protocol.Pubkey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.whitelist[pubkey] = true
	return nil
}

// RemoveWhitelist удаляет из whitelist.
func (m *MockAccessStore) RemoveWhitelist(ctx context.Context, pubkey protocol.Pubkey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.whitelist, pubkey)
	return nil
}

// ListWhitelist возвращает все pubkeys из whitelist.
func (m *MockAccessStore) ListWhitelist(ctx context.Context) ([]protocol.Pubkey, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]protocol.Pubkey, 0, len(m.whitelist))
	for pk := range m.whitelist {
		result = append(result, pk)
	}
	return result, nil
}
