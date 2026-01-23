// Package conn управляет клиентскими соединениями для Quill Core.
package conn

import (
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"google.golang.org/protobuf/proto"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/core/store"
	"github.com/quill-im/quill/pkg/core/transport"
)

// ClientConnection представляет authenticated соединение с клиентом.
// Поддерживает QUIC и WebSocket транспорты.
// Thread-safe через sync.Mutex.
type ClientConnection struct {
	pubkey     store.Pubkey
	conn       *quic.Conn         // для QUIC (legacy)
	transport  transport.Transport // для Transport interface (новый способ)
	remoteAddr net.Addr
	createdAt  time.Time

	mu         sync.Mutex
	pushStream *quic.SendStream // lazy-initialized для QUIC
	lastActive time.Time
	closed     bool
}

// NewClientConnection создаёт новое клиентское соединение.
// pubkey — authenticated публичный ключ клиента.
// conn — установленное QUIC соединение.
func NewClientConnection(pubkey store.Pubkey, conn *quic.Conn) *ClientConnection {
	now := time.Now()
	return &ClientConnection{
		pubkey:     pubkey,
		conn:       conn,
		remoteAddr: conn.RemoteAddr(),
		createdAt:  now,
		lastActive: now,
	}
}

// Pubkey возвращает публичный ключ клиента.
func (c *ClientConnection) Pubkey() store.Pubkey {
	return c.pubkey
}

// RemoteAddr возвращает удалённый адрес клиента.
func (c *ClientConnection) RemoteAddr() net.Addr {
	return c.remoteAddr
}

// CreatedAt возвращает время создания соединения.
func (c *ClientConnection) CreatedAt() time.Time {
	return c.createdAt
}

// LastActive возвращает время последней активности.
func (c *ClientConnection) LastActive() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastActive
}

// IsClosed проверяет закрыто ли соединение.
func (c *ClientConnection) IsClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// Send отправляет Envelope клиенту через push stream.
// Использует lazy-initialized unidirectional stream (server→client).
// При ошибке записи stream закрывается и будет пересоздан при следующем вызове.
func (c *ClientConnection) Send(ctx context.Context, env *pb.Envelope) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return transport.ErrConnectionClosed
	}

	// Lazy-init push stream
	if c.pushStream == nil {
		stream, err := c.conn.OpenUniStream()
		if err != nil {
			return fmt.Errorf("open push stream: %w", err)
		}
		c.pushStream = stream
	}

	// Сериализуем envelope
	data, err := proto.Marshal(env)
	if err != nil {
		return fmt.Errorf("marshal envelope: %w", err)
	}

	// Устанавливаем deadline из context
	if deadline, ok := ctx.Deadline(); ok {
		if err := c.pushStream.SetWriteDeadline(deadline); err != nil {
			slog.Debug("set write deadline failed",
				slog.String("pubkey", c.pubkey.String()),
				slog.String("error", err.Error()),
			)
		}
	}

	// Атомарная запись: собираем length (big-endian) + data в один буфер.
	// Это гарантирует что либо весь пакет записан, либо ничего.
	// Предотвращает corrupted frames при partial write.
	packet := make([]byte, transport.LengthPrefixSize+len(data))
	binary.BigEndian.PutUint32(packet[:transport.LengthPrefixSize], uint32(len(data)))
	copy(packet[transport.LengthPrefixSize:], data)

	if _, err := c.pushStream.Write(packet); err != nil {
		c.closePushStream()
		return fmt.Errorf("write packet: %w", err)
	}

	c.lastActive = time.Now()
	return nil
}

// closePushStream закрывает push stream и сбрасывает указатель.
// Должен вызываться под lock.
func (c *ClientConnection) closePushStream() {
	if c.pushStream != nil {
		if err := c.pushStream.Close(); err != nil {
			slog.Debug("close push stream failed",
				slog.String("pubkey", c.pubkey.String()),
				slog.String("error", err.Error()),
			)
		}
		c.pushStream = nil
	}
}

// Close закрывает соединение.
// После закрытия Send возвращает transport.ErrConnectionClosed.
func (c *ClientConnection) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return nil
	}

	c.closed = true
	c.closePushStream()

	// Закрываем transport (если используется)
	if c.transport != nil {
		if err := c.transport.Close(); err != nil {
			return fmt.Errorf("close transport: %w", err)
		}
		return nil
	}

	// Legacy: закрываем QUIC соединение напрямую
	if c.conn != nil {
		if err := c.conn.CloseWithError(0, "connection closed"); err != nil {
			return fmt.Errorf("close quic connection: %w", err)
		}
	}

	return nil
}

// NewClientConnectionWithTransport создаёт соединение с использованием Transport interface.
// Используется для WebSocket и других транспортов.
func NewClientConnectionWithTransport(pubkey store.Pubkey, t transport.Transport) *ClientConnection {
	now := time.Now()
	return &ClientConnection{
		pubkey:     pubkey,
		transport:  t,
		remoteAddr: t.RemoteAddr(),
		createdAt:  now,
		lastActive: now,
	}
}

// Transport возвращает Transport interface соединения.
// Возвращает nil для legacy QUIC соединений (используйте Send напрямую).
func (c *ClientConnection) Transport() transport.Transport {
	return c.transport
}

// TransportType возвращает тип транспорта.
func (c *ClientConnection) TransportType() transport.Type {
	if c.transport != nil {
		return c.transport.Type()
	}
	return transport.TypeQUIC
}

// SendViaTransport отправляет Envelope через Transport interface.
// Используется для WebSocket и других транспортов.
func (c *ClientConnection) SendViaTransport(ctx context.Context, env *pb.Envelope) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return transport.ErrConnectionClosed
	}

	if c.transport == nil {
		return fmt.Errorf("no transport configured, use Send() for QUIC")
	}

	if err := c.transport.Send(ctx, env); err != nil {
		return fmt.Errorf("transport send: %w", err)
	}

	c.lastActive = time.Now()
	return nil
}
