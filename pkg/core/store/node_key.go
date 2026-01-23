package store

import (
	"crypto/ed25519"
	"sync"
)

// NodePublicKeyProvider предоставляет публичные ключи нод кластера.
// Используется для верификации подписей ConnEvent.
type NodePublicKeyProvider interface {
	// GetNodePublicKey возвращает публичный ключ ноды по её ID.
	// Возвращает nil если нода неизвестна.
	GetNodePublicKey(nodeID string) ed25519.PublicKey
}

// NodeKeyStore — простая реализация NodePublicKeyProvider.
// Хранит маппинг nodeID -> publicKey в памяти.
// Thread-safe через sync.RWMutex.
type NodeKeyStore struct {
	mu   sync.RWMutex
	keys map[string]ed25519.PublicKey
}

// NewNodeKeyStore создаёт пустой NodeKeyStore.
func NewNodeKeyStore() *NodeKeyStore {
	return &NodeKeyStore{
		keys: make(map[string]ed25519.PublicKey),
	}
}

// GetNodePublicKey возвращает публичный ключ ноды.
// Возвращает nil если нода неизвестна.
func (s *NodeKeyStore) GetNodePublicKey(nodeID string) ed25519.PublicKey {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.keys[nodeID]
}

// SetNodePublicKey устанавливает публичный ключ для ноды.
// Перезаписывает существующий ключ если он был.
func (s *NodeKeyStore) SetNodePublicKey(nodeID string, publicKey ed25519.PublicKey) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.keys[nodeID] = publicKey
}

// RemoveNode удаляет публичный ключ ноды.
// Вызывается когда нода покидает кластер.
func (s *NodeKeyStore) RemoveNode(nodeID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.keys, nodeID)
}

// Size возвращает количество известных нод.
func (s *NodeKeyStore) Size() int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return len(s.keys)
}

// Clear удаляет все записи.
func (s *NodeKeyStore) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.keys = make(map[string]ed25519.PublicKey)
}

// Compile-time check
var _ NodePublicKeyProvider = (*NodeKeyStore)(nil)
