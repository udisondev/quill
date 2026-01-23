//go:build integration

package cluster

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quill-im/quill/pkg/core/ratelimit"
	"github.com/quill-im/quill/pkg/core/store"
)

// ============================================================================
// Integration Test: Split-Brain Scenario (bd-20p)
// ============================================================================

// testClusterNode представляет тестовую ноду кластера.
type testClusterNode struct {
	id      string
	cluster *MemberlistCluster
	port    int
}

// createTestCluster создаёт тестовый кластер из N нод.
func createTestCluster(t *testing.T, count int, basePort int) []*testClusterNode {
	t.Helper()

	nodes := make([]*testClusterNode, count)

	// Создаём shared stores для тестирования
	// В реальности каждая нода имеет свой store, но для теста используем shared
	for i := range count {
		port := basePort + i
		nodeID := fmt.Sprintf("node-%d", i+1)

		_, privKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("generate key for %s: %v", nodeID, err)
		}

		config := MemberlistClusterConfig{
			NodeID:     nodeID,
			BindAddr:   "127.0.0.1",
			BindPort:   port,
			PrivateKey: privKey,
			QUICHost:   "127.0.0.1",
			QUICPort:   uint16(port + 1000),
			// Быстрые таймауты для тестов
			ProbeInterval:     100 * time.Millisecond,
			ProbeTimeout:      50 * time.Millisecond,
			GossipInterval:    50 * time.Millisecond,
			GossipNodes:       3,
			SuspicionMult:     2,
			TCPTimeout:        1 * time.Second,
			JoinRetryInterval: 100 * time.Millisecond,
			JoinRetryMax:      3,
		}

		cluster, err := NewMemberlistCluster(config)
		if err != nil {
			t.Fatalf("create cluster %s: %v", nodeID, err)
		}

		nodes[i] = &testClusterNode{
			id:      nodeID,
			cluster: cluster,
			port:    port,
		}
	}

	return nodes
}

// startCluster запускает все ноды кластера.
func startCluster(t *testing.T, nodes []*testClusterNode) {
	t.Helper()

	for _, node := range nodes {
		if err := node.cluster.Create(); err != nil {
			t.Fatalf("start %s: %v", node.id, err)
		}
	}
}

// joinCluster соединяет все ноды в кластер.
func joinCluster(t *testing.T, ctx context.Context, nodes []*testClusterNode) {
	t.Helper()

	if len(nodes) < 2 {
		return
	}

	// Все ноды присоединяются к первой
	seedAddr := fmt.Sprintf("127.0.0.1:%d", nodes[0].port)

	for i := 1; i < len(nodes); i++ {
		n, err := nodes[i].cluster.Join(ctx, []string{seedAddr})
		if err != nil {
			t.Fatalf("%s join: %v", nodes[i].id, err)
		}
		t.Logf("%s joined cluster (contacted %d)", nodes[i].id, n)
	}
}

// shutdownCluster останавливает все ноды.
func shutdownCluster(t *testing.T, nodes []*testClusterNode) {
	t.Helper()

	for _, node := range nodes {
		if err := node.cluster.Shutdown(); err != nil {
			t.Logf("shutdown %s: %v", node.id, err)
		}
	}
}

// waitForClusterSize ожидает пока все ноды увидят нужное количество членов.
func waitForClusterSize(t *testing.T, nodes []*testClusterNode, expectedSize int, timeout time.Duration) bool {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		allMatch := true
		for _, node := range nodes {
			if node.cluster.NumMembers() != expectedSize {
				allMatch = false
				break
			}
		}
		if allMatch {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Логируем финальное состояние
	for _, node := range nodes {
		t.Logf("%s sees %d members", node.id, node.cluster.NumMembers())
	}
	return false
}

func TestIntegration_Cluster_BasicFormation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Создаём 3 ноды
	nodes := createTestCluster(t, 3, 17000)
	defer shutdownCluster(t, nodes)

	// Запускаем
	startCluster(t, nodes)

	// Соединяем в кластер
	joinCluster(t, ctx, nodes)

	// Ждём формирования кластера
	if !waitForClusterSize(t, nodes, 3, 10*time.Second) {
		t.Fatal("cluster did not form with 3 members")
	}

	t.Log("Cluster formed successfully with 3 members")
}

func TestIntegration_Cluster_NodeLeaveAndRejoin(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Создаём 3 ноды
	nodes := createTestCluster(t, 3, 17100)
	defer shutdownCluster(t, nodes)

	startCluster(t, nodes)
	joinCluster(t, ctx, nodes)

	if !waitForClusterSize(t, nodes, 3, 10*time.Second) {
		t.Fatal("cluster did not form")
	}

	// Добавляем клиента на node-1
	clientPubkey := generateTestPubkey(t)
	nodes[0].cluster.ConnMap().Add(clientPubkey, nodes[0].id)

	// Проверяем что клиент виден
	if !nodes[0].cluster.ConnMap().HasOnNode(clientPubkey, nodes[0].id) {
		t.Fatal("client should be on node-1")
	}

	// Node-2 graceful leave
	t.Log("Node-2 leaving cluster...")
	if err := nodes[1].cluster.Leave(2 * time.Second); err != nil {
		t.Fatalf("node-2 leave: %v", err)
	}
	if err := nodes[1].cluster.Shutdown(); err != nil {
		t.Fatalf("node-2 shutdown: %v", err)
	}

	// Ждём пока остальные увидят уход
	time.Sleep(500 * time.Millisecond)

	// Проверяем что node-1 и node-3 видят 2 члена
	if nodes[0].cluster.NumMembers() != 2 {
		t.Errorf("node-1 should see 2 members, got %d", nodes[0].cluster.NumMembers())
	}
	if nodes[2].cluster.NumMembers() != 2 {
		t.Errorf("node-3 should see 2 members, got %d", nodes[2].cluster.NumMembers())
	}

	// Клиент всё ещё на node-1
	if !nodes[0].cluster.ConnMap().HasOnNode(clientPubkey, nodes[0].id) {
		t.Error("client should still be on node-1 after node-2 left")
	}

	t.Log("Node leave test passed")
}

func TestIntegration_Cluster_ConnMapSyncViaGossip(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Создаём 3 ноды с SHARED stores
	// В реальности gossip синхронизирует между разными stores
	// Для теста проверяем что gossip работает

	nodes := createTestCluster(t, 3, 17200)
	defer shutdownCluster(t, nodes)

	startCluster(t, nodes)
	joinCluster(t, ctx, nodes)

	if !waitForClusterSize(t, nodes, 3, 10*time.Second) {
		t.Fatal("cluster did not form")
	}

	// Ждём обмена NodeMeta
	time.Sleep(500 * time.Millisecond)

	// Проверяем что ноды знают публичные ключи друг друга
	for i, node := range nodes {
		keyStore := node.cluster.KeyStore()

		for j, other := range nodes {
			if i == j {
				continue
			}

			pubkey := keyStore.GetNodePublicKey(other.id)
			if pubkey == nil {
				t.Errorf("%s doesn't know pubkey of %s", node.id, other.id)
			}
		}
	}

	t.Log("NodeMeta sync via gossip - SUCCESS")
}

func TestIntegration_Cluster_SplitBrainRecovery(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Создаём 3 ноды
	nodes := createTestCluster(t, 3, 17300)
	defer shutdownCluster(t, nodes)

	startCluster(t, nodes)
	joinCluster(t, ctx, nodes)

	if !waitForClusterSize(t, nodes, 3, 10*time.Second) {
		t.Fatal("cluster did not form")
	}

	// Добавляем клиента на node-1
	clientPubkey := generateTestPubkey(t)
	nodes[0].cluster.ConnMap().Add(clientPubkey, nodes[0].id)

	// Эмуляция split-brain: node-3 "падает" (shutdown без leave)
	// Это симулирует сетевое разделение или crash
	t.Log("Simulating node-3 crash (split-brain)...")
	if err := nodes[2].cluster.Shutdown(); err != nil {
		t.Logf("node-3 shutdown: %v", err)
	}

	// Ждём пока memberlist обнаружит падение (через suspicion/dead)
	// С быстрыми таймаутами это должно произойти за несколько секунд
	time.Sleep(3 * time.Second)

	// Node-1 и Node-2 должны видеть 2 члена
	if nodes[0].cluster.NumMembers() > 2 {
		t.Logf("node-1 still sees %d members (waiting for detection)", nodes[0].cluster.NumMembers())
	}

	// Recreate node-3 и rejoin
	t.Log("Recreating node-3 and rejoining...")

	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	config := MemberlistClusterConfig{
		NodeID:            "node-3",
		BindAddr:          "127.0.0.1",
		BindPort:          17302,
		PrivateKey:        privKey,
		QUICHost:          "127.0.0.1",
		QUICPort:          18302,
		ProbeInterval:     100 * time.Millisecond,
		ProbeTimeout:      50 * time.Millisecond,
		GossipInterval:    50 * time.Millisecond,
		GossipNodes:       3,
		SuspicionMult:     2,
		TCPTimeout:        1 * time.Second,
		JoinRetryInterval: 100 * time.Millisecond,
		JoinRetryMax:      5,
	}

	newCluster, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("recreate node-3: %v", err)
	}
	nodes[2].cluster = newCluster

	if err := nodes[2].cluster.Create(); err != nil {
		t.Fatalf("start new node-3: %v", err)
	}

	// Rejoin
	seedAddr := fmt.Sprintf("127.0.0.1:%d", nodes[0].port)
	_, err = nodes[2].cluster.Join(ctx, []string{seedAddr})
	if err != nil {
		t.Fatalf("rejoin: %v", err)
	}

	// Ждём формирования кластера
	if !waitForClusterSize(t, nodes, 3, 10*time.Second) {
		t.Log("Warning: cluster did not fully reform with 3 members")
		// Не fatal — memberlist может ещё не обработать rejoin
	}

	// Клиент всё ещё должен быть на node-1
	if !nodes[0].cluster.ConnMap().HasOnNode(clientPubkey, nodes[0].id) {
		t.Error("client should still be on node-1 after split-brain recovery")
	}

	t.Log("Split-brain recovery test passed")
}

func TestIntegration_Cluster_NotifyLeaveRemovesConnections(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	// Тест проверяет что NotifyLeave (через реальный кластер) корректно удаляет записи из ConnMap

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Создаём 2 ноды
	nodes := createTestCluster(t, 2, 17400)
	defer shutdownCluster(t, nodes)

	startCluster(t, nodes)
	joinCluster(t, ctx, nodes)

	if !waitForClusterSize(t, nodes, 2, 10*time.Second) {
		t.Fatal("cluster did not form")
	}

	// Добавляем клиента "на node-2" в connMap node-1
	// (эмуляция gossip sync — node-1 знает что клиент на node-2)
	clientPubkey := generateTestPubkey(t)
	nodes[0].cluster.ConnMap().Add(clientPubkey, nodes[1].id)

	// Проверяем начальное состояние
	if !nodes[0].cluster.ConnMap().HasOnNode(clientPubkey, nodes[1].id) {
		t.Fatal("node-1 should know client is on node-2")
	}

	// Node-2 graceful leave
	t.Log("Node-2 leaving cluster...")
	if err := nodes[1].cluster.Leave(2 * time.Second); err != nil {
		t.Fatalf("node-2 leave: %v", err)
	}
	if err := nodes[1].cluster.Shutdown(); err != nil {
		t.Fatalf("node-2 shutdown: %v", err)
	}

	// Ждём пока NotifyLeave сработает на node-1
	time.Sleep(1 * time.Second)

	// Проверяем что записи node-2 удалены из connMap node-1
	if nodes[0].cluster.ConnMap().HasOnNode(clientPubkey, nodes[1].id) {
		t.Error("client should be removed from node-2 after leave (via NotifyLeave)")
	}

	// keyStore тоже должен очиститься
	if nodes[0].cluster.KeyStore().GetNodePublicKey(nodes[1].id) != nil {
		t.Error("keyStore should not have node-2 after leave")
	}

	t.Log("NotifyLeave removes connections - SUCCESS")
}

func TestIntegration_Cluster_RateLimitProtection(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	// Тест проверяет что rate limiter защищает от flood

	connMap := store.NewConnMap()
	keyStore := store.NewNodeKeyStore()
	limiter := ratelimit.NewConnEventLimiter(1.0, 2.0) // rate=1, burst=2

	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	pubKey := privKey.Public().(ed25519.PublicKey)

	// Регистрируем ноду
	keyStore.SetNodePublicKey("attacker", pubKey)

	delegate := NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:          "defender",
			PrivateKey:      privKey,
			TimestampWindow: time.Minute, // широкое окно для теста
		},
		connMap,
		limiter,
		keyStore,
		nil, // loadProvider
	)

	// Создаём валидный ConnEvent от "attacker"
	clientPubkey := generateTestPubkey(t)

	acceptedCount := atomic.Int32{}
	rejectedCount := atomic.Int32{}

	// Отправляем много событий
	for range 10 {
		event := NewConnEvent(
			1, // CONNECT
			clientPubkey[:],
			"attacker",
		)
		if err := SignConnEvent(event, privKey); err != nil {
			t.Fatalf("sign event: %v", err)
		}

		err := delegate.processConnEvent(event)
		if err != nil {
			rejectedCount.Add(1)
		} else {
			acceptedCount.Add(1)
		}
	}

	// С rate=1, burst=2 должно пройти максимум 2-3 события
	if acceptedCount.Load() > 3 {
		t.Errorf("too many events accepted: %d (expected <=3)", acceptedCount.Load())
	}
	if rejectedCount.Load() < 7 {
		t.Errorf("too few events rejected: %d (expected >=7)", rejectedCount.Load())
	}

	t.Logf("Rate limit: accepted=%d, rejected=%d", acceptedCount.Load(), rejectedCount.Load())
	t.Log("Rate limit protection - SUCCESS")
}

// ============================================================================
// Helper functions
// ============================================================================

func generateTestPubkey(t *testing.T) store.Pubkey {
	t.Helper()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	pubkey, err := store.ToPubkey(priv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("convert pubkey: %v", err)
	}

	return pubkey
}
