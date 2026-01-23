package routing

import (
	"slices"

	"github.com/quill-im/quill/pkg/core/store"
)

// NodeInfo содержит информацию о ноде для клиента.
type NodeInfo struct {
	NodeID  string
	Address string
	Load    store.NodeLoad
	Score   float64
}

// NodeSelectorConfig содержит настройки NodeSelector.
type NodeSelectorConfig struct {
	// DefaultTopN — количество нод для возврата по умолчанию.
	// Default: 3 (из ADR-0003).
	DefaultTopN int

	// Hysteresis — порог для redirect (разница score между текущей и минимальной).
	// Default: 0.2 (из ADR-0003).
	Hysteresis float64

	// ScoreConfig — конфигурация для вычисления score.
	ScoreConfig store.LoadScoreConfig
}

// DefaultNodeSelectorConfig возвращает конфигурацию по умолчанию.
func DefaultNodeSelectorConfig() NodeSelectorConfig {
	return NodeSelectorConfig{
		DefaultTopN: 3,
		Hysteresis:  0.2,
		ScoreConfig: store.DefaultLoadScoreConfig(),
	}
}

// NodeSelectorOption настраивает NodeSelectorConfig.
type NodeSelectorOption func(*NodeSelectorConfig)

// WithTopN устанавливает количество нод для возврата.
func WithTopN(n int) NodeSelectorOption {
	return func(c *NodeSelectorConfig) { c.DefaultTopN = n }
}

// WithHysteresis устанавливает порог гистерезиса.
func WithHysteresis(h float64) NodeSelectorOption {
	return func(c *NodeSelectorConfig) { c.Hysteresis = h }
}

// WithScoreConfig устанавливает конфигурацию score.
func WithScoreConfig(cfg store.LoadScoreConfig) NodeSelectorOption {
	return func(c *NodeSelectorConfig) { c.ScoreConfig = cfg }
}

// NodeSelector выбирает ноды с минимальной нагрузкой.
// Реализует алгоритм Composite Load Balancing из ADR-0003.
type NodeSelector struct {
	config       NodeSelectorConfig
	loadStore    *store.NodeLoadStore
	addressStore NodeAddressProvider
}

// NewNodeSelector создаёт новый NodeSelector.
func NewNodeSelector(
	loadStore *store.NodeLoadStore,
	addressStore NodeAddressProvider,
	opts ...NodeSelectorOption,
) *NodeSelector {
	config := DefaultNodeSelectorConfig()
	for _, opt := range opts {
		opt(&config)
	}

	return &NodeSelector{
		config:       config,
		loadStore:    loadStore,
		addressStore: addressStore,
	}
}

// SelectBestNodes возвращает топ N нод с минимальным score.
// Ноды сортируются по score (ascending).
//
// Если currentNodeID указан и текущая нода в топ-N — она включается.
// Возвращает не более topN нод (или config.DefaultTopN если topN <= 0).
func (s *NodeSelector) SelectBestNodes(currentNodeID string, topN int) []NodeInfo {
	if topN <= 0 {
		topN = s.config.DefaultTopN
	}

	loads := s.loadStore.AllLoads()
	if len(loads) == 0 {
		return nil
	}

	// Собираем NodeInfo для всех нод
	nodes := make([]NodeInfo, 0, len(loads))
	for nodeID, load := range loads {
		addr, ok := s.addressStore.GetNodeAddress(nodeID)
		if !ok {
			continue // пропускаем ноды без адреса
		}

		nodes = append(nodes, NodeInfo{
			NodeID:  nodeID,
			Address: addr,
			Load:    load,
			Score:   load.ScoreWith(s.config.ScoreConfig),
		})
	}

	if len(nodes) == 0 {
		return nil
	}

	// Сортируем по score (ascending — меньший score = меньше нагрузки)
	slices.SortFunc(nodes, func(a, b NodeInfo) int {
		if a.Score < b.Score {
			return -1
		}
		if a.Score > b.Score {
			return 1
		}
		return 0
	})

	// Берём топ N
	result := nodes
	if len(result) > topN {
		result = result[:topN]
	}

	// Проверяем есть ли currentNode в результате
	// Если нет, но есть в общем списке — добавляем информацию для клиента
	if currentNodeID != "" {
		found := false
		for _, n := range result {
			if n.NodeID == currentNodeID {
				found = true
				break
			}
		}

		// Если текущая нода не в топ-N, но close к топ — клиент может оставаться
		if !found {
			for _, n := range nodes {
				if n.NodeID == currentNodeID && len(result) > 0 {
					// Добавляем в конец результата для информирования клиента
					// Клиент сам решит — переподключаться или нет
					if n.Score <= result[0].Score+s.config.Hysteresis {
						result = append(result, n)
					}
					break
				}
			}
		}
	}

	return result
}

// ShouldRedirect определяет нужен ли redirect для данной ноды.
// Используется для sticky sessions — не перенаправлять активные соединения.
//
// Возвращает true если score текущей ноды превышает минимальный score + гистерезис.
func (s *NodeSelector) ShouldRedirect(nodeID string) bool {
	load, ok := s.loadStore.GetNodeLoad(nodeID)
	if !ok {
		return false // нода не найдена — не redirect
	}

	currentScore := load.ScoreWith(s.config.ScoreConfig)
	minScore := s.loadStore.MinScore()

	return currentScore > minScore+s.config.Hysteresis
}

// MinScore возвращает минимальный score среди всех нод.
func (s *NodeSelector) MinScore() float64 {
	return s.loadStore.MinScore()
}
