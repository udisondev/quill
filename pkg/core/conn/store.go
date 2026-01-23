package conn

import (
	"log/slog"
	"slices"
	"sync"

	"github.com/quill-im/quill/pkg/core/store"
)

// GossipBroadcaster определяет интерфейс для broadcast событий подключения.
// Используется для dependency injection и тестирования.
type GossipBroadcaster interface {
	// BroadcastConnect оповещает кластер о подключении клиента.
	BroadcastConnect(pubkey store.Pubkey) error

	// BroadcastDisconnect оповещает кластер об отключении клиента.
	BroadcastDisconnect(pubkey store.Pubkey) error
}

// Store хранит все клиентские соединения.
// Управляет регистрацией/разрегистрацией соединений и интеграцией с gossip.
// Thread-safe через sync.RWMutex.
//
// ВАЖНО: Lock ordering — сначала Store.mu, потом ClientConnection.mu.
// BroadcastConnect/Disconnect вызываются ВНЕ lock для предотвращения deadlock.
type Store struct {
	mu    sync.RWMutex
	conns map[store.Pubkey][]*ClientConnection

	gossip GossipBroadcaster
}

// NewStore создаёт новый store.
// gossip может быть nil если broadcast не нужен (для тестов).
func NewStore(gossip GossipBroadcaster) *Store {
	return &Store{
		conns:  make(map[store.Pubkey][]*ClientConnection),
		gossip: gossip,
	}
}

// Register регистрирует новое клиентское соединение.
// Если это первое соединение для pubkey, вызывает BroadcastConnect.
//
// ВАЖНО: BroadcastConnect вызывается ВНЕ lock.
func (s *Store) Register(conn *ClientConnection) error {
	if conn == nil {
		return nil
	}

	pubkey := conn.Pubkey()

	// Захватываем lock, определяем isFirst, добавляем соединение
	s.mu.Lock()
	isFirst := len(s.conns[pubkey]) == 0
	s.conns[pubkey] = append(s.conns[pubkey], conn)
	s.mu.Unlock()

	// BroadcastConnect вне lock
	if isFirst && s.gossip != nil {
		if err := s.gossip.BroadcastConnect(pubkey); err != nil {
			slog.Error("broadcast connect failed",
				slog.String("pubkey", pubkey.String()),
				slog.String("error", err.Error()),
			)
			// Не возвращаем ошибку — соединение уже зарегистрировано,
			// gossip подхватит при следующем sync
		}

		slog.Debug("client connected",
			slog.String("pubkey", pubkey.String()),
			slog.String("remote_addr", conn.RemoteAddr().String()),
		)
	}

	return nil
}

// Unregister удаляет клиентское соединение.
// Если это последнее соединение для pubkey, вызывает BroadcastDisconnect.
//
// ВАЖНО: BroadcastDisconnect вызывается ВНЕ lock.
func (s *Store) Unregister(conn *ClientConnection) error {
	if conn == nil {
		return nil
	}

	pubkey := conn.Pubkey()

	// Захватываем lock, удаляем соединение, определяем isLast
	s.mu.Lock()
	conns := s.conns[pubkey]

	// Ищем соединение по указателю
	idx := -1
	for i, c := range conns {
		if c == conn {
			idx = i
			break
		}
	}

	if idx < 0 {
		s.mu.Unlock()
		return nil // соединение не найдено, уже удалено
	}

	// Удаляем соединение
	s.conns[pubkey] = slices.Delete(conns, idx, idx+1)
	isLast := len(s.conns[pubkey]) == 0

	// Очищаем пустую запись
	if isLast {
		delete(s.conns, pubkey)
	}
	s.mu.Unlock()

	// BroadcastDisconnect вне lock
	if isLast && s.gossip != nil {
		if err := s.gossip.BroadcastDisconnect(pubkey); err != nil {
			slog.Error("broadcast disconnect failed",
				slog.String("pubkey", pubkey.String()),
				slog.String("error", err.Error()),
			)
			// Не возвращаем ошибку — gossip подхватит при следующем sync
		}

		slog.Debug("client disconnected",
			slog.String("pubkey", pubkey.String()),
		)
	}

	return nil
}

// Get возвращает все соединения для pubkey.
// Возвращает nil если pubkey не найден.
// Возвращает копию slice для thread-safety.
func (s *Store) Get(pubkey store.Pubkey) []*ClientConnection {
	s.mu.RLock()
	defer s.mu.RUnlock()

	conns := s.conns[pubkey]
	if len(conns) == 0 {
		return nil
	}

	// Возвращаем копию slice
	result := make([]*ClientConnection, len(conns))
	copy(result, conns)
	return result
}

// Count возвращает количество уникальных pubkey (клиентов).
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.conns)
}

// CountConnections возвращает общее количество соединений.
// Один клиент может иметь несколько устройств (соединений).
func (s *Store) CountConnections() int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	total := 0
	for _, conns := range s.conns {
		total += len(conns)
	}
	return total
}

// Has проверяет есть ли соединения для pubkey.
func (s *Store) Has(pubkey store.Pubkey) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.conns[pubkey]) > 0
}

// Close закрывает все соединения и очищает store.
// Используется при graceful shutdown.
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, conns := range s.conns {
		for _, conn := range conns {
			if err := conn.Close(); err != nil {
				slog.Debug("error closing client connection",
					slog.String("pubkey", conn.Pubkey().String()),
					slog.String("error", err.Error()),
				)
			}
		}
	}

	s.conns = make(map[store.Pubkey][]*ClientConnection)
}
