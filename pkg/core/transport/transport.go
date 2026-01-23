// Package transport предоставляет абстракцию транспортного уровня для Quill Core.
// Поддерживает QUIC и WebSocket транспорты с единым framing protocol.
package transport

import (
	"context"
	"errors"
	"net"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
)

// Константы протокола.
const (
	// LengthPrefixSize — размер length prefix (4 bytes big-endian).
	LengthPrefixSize = 4

	// MaxMessageSize — максимальный размер сообщения (64 KB).
	MaxMessageSize = 64 * 1024
)

// Ошибки транспорта.
var (
	// ErrConnectionClosed возвращается при попытке отправить сообщение
	// через закрытое соединение.
	ErrConnectionClosed = errors.New("connection closed")

	// ErrMessageTooLarge возвращается когда сообщение превышает MaxMessageSize.
	ErrMessageTooLarge = errors.New("message too large")
)

// Type определяет тип транспорта.
type Type int

const (
	// TypeQUIC — QUIC транспорт (UDP).
	TypeQUIC Type = iota
	// TypeWebSocket — WebSocket транспорт (TCP).
	TypeWebSocket
)

// String возвращает строковое представление типа транспорта.
func (t Type) String() string {
	switch t {
	case TypeQUIC:
		return "quic"
	case TypeWebSocket:
		return "websocket"
	default:
		return "unknown"
	}
}

// Transport абстрагирует протокол передачи данных.
// Используется для поддержки QUIC и WebSocket транспортов.
//
// Framing protocol:
//   - 4 bytes big-endian length prefix
//   - Protobuf-encoded Envelope
type Transport interface {
	// Send отправляет Envelope получателю.
	// Использует length-prefixed framing (4 bytes BE + protobuf).
	Send(ctx context.Context, env *pb.Envelope) error

	// Receive получает следующий Envelope.
	// Блокирует до получения данных или ошибки.
	Receive(ctx context.Context) (*pb.Envelope, error)

	// Close закрывает транспорт.
	Close() error

	// RemoteAddr возвращает адрес удалённой стороны.
	RemoteAddr() net.Addr

	// Type возвращает тип транспорта для метрик и rate limiting.
	Type() Type
}
