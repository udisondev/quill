package client

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/core/transport"
)

// incomingChannelBuffer размер буфера канала входящих сообщений.
const incomingChannelBuffer = 128

// NodeConfig конфигурация подключения к ноде.
type NodeConfig struct {
	// QUICAddr адрес для QUIC подключения (host:port).
	QUICAddr string

	// WebSocketURL URL для WebSocket подключения (ws:// или wss://).
	WebSocketURL string

	// TLSConfig конфигурация TLS.
	TLSConfig *tls.Config
}

// ConnectionConfig конфигурация Connection.
type ConnectionConfig struct {
	// PrivateKey приватный ключ клиента для аутентификации.
	PrivateKey ed25519.PrivateKey

	// Nodes список нод для подключения.
	Nodes []NodeConfig

	// DialTimeout таймаут на подключение к одной ноде.
	DialTimeout time.Duration

	// ReconnectInterval интервал между попытками переподключения.
	ReconnectInterval time.Duration

	// EnableFallback включает автоматический fallback QUIC → WebSocket.
	EnableFallback bool
}

// DefaultConnectionConfig возвращает конфигурацию по умолчанию.
func DefaultConnectionConfig() ConnectionConfig {
	return ConnectionConfig{
		DialTimeout:       10 * time.Second,
		ReconnectInterval: 5 * time.Second,
		EnableFallback:    true,
	}
}

// Connection управляет подключением к нодам кластера.
// Поддерживает fallback между транспортами и reconnect.
type Connection struct {
	config ConnectionConfig

	mu        sync.RWMutex
	transport Transport
	nodeIdx   int
	connected bool

	// Channel mode
	incomeCh    chan *v1.Envelope  // канал входящих сообщений
	channelMode bool               // true если активен IncomeCh
	readCancel  context.CancelFunc // для остановки readLoop
}

// NewConnection создаёт новый Connection.
func NewConnection(config ConnectionConfig) *Connection {
	return &Connection{
		config: config,
	}
}

// Connect подключается к кластеру.
// Пробует все ноды по порядку, для каждой ноды сначала QUIC, затем WebSocket.
func (c *Connection) Connect(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.connected {
		return ErrAlreadyConnected
	}

	var lastErr error

	// Пробуем все ноды
	for i, node := range c.config.Nodes {
		tr, err := c.dialNode(ctx, node)
		if err != nil {
			lastErr = err
			slog.Debug("failed to connect to node",
				slog.Int("node_idx", i),
				slog.String("error", err.Error()),
			)
			continue
		}

		// Подключились — аутентифицируемся
		if err := c.authenticate(ctx, tr); err != nil {
			if closeErr := tr.Close(); closeErr != nil {
				slog.Debug("close transport after auth failure",
					slog.String("error", closeErr.Error()),
				)
			}
			lastErr = fmt.Errorf("auth node %d: %w", i, err)
			slog.Debug("authentication failed",
				slog.Int("node_idx", i),
				slog.String("error", err.Error()),
			)
			continue
		}

		c.transport = tr
		c.nodeIdx = i
		c.connected = true

		slog.Info("connected to node",
			slog.Int("node_idx", i),
			slog.String("transport", tr.Type().String()),
			slog.String("remote_addr", tr.RemoteAddr().String()),
		)

		return nil
	}

	if lastErr != nil {
		return fmt.Errorf("%w: %v", ErrAllTransportsFailed, lastErr)
	}
	return ErrAllTransportsFailed
}

// dialNode пытается подключиться к ноде, используя fallback если нужно.
func (c *Connection) dialNode(ctx context.Context, node NodeConfig) (Transport, error) {
	dialCtx, cancel := context.WithTimeout(ctx, c.config.DialTimeout)
	defer cancel()

	var errs []error

	// Сначала пробуем QUIC (если есть адрес)
	if node.QUICAddr != "" {
		tr, err := c.dialQUIC(dialCtx, node)
		if err == nil {
			return tr, nil
		}
		errs = append(errs, fmt.Errorf("quic: %w", err))

		// Если fallback отключён — сразу возвращаем ошибку
		if !c.config.EnableFallback {
			return nil, errors.Join(errs...)
		}
	}

	// Затем пробуем WebSocket (если есть URL)
	if node.WebSocketURL != "" {
		tr, err := c.dialWebSocket(dialCtx, node)
		if err == nil {
			return tr, nil
		}
		errs = append(errs, fmt.Errorf("websocket: %w", err))
	}

	if len(errs) == 0 {
		return nil, errors.New("no transport addresses configured")
	}

	return nil, errors.Join(errs...)
}

// dialQUIC подключается по QUIC.
// TODO: реализовать когда будет QUIC клиент.
func (c *Connection) dialQUIC(_ context.Context, _ NodeConfig) (Transport, error) {
	return nil, errors.New("QUIC client not implemented")
}

// dialWebSocket подключается по WebSocket.
func (c *Connection) dialWebSocket(ctx context.Context, node NodeConfig) (Transport, error) {
	opts := &WebSocketDialOptions{
		TLSConfig: node.TLSConfig,
	}

	return DialWebSocket(ctx, node.WebSocketURL, opts)
}

// authenticate выполняет аутентификацию на ноде.
// Для WebSocket используется AuthMessage wrapper.
func (c *Connection) authenticate(ctx context.Context, tr Transport) error {
	// Для WebSocket используем AuthMessage
	if tr.Type() == transport.TypeWebSocket {
		wsTransport, ok := tr.(*WebSocketTransport)
		if !ok {
			return fmt.Errorf("transport type mismatch: expected *WebSocketTransport, got %T", tr)
		}
		return c.authenticateWebSocket(ctx, wsTransport)
	}

	// TODO: для QUIC будет другой протокол
	return errors.New("QUIC authentication not implemented")
}

// authenticateWebSocket выполняет аутентификацию через WebSocket.
// Протокол:
// 1. Сервер отправляет AuthMessage{challenge=...}
// 2. Клиент отправляет AuthMessage{auth_request=...}
// 3. Сервер отправляет AuthMessage{auth_response=...}
func (c *Connection) authenticateWebSocket(ctx context.Context, tr *WebSocketTransport) error {
	// 1. Получаем challenge
	challengeMsg, err := tr.ReceiveAuthMessage(ctx)
	if err != nil {
		return fmt.Errorf("receive challenge: %w", err)
	}

	challenge := challengeMsg.GetChallenge()
	if challenge == nil {
		return fmt.Errorf("expected challenge, got: %T", challengeMsg.GetMessage())
	}

	// 2. Аутентифицируемся
	authReq, err := Authenticate(challenge, c.config.PrivateKey)
	if err != nil {
		return fmt.Errorf("sign challenge: %w", err)
	}

	// 3. Отправляем AuthRequest
	if err := tr.SendAuthMessage(ctx, &v1.AuthMessage{
		Message: &v1.AuthMessage_AuthRequest{
			AuthRequest: authReq,
		},
	}); err != nil {
		return fmt.Errorf("send auth request: %w", err)
	}

	// 4. Получаем ответ
	respMsg, err := tr.ReceiveAuthMessage(ctx)
	if err != nil {
		return fmt.Errorf("receive auth response: %w", err)
	}

	authResp := respMsg.GetAuthResponse()
	if authResp == nil {
		return fmt.Errorf("expected auth response, got: %T", respMsg.GetMessage())
	}

	// 5. Проверяем результат
	if err := HandleAuthResponse(authResp); err != nil {
		return fmt.Errorf("%w: %v", ErrAuthFailed, err)
	}

	return nil
}

// Send отправляет Envelope через активное соединение.
func (c *Connection) Send(ctx context.Context, env *v1.Envelope) error {
	c.mu.RLock()
	tr := c.transport
	connected := c.connected
	c.mu.RUnlock()

	if !connected || tr == nil {
		return ErrNotConnected
	}

	return tr.Send(ctx, env)
}

// Receive получает следующий Envelope.
// Если активен channel mode (вызван IncomeCh), возвращает ErrUseIncomeCh.
func (c *Connection) Receive(ctx context.Context) (*v1.Envelope, error) {
	c.mu.RLock()
	tr := c.transport
	connected := c.connected
	channelMode := c.channelMode
	c.mu.RUnlock()

	if channelMode {
		return nil, ErrUseIncomeCh
	}

	if !connected || tr == nil {
		return nil, ErrNotConnected
	}

	return tr.Receive(ctx)
}

// IncomeCh возвращает канал для получения входящих сообщений.
// После вызова этого метода Receive() будет возвращать ErrUseIncomeCh.
//
// Повторные вызовы возвращают существующий канал.
// Канал закрывается при ошибке чтения или вызове Close().
func (c *Connection) IncomeCh() <-chan *v1.Envelope {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Если уже в channel mode — возвращаем существующий канал
	if c.channelMode && c.incomeCh != nil {
		return c.incomeCh
	}

	c.incomeCh = make(chan *v1.Envelope, incomingChannelBuffer)
	c.channelMode = true

	// Внутренний контекст — readLoop живёт до Close() или ошибки
	readCtx, cancel := context.WithCancel(context.Background())
	c.readCancel = cancel

	go c.readLoop(readCtx)

	return c.incomeCh
}

// readLoop читает сообщения из transport и отправляет в incomeCh.
func (c *Connection) readLoop(ctx context.Context) {
	defer func() {
		c.mu.Lock()
		if c.incomeCh != nil {
			close(c.incomeCh)
			c.incomeCh = nil
		}
		c.channelMode = false
		c.readCancel = nil
		c.mu.Unlock()
	}()

	for {
		c.mu.RLock()
		tr := c.transport
		connected := c.connected
		c.mu.RUnlock()

		if !connected || tr == nil {
			slog.Debug("readLoop: not connected, stopping")
			return
		}

		env, err := tr.Receive(ctx)
		if err != nil {
			// Проверяем, была ли это отмена контекста
			if ctx.Err() != nil {
				slog.Debug("readLoop: context cancelled")
				return
			}
			slog.Debug("readLoop: receive error",
				slog.String("error", err.Error()),
			)
			return
		}

		select {
		case c.incomeCh <- env:
		case <-ctx.Done():
			slog.Debug("readLoop: context done while sending")
			return
		}
	}
}

// Close закрывает соединение.
func (c *Connection) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.connected {
		return nil
	}

	// Останавливаем readLoop если активен
	if c.readCancel != nil {
		c.readCancel()
		c.readCancel = nil
	}

	c.connected = false

	if c.transport != nil {
		if err := c.transport.Close(); err != nil {
			return fmt.Errorf("close transport: %w", err)
		}
		c.transport = nil
	}

	slog.Info("connection closed")
	return nil
}

// IsConnected возвращает true если соединение активно.
func (c *Connection) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.connected
}

// TransportType возвращает тип текущего транспорта.
func (c *Connection) TransportType() transport.Type {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.transport == nil {
		return transport.Type(-1)
	}
	return c.transport.Type()
}

// RemoteAddr возвращает адрес удалённой ноды.
func (c *Connection) RemoteAddr() net.Addr {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.transport == nil {
		return nil
	}
	return c.transport.RemoteAddr()
}

// Reconnect переподключается к кластеру.
// Закрывает текущее соединение и подключается заново.
// Если соединение было в channel mode, восстанавливает его после переподключения.
func (c *Connection) Reconnect(ctx context.Context) error {
	// Запоминаем был ли channel mode
	c.mu.RLock()
	wasChannelMode := c.channelMode
	c.mu.RUnlock()

	if err := c.Close(); err != nil {
		slog.Debug("close before reconnect",
			slog.String("error", err.Error()),
		)
	}

	// Небольшая пауза перед переподключением
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(c.config.ReconnectInterval):
	}

	if err := c.Connect(ctx); err != nil {
		return err
	}

	// Восстанавливаем channel mode если был активен
	if wasChannelMode {
		c.IncomeCh()
	}

	return nil
}
