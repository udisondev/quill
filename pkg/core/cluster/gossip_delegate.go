package cluster

import (
	"crypto/ed25519"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/hashicorp/memberlist"
	"google.golang.org/protobuf/proto"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/core/ratelimit"
	"github.com/quill-im/quill/pkg/core/store"
)

// GossipDelegateConfig содержит настройки delegate.
type GossipDelegateConfig struct {
	// NodeID — идентификатор текущей ноды.
	NodeID string

	// PrivateKey — приватный ключ для подписи исходящих ConnEvent.
	PrivateKey ed25519.PrivateKey

	// TimestampWindow — окно валидации timestamp (default: 30 sec).
	TimestampWindow time.Duration

	// QUICHost — IP адрес для QUIC соединений (для NodeMeta).
	QUICHost string

	// QUICPort — порт для QUIC соединений (для NodeMeta).
	QUICPort uint16
}

// LoadProvider предоставляет текущую нагрузку ноды.
type LoadProvider interface {
	// CurrentLoad возвращает текущие метрики нагрузки.
	CurrentLoad() store.NodeLoad
}

// GossipDelegate реализует memberlist.Delegate для распространения ConnEvent.
// Обрабатывает входящие события, валидирует подписи и обновляет ConnMap.
type GossipDelegate struct {
	config       GossipDelegateConfig
	connMap      *store.ConnMap
	limiter      *ratelimit.ConnEventLimiter
	keyProvider  store.NodePublicKeyProvider
	loadProvider LoadProvider

	// broadcasts — очередь событий для broadcast.
	mu         sync.Mutex
	broadcasts []*pb.ConnEvent
}

// NewGossipDelegate создаёт новый delegate.
// loadProvider может быть nil — в этом случае нагрузка в NodeMeta будет нулевой.
func NewGossipDelegate(
	config GossipDelegateConfig,
	connMap *store.ConnMap,
	limiter *ratelimit.ConnEventLimiter,
	keyProvider store.NodePublicKeyProvider,
	loadProvider LoadProvider,
) *GossipDelegate {
	if config.TimestampWindow == 0 {
		config.TimestampWindow = ConnEventTimestampWindow
	}

	return &GossipDelegate{
		config:       config,
		connMap:      connMap,
		limiter:      limiter,
		keyProvider:  keyProvider,
		loadProvider: loadProvider,
	}
}

// NotifyMsg вызывается memberlist при получении user-data сообщения.
// Обрабатывает входящие ConnEvent.
// ВАЖНО: не должен блокироваться (блокирует UDP receive loop).
func (d *GossipDelegate) NotifyMsg(msg []byte) {
	// Копируем данные (memberlist может переиспользовать буфер)
	data := make([]byte, len(msg))
	copy(data, msg)

	var event pb.ConnEvent
	if err := proto.Unmarshal(data, &event); err != nil {
		slog.Warn("unmarshal ConnEvent failed",
			slog.String("error", err.Error()),
		)
		return
	}

	if err := d.processConnEvent(&event); err != nil {
		slog.Warn("process ConnEvent failed",
			slog.String("node_id", event.GetNodeId()),
			slog.String("error", err.Error()),
		)
	}
}

// processConnEvent валидирует и обрабатывает входящий ConnEvent.
func (d *GossipDelegate) processConnEvent(event *pb.ConnEvent) error {
	nodeID := event.GetNodeId()

	// 1. Rate limit проверка
	if !d.limiter.Allow(nodeID) {
		return fmt.Errorf("%w: node %s", ErrRateLimitExceeded, nodeID)
	}

	// 2. Получаем публичный ключ ноды
	nodePublicKey := d.keyProvider.GetNodePublicKey(nodeID)
	if nodePublicKey == nil {
		return fmt.Errorf("%w: %s", ErrUnknownNode, nodeID)
	}

	// 3. Валидируем подпись и timestamp
	if err := ValidateConnEvent(event, nodePublicKey, d.config.TimestampWindow); err != nil {
		return fmt.Errorf("validate ConnEvent: %w", err)
	}

	// 4. Обновляем ConnMap
	pubkey, err := store.ToPubkey(event.GetPubkey())
	if err != nil {
		return fmt.Errorf("invalid pubkey: %w", err)
	}

	switch event.GetType() {
	case pb.ConnEventType_CONN_EVENT_TYPE_CONNECT:
		d.connMap.Add(pubkey, nodeID)
		slog.Debug("client connected via gossip",
			slog.String("pubkey", pubkey.String()),
			slog.String("node_id", nodeID),
		)

	case pb.ConnEventType_CONN_EVENT_TYPE_DISCONNECT:
		d.connMap.Remove(pubkey, nodeID)
		slog.Debug("client disconnected via gossip",
			slog.String("pubkey", pubkey.String()),
			slog.String("node_id", nodeID),
		)

	default:
		return fmt.Errorf("unknown event type: %v", event.GetType())
	}

	return nil
}

// GetBroadcasts возвращает накопленные события для broadcast.
// Вызывается memberlist когда есть возможность отправить данные.
func (d *GossipDelegate) GetBroadcasts(overhead, limit int) [][]byte {
	d.mu.Lock()
	defer d.mu.Unlock()

	if len(d.broadcasts) == 0 {
		return nil
	}

	var result [][]byte
	remaining := limit

	for len(d.broadcasts) > 0 && remaining > overhead {
		event := d.broadcasts[0]

		data, err := proto.Marshal(event)
		if err != nil {
			slog.Error("marshal ConnEvent for broadcast failed",
				slog.String("error", err.Error()),
			)
			d.broadcasts = d.broadcasts[1:]
			continue
		}

		if len(data)+overhead > remaining {
			break
		}

		result = append(result, data)
		remaining -= len(data) + overhead
		d.broadcasts = d.broadcasts[1:]
	}

	return result
}

// NodeMeta возвращает метаданные ноды для alive messages.
// Формат: compact binary, 65 bytes (см. NodeMeta struct).
func (d *GossipDelegate) NodeMeta(limit int) []byte {
	if limit < NodeMetaSize {
		slog.Warn("NodeMeta limit too small",
			slog.Int("limit", limit),
			slog.Int("required", NodeMetaSize),
		)
		return nil
	}

	// Получаем публичный ключ из приватного
	var pubkey [32]byte
	copy(pubkey[:], d.config.PrivateKey.Public().(ed25519.PublicKey))

	// Парсим IP адрес
	ip := net.ParseIP(d.config.QUICHost)
	if ip == nil {
		// Если не задан или невалидный — используем 0.0.0.0
		ip = net.IPv4zero
	}

	meta := NewNodeMeta(pubkey, ip, d.config.QUICPort)

	// Добавляем метрики нагрузки если есть провайдер
	if d.loadProvider != nil {
		meta.SetLoad(d.loadProvider.CurrentLoad())
	}

	return meta.Encode()
}

// LocalState возвращает локальное состояние для TCP Push/Pull.
// Используется для синхронизации при join.
func (d *GossipDelegate) LocalState(join bool) []byte {
	// TODO: для полной синхронизации можно передать весь connMap
	// Но это не критично — события придут через gossip
	return nil
}

// MergeRemoteState объединяет состояние от удалённой ноды.
func (d *GossipDelegate) MergeRemoteState(buf []byte, join bool) {
	// TODO: обработка полного состояния при join
}

// BroadcastConnect создаёт и ставит в очередь ConnEvent для подключения клиента.
func (d *GossipDelegate) BroadcastConnect(pubkey store.Pubkey) error {
	event := NewConnEvent(pb.ConnEventType_CONN_EVENT_TYPE_CONNECT, pubkey[:], d.config.NodeID)

	if err := SignConnEvent(event, d.config.PrivateKey); err != nil {
		return fmt.Errorf("sign ConnEvent: %w", err)
	}

	// Добавляем локально
	d.connMap.Add(pubkey, d.config.NodeID)

	// Ставим в очередь на broadcast
	d.mu.Lock()
	d.broadcasts = append(d.broadcasts, event)
	d.mu.Unlock()

	slog.Debug("broadcast client connect",
		slog.String("pubkey", pubkey.String()),
	)

	return nil
}

// BroadcastDisconnect создаёт и ставит в очередь ConnEvent для отключения клиента.
func (d *GossipDelegate) BroadcastDisconnect(pubkey store.Pubkey) error {
	event := NewConnEvent(pb.ConnEventType_CONN_EVENT_TYPE_DISCONNECT, pubkey[:], d.config.NodeID)

	if err := SignConnEvent(event, d.config.PrivateKey); err != nil {
		return fmt.Errorf("sign ConnEvent: %w", err)
	}

	// Удаляем локально
	d.connMap.Remove(pubkey, d.config.NodeID)

	// Ставим в очередь на broadcast
	d.mu.Lock()
	d.broadcasts = append(d.broadcasts, event)
	d.mu.Unlock()

	slog.Debug("broadcast client disconnect",
		slog.String("pubkey", pubkey.String()),
	)

	return nil
}

// PendingBroadcasts возвращает количество событий в очереди broadcast.
// Используется для мониторинга и тестов.
func (d *GossipDelegate) PendingBroadcasts() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.broadcasts)
}

// Compile-time check
var _ memberlist.Delegate = (*GossipDelegate)(nil)
