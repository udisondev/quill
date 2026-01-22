package core

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"

	"google.golang.org/protobuf/proto"
	"github.com/coder/websocket"

	pb "github.com/quill-im/quill/pkg/proto/core/v1"
)

// WebSocketTransport реализует Transport для WebSocket соединений.
// Использует binary WebSocket messages с length-prefixed framing для совместимости с QUIC.
type WebSocketTransport struct {
	conn       *websocket.Conn
	remoteAddr net.Addr

	mu     sync.Mutex
	closed bool
}

// NewWebSocketTransport создаёт новый WebSocket транспорт.
func NewWebSocketTransport(conn *websocket.Conn, remoteAddr net.Addr) *WebSocketTransport {
	return &WebSocketTransport{
		conn:       conn,
		remoteAddr: remoteAddr,
	}
}

// Send отправляет Envelope через WebSocket.
// Использует length-prefixed framing для совместимости с QUIC.
func (t *WebSocketTransport) Send(ctx context.Context, env *pb.Envelope) error {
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
func (t *WebSocketTransport) Receive(ctx context.Context) (*pb.Envelope, error) {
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
		return nil, fmt.Errorf("unexpected message type: %v", msgType)
	}

	// Проверяем минимальную длину (4 bytes length prefix)
	if len(data) < 4 {
		return nil, fmt.Errorf("message too short: %d bytes", len(data))
	}

	// Читаем length prefix
	length := binary.BigEndian.Uint32(data[:4])

	// Защита от слишком больших сообщений (64 KB)
	const maxMessageSize = 64 * 1024
	if length > maxMessageSize {
		return nil, fmt.Errorf("message too large: %d > %d", length, maxMessageSize)
	}

	// Проверяем что данных достаточно
	if uint32(len(data)-4) < length {
		return nil, fmt.Errorf("incomplete message: got %d bytes, expected %d", len(data)-4, length)
	}

	// Десериализуем envelope
	env := &pb.Envelope{}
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
		if err := t.conn.Close(websocket.StatusNormalClosure, "transport closed"); err != nil {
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
func (t *WebSocketTransport) Type() TransportType {
	return TransportTypeWebSocket
}

// webSocketStreamWrapper оборачивает WebSocket для реализации ConnStream.
// Используется для совместимости с API, ожидающим stream-like интерфейс.
type webSocketStreamWrapper struct {
	conn       *websocket.Conn
	reader     io.Reader
	ctx        context.Context
	mu         sync.Mutex
	remoteAddr net.Addr
}

// newWebSocketStreamWrapper создаёт обёртку над WebSocket соединением.
func newWebSocketStreamWrapper(ctx context.Context, conn *websocket.Conn, remoteAddr net.Addr) *webSocketStreamWrapper {
	return &webSocketStreamWrapper{
		conn:       conn,
		ctx:        ctx,
		remoteAddr: remoteAddr,
	}
}

func (w *webSocketStreamWrapper) Read(p []byte) (n int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	// Если есть незавершённое чтение, продолжаем
	if w.reader != nil {
		n, err = w.reader.Read(p)
		if err == io.EOF {
			w.reader = nil
			err = nil
			if n == 0 {
				// Читаем следующее сообщение
				return w.readNextMessage(p)
			}
		}
		return n, err
	}

	return w.readNextMessage(p)
}

func (w *webSocketStreamWrapper) readNextMessage(p []byte) (int, error) {
	msgType, reader, err := w.conn.Reader(w.ctx)
	if err != nil {
		return 0, err
	}

	if msgType != websocket.MessageBinary {
		return 0, fmt.Errorf("unexpected message type: %v", msgType)
	}

	w.reader = reader
	return reader.Read(p)
}

func (w *webSocketStreamWrapper) Write(p []byte) (n int, err error) {
	err = w.conn.Write(w.ctx, websocket.MessageBinary, p)
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *webSocketStreamWrapper) Close() error {
	return w.conn.Close(websocket.StatusNormalClosure, "stream closed")
}

// Compile-time проверка интерфейса.
var _ Transport = (*WebSocketTransport)(nil)
var _ ConnStream = (*webSocketStreamWrapper)(nil)
