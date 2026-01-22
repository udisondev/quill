package core

import (
	"context"
	"net"
	"sync"
	"testing"

	pb "github.com/quill-im/quill/pkg/proto/core/v1"
)

// mockTransport реализует Transport для тестов.
type mockTransport struct {
	mu         sync.Mutex
	sendCalls  []*pb.Envelope
	recvQueue  []*pb.Envelope
	closed     bool
	remoteAddr net.Addr
	ttype      TransportType
	sendErr    error
	recvErr    error
}

func newMockTransport(ttype TransportType) *mockTransport {
	return &mockTransport{
		ttype:      ttype,
		remoteAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12345},
	}
}

func (m *mockTransport) Send(_ context.Context, env *pb.Envelope) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return ErrConnectionClosed
	}
	if m.sendErr != nil {
		return m.sendErr
	}
	m.sendCalls = append(m.sendCalls, env)
	return nil
}

func (m *mockTransport) Receive(_ context.Context) (*pb.Envelope, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return nil, ErrConnectionClosed
	}
	if m.recvErr != nil {
		return nil, m.recvErr
	}
	if len(m.recvQueue) == 0 {
		return nil, context.DeadlineExceeded
	}
	env := m.recvQueue[0]
	m.recvQueue = m.recvQueue[1:]
	return env, nil
}

func (m *mockTransport) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

func (m *mockTransport) RemoteAddr() net.Addr {
	return m.remoteAddr
}

func (m *mockTransport) Type() TransportType {
	return m.ttype
}

func (m *mockTransport) queueEnvelope(env *pb.Envelope) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recvQueue = append(m.recvQueue, env)
}

func TestTransportType_String(t *testing.T) {
	tests := []struct {
		name  string
		ttype TransportType
		want  string
	}{
		{"quic", TransportTypeQUIC, "quic"},
		{"websocket", TransportTypeWebSocket, "websocket"},
		{"unknown", TransportType(99), "unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.ttype.String(); got != tt.want {
				t.Errorf("TransportType.String() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMockTransport_Send(t *testing.T) {
	m := newMockTransport(TransportTypeQUIC)
	ctx := context.Background()

	env := &pb.Envelope{
		ToPubkey: []byte("recipient"),
		Nonce:    123,
	}

	if err := m.Send(ctx, env); err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	if len(m.sendCalls) != 1 {
		t.Errorf("expected 1 send call, got %d", len(m.sendCalls))
	}

	if m.sendCalls[0].Nonce != 123 {
		t.Errorf("expected nonce 123, got %d", m.sendCalls[0].Nonce)
	}
}

func TestMockTransport_Receive(t *testing.T) {
	m := newMockTransport(TransportTypeWebSocket)
	ctx := context.Background()

	env := &pb.Envelope{
		ToPubkey: []byte("recipient"),
		Nonce:    456,
	}
	m.queueEnvelope(env)

	got, err := m.Receive(ctx)
	if err != nil {
		t.Fatalf("Receive() error = %v", err)
	}

	if got.Nonce != 456 {
		t.Errorf("expected nonce 456, got %d", got.Nonce)
	}
}

func TestMockTransport_Closed(t *testing.T) {
	m := newMockTransport(TransportTypeQUIC)
	ctx := context.Background()

	if err := m.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	env := &pb.Envelope{Nonce: 1}
	if err := m.Send(ctx, env); err != ErrConnectionClosed {
		t.Errorf("Send() on closed transport = %v, want ErrConnectionClosed", err)
	}

	if _, err := m.Receive(ctx); err != ErrConnectionClosed {
		t.Errorf("Receive() on closed transport = %v, want ErrConnectionClosed", err)
	}
}

func TestClientConnection_WithTransport(t *testing.T) {
	pubkey := Pubkey{}
	copy(pubkey[:], "test-pubkey-32-bytes-long-xxxxx")

	transport := newMockTransport(TransportTypeWebSocket)
	conn := NewClientConnectionWithTransport(pubkey, transport)

	// Проверяем базовые поля
	if conn.Pubkey() != pubkey {
		t.Errorf("Pubkey() = %v, want %v", conn.Pubkey(), pubkey)
	}

	if conn.TransportType() != TransportTypeWebSocket {
		t.Errorf("TransportType() = %v, want %v", conn.TransportType(), TransportTypeWebSocket)
	}

	if conn.Transport() != transport {
		t.Errorf("Transport() = %v, want %v", conn.Transport(), transport)
	}

	// Проверяем SendViaTransport
	ctx := context.Background()
	env := &pb.Envelope{Nonce: 789}

	if err := conn.SendViaTransport(ctx, env); err != nil {
		t.Fatalf("SendViaTransport() error = %v", err)
	}

	if len(transport.sendCalls) != 1 {
		t.Errorf("expected 1 send call, got %d", len(transport.sendCalls))
	}
}

func TestClientConnection_WithTransport_Close(t *testing.T) {
	pubkey := Pubkey{}
	copy(pubkey[:], "test-pubkey-32-bytes-long-xxxxx")

	transport := newMockTransport(TransportTypeWebSocket)
	conn := NewClientConnectionWithTransport(pubkey, transport)

	if err := conn.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	if !transport.closed {
		t.Error("expected transport to be closed")
	}

	if !conn.IsClosed() {
		t.Error("expected connection to be closed")
	}

	// Повторное закрытие не должно вызывать ошибку
	if err := conn.Close(); err != nil {
		t.Errorf("Close() second call error = %v", err)
	}
}

// Compile-time проверка интерфейса.
var _ Transport = (*mockTransport)(nil)
