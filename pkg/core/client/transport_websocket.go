package client

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/core/transport"
)

// WebSocketTransport реализует клиентский Transport для WebSocket соединений.
// Использует binary WebSocket messages с length-prefixed framing для совместимости с core.
type WebSocketTransport struct {
	conn       *websocket.Conn
	remoteAddr net.Addr

	mu     sync.Mutex
	closed bool
}

// WebSocketDialOptions опции для подключения WebSocket.
type WebSocketDialOptions struct {
	// TLSConfig конфигурация TLS для wss:// соединений.
	TLSConfig *tls.Config
}

// DialWebSocket подключается к WebSocket серверу.
// URL должен быть в формате ws://host:port/path или wss://host:port/path.
func DialWebSocket(ctx context.Context, url string, opts *WebSocketDialOptions) (*WebSocketTransport, error) {
	dialOpts := &websocket.DialOptions{}

	if opts != nil && opts.TLSConfig != nil {
		dialOpts.HTTPClient = newTLSHTTPClient(opts.TLSConfig)
	}

	conn, resp, err := websocket.Dial(ctx, url, dialOpts)
	if err != nil {
		if resp != nil {
			return nil, fmt.Errorf("dial websocket %s: status %d: %w", url, resp.StatusCode, err)
		}
		return nil, fmt.Errorf("dial websocket %s: %w", url, err)
	}

	// Извлекаем remote address из response или URL
	remoteAddr := parseRemoteAddr(url)

	slog.Debug("websocket connected",
		slog.String("url", url),
		slog.String("remote_addr", remoteAddr.String()),
	)

	return &WebSocketTransport{
		conn:       conn,
		remoteAddr: remoteAddr,
	}, nil
}

// Send отправляет Envelope через WebSocket.
// Использует length-prefixed framing для совместимости с core.
func (t *WebSocketTransport) Send(ctx context.Context, env *v1.Envelope) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.closed {
		return ErrConnectionClosed
	}

	// Сериализуем envelope
	data, err := proto.Marshal(env)
	if err != nil {
		return fmt.Errorf("marshal envelope: %w", err)
	}

	if len(data) > transport.MaxMessageSize {
		return fmt.Errorf("%w: %d > %d", ErrMessageTooLarge, len(data), transport.MaxMessageSize)
	}

	// Length-prefixed framing: 4 bytes big-endian + data
	packet := make([]byte, 4+len(data))
	binary.BigEndian.PutUint32(packet[:4], uint32(len(data)))
	copy(packet[4:], data)

	// Отправляем как binary message
	if err := t.conn.Write(ctx, websocket.MessageBinary, packet); err != nil {
		return fmt.Errorf("write message: %w", err)
	}

	return nil
}

// Receive получает следующий Envelope из WebSocket.
func (t *WebSocketTransport) Receive(ctx context.Context) (*v1.Envelope, error) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil, ErrConnectionClosed
	}
	conn := t.conn
	t.mu.Unlock()

	// Читаем WebSocket message
	msgType, data, err := conn.Read(ctx)
	if err != nil {
		return nil, fmt.Errorf("read message: %w", err)
	}

	// Проверяем тип сообщения
	if msgType != websocket.MessageBinary {
		return nil, fmt.Errorf("%w: unexpected message type: %v", ErrInvalidMessage, msgType)
	}

	// Проверяем минимальную длину (4 bytes length prefix)
	if len(data) < 4 {
		return nil, fmt.Errorf("%w: message too short: %d bytes", ErrInvalidMessage, len(data))
	}

	// Читаем length prefix
	length := binary.BigEndian.Uint32(data[:4])

	// Защита от слишком больших сообщений
	if length > transport.MaxMessageSize {
		return nil, fmt.Errorf("%w: %d > %d", ErrMessageTooLarge, length, transport.MaxMessageSize)
	}

	// Проверяем что данных достаточно
	if uint32(len(data)-4) < length {
		return nil, fmt.Errorf("%w: incomplete message: got %d bytes, expected %d",
			ErrInvalidMessage, len(data)-4, length)
	}

	// Десериализуем envelope
	env := &v1.Envelope{}
	if err := proto.Unmarshal(data[4:4+length], env); err != nil {
		return nil, fmt.Errorf("unmarshal envelope: %w", err)
	}

	return env, nil
}

// Close закрывает WebSocket транспорт.
func (t *WebSocketTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.closed {
		return nil
	}

	t.closed = true

	if t.conn != nil {
		if err := t.conn.Close(websocket.StatusNormalClosure, "client closed"); err != nil {
			slog.Debug("close websocket failed",
				slog.String("error", err.Error()),
			)
			return fmt.Errorf("close websocket: %w", err)
		}
	}

	return nil
}

// RemoteAddr возвращает адрес удалённой стороны.
func (t *WebSocketTransport) RemoteAddr() net.Addr {
	return t.remoteAddr
}

// Type возвращает тип транспорта.
func (t *WebSocketTransport) Type() transport.Type {
	return transport.TypeWebSocket
}

// wsRemoteAddr реализует net.Addr для WebSocket.
type wsRemoteAddr struct {
	host string
}

func (a *wsRemoteAddr) Network() string { return "websocket" }
func (a *wsRemoteAddr) String() string  { return a.host }

// parseRemoteAddr извлекает host из WebSocket URL.
func parseRemoteAddr(url string) net.Addr {
	// Простой парсинг: пропускаем ws:// или wss://
	host := url
	for _, prefix := range []string{"wss://", "ws://"} {
		if len(url) > len(prefix) && url[:len(prefix)] == prefix {
			host = url[len(prefix):]
			break
		}
	}

	// Отрезаем path если есть
	for i, c := range host {
		if c == '/' {
			host = host[:i]
			break
		}
	}

	return &wsRemoteAddr{host: host}
}

// newTLSHTTPClient создаёт HTTP клиент с TLS конфигурацией.
func newTLSHTTPClient(tlsConfig *tls.Config) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: tlsConfig,
		},
	}
}

// maxAuthMessageSize максимальный размер AuthMessage (4 KB).
const maxAuthMessageSize = 4 * 1024

// SendAuthMessage отправляет AuthMessage через WebSocket.
// Использует length-prefixed framing (4 bytes BE + protobuf).
func (t *WebSocketTransport) SendAuthMessage(ctx context.Context, msg *v1.AuthMessage) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.closed {
		return ErrConnectionClosed
	}

	data, err := proto.Marshal(msg)
	if err != nil {
		return fmt.Errorf("marshal auth message: %w", err)
	}

	packet := make([]byte, 4+len(data))
	binary.BigEndian.PutUint32(packet[:4], uint32(len(data)))
	copy(packet[4:], data)

	if err := t.conn.Write(ctx, websocket.MessageBinary, packet); err != nil {
		return fmt.Errorf("write message: %w", err)
	}

	return nil
}

// ReceiveAuthMessage получает AuthMessage через WebSocket.
// Ожидает length-prefixed framing (4 bytes BE + protobuf).
func (t *WebSocketTransport) ReceiveAuthMessage(ctx context.Context) (*v1.AuthMessage, error) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil, ErrConnectionClosed
	}
	conn := t.conn
	t.mu.Unlock()

	msgType, data, err := conn.Read(ctx)
	if err != nil {
		return nil, fmt.Errorf("read message: %w", err)
	}

	if msgType != websocket.MessageBinary {
		return nil, fmt.Errorf("unexpected message type: %v, expected binary", msgType)
	}

	if len(data) < 4 {
		return nil, fmt.Errorf("message too short: %d bytes", len(data))
	}

	length := binary.BigEndian.Uint32(data[:4])

	if length > maxAuthMessageSize {
		return nil, fmt.Errorf("auth message too large: %d > %d", length, maxAuthMessageSize)
	}

	if uint32(len(data)-4) < length {
		return nil, fmt.Errorf("incomplete message: got %d bytes, expected %d", len(data)-4, length)
	}

	msg := &v1.AuthMessage{}
	if err := proto.Unmarshal(data[4:4+length], msg); err != nil {
		return nil, fmt.Errorf("unmarshal auth message: %w", err)
	}

	return msg, nil
}

// Compile-time проверка интерфейса.
var _ Transport = (*WebSocketTransport)(nil)
