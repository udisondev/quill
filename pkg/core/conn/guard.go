package conn

import (
	"context"
	"net"

	"github.com/quill-im/quill/pkg/core/transport"
)

// Guard абстрагирует защиту соединения для разных транспортов.
//
// Для QUIC:
//   - Ожидание завершения TLS handshake
//   - Защита от 0-RTT replay атак
//
// Для WebSocket:
//   - TLS handshake уже завершён при HTTP upgrade
//   - WaitHandshake возвращает nil немедленно
type Guard interface {
	// WaitHandshake ждёт завершения TLS handshake.
	// Для QUIC блокирует до завершения.
	// Для WebSocket возвращает nil немедленно.
	WaitHandshake(ctx context.Context) error

	// IsHandshakeComplete проверяет завершён ли TLS handshake.
	IsHandshakeComplete() bool

	// TLSSessionID возвращает идентификатор TLS сессии для challenge-response.
	// Используется для привязки challenge к конкретному соединению (защита от MITM).
	//
	// Для QUIC: Connection ID или TLS exporter.
	// Для WebSocket: хеш от TLS state или peer certificate.
	TLSSessionID() ([]byte, error)

	// AcceptStream принимает входящий stream после завершения handshake.
	// Для QUIC: блокирует до завершения handshake, затем принимает stream.
	// Для WebSocket: возвращает обёртку над WebSocket connection.
	AcceptStream(ctx context.Context) (Stream, error)

	// Close закрывает соединение.
	Close() error

	// RemoteAddr возвращает адрес удалённой стороны.
	RemoteAddr() net.Addr

	// TransportType возвращает тип транспорта.
	TransportType() transport.Type
}

// Stream абстрагирует stream для чтения/записи.
// Для QUIC это *quic.Stream.
// Для WebSocket это обёртка над *websocket.Conn.
type Stream interface {
	// Read читает данные из stream.
	Read(p []byte) (n int, err error)

	// Write записывает данные в stream.
	Write(p []byte) (n int, err error)

	// Close закрывает stream.
	Close() error
}
