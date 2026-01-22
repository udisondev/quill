package core

import (
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// mockGossipBroadcaster — mock для тестирования ClientConnectionStore.
type mockGossipBroadcaster struct {
	mu                   sync.Mutex
	connectCalls         []Pubkey
	disconnectCalls      []Pubkey
	connectErr           error
	disconnectErr        error
	connectCallCount     int32
	disconnectCallCount  int32
}

func newMockGossipBroadcaster() *mockGossipBroadcaster {
	return &mockGossipBroadcaster{}
}

func (m *mockGossipBroadcaster) BroadcastConnect(pubkey Pubkey) error {
	atomic.AddInt32(&m.connectCallCount, 1)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.connectCalls = append(m.connectCalls, pubkey)
	return m.connectErr
}

func (m *mockGossipBroadcaster) BroadcastDisconnect(pubkey Pubkey) error {
	atomic.AddInt32(&m.disconnectCallCount, 1)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.disconnectCalls = append(m.disconnectCalls, pubkey)
	return m.disconnectErr
}

func (m *mockGossipBroadcaster) ConnectCalls() []Pubkey {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]Pubkey, len(m.connectCalls))
	copy(result, m.connectCalls)
	return result
}

func (m *mockGossipBroadcaster) DisconnectCalls() []Pubkey {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]Pubkey, len(m.disconnectCalls))
	copy(result, m.disconnectCalls)
	return result
}

func (m *mockGossipBroadcaster) ConnectCallCount() int {
	return int(atomic.LoadInt32(&m.connectCallCount))
}

func (m *mockGossipBroadcaster) DisconnectCallCount() int {
	return int(atomic.LoadInt32(&m.disconnectCallCount))
}

// createTestClientConnection создаёт тестовое соединение без реального QUIC.
func createTestClientConnection(pubkey Pubkey) *ClientConnection {
	return &ClientConnection{
		pubkey:     pubkey,
		remoteAddr: &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 12345},
		createdAt:  time.Now(),
		lastActive: time.Now(),
	}
}

// Тесты для ClientConnectionStore

func TestClientConnectionStore_NewClientConnectionStore(t *testing.T) {
	gossip := newMockGossipBroadcaster()
	store := NewClientConnectionStore(gossip)

	if store == nil {
		t.Fatal("NewClientConnectionStore() = nil")
	}

	if store.Count() != 0 {
		t.Errorf("Count() = %d, want 0", store.Count())
	}

	if store.CountConnections() != 0 {
		t.Errorf("CountConnections() = %d, want 0", store.CountConnections())
	}
}

func TestClientConnectionStore_NewClientConnectionStore_NilGossip(t *testing.T) {
	store := NewClientConnectionStore(nil)

	if store == nil {
		t.Fatal("NewClientConnectionStore(nil) = nil")
	}

	// Должно работать без паники
	pk := testPubkey(1)
	conn := createTestClientConnection(pk)
	if err := store.Register(conn); err != nil {
		t.Errorf("Register() error = %v", err)
	}
}

func TestClientConnectionStore_Register_FirstConnection(t *testing.T) {
	gossip := newMockGossipBroadcaster()
	store := NewClientConnectionStore(gossip)

	pk := testPubkey(1)
	conn := createTestClientConnection(pk)

	if err := store.Register(conn); err != nil {
		t.Errorf("Register() error = %v", err)
	}

	// Должен быть вызван BroadcastConnect
	if gossip.ConnectCallCount() != 1 {
		t.Errorf("BroadcastConnect calls = %d, want 1", gossip.ConnectCallCount())
	}

	calls := gossip.ConnectCalls()
	if len(calls) != 1 || calls[0] != pk {
		t.Errorf("BroadcastConnect called with %v, want %v", calls, pk)
	}

	// Store должен содержать соединение
	if store.Count() != 1 {
		t.Errorf("Count() = %d, want 1", store.Count())
	}

	conns := store.Get(pk)
	if len(conns) != 1 || conns[0] != conn {
		t.Error("Get() did not return registered connection")
	}
}

func TestClientConnectionStore_Register_SecondConnection(t *testing.T) {
	gossip := newMockGossipBroadcaster()
	store := NewClientConnectionStore(gossip)

	pk := testPubkey(1)
	conn1 := createTestClientConnection(pk)
	conn2 := createTestClientConnection(pk)

	// Первое соединение
	if err := store.Register(conn1); err != nil {
		t.Errorf("Register(conn1) error = %v", err)
	}

	// Второе соединение для того же pubkey
	if err := store.Register(conn2); err != nil {
		t.Errorf("Register(conn2) error = %v", err)
	}

	// BroadcastConnect должен быть вызван только 1 раз (для первого)
	if gossip.ConnectCallCount() != 1 {
		t.Errorf("BroadcastConnect calls = %d, want 1", gossip.ConnectCallCount())
	}

	// Должно быть 2 соединения для одного pubkey
	if store.Count() != 1 {
		t.Errorf("Count() = %d, want 1 (unique pubkeys)", store.Count())
	}

	if store.CountConnections() != 2 {
		t.Errorf("CountConnections() = %d, want 2", store.CountConnections())
	}

	conns := store.Get(pk)
	if len(conns) != 2 {
		t.Errorf("Get() len = %d, want 2", len(conns))
	}
}

func TestClientConnectionStore_Register_Nil(t *testing.T) {
	gossip := newMockGossipBroadcaster()
	store := NewClientConnectionStore(gossip)

	if err := store.Register(nil); err != nil {
		t.Errorf("Register(nil) error = %v, want nil", err)
	}

	if gossip.ConnectCallCount() != 0 {
		t.Errorf("BroadcastConnect calls = %d, want 0", gossip.ConnectCallCount())
	}
}

func TestClientConnectionStore_Unregister_LastConnection(t *testing.T) {
	gossip := newMockGossipBroadcaster()
	store := NewClientConnectionStore(gossip)

	pk := testPubkey(1)
	conn := createTestClientConnection(pk)

	_ = store.Register(conn)

	// Удаляем единственное соединение
	if err := store.Unregister(conn); err != nil {
		t.Errorf("Unregister() error = %v", err)
	}

	// Должен быть вызван BroadcastDisconnect
	if gossip.DisconnectCallCount() != 1 {
		t.Errorf("BroadcastDisconnect calls = %d, want 1", gossip.DisconnectCallCount())
	}

	calls := gossip.DisconnectCalls()
	if len(calls) != 1 || calls[0] != pk {
		t.Errorf("BroadcastDisconnect called with %v, want %v", calls, pk)
	}

	// Store должен быть пустым
	if store.Count() != 0 {
		t.Errorf("Count() = %d, want 0", store.Count())
	}

	if store.Has(pk) {
		t.Error("Has() = true, want false")
	}
}

func TestClientConnectionStore_Unregister_NotLastConnection(t *testing.T) {
	gossip := newMockGossipBroadcaster()
	store := NewClientConnectionStore(gossip)

	pk := testPubkey(1)
	conn1 := createTestClientConnection(pk)
	conn2 := createTestClientConnection(pk)

	_ = store.Register(conn1)
	_ = store.Register(conn2)

	// Удаляем первое соединение (не последнее)
	if err := store.Unregister(conn1); err != nil {
		t.Errorf("Unregister() error = %v", err)
	}

	// BroadcastDisconnect НЕ должен быть вызван
	if gossip.DisconnectCallCount() != 0 {
		t.Errorf("BroadcastDisconnect calls = %d, want 0", gossip.DisconnectCallCount())
	}

	// Должно остаться одно соединение
	if store.CountConnections() != 1 {
		t.Errorf("CountConnections() = %d, want 1", store.CountConnections())
	}

	conns := store.Get(pk)
	if len(conns) != 1 || conns[0] != conn2 {
		t.Error("Get() should return conn2")
	}
}

func TestClientConnectionStore_Unregister_NotFound(t *testing.T) {
	gossip := newMockGossipBroadcaster()
	store := NewClientConnectionStore(gossip)

	pk := testPubkey(1)
	conn := createTestClientConnection(pk)

	// Удаляем незарегистрированное соединение
	if err := store.Unregister(conn); err != nil {
		t.Errorf("Unregister() error = %v, want nil", err)
	}

	// Ничего не должно быть вызвано
	if gossip.DisconnectCallCount() != 0 {
		t.Errorf("BroadcastDisconnect calls = %d, want 0", gossip.DisconnectCallCount())
	}
}

func TestClientConnectionStore_Unregister_Nil(t *testing.T) {
	gossip := newMockGossipBroadcaster()
	store := NewClientConnectionStore(gossip)

	if err := store.Unregister(nil); err != nil {
		t.Errorf("Unregister(nil) error = %v, want nil", err)
	}

	if gossip.DisconnectCallCount() != 0 {
		t.Errorf("BroadcastDisconnect calls = %d, want 0", gossip.DisconnectCallCount())
	}
}

func TestClientConnectionStore_Get_NotFound(t *testing.T) {
	store := NewClientConnectionStore(nil)

	pk := testPubkey(1)
	conns := store.Get(pk)

	if conns != nil {
		t.Errorf("Get() = %v, want nil", conns)
	}
}

func TestClientConnectionStore_Get_Copy(t *testing.T) {
	store := NewClientConnectionStore(nil)

	pk := testPubkey(1)
	conn := createTestClientConnection(pk)
	_ = store.Register(conn)

	// Получаем соединения
	conns1 := store.Get(pk)
	conns2 := store.Get(pk)

	// Модификация одного slice не должна влиять на другой
	conns1[0] = nil

	if conns2[0] == nil {
		t.Error("Get() returns same slice, not copy")
	}
}

func TestClientConnectionStore_Has(t *testing.T) {
	store := NewClientConnectionStore(nil)

	pk := testPubkey(1)
	conn := createTestClientConnection(pk)

	if store.Has(pk) {
		t.Error("Has() = true before register, want false")
	}

	_ = store.Register(conn)

	if !store.Has(pk) {
		t.Error("Has() = false after register, want true")
	}

	_ = store.Unregister(conn)

	if store.Has(pk) {
		t.Error("Has() = true after unregister, want false")
	}
}

func TestClientConnectionStore_MultipleClients(t *testing.T) {
	gossip := newMockGossipBroadcaster()
	store := NewClientConnectionStore(gossip)

	pk1 := testPubkey(1)
	pk2 := testPubkey(2)
	pk3 := testPubkey(3)

	conn1 := createTestClientConnection(pk1)
	conn2a := createTestClientConnection(pk2)
	conn2b := createTestClientConnection(pk2)
	conn3 := createTestClientConnection(pk3)

	_ = store.Register(conn1)
	_ = store.Register(conn2a)
	_ = store.Register(conn2b)
	_ = store.Register(conn3)

	// BroadcastConnect вызван для 3 уникальных pubkey
	if gossip.ConnectCallCount() != 3 {
		t.Errorf("BroadcastConnect calls = %d, want 3", gossip.ConnectCallCount())
	}

	// 3 уникальных клиента
	if store.Count() != 3 {
		t.Errorf("Count() = %d, want 3", store.Count())
	}

	// 4 соединения всего
	if store.CountConnections() != 4 {
		t.Errorf("CountConnections() = %d, want 4", store.CountConnections())
	}
}

func TestClientConnectionStore_Concurrent(t *testing.T) {
	gossip := newMockGossipBroadcaster()
	store := NewClientConnectionStore(gossip)

	var wg sync.WaitGroup
	const numGoroutines = 100
	const numOps = 10

	for i := range numGoroutines {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()

			pk := testPubkey(byte(id % 10)) // 10 уникальных pubkey
			conn := createTestClientConnection(pk)

			for range numOps {
				_ = store.Register(conn)
				_ = store.Get(pk)
				_ = store.Has(pk)
				_ = store.Count()
				_ = store.CountConnections()
				_ = store.Unregister(conn)
			}
		}(i)
	}

	wg.Wait()

	// После всех операций store может быть не пустым из-за race conditions,
	// но главное — без deadlock и panic
}

func TestClientConnectionStore_Close(t *testing.T) {
	store := NewClientConnectionStore(nil)

	pk := testPubkey(1)
	conn := createTestClientConnection(pk)
	_ = store.Register(conn)

	store.Close()

	// После Close store должен быть пустым
	if store.Count() != 0 {
		t.Errorf("Count() after Close() = %d, want 0", store.Count())
	}

	if store.CountConnections() != 0 {
		t.Errorf("CountConnections() after Close() = %d, want 0", store.CountConnections())
	}
}

// Проверяем соответствие интерфейсу
var _ GossipBroadcaster = (*mockGossipBroadcaster)(nil)
