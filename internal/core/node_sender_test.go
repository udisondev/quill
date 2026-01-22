package core

import (
	"context"
	"crypto/tls"
	"errors"
	"testing"
	"time"
)

func TestNodeConnectionState_String(t *testing.T) {
	tests := []struct {
		state NodeConnectionState
		want  string
	}{
		{NodeConnectionDisconnected, "disconnected"},
		{NodeConnectionConnecting, "connecting"},
		{NodeConnectionConnected, "connected"},
		{NodeConnectionUnhealthy, "unhealthy"},
		{NodeConnectionState(99), "unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := tt.state.String(); got != tt.want {
				t.Errorf("String() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNodeConnection_State(t *testing.T) {
	nc := newNodeConnection("node1", "127.0.0.1:8080", 100*time.Millisecond)

	if nc.State() != NodeConnectionDisconnected {
		t.Errorf("initial state = %v, want disconnected", nc.State())
	}
}

func TestNodeConnection_IsAvailable(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*NodeConnection)
		want  bool
	}{
		{
			name:  "disconnected",
			setup: func(nc *NodeConnection) {},
			want:  false,
		},
		{
			name: "unhealthy within cooldown",
			setup: func(nc *NodeConnection) {
				nc.state = NodeConnectionUnhealthy
				nc.unhealthyUntil = time.Now().Add(time.Hour)
			},
			want: false,
		},
		{
			name: "unhealthy after cooldown",
			setup: func(nc *NodeConnection) {
				nc.state = NodeConnectionUnhealthy
				nc.unhealthyUntil = time.Now().Add(-time.Second)
			},
			want: false, // после cooldown можно пробовать reconnect, но не available
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nc := newNodeConnection("node1", "127.0.0.1:8080", 100*time.Millisecond)
			tt.setup(nc)

			if got := nc.IsAvailable(); got != tt.want {
				t.Errorf("IsAvailable() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNodeConnection_MarkFailed(t *testing.T) {
	t.Run("increments attempt counter", func(t *testing.T) {
		nc := newNodeConnection("node1", "127.0.0.1:8080", 100*time.Millisecond)

		nc.MarkFailed(5, 30*time.Second)

		if nc.reconnectAttempt != 1 {
			t.Errorf("reconnectAttempt = %d, want 1", nc.reconnectAttempt)
		}
		if nc.state != NodeConnectionDisconnected {
			t.Errorf("state = %v, want disconnected", nc.state)
		}
	})

	t.Run("marks unhealthy after max attempts", func(t *testing.T) {
		nc := newNodeConnection("node1", "127.0.0.1:8080", 100*time.Millisecond)

		for range 5 {
			nc.MarkFailed(5, 30*time.Second)
		}

		if nc.state != NodeConnectionUnhealthy {
			t.Errorf("state = %v, want unhealthy", nc.state)
		}
		if nc.unhealthyUntil.Before(time.Now()) {
			t.Error("unhealthyUntil should be in the future")
		}
	})
}

func TestNodeConnection_nextBackoff(t *testing.T) {
	tests := []struct {
		name           string
		currentBackoff time.Duration
		maxBackoff     time.Duration
		wantMin        time.Duration
		wantMax        time.Duration
	}{
		{
			name:           "initial doubling",
			currentBackoff: 100 * time.Millisecond,
			maxBackoff:     5 * time.Second,
			wantMin:        160 * time.Millisecond, // 200ms * 0.8
			wantMax:        240 * time.Millisecond, // 200ms * 1.2
		},
		{
			name:           "capped at max",
			currentBackoff: 3 * time.Second,
			maxBackoff:     5 * time.Second,
			wantMin:        4 * time.Second, // 5s * 0.8
			wantMax:        6 * time.Second, // 5s * 1.2
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nc := &NodeConnection{backoff: tt.currentBackoff}

			// Проверяем несколько итераций для учёта jitter
			for range 10 {
				got := nc.nextBackoff(tt.maxBackoff)
				if got < tt.wantMin || got > tt.wantMax {
					t.Errorf("nextBackoff() = %v, want [%v, %v]", got, tt.wantMin, tt.wantMax)
				}
				// Сбрасываем backoff для следующей итерации
				nc.backoff = tt.currentBackoff
			}
		})
	}
}

func TestNodeConnection_Close(t *testing.T) {
	nc := newNodeConnection("node1", "127.0.0.1:8080", 100*time.Millisecond)

	// Close без соединения не должен возвращать ошибку
	if err := nc.Close(); err != nil {
		t.Errorf("Close() error = %v", err)
	}

	if nc.state != NodeConnectionDisconnected {
		t.Errorf("state after close = %v, want disconnected", nc.state)
	}
}

// nodeSenderMockTLSProvider для тестов NodeSender.
type nodeSenderMockTLSProvider struct {
	serverConfig *tls.Config
	clientConfig *tls.Config
	nodeID       string
	err          error
}

func (m *nodeSenderMockTLSProvider) ServerTLSConfig() (*tls.Config, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.serverConfig, nil
}

func (m *nodeSenderMockTLSProvider) ClientTLSConfig() (*tls.Config, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.clientConfig, nil
}

func (m *nodeSenderMockTLSProvider) NodeID() string {
	return m.nodeID
}

func (m *nodeSenderMockTLSProvider) Reload() error {
	return m.err
}

// nodeSenderMockAddressProvider для тестов NodeSender.
type nodeSenderMockAddressProvider struct {
	addrs map[string]string
}

func (m *nodeSenderMockAddressProvider) GetNodeAddress(nodeID string) (string, bool) {
	addr, ok := m.addrs[nodeID]
	return addr, ok
}

func TestQuicNodeSender_Close(t *testing.T) {
	addrStore := &nodeSenderMockAddressProvider{addrs: map[string]string{}}
	tlsProvider := &nodeSenderMockTLSProvider{}

	sender := NewQuicNodeSender(
		DefaultNodeSenderConfig(),
		tlsProvider,
		DefaultQuicConfig(),
		addrStore,
	)

	// Close должен быть idempotent
	if err := sender.Close(); err != nil {
		t.Errorf("first Close() error = %v", err)
	}

	if err := sender.Close(); err != nil {
		t.Errorf("second Close() error = %v", err)
	}

	// Проверяем что sender закрыт
	if !sender.closed {
		t.Error("sender.closed should be true after Close()")
	}
}

func TestQuicNodeSender_SendToNode_Closed(t *testing.T) {
	addrStore := &nodeSenderMockAddressProvider{addrs: map[string]string{"node1": "127.0.0.1:8080"}}
	tlsProvider := &nodeSenderMockTLSProvider{}

	sender := NewQuicNodeSender(
		DefaultNodeSenderConfig(),
		tlsProvider,
		DefaultQuicConfig(),
		addrStore,
	)

	if err := sender.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	// SendToNode после Close должен вернуть ErrSenderClosed
	ctx := context.Background()

	_, err := sender.SendToNode(ctx, nil)
	if !errors.Is(err, ErrSenderClosed) {
		t.Errorf("SendToNode() after Close() error = %v, want ErrSenderClosed", err)
	}
}

func TestQuicNodeSender_SendToNode_UnknownNode(t *testing.T) {
	addrStore := &nodeSenderMockAddressProvider{addrs: map[string]string{}}
	tlsProvider := &nodeSenderMockTLSProvider{}

	sender := NewQuicNodeSender(
		DefaultNodeSenderConfig(),
		tlsProvider,
		DefaultQuicConfig(),
		addrStore,
	)
	defer func() {
		if err := sender.Close(); err != nil {
			t.Logf("Close() error = %v", err)
		}
	}()

	ctx := context.Background()

	// Так как мы в том же пакете, используем минимальный тест
	_, err := sender.getOrCreateConnection(ctx, "unknown-node")
	if !errors.Is(err, ErrUnknownNode) {
		t.Errorf("getOrCreateConnection() error = %v, want ErrUnknownNode", err)
	}
}

func TestQuicNodeSender_RemoveNode(t *testing.T) {
	addrStore := &nodeSenderMockAddressProvider{addrs: map[string]string{"node1": "127.0.0.1:8080"}}
	tlsProvider := &nodeSenderMockTLSProvider{}

	sender := NewQuicNodeSender(
		DefaultNodeSenderConfig(),
		tlsProvider,
		DefaultQuicConfig(),
		addrStore,
	)
	defer func() {
		if err := sender.Close(); err != nil {
			t.Logf("Close() error = %v", err)
		}
	}()

	// Добавляем соединение напрямую
	sender.mu.Lock()
	sender.conns["node1"] = newNodeConnection("node1", "127.0.0.1:8080", 100*time.Millisecond)
	sender.mu.Unlock()

	// Удаляем
	sender.RemoveNode("node1")

	// Проверяем что удалено
	sender.mu.RLock()
	_, exists := sender.conns["node1"]
	sender.mu.RUnlock()

	if exists {
		t.Error("node1 should be removed from conns")
	}

	// Повторное удаление не должно паниковать
	sender.RemoveNode("node1")
}

func TestDefaultNodeSenderConfig(t *testing.T) {
	cfg := DefaultNodeSenderConfig()

	if cfg.DialTimeout != 5*time.Second {
		t.Errorf("DialTimeout = %v, want 5s", cfg.DialTimeout)
	}
	if cfg.RequestTimeout != 5*time.Second {
		t.Errorf("RequestTimeout = %v, want 5s", cfg.RequestTimeout)
	}
	if cfg.MaxReconnectAttempts != 5 {
		t.Errorf("MaxReconnectAttempts = %d, want 5", cfg.MaxReconnectAttempts)
	}
	if cfg.ReconnectBackoff != 100*time.Millisecond {
		t.Errorf("ReconnectBackoff = %v, want 100ms", cfg.ReconnectBackoff)
	}
	if cfg.MaxReconnectBackoff != 5*time.Second {
		t.Errorf("MaxReconnectBackoff = %v, want 5s", cfg.MaxReconnectBackoff)
	}
	if cfg.UnhealthyCooldown != 30*time.Second {
		t.Errorf("UnhealthyCooldown = %v, want 30s", cfg.UnhealthyCooldown)
	}
}

func TestNodeConnection_SetConnected(t *testing.T) {
	nc := newNodeConnection("node1", "127.0.0.1:8080", 100*time.Millisecond)

	// Симулируем несколько неудачных попыток
	nc.reconnectAttempt = 3
	nc.backoff = 800 * time.Millisecond

	// SetConnected с nil conn (для unit-теста без реального QUIC)
	nc.SetConnected(nil)

	if nc.State() != NodeConnectionConnected {
		t.Errorf("state = %v, want connected", nc.State())
	}

	if nc.reconnectAttempt != 0 {
		t.Errorf("reconnectAttempt = %d, want 0 (should be reset)", nc.reconnectAttempt)
	}
}

func TestNodeConnection_resetBackoff(t *testing.T) {
	nc := newNodeConnection("node1", "127.0.0.1:8080", 100*time.Millisecond)

	// Увеличиваем backoff
	nc.backoff = 2 * time.Second

	// Сбрасываем
	initialBackoff := 100 * time.Millisecond
	nc.resetBackoff(initialBackoff)

	nc.mu.RLock()
	currentBackoff := nc.backoff
	nc.mu.RUnlock()

	if currentBackoff != initialBackoff {
		t.Errorf("backoff = %v, want %v", currentBackoff, initialBackoff)
	}
}

func TestQuicNodeSender_SendToNode_NilEnvelope(t *testing.T) {
	addrStore := &nodeSenderMockAddressProvider{addrs: map[string]string{"node1": "127.0.0.1:8080"}}
	tlsProvider := &nodeSenderMockTLSProvider{}

	sender := NewQuicNodeSender(
		DefaultNodeSenderConfig(),
		tlsProvider,
		DefaultQuicConfig(),
		addrStore,
	)
	defer func() {
		if err := sender.Close(); err != nil {
			t.Logf("Close() error = %v", err)
		}
	}()

	ctx := context.Background()

	_, err := sender.SendToNode(ctx, nil)
	if err == nil {
		t.Error("SendToNode(nil) should return error")
	}

	// Проверяем что ошибка содержит информацию о nil envelope
	if err.Error() != "node envelope is nil" {
		t.Errorf("SendToNode(nil) error = %q, want %q", err.Error(), "node envelope is nil")
	}
}
