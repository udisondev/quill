package conn

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"net"

	"github.com/coder/websocket"

	"github.com/quill-im/quill/pkg/core/transport"
)

// WebSocketGuard реализует Guard для WebSocket соединений.
// TLS handshake уже завершён при HTTP upgrade, поэтому WaitHandshake возвращает nil немедленно.
type WebSocketGuard struct {
	conn       *websocket.Conn
	remoteAddr net.Addr
	tlsState   *tls.ConnectionState
}

// NewWebSocketGuard создаёт новый guard для WebSocket соединения.
// tlsState получается из http.Request.TLS при WebSocket upgrade.
func NewWebSocketGuard(conn *websocket.Conn, remoteAddr net.Addr, tlsState *tls.ConnectionState) *WebSocketGuard {
	return &WebSocketGuard{
		conn:       conn,
		remoteAddr: remoteAddr,
		tlsState:   tlsState,
	}
}

// WaitHandshake для WebSocket возвращает nil немедленно,
// т.к. TLS handshake уже завершён при HTTP upgrade.
func (g *WebSocketGuard) WaitHandshake(_ context.Context) error {
	return nil
}

// IsHandshakeComplete для WebSocket всегда возвращает true,
// т.к. TLS handshake завершён при HTTP upgrade.
func (g *WebSocketGuard) IsHandshakeComplete() bool {
	return true
}

// TLSSessionID возвращает идентификатор TLS сессии для challenge-response.
// Для WebSocket используем хеш от TLS state.
func (g *WebSocketGuard) TLSSessionID() ([]byte, error) {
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
func (g *WebSocketGuard) AcceptStream(ctx context.Context) (Stream, error) {
	return transport.NewWebSocketStreamWrapper(ctx, g.conn, g.remoteAddr), nil
}

// Close закрывает WebSocket соединение.
func (g *WebSocketGuard) Close() error {
	return g.conn.Close(websocket.StatusNormalClosure, "connection closed")
}

// RemoteAddr возвращает адрес удалённой стороны.
func (g *WebSocketGuard) RemoteAddr() net.Addr {
	return g.remoteAddr
}

// TransportType возвращает тип транспорта.
func (g *WebSocketGuard) TransportType() transport.Type {
	return transport.TypeWebSocket
}

// WriteMessage отправляет binary message через WebSocket.
// Используется для auth протокола.
func (g *WebSocketGuard) WriteMessage(ctx context.Context, data []byte) error {
	return g.conn.Write(ctx, websocket.MessageBinary, data)
}

// ReadMessage читает следующее binary message из WebSocket.
// Возвращает данные и ошибку.
func (g *WebSocketGuard) ReadMessage(ctx context.Context) ([]byte, error) {
	msgType, data, err := g.conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	if msgType != websocket.MessageBinary {
		return nil, ErrUnexpectedMessageType
	}
	return data, nil
}

// Compile-time проверка интерфейса.
var _ Guard = (*WebSocketGuard)(nil)
