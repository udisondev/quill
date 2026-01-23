//go:build integration

// Package e2e содержит end-to-end тесты для Quill.
package e2e

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/core/routing"
	"github.com/quill-im/quill/pkg/core/store"
)

// ============================================================================
// Test infrastructure for E2E tests
// ============================================================================

// mockClientConnection эмулирует клиентское соединение для тестов.
type mockClientConnection struct {
	pubkey   store.Pubkey
	incoming chan *pb.Envelope
	closed   atomic.Bool
}

func newMockClientConnection(pubkey store.Pubkey) *mockClientConnection {
	return &mockClientConnection{
		pubkey:   pubkey,
		incoming: make(chan *pb.Envelope, 100),
	}
}

func (c *mockClientConnection) Send(ctx context.Context, env *pb.Envelope) error {
	if c.closed.Load() {
		return nil
	}
	select {
	case c.incoming <- env:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *mockClientConnection) Receive(ctx context.Context) (*pb.Envelope, error) {
	select {
	case env := <-c.incoming:
		return env, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *mockClientConnection) Close() error {
	c.closed.Store(true)
	return nil
}

// mockLocalDeliverer реализует LocalDeliverer для тестов.
type mockLocalDeliverer struct {
	mu      sync.RWMutex
	clients map[store.Pubkey]*mockClientConnection
}

func newMockLocalDeliverer() *mockLocalDeliverer {
	return &mockLocalDeliverer{
		clients: make(map[store.Pubkey]*mockClientConnection),
	}
}

func (d *mockLocalDeliverer) Register(client *mockClientConnection) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.clients[client.pubkey] = client
}

func (d *mockLocalDeliverer) Unregister(pubkey store.Pubkey) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.clients, pubkey)
}

func (d *mockLocalDeliverer) DeliverLocal(ctx context.Context, env *pb.Envelope) (bool, error) {
	toPubkey, err := store.ToPubkey(env.GetToPubkey())
	if err != nil {
		return false, err
	}

	d.mu.RLock()
	client, exists := d.clients[toPubkey]
	d.mu.RUnlock()

	if !exists {
		return false, nil
	}

	if err := client.Send(ctx, env); err != nil {
		return false, err
	}

	return true, nil
}

// mockNodeSender связывает роутеры напрямую для тестов.
type mockNodeSender struct {
	mu      sync.RWMutex
	routers map[string]*routing.Router
}

func newMockNodeSender() *mockNodeSender {
	return &mockNodeSender{
		routers: make(map[string]*routing.Router),
	}
}

func (s *mockNodeSender) RegisterRouter(nodeID string, router *routing.Router) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routers[nodeID] = router
}

func (s *mockNodeSender) SendToNode(ctx context.Context, nodeEnv *pb.NodeEnvelope) (*pb.NodeEnvelopeResponse, error) {
	targetNodeID := nodeEnv.GetTargetNodeId()

	s.mu.RLock()
	router, exists := s.routers[targetNodeID]
	s.mu.RUnlock()

	if !exists {
		return &pb.NodeEnvelopeResponse{
			Delivered:    false,
			Error:        pb.DeliveryError_DELIVERY_ERROR_RECIPIENT_NOT_FOUND,
			ErrorMessage: "node not found",
		}, nil
	}

	// Напрямую вызываем HandleNodeEnvelope на целевом роутере
	return router.HandleNodeEnvelope(ctx, nodeEnv), nil
}

// testNode представляет тестовую ноду.
type testNode struct {
	id        string
	connMap   *store.ConnMap
	deliverer *mockLocalDeliverer
	router    *routing.Router
}

func newTestNode(id string, connMap *store.ConnMap, sender routing.NodeSender) *testNode {
	deliverer := newMockLocalDeliverer()

	router := routing.NewRouter(
		routing.RouterConfig{NodeID: id},
		connMap,
		sender,
		deliverer,
	)

	return &testNode{
		id:        id,
		connMap:   connMap,
		deliverer: deliverer,
		router:    router,
	}
}

// ============================================================================
// E2E Test: Two Nodes - Cross-Node Delivery (bd-1uu)
// ============================================================================

func TestE2E_TwoNodes_CrossNodeDelivery(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping E2E test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Генерируем ключи для двух клиентов
	_, clientAPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client A key: %v", err)
	}
	clientAPubkey, err := store.ToPubkey(clientAPriv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("convert client A pubkey: %v", err)
	}

	_, clientBPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client B key: %v", err)
	}
	clientBPubkey, err := store.ToPubkey(clientBPriv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("convert client B pubkey: %v", err)
	}

	// Создаём shared ConnMap (эмуляция gossip sync)
	connMap := store.NewConnMap()

	// Создаём mock NodeSender
	nodeSender := newMockNodeSender()

	// Создаём две ноды
	node1 := newTestNode("node-1", connMap, nodeSender)
	node2 := newTestNode("node-2", connMap, nodeSender)

	// Регистрируем роутеры в NodeSender
	nodeSender.RegisterRouter("node-1", node1.router)
	nodeSender.RegisterRouter("node-2", node2.router)

	// Создаём mock клиентов
	clientA := newMockClientConnection(clientAPubkey)
	clientB := newMockClientConnection(clientBPubkey)

	// Регистрируем клиента A на ноде 1
	node1.deliverer.Register(clientA)
	connMap.Add(clientAPubkey, "node-1")

	// Регистрируем клиента B на ноде 2
	node2.deliverer.Register(clientB)
	connMap.Add(clientBPubkey, "node-2")

	// Проверяем что ConnMap корректен
	if !connMap.HasOnNode(clientAPubkey, "node-1") {
		t.Fatal("client A should be on node-1")
	}
	if !connMap.HasOnNode(clientBPubkey, "node-2") {
		t.Fatal("client B should be on node-2")
	}

	// Клиент A отправляет сообщение клиенту B
	testPayload := []byte("Hello from A to B!")
	testNonce := uint64(12345)

	env := &pb.Envelope{
		ToPubkey:   clientBPubkey[:],
		FromPubkey: clientAPubkey[:], // В реальности заполняется сервером
		Nonce:      testNonce,
		Payload:    testPayload,
	}

	// Роутим через ноду 1 (где подключён клиент A)
	result, err := node1.router.Route(ctx, env)
	if err != nil {
		t.Fatalf("route message: %v", err)
	}

	// Проверяем результат роутинга
	if result.DeliveredLocally {
		t.Error("should not be delivered locally on node-1")
	}
	if len(result.SentToNodes) != 1 || result.SentToNodes[0] != "node-2" {
		t.Errorf("expected sent to node-2, got: %v", result.SentToNodes)
	}
	if len(result.Errors) > 0 {
		t.Errorf("unexpected errors: %v", result.Errors)
	}

	// Проверяем что клиент B получил сообщение
	select {
	case received := <-clientB.incoming:
		if string(received.GetPayload()) != string(testPayload) {
			t.Errorf("payload mismatch: got %q, want %q", received.GetPayload(), testPayload)
		}
		if received.GetNonce() != testNonce {
			t.Errorf("nonce mismatch: got %d, want %d", received.GetNonce(), testNonce)
		}
		// Проверяем from_pubkey
		fromPubkey, err := store.ToPubkey(received.GetFromPubkey())
		if err != nil {
			t.Errorf("invalid from_pubkey: %v", err)
		} else if fromPubkey != clientAPubkey {
			t.Errorf("from_pubkey mismatch: got %s, want %s", fromPubkey, clientAPubkey)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for message on client B")
	}

	t.Log("Cross-node delivery: client A (node-1) -> client B (node-2) - SUCCESS")
}

func TestE2E_TwoNodes_BidirectionalDelivery(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping E2E test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Генерируем ключи
	_, clientAPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client A key: %v", err)
	}
	clientAPubkey, err := store.ToPubkey(clientAPriv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("convert client A pubkey: %v", err)
	}

	_, clientBPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client B key: %v", err)
	}
	clientBPubkey, err := store.ToPubkey(clientBPriv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("convert client B pubkey: %v", err)
	}

	// Создаём инфраструктуру
	connMap := store.NewConnMap()
	nodeSender := newMockNodeSender()

	node1 := newTestNode("node-1", connMap, nodeSender)
	node2 := newTestNode("node-2", connMap, nodeSender)

	nodeSender.RegisterRouter("node-1", node1.router)
	nodeSender.RegisterRouter("node-2", node2.router)

	clientA := newMockClientConnection(clientAPubkey)
	clientB := newMockClientConnection(clientBPubkey)

	node1.deliverer.Register(clientA)
	connMap.Add(clientAPubkey, "node-1")

	node2.deliverer.Register(clientB)
	connMap.Add(clientBPubkey, "node-2")

	// Тест 1: A -> B
	envAtoB := &pb.Envelope{
		ToPubkey:   clientBPubkey[:],
		FromPubkey: clientAPubkey[:],
		Nonce:      1,
		Payload:    []byte("Message from A to B"),
	}

	if _, err := node1.router.Route(ctx, envAtoB); err != nil {
		t.Fatalf("route A->B: %v", err)
	}

	select {
	case received := <-clientB.incoming:
		if received.GetNonce() != 1 {
			t.Errorf("A->B: nonce mismatch: got %d, want 1", received.GetNonce())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for A->B message")
	}

	// Тест 2: B -> A
	envBtoA := &pb.Envelope{
		ToPubkey:   clientAPubkey[:],
		FromPubkey: clientBPubkey[:],
		Nonce:      2,
		Payload:    []byte("Message from B to A"),
	}

	if _, err := node2.router.Route(ctx, envBtoA); err != nil {
		t.Fatalf("route B->A: %v", err)
	}

	select {
	case received := <-clientA.incoming:
		if received.GetNonce() != 2 {
			t.Errorf("B->A: nonce mismatch: got %d, want 2", received.GetNonce())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for B->A message")
	}

	t.Log("Bidirectional delivery: A<->B across nodes - SUCCESS")
}

func TestE2E_TwoNodes_LocalDeliveryPreferred(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping E2E test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Генерируем ключи
	_, clientAPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client A key: %v", err)
	}
	clientAPubkey, err := store.ToPubkey(clientAPriv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("convert client A pubkey: %v", err)
	}

	_, clientBPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client B key: %v", err)
	}
	clientBPubkey, err := store.ToPubkey(clientBPriv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("convert client B pubkey: %v", err)
	}

	// Создаём инфраструктуру
	connMap := store.NewConnMap()
	nodeSender := newMockNodeSender()

	node1 := newTestNode("node-1", connMap, nodeSender)
	node2 := newTestNode("node-2", connMap, nodeSender)

	nodeSender.RegisterRouter("node-1", node1.router)
	nodeSender.RegisterRouter("node-2", node2.router)

	clientA := newMockClientConnection(clientAPubkey)
	clientB := newMockClientConnection(clientBPubkey)

	// Оба клиента на одной ноде (node-1)
	node1.deliverer.Register(clientA)
	node1.deliverer.Register(clientB)
	connMap.Add(clientAPubkey, "node-1")
	connMap.Add(clientBPubkey, "node-1")

	// A -> B (локальная доставка)
	env := &pb.Envelope{
		ToPubkey:   clientBPubkey[:],
		FromPubkey: clientAPubkey[:],
		Nonce:      1,
		Payload:    []byte("Local message"),
	}

	result, err := node1.router.Route(ctx, env)
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	// Должна быть локальная доставка, не через другую ноду
	if !result.DeliveredLocally {
		t.Error("expected local delivery")
	}
	if len(result.SentToNodes) > 0 {
		t.Errorf("should not send to other nodes, got: %v", result.SentToNodes)
	}

	// Проверяем получение
	select {
	case received := <-clientB.incoming:
		if received.GetNonce() != 1 {
			t.Errorf("nonce mismatch: got %d, want 1", received.GetNonce())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for local message")
	}

	t.Log("Local delivery preferred over cross-node - SUCCESS")
}

func TestE2E_TwoNodes_MultipleDevices(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping E2E test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Генерируем ключи
	_, clientAPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client A key: %v", err)
	}
	clientAPubkey, err := store.ToPubkey(clientAPriv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("convert client A pubkey: %v", err)
	}

	_, clientBPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client B key: %v", err)
	}
	clientBPubkey, err := store.ToPubkey(clientBPriv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("convert client B pubkey: %v", err)
	}

	// Создаём инфраструктуру
	connMap := store.NewConnMap()
	nodeSender := newMockNodeSender()

	node1 := newTestNode("node-1", connMap, nodeSender)
	node2 := newTestNode("node-2", connMap, nodeSender)

	nodeSender.RegisterRouter("node-1", node1.router)
	nodeSender.RegisterRouter("node-2", node2.router)

	clientA := newMockClientConnection(clientAPubkey)

	// Клиент B подключён к обеим нодам (два устройства)
	clientBDevice1 := newMockClientConnection(clientBPubkey)
	clientBDevice2 := newMockClientConnection(clientBPubkey)

	node1.deliverer.Register(clientA)
	connMap.Add(clientAPubkey, "node-1")

	// B на node-1 (device 1)
	node1.deliverer.Register(clientBDevice1)
	connMap.Add(clientBPubkey, "node-1")

	// B на node-2 (device 2)
	node2.deliverer.Register(clientBDevice2)
	connMap.Add(clientBPubkey, "node-2")

	// A -> B (должен доставить на оба устройства)
	env := &pb.Envelope{
		ToPubkey:   clientBPubkey[:],
		FromPubkey: clientAPubkey[:],
		Nonce:      1,
		Payload:    []byte("Message to multiple devices"),
	}

	result, err := node1.router.Route(ctx, env)
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	// Должна быть и локальная доставка (device1), и отправка на node-2 (device2)
	if !result.DeliveredLocally {
		t.Error("expected local delivery to device 1")
	}
	if len(result.SentToNodes) != 1 || result.SentToNodes[0] != "node-2" {
		t.Errorf("expected send to node-2, got: %v", result.SentToNodes)
	}

	// Проверяем получение на device 1 (локальное)
	select {
	case received := <-clientBDevice1.incoming:
		if received.GetNonce() != 1 {
			t.Errorf("device1: nonce mismatch: got %d, want 1", received.GetNonce())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for message on device 1")
	}

	// Проверяем получение на device 2 (через node-2)
	select {
	case received := <-clientBDevice2.incoming:
		if received.GetNonce() != 1 {
			t.Errorf("device2: nonce mismatch: got %d, want 1", received.GetNonce())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for message on device 2")
	}

	t.Log("Multi-device delivery across nodes - SUCCESS")
}

func TestE2E_TwoNodes_RecipientNotFound(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping E2E test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Генерируем ключи
	_, clientAPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client A key: %v", err)
	}
	clientAPubkey, err := store.ToPubkey(clientAPriv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("convert client A pubkey: %v", err)
	}

	// Несуществующий получатель
	_, unknownPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate unknown key: %v", err)
	}
	unknownPubkey, err := store.ToPubkey(unknownPriv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("convert unknown pubkey: %v", err)
	}

	// Создаём инфраструктуру
	connMap := store.NewConnMap()
	nodeSender := newMockNodeSender()

	node1 := newTestNode("node-1", connMap, nodeSender)

	nodeSender.RegisterRouter("node-1", node1.router)

	clientA := newMockClientConnection(clientAPubkey)
	node1.deliverer.Register(clientA)
	connMap.Add(clientAPubkey, "node-1")

	// A -> unknown (должен вернуть ошибку)
	env := &pb.Envelope{
		ToPubkey:   unknownPubkey[:],
		FromPubkey: clientAPubkey[:],
		Nonce:      1,
		Payload:    []byte("Message to unknown"),
	}

	_, err = node1.router.Route(ctx, env)
	if err == nil {
		t.Fatal("expected error for unknown recipient")
	}

	if err != routing.ErrRecipientNotFound {
		t.Errorf("expected ErrRecipientNotFound, got: %v", err)
	}

	t.Log("Recipient not found error handling - SUCCESS")
}
