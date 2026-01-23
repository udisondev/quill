package store

import (
	"maps"
	"math"
	"sync"
)

// NodeLoadStore хранит метрики нагрузки всех нод кластера.
// Thread-safe через RWMutex.
type NodeLoadStore struct {
	mu    sync.RWMutex
	loads map[string]NodeLoad // nodeID → load
}

// NewNodeLoadStore создаёт новый NodeLoadStore.
func NewNodeLoadStore() *NodeLoadStore {
	return &NodeLoadStore{
		loads: make(map[string]NodeLoad),
	}
}

// SetNodeLoad устанавливает нагрузку для ноды.
func (s *NodeLoadStore) SetNodeLoad(nodeID string, load NodeLoad) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads[nodeID] = load
}

// GetNodeLoad возвращает нагрузку ноды.
// Возвращает zero value если нода не найдена.
func (s *NodeLoadStore) GetNodeLoad(nodeID string) (NodeLoad, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	load, ok := s.loads[nodeID]
	return load, ok
}

// RemoveNode удаляет ноду из store.
func (s *NodeLoadStore) RemoveNode(nodeID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.loads, nodeID)
}

// AllLoads возвращает копию всех нагрузок.
func (s *NodeLoadStore) AllLoads() map[string]NodeLoad {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make(map[string]NodeLoad, len(s.loads))
	maps.Copy(result, s.loads)
	return result
}

// Count возвращает количество нод в store.
func (s *NodeLoadStore) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.loads)
}

// MinScore возвращает минимальный score среди всех нод.
// Возвращает 0 если store пуст.
func (s *NodeLoadStore) MinScore() float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.loads) == 0 {
		return 0
	}

	minScore := math.MaxFloat64
	for _, load := range s.loads {
		score := load.Score()
		if score < minScore {
			minScore = score
		}
	}
	return minScore
}
