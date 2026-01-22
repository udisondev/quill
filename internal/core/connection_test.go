package core

import (
	"context"
	"crypto/tls"
	"net"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

// mockConnection для тестирования ConnectionGuard без реального QUIC.
type mockConnection struct {
	handshakeDone chan struct{}
	used0RTT      bool
	tlsUnique     []byte
}

func newMockConnection(handshakeComplete bool, used0RTT bool) *mockConnection {
	m := &mockConnection{
		handshakeDone: make(chan struct{}),
		used0RTT:      used0RTT,
		tlsUnique:     []byte{1, 2, 3, 4, 5, 6, 7, 8},
	}
	if handshakeComplete {
		close(m.handshakeDone)
	}
	return m
}

func (m *mockConnection) ConnectionState() quic.ConnectionState {
	return quic.ConnectionState{
		Used0RTT: m.used0RTT,
		TLS: tls.ConnectionState{
			TLSUnique: m.tlsUnique,
		},
	}
}

func (m *mockConnection) HandshakeComplete() <-chan struct{} {
	return m.handshakeDone
}

func (m *mockConnection) AcceptStream(_ context.Context) (*quic.Stream, error) {
	return nil, nil // не используется в этих тестах
}

func (m *mockConnection) OpenStream() (*quic.Stream, error) {
	return nil, nil
}

func (m *mockConnection) CloseWithError(_ quic.ApplicationErrorCode, _ string) error {
	return nil
}

func (m *mockConnection) LocalAddr() net.Addr  { return nil }
func (m *mockConnection) RemoteAddr() net.Addr { return nil }

// Compile-time проверка, что mockConnection реализует Connection.
var _ Connection = (*mockConnection)(nil)

func TestConnectionGuard_IsHandshakeComplete(t *testing.T) {
	tests := []struct {
		name              string
		handshakeComplete bool
		want              bool
	}{
		{"handshake complete", true, true},
		{"handshake not complete", false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := newMockConnection(tt.handshakeComplete, false)
			guard := NewConnectionGuard(mock)

			if got := guard.IsHandshakeComplete(); got != tt.want {
				t.Errorf("IsHandshakeComplete() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestConnectionGuard_WaitHandshake(t *testing.T) {
	t.Run("immediate completion", func(t *testing.T) {
		mock := newMockConnection(true, false)
		guard := NewConnectionGuard(mock)

		ctx := context.Background()
		if err := guard.WaitHandshake(ctx); err != nil {
			t.Errorf("WaitHandshake() error = %v", err)
		}
	})

	t.Run("context canceled", func(t *testing.T) {
		mock := newMockConnection(false, false)
		guard := NewConnectionGuard(mock)

		ctx, cancel := context.WithCancel(context.Background())
		cancel() // отменяем сразу

		err := guard.WaitHandshake(ctx)
		if err == nil {
			t.Error("WaitHandshake() should return error for canceled context")
		}
	})

	t.Run("timeout", func(t *testing.T) {
		mock := newMockConnection(false, false)
		guard := NewConnectionGuard(mock)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()

		err := guard.WaitHandshake(ctx)
		if err == nil {
			t.Error("WaitHandshake() should return error on timeout")
		}
	})

	t.Run("async completion", func(t *testing.T) {
		mock := newMockConnection(false, false)
		guard := NewConnectionGuard(mock)

		// Завершаем handshake асинхронно
		go func() {
			time.Sleep(10 * time.Millisecond)
			close(mock.handshakeDone)
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		if err := guard.WaitHandshake(ctx); err != nil {
			t.Errorf("WaitHandshake() error = %v", err)
		}
	})
}

func TestConnectionGuard_Used0RTT(t *testing.T) {
	tests := []struct {
		name     string
		used0RTT bool
		want     bool
	}{
		{"0-RTT used", true, true},
		{"0-RTT not used", false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := newMockConnection(true, tt.used0RTT)
			guard := NewConnectionGuard(mock)

			if got := guard.Used0RTT(); got != tt.want {
				t.Errorf("Used0RTT() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestConnectionGuard_TLSSessionID(t *testing.T) {
	t.Run("after handshake", func(t *testing.T) {
		mock := newMockConnection(true, false)
		mock.tlsUnique = []byte{1, 2, 3, 4, 5, 6, 7, 8}
		guard := NewConnectionGuard(mock)

		sessionID, err := guard.TLSSessionID()
		if err != nil {
			t.Errorf("TLSSessionID() error = %v", err)
		}
		if len(sessionID) == 0 {
			t.Error("TLSSessionID() returned empty")
		}
		if sessionID[0] != 1 {
			t.Errorf("TLSSessionID()[0] = %d, want 1", sessionID[0])
		}
	})

	t.Run("before handshake", func(t *testing.T) {
		mock := newMockConnection(false, false)
		guard := NewConnectionGuard(mock)

		_, err := guard.TLSSessionID()
		if err != ErrHandshakeNotComplete {
			t.Errorf("TLSSessionID() error = %v, want %v", err, ErrHandshakeNotComplete)
		}
	})
}

func TestConnectionGuard_Underlying(t *testing.T) {
	mock := newMockConnection(true, false)
	guard := NewConnectionGuard(mock)

	underlying := guard.Underlying()
	if underlying != mock {
		t.Error("Underlying() did not return the wrapped connection")
	}
}

func TestConnectionGuard_AddressMethods(t *testing.T) {
	mock := newMockConnection(true, false)
	guard := NewConnectionGuard(mock)

	// Оба метода возвращают nil в mock, просто проверяем что не паникуют
	_ = guard.LocalAddr()
	_ = guard.RemoteAddr()
}

func TestConnectionGuard_CloseWithError(t *testing.T) {
	mock := newMockConnection(true, false)
	guard := NewConnectionGuard(mock)

	// Проверяем что метод не паникует
	err := guard.CloseWithError(0, "test close")
	if err != nil {
		t.Errorf("CloseWithError() error = %v", err)
	}
}
