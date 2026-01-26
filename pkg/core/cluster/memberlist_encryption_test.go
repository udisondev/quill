package cluster

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"testing"
	"time"
)

// encryptionTestProvider реализует tlsconf.Provider для тестов шифрования.
type encryptionTestProvider struct {
	nodeID string
}

func (p *encryptionTestProvider) ServerTLSConfig() (*tls.Config, error) { return nil, nil }
func (p *encryptionTestProvider) ClientTLSConfig() (*tls.Config, error) { return nil, nil }
func (p *encryptionTestProvider) NodeID() string                        { return p.nodeID }
func (p *encryptionTestProvider) Reload() error                         { return nil }

// createTestClusterWithEncryption создаёт тестовый кластер с шифрованием.
func createTestClusterWithEncryption(t *testing.T, nodeID string, port int, encryption *MemberlistEncryption) *MemberlistCluster {
	t.Helper()

	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	config := MemberlistClusterConfig{
		NodeID:            nodeID,
		BindAddr:          "127.0.0.1",
		BindPort:          port,
		PrivateKey:        privKey,
		QUICHost:          "127.0.0.1",
		QUICPort:          uint16(port + 1000),
		Encryption:        encryption,
		ProbeInterval:     100 * time.Millisecond,
		ProbeTimeout:      50 * time.Millisecond,
		GossipInterval:    50 * time.Millisecond,
		JoinRetryInterval: 100 * time.Millisecond,
		JoinRetryMax:      1,
	}

	cluster, err := NewMemberlistCluster(config)
	if err != nil {
		t.Fatalf("create cluster: %v", err)
	}

	return cluster
}

func TestMemberlistCluster_EncryptionMethods_NotStarted(t *testing.T) {
	provider := &encryptionTestProvider{nodeID: "test-node"}
	primaryKey, err := GenerateEncryptionKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	encryption, err := NewMemberlistEncryption(primaryKey, provider)
	if err != nil {
		t.Fatalf("create encryption: %v", err)
	}

	cluster := createTestClusterWithEncryption(t, "test-node", 17000, encryption)

	// Все методы должны вернуть ErrClusterNotStarted
	newKey, _ := GenerateEncryptionKey()

	if err := cluster.AddEncryptionKey(newKey); err != ErrClusterNotStarted {
		t.Errorf("AddEncryptionKey() error = %v, want %v", err, ErrClusterNotStarted)
	}

	if err := cluster.RemoveEncryptionKey(newKey); err != ErrClusterNotStarted {
		t.Errorf("RemoveEncryptionKey() error = %v, want %v", err, ErrClusterNotStarted)
	}

	if err := cluster.UseEncryptionKey(newKey); err != ErrClusterNotStarted {
		t.Errorf("UseEncryptionKey() error = %v, want %v", err, ErrClusterNotStarted)
	}

	if _, err := cluster.GetPrimaryEncryptionKey(); err != ErrClusterNotStarted {
		t.Errorf("GetPrimaryEncryptionKey() error = %v, want %v", err, ErrClusterNotStarted)
	}

	keys := cluster.GetEncryptionKeys()
	if keys != nil {
		t.Errorf("GetEncryptionKeys() = %v, want nil", keys)
	}
}

func TestMemberlistCluster_EncryptionMethods_NoEncryption(t *testing.T) {
	cluster := createTestClusterWithEncryption(t, "test-node", 17001, nil)

	if err := cluster.Create(); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	defer func() {
		_ = cluster.Shutdown()
	}()

	newKey, _ := GenerateEncryptionKey()

	// Все методы должны вернуть ErrEncryptionNotConfigured
	if err := cluster.AddEncryptionKey(newKey); err != ErrEncryptionNotConfigured {
		t.Errorf("AddEncryptionKey() error = %v, want %v", err, ErrEncryptionNotConfigured)
	}

	if err := cluster.RemoveEncryptionKey(newKey); err != ErrEncryptionNotConfigured {
		t.Errorf("RemoveEncryptionKey() error = %v, want %v", err, ErrEncryptionNotConfigured)
	}

	if err := cluster.UseEncryptionKey(newKey); err != ErrEncryptionNotConfigured {
		t.Errorf("UseEncryptionKey() error = %v, want %v", err, ErrEncryptionNotConfigured)
	}

	if _, err := cluster.GetPrimaryEncryptionKey(); err != ErrEncryptionNotConfigured {
		t.Errorf("GetPrimaryEncryptionKey() error = %v, want %v", err, ErrEncryptionNotConfigured)
	}
}

func TestMemberlistCluster_EncryptionMethods_Shutdown(t *testing.T) {
	provider := &encryptionTestProvider{nodeID: "test-node"}
	primaryKey, err := GenerateEncryptionKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	encryption, err := NewMemberlistEncryption(primaryKey, provider)
	if err != nil {
		t.Fatalf("create encryption: %v", err)
	}

	cluster := createTestClusterWithEncryption(t, "test-node", 17002, encryption)

	if err := cluster.Create(); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if err := cluster.Shutdown(); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}

	newKey, _ := GenerateEncryptionKey()

	// Все методы должны вернуть ErrClusterShutdown
	if err := cluster.AddEncryptionKey(newKey); err != ErrClusterShutdown {
		t.Errorf("AddEncryptionKey() error = %v, want %v", err, ErrClusterShutdown)
	}

	if err := cluster.RemoveEncryptionKey(newKey); err != ErrClusterShutdown {
		t.Errorf("RemoveEncryptionKey() error = %v, want %v", err, ErrClusterShutdown)
	}

	if err := cluster.UseEncryptionKey(newKey); err != ErrClusterShutdown {
		t.Errorf("UseEncryptionKey() error = %v, want %v", err, ErrClusterShutdown)
	}
}

func TestMemberlistCluster_Encryption(t *testing.T) {
	provider := &encryptionTestProvider{nodeID: "test-node"}
	primaryKey, err := GenerateEncryptionKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	encryption, err := NewMemberlistEncryption(primaryKey, provider)
	if err != nil {
		t.Fatalf("create encryption: %v", err)
	}

	cluster := createTestClusterWithEncryption(t, "test-node", 17003, encryption)

	if err := cluster.Create(); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	defer func() {
		_ = cluster.Shutdown()
	}()

	// Проверяем начальное состояние
	primary, err := cluster.GetPrimaryEncryptionKey()
	if err != nil {
		t.Fatalf("GetPrimaryEncryptionKey() error = %v", err)
	}

	if primary != primaryKey {
		t.Errorf("primary key mismatch: got %v, want %v", primary.String(), primaryKey.String())
	}

	keys := cluster.GetEncryptionKeys()
	if len(keys) != 1 {
		t.Errorf("GetEncryptionKeys() length = %d, want 1", len(keys))
	}

	// Добавляем новый ключ
	newKey, err := GenerateEncryptionKey()
	if err != nil {
		t.Fatalf("generate new key: %v", err)
	}

	if err := cluster.AddEncryptionKey(newKey); err != nil {
		t.Errorf("AddEncryptionKey() error = %v", err)
	}

	keys = cluster.GetEncryptionKeys()
	if len(keys) != 2 {
		t.Errorf("GetEncryptionKeys() length = %d, want 2", len(keys))
	}

	// Ротация ключа
	if err := cluster.UseEncryptionKey(newKey); err != nil {
		t.Errorf("UseEncryptionKey() error = %v", err)
	}

	primary, err = cluster.GetPrimaryEncryptionKey()
	if err != nil {
		t.Fatalf("GetPrimaryEncryptionKey() after rotation error = %v", err)
	}

	if primary != newKey {
		t.Errorf("primary key after rotation mismatch: got %v, want %v", primary.String(), newKey.String())
	}

	// Удаляем старый ключ
	if err := cluster.RemoveEncryptionKey(primaryKey); err != nil {
		t.Errorf("RemoveEncryptionKey() error = %v", err)
	}

	keys = cluster.GetEncryptionKeys()
	if len(keys) != 1 {
		t.Errorf("GetEncryptionKeys() after remove length = %d, want 1", len(keys))
	}
}

func TestMemberlistCluster_EncryptionAccessor(t *testing.T) {
	provider := &encryptionTestProvider{nodeID: "test-node"}
	primaryKey, err := GenerateEncryptionKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	encryption, err := NewMemberlistEncryption(primaryKey, provider)
	if err != nil {
		t.Fatalf("create encryption: %v", err)
	}

	cluster := createTestClusterWithEncryption(t, "test-node", 17004, encryption)

	if got := cluster.Encryption(); got != encryption {
		t.Errorf("Encryption() = %v, want %v", got, encryption)
	}

	// Без шифрования
	clusterNoEnc := createTestClusterWithEncryption(t, "test-node-no-enc", 17005, nil)

	if got := clusterNoEnc.Encryption(); got != nil {
		t.Errorf("Encryption() without config = %v, want nil", got)
	}
}
