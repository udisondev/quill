package core

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/hashicorp/memberlist"
)

func generateClusterKeyPair() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(rand.Reader)
}

func newTestClusterConfig(t *testing.T, nodeID string, port int) MemberlistClusterConfig {
	t.Helper()

	_, priv, err := generateClusterKeyPair()
	if err != nil {
		t.Fatalf("generate key pair: %v", err)
	}

	return MemberlistClusterConfig{
		NodeID:            nodeID,
		BindAddr:          "127.0.0.1",
		BindPort:          port,
		QUICHost:          "127.0.0.1",
		QUICPort:          uint16(port + 1000),
		PrivateKey:        priv,
		JoinRetryInterval: 100 * time.Millisecond,
		JoinRetryMax:      2,
		ProbeInterval:     100 * time.Millisecond,
		GossipInterval:    50 * time.Millisecond,
	}
}

// waitForCondition ждёт выполнения условия с polling вместо time.Sleep.
// Возвращает true если условие выполнилось до таймаута, false иначе.
func waitForCondition(t *testing.T, timeout time.Duration, condition func() bool) bool {
	t.Helper()

	deadline := time.Now().Add(timeout)
	interval := 10 * time.Millisecond

	for time.Now().Before(deadline) {
		if condition() {
			return true
		}
		time.Sleep(interval)
	}
	return false
}

func TestNewMemberlistCluster_ValidConfig(t *testing.T) {
	config := newTestClusterConfig(t, "node-1", 17946)

	mc, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("NewMemberlistCluster() error: %v", err)
	}

	if mc == nil {
		t.Fatal("NewMemberlistCluster() returned nil")
	}

	if mc.NodeID() != "node-1" {
		t.Errorf("NodeID() = %q, want %q", mc.NodeID(), "node-1")
	}

	if mc.IsRunning() {
		t.Error("IsRunning() should be false before Create()")
	}
}

func TestNewMemberlistCluster_InvalidConfig(t *testing.T) {
	tests := []struct {
		name    string
		modify  func(*MemberlistClusterConfig)
		wantErr error
	}{
		{
			name: "empty node ID",
			modify: func(c *MemberlistClusterConfig) {
				c.NodeID = ""
			},
			wantErr: ErrEmptyNodeID,
		},
		{
			name: "empty bind address",
			modify: func(c *MemberlistClusterConfig) {
				c.BindAddr = ""
			},
			wantErr: ErrEmptyBindAddr,
		},
		{
			name: "invalid bind port zero",
			modify: func(c *MemberlistClusterConfig) {
				c.BindPort = 0
			},
			wantErr: ErrInvalidBindPort,
		},
		{
			name: "invalid bind port negative",
			modify: func(c *MemberlistClusterConfig) {
				c.BindPort = -1
			},
			wantErr: ErrInvalidBindPort,
		},
		{
			name: "nil private key",
			modify: func(c *MemberlistClusterConfig) {
				c.PrivateKey = nil
			},
			wantErr: ErrNilPrivateKey,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := newTestClusterConfig(t, "node-1", 17947)
			tt.modify(&config)

			_, err := NewMemberlistCluster(config)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("NewMemberlistCluster() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestMemberlistCluster_CreateAndShutdown(t *testing.T) {
	config := newTestClusterConfig(t, "node-create", 17948)

	mc, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("NewMemberlistCluster() error: %v", err)
	}

	// Create cluster
	if err := mc.Create(); err != nil {
		t.Fatalf("Create() error: %v", err)
	}

	if !mc.IsRunning() {
		t.Error("IsRunning() should be true after Create()")
	}

	if mc.NumMembers() != 1 {
		t.Errorf("NumMembers() = %d, want 1", mc.NumMembers())
	}

	localNode := mc.LocalNode()
	if localNode == nil {
		t.Error("LocalNode() should not be nil")
	}

	if localNode != nil && localNode.Name != "node-create" {
		t.Errorf("LocalNode().Name = %q, want %q", localNode.Name, "node-create")
	}

	// Shutdown
	if err := mc.Shutdown(); err != nil {
		t.Fatalf("Shutdown() error: %v", err)
	}

	if mc.IsRunning() {
		t.Error("IsRunning() should be false after Shutdown()")
	}
}

func TestMemberlistCluster_CreateTwice(t *testing.T) {
	config := newTestClusterConfig(t, "node-twice", 17949)

	mc, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("NewMemberlistCluster() error: %v", err)
	}

	if err := mc.Create(); err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	defer func() {
		if err := mc.Shutdown(); err != nil {
			t.Logf("Shutdown() error: %v", err)
		}
	}()

	// Попытка создать второй раз
	err = mc.Create()
	if err != ErrClusterAlreadyStarted {
		t.Errorf("Create() second time error = %v, want %v", err, ErrClusterAlreadyStarted)
	}
}

func TestMemberlistCluster_JoinWithoutCreate(t *testing.T) {
	config := newTestClusterConfig(t, "node-no-create", 17950)

	mc, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("NewMemberlistCluster() error: %v", err)
	}

	ctx := context.Background()
	_, err = mc.Join(ctx, []string{"127.0.0.1:17951"})
	if err != ErrClusterNotStarted {
		t.Errorf("Join() error = %v, want %v", err, ErrClusterNotStarted)
	}
}

func TestMemberlistCluster_JoinNoSeeds(t *testing.T) {
	config := newTestClusterConfig(t, "node-no-seeds", 17952)

	mc, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("NewMemberlistCluster() error: %v", err)
	}

	if err := mc.Create(); err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	defer func() {
		if err := mc.Shutdown(); err != nil {
			t.Logf("Shutdown() error: %v", err)
		}
	}()

	ctx := context.Background()
	_, err = mc.Join(ctx, []string{})
	if err != ErrNoSeedNodes {
		t.Errorf("Join() error = %v, want %v", err, ErrNoSeedNodes)
	}

	_, err = mc.Join(ctx, nil)
	if err != ErrNoSeedNodes {
		t.Errorf("Join() with nil error = %v, want %v", err, ErrNoSeedNodes)
	}
}

func TestMemberlistCluster_JoinSelfFiltered(t *testing.T) {
	config := newTestClusterConfig(t, "node-self", 17953)

	mc, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("NewMemberlistCluster() error: %v", err)
	}

	if err := mc.Create(); err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	defer func() {
		if err := mc.Shutdown(); err != nil {
			t.Logf("Shutdown() error: %v", err)
		}
	}()

	ctx := context.Background()
	// Передаём свой адрес как seed — должен быть отфильтрован
	n, err := mc.Join(ctx, []string{"127.0.0.1:17953"})
	if err != nil {
		t.Errorf("Join() with self as seed should not error: %v", err)
	}
	if n != 0 {
		t.Errorf("Join() contacted = %d, want 0 (self filtered)", n)
	}
}

func TestMemberlistCluster_TwoNodesJoin(t *testing.T) {
	// Создаём первую ноду
	config1 := newTestClusterConfig(t, "node-1", 17954)
	mc1, err := NewMemberlistCluster(config1)
	if err != nil {
		t.Fatalf("NewMemberlistCluster(node-1) error: %v", err)
	}

	if err := mc1.Create(); err != nil {
		t.Fatalf("Create(node-1) error: %v", err)
	}
	defer func() {
		if err := mc1.Shutdown(); err != nil {
			t.Logf("Shutdown(node-1) error: %v", err)
		}
	}()

	// Создаём вторую ноду
	config2 := newTestClusterConfig(t, "node-2", 17955)
	mc2, err := NewMemberlistCluster(config2)
	if err != nil {
		t.Fatalf("NewMemberlistCluster(node-2) error: %v", err)
	}

	if err := mc2.Create(); err != nil {
		t.Fatalf("Create(node-2) error: %v", err)
	}
	defer func() {
		if err := mc2.Shutdown(); err != nil {
			t.Logf("Shutdown(node-2) error: %v", err)
		}
	}()

	// node-2 присоединяется к node-1
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	n, err := mc2.Join(ctx, []string{"127.0.0.1:17954"})
	if err != nil {
		t.Fatalf("Join() error: %v", err)
	}
	if n != 1 {
		t.Errorf("Join() contacted = %d, want 1", n)
	}

	// Ждём синхронизации gossip
	if !waitForCondition(t, 2*time.Second, func() bool {
		return mc1.NumMembers() == 2 && mc2.NumMembers() == 2
	}) {
		t.Errorf("gossip sync timeout: node-1 NumMembers() = %d, node-2 NumMembers() = %d, want 2",
			mc1.NumMembers(), mc2.NumMembers())
	}
}

func TestMemberlistCluster_Leave(t *testing.T) {
	// Создаём первую ноду
	config1 := newTestClusterConfig(t, "node-leave-1", 17956)
	mc1, err := NewMemberlistCluster(config1)
	if err != nil {
		t.Fatalf("NewMemberlistCluster(node-1) error: %v", err)
	}

	if err := mc1.Create(); err != nil {
		t.Fatalf("Create(node-1) error: %v", err)
	}
	defer func() {
		if err := mc1.Shutdown(); err != nil {
			t.Logf("Shutdown(node-1) error: %v", err)
		}
	}()

	// Создаём вторую ноду
	config2 := newTestClusterConfig(t, "node-leave-2", 17957)
	mc2, err := NewMemberlistCluster(config2)
	if err != nil {
		t.Fatalf("NewMemberlistCluster(node-2) error: %v", err)
	}

	if err := mc2.Create(); err != nil {
		t.Fatalf("Create(node-2) error: %v", err)
	}
	defer func() {
		if err := mc2.Shutdown(); err != nil {
			t.Logf("Shutdown(node-2) error: %v", err)
		}
	}()

	// node-2 присоединяется к node-1
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err = mc2.Join(ctx, []string{"127.0.0.1:17956"})
	if err != nil {
		t.Fatalf("Join() error: %v", err)
	}

	// Ждём синхронизации gossip перед leave
	if !waitForCondition(t, 2*time.Second, func() bool {
		return mc1.NumMembers() == 2 && mc2.NumMembers() == 2
	}) {
		t.Fatalf("gossip sync timeout before leave")
	}

	// node-2 покидает кластер
	if err := mc2.Leave(time.Second); err != nil {
		t.Fatalf("Leave() error: %v", err)
	}

	// Ждём propagation — node-1 должен видеть только себя
	if !waitForCondition(t, 2*time.Second, func() bool {
		return mc1.NumMembers() == 1
	}) {
		t.Errorf("leave propagation timeout: node-1 NumMembers() = %d, want 1", mc1.NumMembers())
	}
}

func TestMemberlistCluster_LeaveWithoutCreate(t *testing.T) {
	config := newTestClusterConfig(t, "node-no-leave", 17958)

	mc, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("NewMemberlistCluster() error: %v", err)
	}

	err = mc.Leave(time.Second)
	if err != ErrClusterNotStarted {
		t.Errorf("Leave() error = %v, want %v", err, ErrClusterNotStarted)
	}
}

func TestMemberlistCluster_ShutdownTwice(t *testing.T) {
	config := newTestClusterConfig(t, "node-shutdown-twice", 17959)

	mc, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("NewMemberlistCluster() error: %v", err)
	}

	if err := mc.Create(); err != nil {
		t.Fatalf("Create() error: %v", err)
	}

	if err := mc.Shutdown(); err != nil {
		t.Fatalf("Shutdown() first error: %v", err)
	}

	// Второй shutdown не должен вернуть ошибку
	if err := mc.Shutdown(); err != nil {
		t.Errorf("Shutdown() second error: %v, want nil", err)
	}
}

func TestMemberlistCluster_AfterShutdown(t *testing.T) {
	config := newTestClusterConfig(t, "node-after-shutdown", 17960)

	mc, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("NewMemberlistCluster() error: %v", err)
	}

	if err := mc.Create(); err != nil {
		t.Fatalf("Create() error: %v", err)
	}

	if err := mc.Shutdown(); err != nil {
		t.Fatalf("Shutdown() error: %v", err)
	}

	// После shutdown все операции должны возвращать ошибку
	if err := mc.Create(); err != ErrClusterShutdown {
		t.Errorf("Create() after shutdown error = %v, want %v", err, ErrClusterShutdown)
	}

	ctx := context.Background()
	if _, err := mc.Join(ctx, []string{"127.0.0.1:17961"}); err != ErrClusterShutdown {
		t.Errorf("Join() after shutdown error = %v, want %v", err, ErrClusterShutdown)
	}

	if err := mc.Leave(time.Second); err != ErrClusterShutdown {
		t.Errorf("Leave() after shutdown error = %v, want %v", err, ErrClusterShutdown)
	}
}

func TestMemberlistCluster_Getters(t *testing.T) {
	config := newTestClusterConfig(t, "node-getters", 17962)

	mc, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("NewMemberlistCluster() error: %v", err)
	}

	// До Create
	if mc.ConnMap() == nil {
		t.Error("ConnMap() should not be nil")
	}
	if mc.KeyStore() == nil {
		t.Error("KeyStore() should not be nil")
	}
	if mc.AddressStore() == nil {
		t.Error("AddressStore() should not be nil")
	}
	if mc.Delegate() != nil {
		t.Error("Delegate() should be nil before Create()")
	}
	if mc.LocalNode() != nil {
		t.Error("LocalNode() should be nil before Create()")
	}
	if mc.Members() != nil {
		t.Error("Members() should be nil before Create()")
	}
	if mc.HealthScore() != -1 {
		t.Errorf("HealthScore() before Create = %d, want -1", mc.HealthScore())
	}

	// После Create
	if err := mc.Create(); err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	defer func() {
		if err := mc.Shutdown(); err != nil {
			t.Logf("Shutdown() error: %v", err)
		}
	}()

	if mc.Delegate() == nil {
		t.Error("Delegate() should not be nil after Create()")
	}
	if mc.LocalNode() == nil {
		t.Error("LocalNode() should not be nil after Create()")
	}
	if len(mc.Members()) != 1 {
		t.Errorf("Members() len = %d, want 1", len(mc.Members()))
	}

	// HealthScore = 0 означает здоровую ноду
	hs := mc.HealthScore()
	if hs < 0 {
		t.Errorf("HealthScore() = %d, want >= 0", hs)
	}
}

func TestMemberlistCluster_Options(t *testing.T) {
	config := newTestClusterConfig(t, "node-options", 17963)

	customConnMap := NewConnMap()
	customKeyStore := NewNodeKeyStore()
	customAddressStore := NewNodeAddressStore()
	customLimiter := NewConnEventLimiter(50, 100)

	mc, err := NewMemberlistCluster(config,
		WithConnMap(customConnMap),
		WithKeyStore(customKeyStore),
		WithAddressStore(customAddressStore),
		WithLimiter(customLimiter),
		WithProbeInterval(200*time.Millisecond),
		WithGossipInterval(100*time.Millisecond),
		WithJoinRetry(200*time.Millisecond, 5),
	)
	if err != nil {
		t.Fatalf("NewMemberlistCluster() error: %v", err)
	}

	if mc.ConnMap() != customConnMap {
		t.Error("ConnMap() should return custom instance")
	}
	if mc.KeyStore() != customKeyStore {
		t.Error("KeyStore() should return custom instance")
	}
	if mc.AddressStore() != customAddressStore {
		t.Error("AddressStore() should return custom instance")
	}
}

func TestMemberlistCluster_JoinContextCanceled(t *testing.T) {
	config := newTestClusterConfig(t, "node-ctx-cancel", 17964)

	mc, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("NewMemberlistCluster() error: %v", err)
	}

	if err := mc.Create(); err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	defer func() {
		if err := mc.Shutdown(); err != nil {
			t.Logf("Shutdown() error: %v", err)
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Отменяем сразу

	_, err = mc.Join(ctx, []string{"127.0.0.1:17999"})
	if err != context.Canceled {
		t.Errorf("Join() with canceled context error = %v, want %v", err, context.Canceled)
	}
}

func TestMemberlistCluster_SendBestEffort(t *testing.T) {
	// Создаём две ноды
	config1 := newTestClusterConfig(t, "node-send-1", 17965)
	mc1, err := NewMemberlistCluster(config1)
	if err != nil {
		t.Fatalf("NewMemberlistCluster(node-1) error: %v", err)
	}

	if err := mc1.Create(); err != nil {
		t.Fatalf("Create(node-1) error: %v", err)
	}
	defer func() {
		if err := mc1.Shutdown(); err != nil {
			t.Logf("Shutdown(node-1) error: %v", err)
		}
	}()

	config2 := newTestClusterConfig(t, "node-send-2", 17966)
	mc2, err := NewMemberlistCluster(config2)
	if err != nil {
		t.Fatalf("NewMemberlistCluster(node-2) error: %v", err)
	}

	if err := mc2.Create(); err != nil {
		t.Fatalf("Create(node-2) error: %v", err)
	}
	defer func() {
		if err := mc2.Shutdown(); err != nil {
			t.Logf("Shutdown(node-2) error: %v", err)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := mc2.Join(ctx, []string{"127.0.0.1:17965"}); err != nil {
		t.Fatalf("Join() error: %v", err)
	}

	// Ждём синхронизации gossip и появления node-send-1 в списке members
	var targetNode *memberlist.Node
	if !waitForCondition(t, 2*time.Second, func() bool {
		for _, n := range mc2.Members() {
			if n.Name == "node-send-1" {
				targetNode = n
				return true
			}
		}
		return false
	}) {
		t.Fatal("node-send-1 not found in members after timeout")
	}

	// Отправляем сообщение
	msg := []byte("test message")
	if err := mc2.SendBestEffort(targetNode, msg); err != nil {
		t.Errorf("SendBestEffort() error: %v", err)
	}
}

func TestMemberlistCluster_SendWithoutCreate(t *testing.T) {
	config := newTestClusterConfig(t, "node-send-no-create", 17967)

	mc, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("NewMemberlistCluster() error: %v", err)
	}

	node := &memberlist.Node{Name: "fake"}
	msg := []byte("test")

	if err := mc.SendBestEffort(node, msg); err != ErrClusterNotStarted {
		t.Errorf("SendBestEffort() error = %v, want %v", err, ErrClusterNotStarted)
	}

	if err := mc.SendToNode(node, msg); err != ErrClusterNotStarted {
		t.Errorf("SendToNode() error = %v, want %v", err, ErrClusterNotStarted)
	}
}

func TestMemberlistCluster_ThreeNodesCluster(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping three node cluster test in short mode")
	}

	// Создаём 3 ноды
	var clusters []*MemberlistCluster

	for i := range 3 {
		port := 17968 + i
		nodeID := fmt.Sprintf("node-%d", i+1)

		config := newTestClusterConfig(t, nodeID, port)
		mc, err := NewMemberlistCluster(config)
		if err != nil {
			t.Fatalf("NewMemberlistCluster(%s) error: %v", nodeID, err)
		}

		if err := mc.Create(); err != nil {
			t.Fatalf("Create(%s) error: %v", nodeID, err)
		}

		clusters = append(clusters, mc)
	}

	defer func() {
		for _, mc := range clusters {
			if err := mc.Shutdown(); err != nil {
				t.Logf("Shutdown() error: %v", err)
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Ноды 2 и 3 присоединяются к ноде 1
	for i := 1; i < 3; i++ {
		_, err := clusters[i].Join(ctx, []string{"127.0.0.1:17968"})
		if err != nil {
			t.Fatalf("Join(node-%d) error: %v", i+1, err)
		}
	}

	// Ждём синхронизации — все ноды должны видеть всех (3 участника)
	if !waitForCondition(t, 5*time.Second, func() bool {
		for _, mc := range clusters {
			if mc.NumMembers() != 3 {
				return false
			}
		}
		return true
	}) {
		for i, mc := range clusters {
			t.Errorf("node-%d NumMembers() = %d, want 3", i+1, mc.NumMembers())
		}
	}
}
