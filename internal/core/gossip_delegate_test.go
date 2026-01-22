package core

import (
	"crypto/ed25519"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/quill-im/quill/pkg/proto/core/v1"
)

func TestGossipDelegate_BroadcastConnect(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	keyStore := NewNodeKeyStore()
	keyStore.SetNodePublicKey("node1", pub)

	connMap := NewConnMap()
	limiter := NewDefaultConnEventLimiter()

	delegate := NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:     "node1",
			PrivateKey: priv,
		},
		connMap,
		limiter,
		keyStore,
		nil, // loadProvider
	)

	pk := testPubkey(1)
	if err := delegate.BroadcastConnect(pk); err != nil {
		t.Fatalf("BroadcastConnect() error = %v", err)
	}

	// Проверяем что запись добавлена в connMap
	if !connMap.Has(pk) {
		t.Error("pubkey not found in connMap after BroadcastConnect")
	}

	// Проверяем что событие в очереди broadcast
	if delegate.PendingBroadcasts() != 1 {
		t.Errorf("PendingBroadcasts() = %d, want 1", delegate.PendingBroadcasts())
	}
}

func TestGossipDelegate_BroadcastDisconnect(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	keyStore := NewNodeKeyStore()
	keyStore.SetNodePublicKey("node1", pub)

	connMap := NewConnMap()
	limiter := NewDefaultConnEventLimiter()

	delegate := NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:     "node1",
			PrivateKey: priv,
		},
		connMap,
		limiter,
		keyStore,
		nil, // loadProvider
	)

	pk := testPubkey(1)

	// Сначала подключаем
	connMap.Add(pk, "node1")

	if err := delegate.BroadcastDisconnect(pk); err != nil {
		t.Fatalf("BroadcastDisconnect() error = %v", err)
	}

	// Проверяем что запись удалена из connMap
	if connMap.Has(pk) {
		t.Error("pubkey should be removed from connMap after BroadcastDisconnect")
	}

	// Проверяем что событие в очереди broadcast
	if delegate.PendingBroadcasts() != 1 {
		t.Errorf("PendingBroadcasts() = %d, want 1", delegate.PendingBroadcasts())
	}
}

func TestGossipDelegate_NotifyMsg_ValidEvent(t *testing.T) {
	// Создаём ключи для node2 (источник события)
	pub2, priv2, _ := ed25519.GenerateKey(nil)

	keyStore := NewNodeKeyStore()
	keyStore.SetNodePublicKey("node2", pub2)

	connMap := NewConnMap()
	limiter := NewDefaultConnEventLimiter()

	// Делегат для node1 (получатель события)
	_, priv1, _ := ed25519.GenerateKey(nil)
	delegate := NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:     "node1",
			PrivateKey: priv1,
		},
		connMap,
		limiter,
		keyStore,
		nil, // loadProvider
	)

	// Создаём событие от node2
	pk := testPubkey(1)
	event := NewConnEvent(pb.ConnEventType_CONN_EVENT_TYPE_CONNECT, pk[:], "node2")
	if err := SignConnEvent(event, priv2); err != nil {
		t.Fatalf("SignConnEvent() error = %v", err)
	}

	// Сериализуем
	data, err := proto.Marshal(event)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	// Обрабатываем
	delegate.NotifyMsg(data)

	// Проверяем что запись добавлена
	if !connMap.HasOnNode(pk, "node2") {
		t.Error("pubkey should be in connMap on node2")
	}
}

func TestGossipDelegate_NotifyMsg_InvalidSignature(t *testing.T) {
	// Создаём ключи
	pub2, _, _ := ed25519.GenerateKey(nil)
	_, wrongPriv, _ := ed25519.GenerateKey(nil) // другой ключ

	keyStore := NewNodeKeyStore()
	keyStore.SetNodePublicKey("node2", pub2)

	connMap := NewConnMap()
	limiter := NewDefaultConnEventLimiter()

	_, priv1, _ := ed25519.GenerateKey(nil)
	delegate := NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:     "node1",
			PrivateKey: priv1,
		},
		connMap,
		limiter,
		keyStore,
		nil, // loadProvider
	)

	// Создаём событие с неправильной подписью
	pk := testPubkey(1)
	event := NewConnEvent(pb.ConnEventType_CONN_EVENT_TYPE_CONNECT, pk[:], "node2")
	if err := SignConnEvent(event, wrongPriv); err != nil {
		t.Fatalf("SignConnEvent() error = %v", err)
	}

	data, _ := proto.Marshal(event)
	delegate.NotifyMsg(data)

	// Запись НЕ должна быть добавлена
	if connMap.Has(pk) {
		t.Error("pubkey should NOT be in connMap with invalid signature")
	}
}

func TestGossipDelegate_NotifyMsg_UnknownNode(t *testing.T) {
	keyStore := NewNodeKeyStore()
	// НЕ добавляем ключ для node2

	connMap := NewConnMap()
	limiter := NewDefaultConnEventLimiter()

	_, priv1, _ := ed25519.GenerateKey(nil)
	delegate := NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:     "node1",
			PrivateKey: priv1,
		},
		connMap,
		limiter,
		keyStore,
		nil, // loadProvider
	)

	_, priv2, _ := ed25519.GenerateKey(nil)
	pk := testPubkey(1)
	event := NewConnEvent(pb.ConnEventType_CONN_EVENT_TYPE_CONNECT, pk[:], "node2")
	if err := SignConnEvent(event, priv2); err != nil {
		t.Fatalf("SignConnEvent() error = %v", err)
	}

	data, _ := proto.Marshal(event)
	delegate.NotifyMsg(data)

	// Запись НЕ должна быть добавлена
	if connMap.Has(pk) {
		t.Error("pubkey should NOT be in connMap from unknown node")
	}
}

func TestGossipDelegate_NotifyMsg_RateLimitExceeded(t *testing.T) {
	pub2, priv2, _ := ed25519.GenerateKey(nil)

	keyStore := NewNodeKeyStore()
	keyStore.SetNodePublicKey("node2", pub2)

	connMap := NewConnMap()
	// Limiter с очень маленьким burst
	limiter := NewConnEventLimiter(1, 1)

	_, priv1, _ := ed25519.GenerateKey(nil)
	delegate := NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:     "node1",
			PrivateKey: priv1,
		},
		connMap,
		limiter,
		keyStore,
		nil, // loadProvider
	)

	// Первое событие должно пройти
	pk1 := testPubkey(1)
	event1 := NewConnEvent(pb.ConnEventType_CONN_EVENT_TYPE_CONNECT, pk1[:], "node2")
	if err := SignConnEvent(event1, priv2); err != nil {
		t.Fatalf("SignConnEvent() error = %v", err)
	}
	data1, _ := proto.Marshal(event1)
	delegate.NotifyMsg(data1)

	if !connMap.Has(pk1) {
		t.Error("first event should be processed")
	}

	// Второе событие должно быть отклонено (rate limit)
	pk2 := testPubkey(2)
	event2 := NewConnEvent(pb.ConnEventType_CONN_EVENT_TYPE_CONNECT, pk2[:], "node2")
	if err := SignConnEvent(event2, priv2); err != nil {
		t.Fatalf("SignConnEvent() error = %v", err)
	}
	data2, _ := proto.Marshal(event2)
	delegate.NotifyMsg(data2)

	if connMap.Has(pk2) {
		t.Error("second event should be rejected due to rate limit")
	}
}

func TestGossipDelegate_NotifyMsg_ExpiredTimestamp(t *testing.T) {
	pub2, priv2, _ := ed25519.GenerateKey(nil)

	keyStore := NewNodeKeyStore()
	keyStore.SetNodePublicKey("node2", pub2)

	connMap := NewConnMap()
	limiter := NewDefaultConnEventLimiter()

	_, priv1, _ := ed25519.GenerateKey(nil)
	delegate := NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:          "node1",
			PrivateKey:      priv1,
			TimestampWindow: 1 * time.Second, // очень маленькое окно
		},
		connMap,
		limiter,
		keyStore,
		nil, // loadProvider
	)

	// Создаём событие со старым timestamp
	pk := testPubkey(1)
	event := &pb.ConnEvent{
		Type:      pb.ConnEventType_CONN_EVENT_TYPE_CONNECT,
		Pubkey:    pk[:],
		NodeId:    "node2",
		Timestamp: time.Now().Add(-10 * time.Second).Unix(), // 10 секунд назад
	}
	if err := SignConnEvent(event, priv2); err != nil {
		t.Fatalf("SignConnEvent() error = %v", err)
	}

	data, _ := proto.Marshal(event)
	delegate.NotifyMsg(data)

	// Запись НЕ должна быть добавлена
	if connMap.Has(pk) {
		t.Error("event with expired timestamp should be rejected")
	}
}

func TestGossipDelegate_GetBroadcasts(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(nil)
	keyStore := NewNodeKeyStore()

	connMap := NewConnMap()
	limiter := NewDefaultConnEventLimiter()

	delegate := NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:     "node1",
			PrivateKey: priv,
		},
		connMap,
		limiter,
		keyStore,
		nil, // loadProvider
	)

	// Добавляем несколько событий
	for i := range 5 {
		pk := testPubkey(byte(i))
		if err := delegate.BroadcastConnect(pk); err != nil {
			t.Fatalf("BroadcastConnect() error = %v", err)
		}
	}

	if delegate.PendingBroadcasts() != 5 {
		t.Errorf("PendingBroadcasts() = %d, want 5", delegate.PendingBroadcasts())
	}

	// Забираем broadcasts
	broadcasts := delegate.GetBroadcasts(10, 1000) // overhead=10, limit=1000

	if len(broadcasts) != 5 {
		t.Errorf("GetBroadcasts() len = %d, want 5", len(broadcasts))
	}

	if delegate.PendingBroadcasts() != 0 {
		t.Errorf("PendingBroadcasts() after GetBroadcasts = %d, want 0", delegate.PendingBroadcasts())
	}
}

func TestGossipDelegate_GetBroadcasts_LimitRespected(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(nil)
	keyStore := NewNodeKeyStore()

	connMap := NewConnMap()
	limiter := NewDefaultConnEventLimiter()

	delegate := NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:     "node1",
			PrivateKey: priv,
		},
		connMap,
		limiter,
		keyStore,
		nil, // loadProvider
	)

	// Добавляем события
	for i := range 10 {
		pk := testPubkey(byte(i))
		if err := delegate.BroadcastConnect(pk); err != nil {
			t.Fatalf("BroadcastConnect() error = %v", err)
		}
	}

	// Забираем с маленьким лимитом (только одно событие поместится)
	broadcasts := delegate.GetBroadcasts(10, 150) // ~100 bytes per event + 10 overhead

	if len(broadcasts) > 2 {
		t.Errorf("GetBroadcasts() should respect limit, got %d events", len(broadcasts))
	}

	// Остальные должны остаться в очереди
	if delegate.PendingBroadcasts() < 8 {
		t.Errorf("PendingBroadcasts() = %d, expected at least 8", delegate.PendingBroadcasts())
	}
}

func TestGossipDelegate_NodeMeta(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(nil)
	keyStore := NewNodeKeyStore()

	connMap := NewConnMap()
	limiter := NewDefaultConnEventLimiter()

	delegate := NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:     "node1",
			PrivateKey: priv,
			QUICHost:   "192.168.1.100",
			QUICPort:   8443,
		},
		connMap,
		limiter,
		keyStore,
		nil, // loadProvider
	)

	// Запрашиваем meta с достаточным лимитом
	meta := delegate.NodeMeta(NodeMetaSize + 100)
	if meta == nil {
		t.Fatal("NodeMeta() returned nil with sufficient limit")
	}

	if len(meta) != NodeMetaSize {
		t.Errorf("NodeMeta() len = %d, want %d", len(meta), NodeMetaSize)
	}

	// Декодируем и проверяем
	decoded, err := DecodeNodeMeta(meta)
	if err != nil {
		t.Fatalf("DecodeNodeMeta() error = %v", err)
	}

	if decoded.Port != 8443 {
		t.Errorf("Port = %d, want 8443", decoded.Port)
	}

	if decoded.Address() != "192.168.1.100:8443" {
		t.Errorf("Address() = %q, want %q", decoded.Address(), "192.168.1.100:8443")
	}

	// Проверяем pubkey соответствует приватному ключу
	expectedPubkey := priv.Public().(ed25519.PublicKey)
	if string(decoded.Pubkey[:]) != string(expectedPubkey) {
		t.Error("Pubkey mismatch")
	}
}

func TestGossipDelegate_NodeMeta_LimitTooSmall(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(nil)
	keyStore := NewNodeKeyStore()

	connMap := NewConnMap()
	limiter := NewDefaultConnEventLimiter()

	delegate := NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:     "node1",
			PrivateKey: priv,
			QUICHost:   "192.168.1.100",
			QUICPort:   8443,
		},
		connMap,
		limiter,
		keyStore,
		nil,
	)

	// Запрашиваем meta с недостаточным лимитом
	meta := delegate.NodeMeta(10) // слишком мало
	if meta != nil {
		t.Error("NodeMeta() should return nil when limit too small")
	}
}

// mockLoadProvider реализует LoadProvider для тестов.
type mockLoadProvider struct {
	load NodeLoad
}

func (m *mockLoadProvider) CurrentLoad() NodeLoad {
	return m.load
}

func TestGossipDelegate_NodeMeta_WithLoadProvider(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(nil)
	keyStore := NewNodeKeyStore()

	connMap := NewConnMap()
	limiter := NewDefaultConnEventLimiter()

	loadProvider := &mockLoadProvider{
		load: NodeLoad{
			Connections: 100,
			MsgPerSec:   50.5,
			BytesPerSec: 2048,
			CPUPercent:  75,
		},
	}

	delegate := NewGossipDelegate(
		GossipDelegateConfig{
			NodeID:     "node1",
			PrivateKey: priv,
			QUICHost:   "10.0.0.1",
			QUICPort:   9000,
		},
		connMap,
		limiter,
		keyStore,
		loadProvider,
	)

	meta := delegate.NodeMeta(NodeMetaSize + 100)
	if meta == nil {
		t.Fatal("NodeMeta() returned nil")
	}

	decoded, err := DecodeNodeMeta(meta)
	if err != nil {
		t.Fatalf("DecodeNodeMeta() error = %v", err)
	}

	if decoded.Connections != 100 {
		t.Errorf("Connections = %d, want 100", decoded.Connections)
	}

	if decoded.CPUPercent != 75 {
		t.Errorf("CPUPercent = %d, want 75", decoded.CPUPercent)
	}
}
