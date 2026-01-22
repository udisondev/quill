package core

import (
	"crypto/ed25519"
	"fmt"
	"slices"
	"sync"
)

// PubkeySize — размер ed25519 public key.
const PubkeySize = ed25519.PublicKeySize // 32 bytes

// Pubkey представляет ed25519 public key как фиксированный массив.
// Используется как ключ в map (слайсы нельзя использовать как ключи).
type Pubkey [PubkeySize]byte

// String возвращает hex-представление первых 8 байт pubkey.
func (p Pubkey) String() string {
	return fmt.Sprintf("%x", p[:8])
}

// ConnMap хранит соответствие pubkey -> []NodeID.
// Каждый клиент может быть подключён к нескольким нодам (до 3 для отказоустойчивости).
// Thread-safe через sync.RWMutex.
type ConnMap struct {
	mu    sync.RWMutex
	conns map[Pubkey][]string // pubkey -> node_ids
}

// NewConnMap создаёт пустой ConnMap.
func NewConnMap() *ConnMap {
	return &ConnMap{
		conns: make(map[Pubkey][]string),
	}
}

// Add добавляет запись pubkey -> nodeID.
// Если pubkey уже связан с nodeID, операция игнорируется (идемпотентность).
func (m *ConnMap) Add(pubkey Pubkey, nodeID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	nodes := m.conns[pubkey]

	// Проверяем дубликат
	if slices.Contains(nodes, nodeID) {
		return
	}

	m.conns[pubkey] = append(nodes, nodeID)
}

// Remove удаляет связь pubkey -> nodeID.
// Если после удаления для pubkey не осталось нод, запись удаляется полностью.
func (m *ConnMap) Remove(pubkey Pubkey, nodeID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	nodes := m.conns[pubkey]
	for i, n := range nodes {
		if n == nodeID {
			// Удаляем элемент, сохраняя порядок
			m.conns[pubkey] = slices.Delete(nodes, i, i+1)
			break
		}
	}

	// Очищаем пустые записи
	if len(m.conns[pubkey]) == 0 {
		delete(m.conns, pubkey)
	}
}

// Get возвращает список нод где подключён клиент с pubkey.
// Возвращает nil если pubkey не найден.
func (m *ConnMap) Get(pubkey Pubkey) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	nodes := m.conns[pubkey]
	if len(nodes) == 0 {
		return nil
	}

	// Возвращаем копию чтобы избежать data race
	result := make([]string, len(nodes))
	copy(result, nodes)
	return result
}

// Has проверяет есть ли pubkey в map.
func (m *ConnMap) Has(pubkey Pubkey) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	_, exists := m.conns[pubkey]
	return exists
}

// HasOnNode проверяет подключён ли клиент к указанной ноде.
func (m *ConnMap) HasOnNode(pubkey Pubkey, nodeID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return slices.Contains(m.conns[pubkey], nodeID)
}

// Clear очищает все записи. Используется при shutdown или тестах.
func (m *ConnMap) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.conns = make(map[Pubkey][]string)
}

// RemoveNode удаляет все записи для указанной ноды.
// Вызывается когда нода покидает кластер.
// Возвращает количество удалённых записей.
func (m *ConnMap) RemoveNode(nodeID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()

	removed := 0
	for pubkey, nodes := range m.conns {
		if idx := slices.Index(nodes, nodeID); idx >= 0 {
			m.conns[pubkey] = slices.Delete(nodes, idx, idx+1)
			removed++
		}
		// Очищаем пустые записи
		if len(m.conns[pubkey]) == 0 {
			delete(m.conns, pubkey)
		}
	}
	return removed
}

// Size возвращает количество уникальных pubkey в map.
func (m *ConnMap) Size() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.conns)
}

// TotalConnections возвращает общее количество связей pubkey-node.
func (m *ConnMap) TotalConnections() int {
	m.mu.RLock()
	defer m.mu.RUnlock()

	total := 0
	for _, nodes := range m.conns {
		total += len(nodes)
	}
	return total
}

// ToPubkey конвертирует байтовый слайс в Pubkey.
func ToPubkey(b []byte) (Pubkey, error) {
	if len(b) != PubkeySize {
		return Pubkey{}, fmt.Errorf("invalid pubkey size: got %d, want %d", len(b), PubkeySize)
	}
	var p Pubkey
	copy(p[:], b)
	return p, nil
}
