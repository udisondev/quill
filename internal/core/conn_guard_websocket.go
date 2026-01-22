package core

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"net"

	"github.com/coder/websocket"
)

// WebSocketConnGuard реализует ConnGuard для WebSocket соединений.
// TLS handshake уже завершён при HTTP upgrade, поэтому WaitHandshake возвращает nil немедленно.
type WebSocketConnGuard struct {
	conn       *websocket.Conn
	remoteAddr net.Addr
	tlsState   *tls.ConnectionState
}

// NewWebSocketConnGuard создаёт новый guard для WebSocket соединения.
// tlsState получается из http.Request.TLS при WebSocket upgrade.
func NewWebSocketConnGuard(conn *websocket.Conn, remoteAddr net.Addr, tlsState *tls.ConnectionState) *WebSocketConnGuard {
	return &WebSocketConnGuard{
		conn:       conn,
		remoteAddr: remoteAddr,
		tlsState:   tlsState,
	}
}

// WaitHandshake для WebSocket возвращает nil немедленно,
// т.к. TLS handshake уже завершён при HTTP upgrade.
func (g *WebSocketConnGuard) WaitHandshake(_ context.Context) error {
	return nil
}

// IsHandshakeComplete для WebSocket всегда возвращает true,
// т.к. TLS handshake завершён при HTTP upgrade.
func (g *WebSocketConnGuard) IsHandshakeComplete() bool {
	return true
}

// TLSSessionID возвращает идентификатор TLS сессии для challenge-response.
// Для WebSocket используем хеш от TLS state.
func (g *WebSocketConnGuard) TLSSessionID() ([]byte, error) {
	if g.tlsState == nil {
		return nil, ErrNoTLSConnection
	}

	h := sha256.New()

	// Server name
	h.Write([]byte(g.tlsState.ServerName))

	// Remote address
	h.Write([]byte(g.remoteAddr.String()))

	// TLS cipher suite
	cipherSuite := make([]byte, 2)
	cipherSuite[0] = byte(g.tlsState.CipherSuite >> 8)
	cipherSuite[1] = byte(g.tlsState.CipherSuite)
	h.Write(cipherSuite)

	// TLS version
	version := make([]byte, 2)
	version[0] = byte(g.tlsState.Version >> 8)
	version[1] = byte(g.tlsState.Version)
	h.Write(version)

	// Peer certificate (если есть)
	if len(g.tlsState.PeerCertificates) > 0 {
		h.Write(g.tlsState.PeerCertificates[0].Raw)
	}

	return h.Sum(nil), nil
}

// AcceptStream для WebSocket возвращает обёртку над WebSocket соединением.
// WebSocket не поддерживает множественные streams, поэтому возвращается один "stream".
func (g *WebSocketConnGuard) AcceptStream(ctx context.Context) (ConnStream, error) {
	return newWebSocketStreamWrapper(ctx, g.conn, g.remoteAddr), nil
}

// Close закрывает WebSocket соединение.
func (g *WebSocketConnGuard) Close() error {
	return g.conn.Close(websocket.StatusNormalClosure, "connection closed")
}

// RemoteAddr возвращает адрес удалённой стороны.
func (g *WebSocketConnGuard) RemoteAddr() net.Addr {
	return g.remoteAddr
}

// TransportType возвращает тип транспорта.
func (g *WebSocketConnGuard) TransportType() TransportType {
	return TransportTypeWebSocket
}

// Compile-time проверка интерфейса.
var _ ConnGuard = (*WebSocketConnGuard)(nil)
