package transport

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"

	"github.com/quic-go/quic-go"
	"google.golang.org/protobuf/proto"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
)

// QUICTransport реализует Transport для QUIC соединений.
// Использует unidirectional stream для отправки (server→client)
// и bidirectional stream для приёма.
type QUICTransport struct {
	conn *quic.Conn

	mu         sync.Mutex
	sendStream *quic.SendStream // lazy-init для отправки
	recvStream *quic.Stream     // для приёма (опционально)
	closed     bool
}

// NewQUICTransport создаёт новый QUIC транспорт.
func NewQUICTransport(conn *quic.Conn) *QUICTransport {
	return &QUICTransport{conn: conn}
}

// NewQUICTransportWithRecvStream создаёт QUIC транспорт с предустановленным receive stream.
// Используется когда stream уже принят на уровне сервера.
func NewQUICTransportWithRecvStream(conn *quic.Conn, recvStream *quic.Stream) *QUICTransport {
	return &QUICTransport{
		conn:       conn,
		recvStream: recvStream,
	}
}

// Send отправляет Envelope через QUIC.
// Использует lazy-initialized unidirectional stream.
func (t *QUICTransport) Send(ctx context.Context, env *pb.Envelope) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.closed {
		return ErrConnectionClosed
	}

	// Lazy-init send stream
	if t.sendStream == nil {
		stream, err := t.conn.OpenUniStream()
		if err != nil {
			return fmt.Errorf("open send stream: %w", err)
		}
		t.sendStream = stream
	}

	// Сериализуем envelope
	data, err := proto.Marshal(env)
	if err != nil {
		return fmt.Errorf("marshal envelope: %w", err)
	}

	// Устанавливаем deadline из context
	if deadline, ok := ctx.Deadline(); ok {
		if err := t.sendStream.SetWriteDeadline(deadline); err != nil {
			slog.Debug("set write deadline failed",
				slog.String("error", err.Error()),
			)
		}
	}

	// Атомарная запись: length (4 bytes big-endian) + data
	packet := make([]byte, LengthPrefixSize+len(data))
	binary.BigEndian.PutUint32(packet[:LengthPrefixSize], uint32(len(data)))
	copy(packet[LengthPrefixSize:], data)

	if _, err := t.sendStream.Write(packet); err != nil {
		t.closeSendStream()
		return fmt.Errorf("write packet: %w", err)
	}

	return nil
}

// Receive получает следующий Envelope из QUIC stream.
// Требует предварительно установленный receive stream.
func (t *QUICTransport) Receive(ctx context.Context) (*pb.Envelope, error) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil, ErrConnectionClosed
	}
	stream := t.recvStream
	t.mu.Unlock()

	if stream == nil {
		return nil, fmt.Errorf("no receive stream configured")
	}

	// Устанавливаем deadline из context
	if deadline, ok := ctx.Deadline(); ok {
		if err := stream.SetReadDeadline(deadline); err != nil {
			slog.Debug("set read deadline failed",
				slog.String("error", err.Error()),
			)
		}
	}

	// Читаем length prefix (4 bytes big-endian)
	lenBuf := make([]byte, LengthPrefixSize)
	if _, err := io.ReadFull(stream, lenBuf); err != nil {
		return nil, fmt.Errorf("read length: %w", err)
	}

	length := binary.BigEndian.Uint32(lenBuf)

	// Защита от слишком больших сообщений
	if length > MaxMessageSize {
		return nil, fmt.Errorf("%w: %d > %d", ErrMessageTooLarge, length, MaxMessageSize)
	}

	// Читаем данные
	data := make([]byte, length)
	if _, err := io.ReadFull(stream, data); err != nil {
		return nil, fmt.Errorf("read data: %w", err)
	}

	// Десериализуем envelope
	env := &pb.Envelope{}
	if err := proto.Unmarshal(data, env); err != nil {
		return nil, fmt.Errorf("unmarshal envelope: %w", err)
	}

	return env, nil
}

// Close закрывает QUIC транспорт.
func (t *QUICTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.closed {
		return nil
	}

	t.closed = true
	t.closeSendStream()

	if t.recvStream != nil {
		if err := t.recvStream.Close(); err != nil {
			slog.Debug("close recv stream failed",
				slog.String("error", err.Error()),
			)
		}
		t.recvStream = nil
	}

	if t.conn != nil {
		if err := t.conn.CloseWithError(0, "transport closed"); err != nil {
			return fmt.Errorf("close quic connection: %w", err)
		}
	}

	return nil
}

// RemoteAddr возвращает адрес удалённой стороны.
func (t *QUICTransport) RemoteAddr() net.Addr {
	if t.conn == nil {
		return nil
	}
	return t.conn.RemoteAddr()
}

// Type возвращает тип транспорта.
func (t *QUICTransport) Type() Type {
	return TypeQUIC
}

// closeSendStream закрывает send stream. Вызывать под lock.
func (t *QUICTransport) closeSendStream() {
	if t.sendStream != nil {
		if err := t.sendStream.Close(); err != nil {
			slog.Debug("close send stream failed",
				slog.String("error", err.Error()),
			)
		}
		t.sendStream = nil
	}
}

// Compile-time проверка интерфейса.
var _ Transport = (*QUICTransport)(nil)
