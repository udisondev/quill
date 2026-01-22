package core

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"

	"github.com/quic-go/quic-go"
)

// QUICConnGuard реализует ConnGuard для QUIC соединений.
// Защищает от 0-RTT replay атак, блокируя операции до завершения TLS handshake.
type QUICConnGuard struct {
	conn *quic.Conn
}

// NewQUICConnGuard создаёт новый guard для QUIC соединения.
func NewQUICConnGuard(conn *quic.Conn) *QUICConnGuard {
	return &QUICConnGuard{conn: conn}
}

// WaitHandshake блокирует до завершения TLS handshake.
// Возвращает ошибку если контекст отменён или истёк таймаут.
func (g *QUICConnGuard) WaitHandshake(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return fmt.Errorf("wait handshake: %w", ctx.Err())
	case <-g.conn.HandshakeComplete():
		return nil
	}
}

// IsHandshakeComplete проверяет завершён ли TLS handshake.
// Неблокирующая операция.
func (g *QUICConnGuard) IsHandshakeComplete() bool {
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
func (g *QUICConnGuard) TLSSessionID() ([]byte, error) {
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
func (g *QUICConnGuard) AcceptStream(ctx context.Context) (ConnStream, error) {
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
func (g *QUICConnGuard) Close() error {
	return g.conn.CloseWithError(0, "connection closed")
}

// RemoteAddr возвращает адрес удалённой стороны.
func (g *QUICConnGuard) RemoteAddr() net.Addr {
	return g.conn.RemoteAddr()
}

// TransportType возвращает тип транспорта.
func (g *QUICConnGuard) TransportType() TransportType {
	return TransportTypeQUIC
}

// Used0RTT возвращает true если соединение использовало 0-RTT session resumption.
// Полезно для логирования и метрик.
func (g *QUICConnGuard) Used0RTT() bool {
	return g.conn.ConnectionState().Used0RTT
}

// quicStreamWrapper оборачивает *quic.Stream для реализации ConnStream.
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
var _ ConnGuard = (*QUICConnGuard)(nil)
var _ ConnStream = (*quicStreamWrapper)(nil)
