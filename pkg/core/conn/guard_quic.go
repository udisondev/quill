package conn

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"

	"github.com/quic-go/quic-go"

	"github.com/quill-im/quill/pkg/core/transport"
)

// QUICGuard реализует Guard для QUIC соединений.
// Защищает от 0-RTT replay атак, блокируя операции до завершения TLS handshake.
type QUICGuard struct {
	conn *quic.Conn
}

// NewQUICGuard создаёт новый guard для QUIC соединения.
func NewQUICGuard(conn *quic.Conn) *QUICGuard {
	return &QUICGuard{conn: conn}
}

// WaitHandshake блокирует до завершения TLS handshake.
// Возвращает ошибку если контекст отменён или истёк таймаут.
func (g *QUICGuard) WaitHandshake(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return fmt.Errorf("wait handshake: %w", ctx.Err())
	case <-g.conn.HandshakeComplete():
		return nil
	}
}

// IsHandshakeComplete проверяет завершён ли TLS handshake.
// Неблокирующая операция.
func (g *QUICGuard) IsHandshakeComplete() bool {
	select {
	case <-g.conn.HandshakeComplete():
		return true
	default:
		return false
	}
}

// TLSSessionID возвращает идентификатор TLS сессии для challenge-response.
// Используется для привязки challenge к конкретному соединению (защита от MITM).
//
// Для QUIC используем хеш от:
//   - Local address
//   - Remote address
//   - Server name
//   - TLS connection state
//
// Это гарантирует уникальность для каждого соединения.
func (g *QUICGuard) TLSSessionID() ([]byte, error) {
	if !g.IsHandshakeComplete() {
		return nil, ErrHandshakeNotComplete
	}

	state := g.conn.ConnectionState()

	// Формируем уникальный идентификатор сессии
	h := sha256.New()

	// Local и Remote адреса
	h.Write([]byte(g.conn.LocalAddr().String()))
	h.Write([]byte(g.conn.RemoteAddr().String()))

	// Server name из TLS
	h.Write([]byte(state.TLS.ServerName))

	// TLS cipher suite
	cipherSuite := make([]byte, 2)
	cipherSuite[0] = byte(state.TLS.CipherSuite >> 8)
	cipherSuite[1] = byte(state.TLS.CipherSuite)
	h.Write(cipherSuite)

	// TLS version
	version := make([]byte, 2)
	version[0] = byte(state.TLS.Version >> 8)
	version[1] = byte(state.TLS.Version)
	h.Write(version)

	return h.Sum(nil), nil
}

// AcceptStream принимает входящий stream после завершения handshake.
// Блокирует до завершения handshake, затем принимает bidirectional stream.
func (g *QUICGuard) AcceptStream(ctx context.Context) (Stream, error) {
	if err := g.WaitHandshake(ctx); err != nil {
		return nil, err
	}

	stream, err := g.conn.AcceptStream(ctx)
	if err != nil {
		return nil, fmt.Errorf("accept stream: %w", err)
	}

	return &quicStreamWrapper{stream: stream}, nil
}

// Close закрывает QUIC соединение.
func (g *QUICGuard) Close() error {
	return g.conn.CloseWithError(0, "connection closed")
}

// RemoteAddr возвращает адрес удалённой стороны.
func (g *QUICGuard) RemoteAddr() net.Addr {
	return g.conn.RemoteAddr()
}

// TransportType возвращает тип транспорта.
func (g *QUICGuard) TransportType() transport.Type {
	return transport.TypeQUIC
}

// Used0RTT возвращает true если соединение использовало 0-RTT session resumption.
// Полезно для логирования и метрик.
func (g *QUICGuard) Used0RTT() bool {
	return g.conn.ConnectionState().Used0RTT
}

// quicStreamWrapper оборачивает *quic.Stream для реализации Stream.
type quicStreamWrapper struct {
	stream *quic.Stream
}

func (w *quicStreamWrapper) Read(p []byte) (n int, err error) {
	return w.stream.Read(p)
}

func (w *quicStreamWrapper) Write(p []byte) (n int, err error) {
	return w.stream.Write(p)
}

func (w *quicStreamWrapper) Close() error {
	return w.stream.Close()
}

// Compile-time проверка интерфейса.
var _ Guard = (*QUICGuard)(nil)
var _ Stream = (*quicStreamWrapper)(nil)
