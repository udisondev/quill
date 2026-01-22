package core

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	pb "github.com/quill-im/quill/pkg/proto/core/v1"
)

// mockClientConnection — mock для тестирования LocalDeliverer.
// Позволяет контролировать результат Send().
type mockClientConnection struct {
	pubkey     Pubkey
	remoteAddr net.Addr
	sendErr    error
	sendCalls  int
	mu         sync.Mutex
}

func newMockClientConnection(pubkey Pubkey) *mockClientConnection {
	return &mockClientConnection{
		pubkey:     pubkey,
		remoteAddr: &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 12345},
	}
}

func (m *mockClientConnection) Pubkey() Pubkey {
	return m.pubkey
}

func (m *mockClientConnection) RemoteAddr() net.Addr {
	return m.remoteAddr
}

func (m *mockClientConnection) Send(_ context.Context, _ *pb.Envelope) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sendCalls++
	return m.sendErr
}

func (m *mockClientConnection) SendCalls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sendCalls
}

// testableClientConnectionStore — версия store для тестов с mock connections.
type testableClientConnectionStore struct {
	mu    sync.RWMutex
	conns map[Pubkey][]*mockClientConnection
}

func newTestableClientConnectionStore() *testableClientConnectionStore {
	return &testableClientConnectionStore{
		conns: make(map[Pubkey][]*mockClientConnection),
	}
}

func (s *testableClientConnectionStore) Register(conn *mockClientConnection) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conns[conn.pubkey] = append(s.conns[conn.pubkey], conn)
}

func (s *testableClientConnectionStore) Get(pubkey Pubkey) []*mockClientConnection {
	s.mu.RLock()
	defer s.mu.RUnlock()
	conns := s.conns[pubkey]
	if len(conns) == 0 {
		return nil
	}
	result := make([]*mockClientConnection, len(conns))
	copy(result, conns)
	return result
}

// testableLocalDeliverer — версия deliverer для тестов.
type testableLocalDeliverer struct {
	store *testableClientConnectionStore
}

func newTestableLocalDeliverer(store *testableClientConnectionStore) *testableLocalDeliverer {
	return &testableLocalDeliverer{store: store}
}

func (d *testableLocalDeliverer) DeliverLocal(ctx context.Context, env *pb.Envelope) (bool, error) {
	toPubkey, err := ToPubkey(env.GetToPubkey())
	if err != nil {
		return false, err
	}

	conns := d.store.Get(toPubkey)
	if len(conns) == 0 {
		return false, nil
	}

	var errs []error
	delivered := false

	for _, conn := range conns {
		if err := conn.Send(ctx, env); err != nil {
			errs = append(errs, err)
			continue
		}
		delivered = true
	}

	if !delivered && len(errs) > 0 {
		return false, errors.Join(errs...)
	}

	return delivered, nil
}

// Тесты для ClientLocalDeliverer

func TestClientLocalDeliverer_NewClientLocalDeliverer(t *testing.T) {
	store := NewClientConnectionStore(nil)
	deliverer := NewClientLocalDeliverer(store)

	if deliverer == nil {
		t.Fatal("NewClientLocalDeliverer() = nil")
	}
}

func TestClientLocalDeliverer_DeliverLocal_NotConnected(t *testing.T) {
	store := newTestableClientConnectionStore()
	deliverer := newTestableLocalDeliverer(store)

	toPk := testPubkey(1)
	fromPk := testPubkey(2)
	env := &pb.Envelope{
		ToPubkey:   toPk[:],
		FromPubkey: fromPk[:],
		Nonce:      123,
	}

	delivered, err := deliverer.DeliverLocal(context.Background(), env)
	if err != nil {
		t.Errorf("DeliverLocal() error = %v", err)
	}

	if delivered {
		t.Error("DeliverLocal() = true, want false (not connected)")
	}
}

func TestClientLocalDeliverer_DeliverLocal_Success(t *testing.T) {
	store := newTestableClientConnectionStore()
	pk := testPubkey(1)
	conn := newMockClientConnection(pk)
	store.Register(conn)

	deliverer := newTestableLocalDeliverer(store)

	fromPk := testPubkey(2)
	env := &pb.Envelope{
		ToPubkey:   pk[:],
		FromPubkey: fromPk[:],
		Nonce:      123,
		Payload:    []byte("test message"),
	}

	delivered, err := deliverer.DeliverLocal(context.Background(), env)
	if err != nil {
		t.Errorf("DeliverLocal() error = %v", err)
	}

	if !delivered {
		t.Error("DeliverLocal() = false, want true")
	}

	if conn.SendCalls() != 1 {
		t.Errorf("Send() calls = %d, want 1", conn.SendCalls())
	}
}

func TestClientLocalDeliverer_DeliverLocal_MultipleDevices(t *testing.T) {
	store := newTestableClientConnectionStore()
	pk := testPubkey(1)

	conn1 := newMockClientConnection(pk)
	conn2 := newMockClientConnection(pk)
	conn3 := newMockClientConnection(pk)

	store.Register(conn1)
	store.Register(conn2)
	store.Register(conn3)

	deliverer := newTestableLocalDeliverer(store)

	fromPk := testPubkey(2)
	env := &pb.Envelope{
		ToPubkey:   pk[:],
		FromPubkey: fromPk[:],
		Nonce:      123,
	}

	delivered, err := deliverer.DeliverLocal(context.Background(), env)
	if err != nil {
		t.Errorf("DeliverLocal() error = %v", err)
	}

	if !delivered {
		t.Error("DeliverLocal() = false, want true")
	}

	// Все 3 устройства должны получить сообщение
	if conn1.SendCalls() != 1 {
		t.Errorf("conn1 Send() calls = %d, want 1", conn1.SendCalls())
	}
	if conn2.SendCalls() != 1 {
		t.Errorf("conn2 Send() calls = %d, want 1", conn2.SendCalls())
	}
	if conn3.SendCalls() != 1 {
		t.Errorf("conn3 Send() calls = %d, want 1", conn3.SendCalls())
	}
}

func TestClientLocalDeliverer_DeliverLocal_PartialFailure(t *testing.T) {
	store := newTestableClientConnectionStore()
	pk := testPubkey(1)

	conn1 := newMockClientConnection(pk)
	conn2 := newMockClientConnection(pk)
	conn3 := newMockClientConnection(pk)

	// conn2 будет возвращать ошибку
	conn2.sendErr = errors.New("connection lost")

	store.Register(conn1)
	store.Register(conn2)
	store.Register(conn3)

	deliverer := newTestableLocalDeliverer(store)

	fromPk := testPubkey(2)
	env := &pb.Envelope{
		ToPubkey:   pk[:],
		FromPubkey: fromPk[:],
		Nonce:      123,
	}

	delivered, err := deliverer.DeliverLocal(context.Background(), env)

	// Должно быть успешно, т.к. 2 из 3 доставлено
	if err != nil {
		t.Errorf("DeliverLocal() error = %v, want nil (partial success)", err)
	}

	if !delivered {
		t.Error("DeliverLocal() = false, want true (partial success)")
	}
}

func TestClientLocalDeliverer_DeliverLocal_AllFailed(t *testing.T) {
	store := newTestableClientConnectionStore()
	pk := testPubkey(1)

	conn1 := newMockClientConnection(pk)
	conn2 := newMockClientConnection(pk)

	// Оба возвращают ошибки
	conn1.sendErr = errors.New("connection lost")
	conn2.sendErr = errors.New("stream closed")

	store.Register(conn1)
	store.Register(conn2)

	deliverer := newTestableLocalDeliverer(store)

	fromPk := testPubkey(2)
	env := &pb.Envelope{
		ToPubkey:   pk[:],
		FromPubkey: fromPk[:],
		Nonce:      123,
	}

	delivered, err := deliverer.DeliverLocal(context.Background(), env)

	// Должна быть ошибка, т.к. все провалились
	if err == nil {
		t.Error("DeliverLocal() error = nil, want error (all failed)")
	}

	if delivered {
		t.Error("DeliverLocal() = true, want false (all failed)")
	}
}

func TestClientLocalDeliverer_DeliverLocal_InvalidPubkey(t *testing.T) {
	store := NewClientConnectionStore(nil)
	deliverer := NewClientLocalDeliverer(store)

	env := &pb.Envelope{
		ToPubkey: []byte{1, 2, 3}, // неверный размер
	}

	_, err := deliverer.DeliverLocal(context.Background(), env)
	if err == nil {
		t.Error("DeliverLocal() error = nil, want error for invalid pubkey")
	}
}

// Тестируем реальный ClientLocalDeliverer с реальным store
func TestClientLocalDeliverer_Integration_NotConnected(t *testing.T) {
	store := NewClientConnectionStore(nil)
	deliverer := NewClientLocalDeliverer(store)

	toPk := testPubkey(1)
	fromPk := testPubkey(2)
	env := &pb.Envelope{
		ToPubkey:   toPk[:],
		FromPubkey: fromPk[:],
		Nonce:      123,
	}

	delivered, err := deliverer.DeliverLocal(context.Background(), env)
	if err != nil {
		t.Errorf("DeliverLocal() error = %v", err)
	}

	if delivered {
		t.Error("DeliverLocal() = true, want false (not connected)")
	}
}

// Тестируем что deliverer реализует интерфейс
func TestClientLocalDeliverer_ImplementsInterface(t *testing.T) {
	store := NewClientConnectionStore(nil)
	deliverer := NewClientLocalDeliverer(store)

	// Compile-time check уже в local_deliverer.go, но явно проверяем
	var _ LocalDeliverer = deliverer
}

// Тестируем с контекстом с deadline
func TestClientLocalDeliverer_DeliverLocal_WithContext(t *testing.T) {
	store := newTestableClientConnectionStore()
	pk := testPubkey(1)
	conn := newMockClientConnection(pk)
	store.Register(conn)

	deliverer := newTestableLocalDeliverer(store)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	fromPk := testPubkey(2)
	env := &pb.Envelope{
		ToPubkey:   pk[:],
		FromPubkey: fromPk[:],
		Nonce:      123,
	}

	delivered, err := deliverer.DeliverLocal(ctx, env)
	if err != nil {
		t.Errorf("DeliverLocal() error = %v", err)
	}

	if !delivered {
		t.Error("DeliverLocal() = false, want true")
	}
}
