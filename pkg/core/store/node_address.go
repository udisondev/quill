package store

import (
	"maps"
	"sync"
)

// NodeAddressProvider предоставляет адреса нод по их ID.
// Используется для получения endpoint'ов для node-to-node соединений.
type NodeAddressProvider interface {
	// GetNodeAddress возвращает адрес ноды в формате "host:port".
	// Возвращает false если нода неизвестна.
	GetNodeAddress(nodeID string) (addr string, ok bool)
}

// NodeAddressStore — thread-safe хранилище адресов нод.
// Заполняется из NodeMeta через GossipEventDelegate.
type NodeAddressStore struct {
	mu    sync.RWMutex
	addrs map[string]string // nodeID -> "host:port"
}

// NewNodeAddressStore создаёт пустой NodeAddressStore.
func NewNodeAddressStore() *NodeAddressStore {
	return &NodeAddressStore{
		addrs: make(map[string]string),
	}
}

// GetNodeAddress возвращает адрес ноды.
// Возвращает false если нода неизвестна.
func (s *NodeAddressStore) GetNodeAddress(nodeID string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	addr, ok := s.addrs[nodeID]
	return addr, ok
}

// SetNodeAddress устанавливает адрес для ноды.
// Перезаписывает существующий адрес если он был.
func (s *NodeAddressStore) SetNodeAddress(nodeID, addr string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.addrs[nodeID] = addr
}

// RemoveNode удаляет адрес ноды.
// Вызывается когда нода покидает кластер.
func (s *NodeAddressStore) RemoveNode(nodeID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.addrs, nodeID)
}

// Size возвращает количество известных нод.
func (s *NodeAddressStore) Size() int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return len(s.addrs)
}

// Clear удаляет все записи.
func (s *NodeAddressStore) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.addrs = make(map[string]string)
}

// All возвращает копию всех адресов.
func (s *NodeAddressStore) All() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make(map[string]string, len(s.addrs))
	maps.Copy(result, s.addrs)
	return result
}

// Compile-time check
var _ NodeAddressProvider = (*NodeAddressStore)(nil)
