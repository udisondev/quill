package core

import (
	"context"
	"fmt"
	"net"

	"github.com/quic-go/quic-go"
)

// Connection абстрагирует quic.Conn для тестирования.
// Содержит только методы, необходимые для 0-RTT проверок и работы с соединением.
type Connection interface {
	// ConnectionState возвращает состояние QUIC соединения.
	ConnectionState() quic.ConnectionState

	// HandshakeComplete возвращает канал, который закрывается
	// когда TLS handshake завершён.
	HandshakeComplete() <-chan struct{}

	// AcceptStream принимает входящий bidirectional stream.
	AcceptStream(ctx context.Context) (*quic.Stream, error)

	// OpenStream открывает новый bidirectional stream.
	OpenStream() (*quic.Stream, error)

	// CloseWithError закрывает соединение с указанным кодом ошибки.
	CloseWithError(code quic.ApplicationErrorCode, msg string) error

	// LocalAddr возвращает локальный адрес соединения.
	LocalAddr() net.Addr

	// RemoteAddr возвращает удалённый адрес соединения.
	RemoteAddr() net.Addr
}

// Compile-time проверка, что *quic.Conn реализует Connection.
var _ Connection = (*quic.Conn)(nil)

// ConnectionGuard оборачивает Connection и защищает от 0-RTT replay атак.
// Основная функция — блокировать операции до завершения TLS handshake.
type ConnectionGuard struct {
	conn Connection
}

// NewConnectionGuard создаёт новый guard для соединения.
func NewConnectionGuard(conn Connection) *ConnectionGuard {
	return &ConnectionGuard{conn: conn}
}

// WaitHandshake блокирует до завершения TLS handshake.
// Возвращает ошибку если контекст отменён или истёк таймаут.
func (g *ConnectionGuard) WaitHandshake(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return fmt.Errorf("wait handshake: %w", ctx.Err())
	case <-g.conn.HandshakeComplete():
		return nil
	}
}

// IsHandshakeComplete проверяет завершён ли TLS handshake.
// Неблокирующая операция.
func (g *ConnectionGuard) IsHandshakeComplete() bool {
	select {
	case <-g.conn.HandshakeComplete():
		return true
	default:
		return false
	}
}

// Used0RTT возвращает true если соединение использовало 0-RTT session resumption.
// Полезно для логирования и метрик.
func (g *ConnectionGuard) Used0RTT() bool {
	return g.conn.ConnectionState().Used0RTT
}

// TLSSessionID извлекает TLS Session ID для использования в challenge-response.
// Требует завершённого handshake, иначе возвращает ErrHandshakeNotComplete.
func (g *ConnectionGuard) TLSSessionID() ([]byte, error) {
	if !g.IsHandshakeComplete() {
		return nil, ErrHandshakeNotComplete
	}

	state := g.conn.ConnectionState()
	// В TLS 1.3 используем TLSUnique как session identifier.
	// Это значение уникально для каждого handshake.
	return state.TLS.TLSUnique, nil
}

// AcceptStreamAfterHandshake принимает stream только после завершения handshake.
// Это основной метод для защиты от 0-RTT replay атак —
// application data не будут приняты до полного handshake.
func (g *ConnectionGuard) AcceptStreamAfterHandshake(ctx context.Context) (*quic.Stream, error) {
	if err := g.WaitHandshake(ctx); err != nil {
		return nil, err
	}

	stream, err := g.conn.AcceptStream(ctx)
	if err != nil {
		return nil, fmt.Errorf("accept stream: %w", err)
	}

	return stream, nil
}

// OpenStreamAfterHandshake открывает stream только после завершения handshake.
func (g *ConnectionGuard) OpenStreamAfterHandshake(ctx context.Context) (*quic.Stream, error) {
	if err := g.WaitHandshake(ctx); err != nil {
		return nil, err
	}

	stream, err := g.conn.OpenStream()
	if err != nil {
		return nil, fmt.Errorf("open stream: %w", err)
	}

	return stream, nil
}

// CloseWithError закрывает соединение с указанным кодом ошибки.
// Делегирует к underlying connection.
func (g *ConnectionGuard) CloseWithError(code quic.ApplicationErrorCode, msg string) error {
	return g.conn.CloseWithError(code, msg)
}

// LocalAddr возвращает локальный адрес соединения.
func (g *ConnectionGuard) LocalAddr() net.Addr {
	return g.conn.LocalAddr()
}

// RemoteAddr возвращает удалённый адрес соединения.
func (g *ConnectionGuard) RemoteAddr() net.Addr {
	return g.conn.RemoteAddr()
}

// Underlying возвращает обёрнутое соединение.
// Использовать с осторожностью — обходит защиту от 0-RTT.
func (g *ConnectionGuard) Underlying() Connection {
	return g.conn
}
