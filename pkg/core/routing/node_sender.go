package routing

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"google.golang.org/protobuf/proto"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/core/tlsconf"
)

const (
	// maxMessageSize ограничивает размер сообщения (16 MB).
	maxMessageSize = 16 * 1024 * 1024

	// lengthPrefixSize — размер префикса длины для length-prefixed encoding (4 bytes big-endian).
	lengthPrefixSize = 4

	// jitterMinFactor — минимальный множитель для jitter в exponential backoff.
	jitterMinFactor = 0.8

	// jitterRangeSize — диапазон jitter (итого 0.8-1.2, т.е. ±20%).
	jitterRangeSize = 0.4
)

// NodeConnectionState представляет состояние соединения с нодой.
type NodeConnectionState int

const (
	// NodeConnectionDisconnected — соединение не установлено.
	NodeConnectionDisconnected NodeConnectionState = iota

	// NodeConnectionConnecting — идёт процесс подключения.
	NodeConnectionConnecting

	// NodeConnectionConnected — соединение активно.
	NodeConnectionConnected

	// NodeConnectionUnhealthy — соединение помечено как unhealthy после
	// MaxReconnectAttempts неудачных попыток. Cooldown до unhealthyUntil.
	NodeConnectionUnhealthy
)

// String возвращает строковое представление состояния.
func (s NodeConnectionState) String() string {
	switch s {
	case NodeConnectionDisconnected:
		return "disconnected"
	case NodeConnectionConnecting:
		return "connecting"
	case NodeConnectionConnected:
		return "connected"
	case NodeConnectionUnhealthy:
		return "unhealthy"
	default:
		return "unknown"
	}
}

// NodeConnection управляет соединением с одной удалённой нодой.
// Thread-safe через sync.RWMutex.
type NodeConnection struct {
	nodeID string
	addr   string

	mu               sync.RWMutex
	conn             *quic.Conn
	state            NodeConnectionState
	backoff          time.Duration
	reconnectAttempt int
	unhealthyUntil   time.Time
	reconnecting     bool
}

// newNodeConnection создаёт новое соединение в состоянии Disconnected.
func newNodeConnection(nodeID, addr string, initialBackoff time.Duration) *NodeConnection {
	return &NodeConnection{
		nodeID:  nodeID,
		addr:    addr,
		state:   NodeConnectionDisconnected,
		backoff: initialBackoff,
	}
}

// State возвращает текущее состояние соединения.
func (c *NodeConnection) State() NodeConnectionState {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

// IsAvailable проверяет можно ли использовать соединение.
// Возвращает true только для Connected состояния.
// Для Unhealthy проверяет cooldown.
func (c *NodeConnection) IsAvailable() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.state == NodeConnectionConnected && c.conn != nil {
		return true
	}

	// Проверяем cooldown для unhealthy.
	// Возвращаем false — соединение недоступно, но cooldown прошёл
	// и можно инициировать новое подключение через getOrCreateConnection.
	if c.state == NodeConnectionUnhealthy && time.Now().After(c.unhealthyUntil) {
		return false
	}

	return false
}

// GetConn возвращает активное соединение или nil.
func (c *NodeConnection) GetConn() *quic.Conn {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.conn
}

// SetConnected устанавливает соединение и переводит в Connected.
// Сбрасывает backoff и reconnectAttempt.
func (c *NodeConnection) SetConnected(conn *quic.Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.conn = conn
	c.state = NodeConnectionConnected
	c.reconnectAttempt = 0
	// Не сбрасываем backoff до initial - он сбросится при успешном использовании
}

// MarkFailed увеличивает счётчик неудач и обновляет backoff.
// Если превышен maxAttempts — переводит в Unhealthy.
func (c *NodeConnection) MarkFailed(maxAttempts int, unhealthyCooldown time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.reconnectAttempt++
	c.state = NodeConnectionDisconnected

	// Закрываем существующее соединение если есть
	if c.conn != nil {
		if err := c.conn.CloseWithError(0, "connection failed"); err != nil {
			slog.Debug("error closing failed connection",
				slog.String("node_id", c.nodeID),
				slog.String("error", err.Error()),
			)
		}
		c.conn = nil
	}

	if c.reconnectAttempt >= maxAttempts {
		c.state = NodeConnectionUnhealthy
		c.unhealthyUntil = time.Now().Add(unhealthyCooldown)
		c.reconnectAttempt = 0
		slog.Warn("node marked unhealthy",
			slog.String("node_id", c.nodeID),
			slog.Time("until", c.unhealthyUntil),
		)
	}
}

// nextBackoff вычисляет следующий backoff с jitter ±20%.
// Использует crypto/rand для jitter.
func (c *NodeConnection) nextBackoff(maxBackoff time.Duration) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()

	base := c.backoff * 2
	if base > maxBackoff {
		base = maxBackoff
	}
	c.backoff = base

	// Jitter ±20% через crypto/rand
	var jitterBytes [8]byte
	if _, err := rand.Read(jitterBytes[:]); err != nil {
		return base // fallback без jitter
	}

	randVal := float64(binary.LittleEndian.Uint64(jitterBytes[:])) / float64(math.MaxUint64)
	jitterFactor := jitterMinFactor + (randVal * jitterRangeSize)

	return time.Duration(float64(base) * jitterFactor)
}

// resetBackoff сбрасывает backoff к начальному значению.
func (c *NodeConnection) resetBackoff(initialBackoff time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.backoff = initialBackoff
}

// Close закрывает соединение.
func (c *NodeConnection) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn != nil {
		err := c.conn.CloseWithError(0, "shutdown")
		c.conn = nil
		c.state = NodeConnectionDisconnected
		return err
	}
	return nil
}

// NodeSenderConfig содержит настройки QuicNodeSender.
type NodeSenderConfig struct {
	// DialTimeout — таймаут на установку соединения.
	DialTimeout time.Duration

	// RequestTimeout — таймаут на один request/response.
	RequestTimeout time.Duration

	// MaxReconnectAttempts — максимум попыток reconnect перед unhealthy.
	MaxReconnectAttempts int

	// ReconnectBackoff — начальный backoff между попытками.
	ReconnectBackoff time.Duration

	// MaxReconnectBackoff — максимальный backoff.
	MaxReconnectBackoff time.Duration

	// UnhealthyCooldown — время в unhealthy состоянии.
	UnhealthyCooldown time.Duration
}

// DefaultNodeSenderConfig возвращает конфигурацию по умолчанию из ADR-0004.
func DefaultNodeSenderConfig() NodeSenderConfig {
	return NodeSenderConfig{
		DialTimeout:          5 * time.Second,
		RequestTimeout:       5 * time.Second,
		MaxReconnectAttempts: 5,
		ReconnectBackoff:     100 * time.Millisecond,
		MaxReconnectBackoff:  5 * time.Second,
		UnhealthyCooldown:    30 * time.Second,
	}
}

// QuicNodeSender реализует NodeSender для node-to-node коммуникации через QUIC.
// Управляет пулом соединений (одно соединение на ноду).
// Thread-safe.
type QuicNodeSender struct {
	config       NodeSenderConfig
	tlsProvider  tlsconf.Provider
	quicConfig   *quic.Config
	addressStore NodeAddressProvider

	mu     sync.RWMutex
	conns  map[string]*NodeConnection
	closed bool

	ctx    context.Context
	cancel context.CancelFunc
}

// NewQuicNodeSender создаёт новый QuicNodeSender.
// Требует TLSProvider для mTLS и NodeAddressProvider для получения адресов.
func NewQuicNodeSender(
	config NodeSenderConfig,
	tlsProvider tlsconf.Provider,
	quicConfig *quic.Config,
	addressStore NodeAddressProvider,
) *QuicNodeSender {
	ctx, cancel := context.WithCancel(context.Background())

	return &QuicNodeSender{
		config:       config,
		tlsProvider:  tlsProvider,
		quicConfig:   quicConfig,
		addressStore: addressStore,
		conns:        make(map[string]*NodeConnection),
		ctx:          ctx,
		cancel:       cancel,
	}
}

// Compile-time check
var _ NodeSender = (*QuicNodeSender)(nil)

// SendToNode отправляет NodeEnvelope на целевую ноду.
// Реализует интерфейс NodeSender.
func (s *QuicNodeSender) SendToNode(ctx context.Context, nodeEnv *pb.NodeEnvelope) (*pb.NodeEnvelopeResponse, error) {
	s.mu.RLock()
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		return nil, ErrSenderClosed
	}

	if nodeEnv == nil {
		return nil, errors.New("node envelope is nil")
	}

	targetNodeID := nodeEnv.GetTargetNodeId()

	// Получаем соединение (lazy connect)
	nodeConn, err := s.getOrCreateConnection(ctx, targetNodeID)
	if err != nil {
		s.scheduleReconnect(targetNodeID)
		return nil, fmt.Errorf("get connection to %s: %w", targetNodeID, err)
	}

	// Открываем stream для этого запроса
	conn := nodeConn.GetConn()
	if conn == nil {
		s.scheduleReconnect(targetNodeID)
		return nil, fmt.Errorf("connection to %s not available: %w", targetNodeID, ErrTargetNodeUnavailable)
	}

	stream, err := conn.OpenStream()
	if err != nil {
		nodeConn.MarkFailed(s.config.MaxReconnectAttempts, s.config.UnhealthyCooldown)
		s.scheduleReconnect(targetNodeID)
		return nil, fmt.Errorf("open stream to %s: %w", targetNodeID, err)
	}
	defer func() {
		if err := stream.Close(); err != nil {
			slog.Debug("error closing stream",
				slog.String("node_id", targetNodeID),
				slog.String("error", err.Error()),
			)
		}
	}()

	// Устанавливаем deadline на весь request/response
	reqCtx, cancel := context.WithTimeout(ctx, s.config.RequestTimeout)
	defer cancel()

	deadline, _ := reqCtx.Deadline()
	if err := stream.SetDeadline(deadline); err != nil {
		return nil, fmt.Errorf("set stream deadline: %w", err)
	}

	// Отправляем NodeEnvelope (length-prefixed)
	if err := s.writeMessage(stream, nodeEnv); err != nil {
		nodeConn.MarkFailed(s.config.MaxReconnectAttempts, s.config.UnhealthyCooldown)
		s.scheduleReconnect(targetNodeID)
		return nil, fmt.Errorf("write to %s: %w", targetNodeID, err)
	}

	// Читаем NodeEnvelopeResponse
	resp := &pb.NodeEnvelopeResponse{}
	if err := s.readMessage(stream, resp); err != nil {
		nodeConn.MarkFailed(s.config.MaxReconnectAttempts, s.config.UnhealthyCooldown)
		s.scheduleReconnect(targetNodeID)
		return nil, fmt.Errorf("read from %s: %w", targetNodeID, err)
	}

	// Успешный request — сбрасываем backoff
	nodeConn.resetBackoff(s.config.ReconnectBackoff)

	return resp, nil
}

// getOrCreateConnection возвращает существующее или создаёт новое соединение.
// Реализует lazy connect — соединение устанавливается при первом использовании.
func (s *QuicNodeSender) getOrCreateConnection(ctx context.Context, nodeID string) (*NodeConnection, error) {
	// Проверяем закрыт ли sender
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return nil, ErrSenderClosed
	}

	// Пробуем найти существующее соединение
	nodeConn, exists := s.conns[nodeID]
	s.mu.RUnlock()

	if exists && nodeConn.IsAvailable() {
		return nodeConn, nil
	}

	// Получаем адрес ноды
	addr, ok := s.addressStore.GetNodeAddress(nodeID)
	if !ok {
		return nil, fmt.Errorf("get node address %s: %w", nodeID, ErrUnknownNode)
	}

	// Создаём или обновляем соединение под write lock
	s.mu.Lock()

	// Повторная проверка после получения lock
	if s.closed {
		s.mu.Unlock()
		return nil, ErrSenderClosed
	}

	nodeConn, exists = s.conns[nodeID]
	if !exists {
		nodeConn = newNodeConnection(nodeID, addr, s.config.ReconnectBackoff)
		s.conns[nodeID] = nodeConn
	}

	// Если соединение уже connected — возвращаем
	if nodeConn.State() == NodeConnectionConnected {
		s.mu.Unlock()
		return nodeConn, nil
	}

	// Пробуем подключиться (не под основным lock!)
	s.mu.Unlock()
	err := s.connect(ctx, nodeConn)
	if err != nil {
		return nil, err
	}

	return nodeConn, nil
}

// connect устанавливает QUIC соединение.
func (s *QuicNodeSender) connect(ctx context.Context, nodeConn *NodeConnection) error {
	nodeConn.mu.Lock()
	if nodeConn.state == NodeConnectionConnected {
		nodeConn.mu.Unlock()
		return nil
	}
	nodeConn.state = NodeConnectionConnecting
	addr := nodeConn.addr
	nodeID := nodeConn.nodeID
	nodeConn.mu.Unlock()

	// Получаем TLS config для исходящих соединений
	tlsConfig, err := s.tlsProvider.ClientTLSConfig()
	if err != nil {
		nodeConn.MarkFailed(s.config.MaxReconnectAttempts, s.config.UnhealthyCooldown)
		return fmt.Errorf("get client TLS config: %w", err)
	}

	// Dial с таймаутом
	dialCtx, cancel := context.WithTimeout(ctx, s.config.DialTimeout)
	defer cancel()

	conn, err := quic.DialAddr(dialCtx, addr, tlsConfig, s.quicConfig)
	if err != nil {
		nodeConn.MarkFailed(s.config.MaxReconnectAttempts, s.config.UnhealthyCooldown)
		return fmt.Errorf("dial node %s at %s: %w", nodeID, addr, err)
	}

	nodeConn.SetConnected(conn)

	slog.Info("connected to node",
		slog.String("node_id", nodeID),
		slog.String("addr", addr),
	)

	return nil
}

// writeMessage отправляет protobuf сообщение с length prefix (4 bytes big-endian).
func (s *QuicNodeSender) writeMessage(stream *quic.Stream, msg proto.Message) error {
	data, err := proto.Marshal(msg)
	if err != nil {
		return fmt.Errorf("marshal message: %w", err)
	}

	// Length prefix (big-endian)
	var lenBuf [lengthPrefixSize]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(data)))

	if _, err := stream.Write(lenBuf[:]); err != nil {
		return fmt.Errorf("write length: %w", err)
	}

	if _, err := stream.Write(data); err != nil {
		return fmt.Errorf("write data: %w", err)
	}

	return nil
}

// readMessage читает protobuf сообщение с length prefix.
func (s *QuicNodeSender) readMessage(stream *quic.Stream, msg proto.Message) error {
	// Читаем length prefix
	var lenBuf [lengthPrefixSize]byte
	if _, err := io.ReadFull(stream, lenBuf[:]); err != nil {
		return fmt.Errorf("read length: %w", err)
	}

	length := binary.BigEndian.Uint32(lenBuf[:])
	if length > maxMessageSize {
		return fmt.Errorf("message too large: %d > %d", length, maxMessageSize)
	}

	// Читаем данные
	data := make([]byte, length)
	if _, err := io.ReadFull(stream, data); err != nil {
		return fmt.Errorf("read data: %w", err)
	}

	if err := proto.Unmarshal(data, msg); err != nil {
		return fmt.Errorf("unmarshal message: %w", err)
	}

	return nil
}

// scheduleReconnect запускает background reconnect если он ещё не запущен.
// Не блокирует SendToNode.
func (s *QuicNodeSender) scheduleReconnect(nodeID string) {
	s.mu.RLock()
	nodeConn, exists := s.conns[nodeID]
	s.mu.RUnlock()

	if !exists {
		return
	}

	nodeConn.mu.Lock()
	if nodeConn.reconnecting || nodeConn.state == NodeConnectionUnhealthy {
		nodeConn.mu.Unlock()
		return
	}
	nodeConn.reconnecting = true
	// Запускаем goroutine под lock чтобы избежать race между
	// установкой флага reconnecting и чтением его в reconnectLoop
	go s.reconnectLoop(nodeID)
	nodeConn.mu.Unlock()
}

// reconnectLoop выполняет попытки reconnect с exponential backoff.
func (s *QuicNodeSender) reconnectLoop(nodeID string) {
	s.mu.RLock()
	nodeConn, exists := s.conns[nodeID]
	s.mu.RUnlock()

	if !exists {
		return
	}

	defer func() {
		nodeConn.mu.Lock()
		nodeConn.reconnecting = false
		nodeConn.mu.Unlock()
	}()

	for {
		// Проверяем ctx
		select {
		case <-s.ctx.Done():
			return
		default:
		}

		// Проверяем состояние
		state := nodeConn.State()

		if state == NodeConnectionConnected {
			return // уже подключён
		}

		if state == NodeConnectionUnhealthy {
			slog.Debug("node unhealthy, stopping reconnect",
				slog.String("node_id", nodeID),
			)
			return
		}

		backoff := nodeConn.nextBackoff(s.config.MaxReconnectBackoff)

		// Ждём backoff
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(backoff):
		}

		// Пробуем подключиться
		ctx, cancel := context.WithTimeout(s.ctx, s.config.DialTimeout)
		err := s.connect(ctx, nodeConn)
		cancel()

		if err == nil {
			slog.Info("reconnected to node",
				slog.String("node_id", nodeID),
			)
			return
		}

		slog.Debug("reconnect attempt failed",
			slog.String("node_id", nodeID),
			slog.String("error", err.Error()),
			slog.Duration("next_backoff", backoff),
		)
	}
}

// Close закрывает все соединения и останавливает sender.
func (s *QuicNodeSender) Close() error {
	s.cancel() // останавливает все background goroutines

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil
	}
	s.closed = true

	var errs []error
	for nodeID, nodeConn := range s.conns {
		if err := nodeConn.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close connection to %s: %w", nodeID, err))
		}
	}

	// Очищаем map
	s.conns = make(map[string]*NodeConnection)

	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	slog.Info("QuicNodeSender closed")
	return nil
}

// RemoveNode удаляет соединение с нодой (вызывается при NotifyLeave).
func (s *QuicNodeSender) RemoveNode(nodeID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if nodeConn, exists := s.conns[nodeID]; exists {
		if err := nodeConn.Close(); err != nil {
			slog.Debug("error closing connection on remove",
				slog.String("node_id", nodeID),
				slog.String("error", err.Error()),
			)
		}
		delete(s.conns, nodeID)
	}
}
