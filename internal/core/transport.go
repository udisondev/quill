package core

import (
	"context"
	"net"

	pb "github.com/quill-im/quill/pkg/proto/core/v1"
)

// TransportType определяет тип транспорта.
type TransportType int

const (
	// TransportTypeQUIC — QUIC транспорт (UDP).
	TransportTypeQUIC TransportType = iota
	// TransportTypeWebSocket — WebSocket транспорт (TCP).
	TransportTypeWebSocket
)

// String возвращает строковое представление типа транспорта.
func (t TransportType) String() string {
	switch t {
	case TransportTypeQUIC:
		return "quic"
	case TransportTypeWebSocket:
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
	Type() TransportType
}
