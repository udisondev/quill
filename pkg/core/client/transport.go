package client

import (
	"context"
	"net"

	"github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/core/transport"
)

// Transport абстрагирует протокол передачи данных для клиента.
// Используется для поддержки QUIC и WebSocket транспортов.
//
// Framing protocol:
//   - 4 bytes big-endian length prefix
//   - Protobuf-encoded Envelope
type Transport interface {
	// Send отправляет Envelope на сервер.
	// Использует length-prefixed framing (4 bytes BE + protobuf).
	Send(ctx context.Context, env *v1.Envelope) error

	// Receive получает следующий Envelope от сервера.
	// Блокирует до получения данных или ошибки.
	Receive(ctx context.Context) (*v1.Envelope, error)

	// Close закрывает транспорт.
	Close() error

	// RemoteAddr возвращает адрес удалённой стороны.
	RemoteAddr() net.Addr

	// Type возвращает тип транспорта.
	Type() transport.Type
}
