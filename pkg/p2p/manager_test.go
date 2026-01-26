package p2p

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/quill-im/quill/pkg/p2p/signaling"
	"github.com/quill-im/quill/pkg/protocol"
)

func TestNewPeerManager(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()

	pm, err := NewPeerManager(transport, priv, nil)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	if pm == nil {
		t.Fatal("expected non-nil PeerManager")
	}

	if pm.signaling != transport {
		t.Error("signaling transport mismatch")
	}

	if !bytes.Equal(pm.privateKey, priv) {
		t.Error("private key mismatch")
	}

	if pm.dataChannelLabel != DefaultDataChannelLabel {
		t.Errorf("expected default data channel label %q, got %q", DefaultDataChannelLabel, pm.dataChannelLabel)
	}
}

func TestNewPeerManager_NilSignaling(t *testing.T) {
	_, priv := generateTestKeys()

	_, err := NewPeerManager(nil, priv, nil)
	if !errors.Is(err, ErrNilSignaling) {
		t.Errorf("expected ErrNilSignaling, got %v", err)
	}
}

func TestNewPeerManager_NilPrivateKey(t *testing.T) {
	transport := newMockSignalingTransport()

	_, err := NewPeerManager(transport, nil, nil)
	if !errors.Is(err, ErrNilPrivateKey) {
		t.Errorf("expected ErrNilPrivateKey, got %v", err)
	}
}

func TestNewPeerManager_Options(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()

	iceServers := []webrtc.ICEServer{
		{URLs: []string{"stun:stun.l.google.com:19302"}},
	}

	var eventReceived Event
	var eventMu sync.Mutex

	pm, err := NewPeerManager(
		transport,
		priv,
		nil,
		WithManagerICEServers(iceServers),
		WithManagerDataChannelLabel("custom-channel"),
		WithOnEvent(func(e Event) {
			eventMu.Lock()
			eventReceived = e
			eventMu.Unlock()
		}),
	)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	if len(pm.iceServers) != 1 {
		t.Errorf("expected 1 ICE server, got %d", len(pm.iceServers))
	}

	if pm.dataChannelLabel != "custom-channel" {
		t.Errorf("expected custom-channel, got %q", pm.dataChannelLabel)
	}

	// Проверяем callback
	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)

	pm.emitEvent(EventIncomingRequest{RemotePubkey: remotePubkey})

	eventMu.Lock()
	if eventReceived == nil {
		t.Error("event callback not called")
	} else if _, ok := eventReceived.(EventIncomingRequest); !ok {
		t.Errorf("expected EventIncomingRequest, got %T", eventReceived)
	}
	eventMu.Unlock()
}

func TestPeerManager_Start(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()

	pm, err := NewPeerManager(transport, priv, nil)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	ctx := context.Background()
	if err := pm.Start(ctx); err != nil {
		t.Errorf("Start: %v", err)
	}

	if !transport.started.Load() {
		t.Error("transport not started")
	}
}

func TestPeerManager_Connect_AccessDenied(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()
	access := newMockAccessChecker()

	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)
	access.Deny(remotePubkey)

	var eventReceived Event
	var eventMu sync.Mutex

	pm, err := NewPeerManager(
		transport,
		priv,
		access,
		WithOnEvent(func(e Event) {
			eventMu.Lock()
			eventReceived = e
			eventMu.Unlock()
		}),
	)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	ctx := context.Background()
	err = pm.Connect(ctx, remotePubkey)
	if !errors.Is(err, ErrAccessDenied) {
		t.Errorf("expected ErrAccessDenied, got %v", err)
	}

	// Проверяем событие
	eventMu.Lock()
	if eventReceived == nil {
		t.Error("expected access denied event")
	} else if e, ok := eventReceived.(EventAccessDenied); !ok {
		t.Errorf("expected EventAccessDenied, got %T", eventReceived)
	} else if e.RemotePubkey != remotePubkey {
		t.Error("wrong pubkey in event")
	}
	eventMu.Unlock()
}

func TestPeerManager_Disconnect(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()

	pm, err := NewPeerManager(transport, priv, nil)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)

	// Добавляем peer вручную для теста
	pc, _ := NewPeerConnection(remotePubkey, transport, priv)
	pm.mu.Lock()
	pm.peers[remotePubkey] = pc
	pm.mu.Unlock()

	// Disconnect
	if err := pm.Disconnect(remotePubkey); err != nil {
		t.Errorf("Disconnect: %v", err)
	}

	// Проверяем что peer удалён
	pm.mu.RLock()
	_, exists := pm.peers[remotePubkey]
	pm.mu.RUnlock()

	if exists {
		t.Error("peer should be removed after disconnect")
	}
}

func TestPeerManager_Disconnect_NotFound(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()

	pm, err := NewPeerManager(transport, priv, nil)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)

	// Disconnect несуществующего peer должен быть без ошибки
	if err := pm.Disconnect(remotePubkey); err != nil {
		t.Errorf("Disconnect not found: %v", err)
	}
}

func TestPeerManager_Send_PeerNotFound(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()

	pm, err := NewPeerManager(transport, priv, nil)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)

	err = pm.Send(remotePubkey, []byte("test"))
	if !errors.Is(err, ErrPeerNotFound) {
		t.Errorf("expected ErrPeerNotFound, got %v", err)
	}
}

func TestPeerManager_GetPeer(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()

	pm, err := NewPeerManager(transport, priv, nil)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)

	// Нет peer
	_, exists := pm.GetPeer(remotePubkey)
	if exists {
		t.Error("expected peer not to exist")
	}

	// Добавляем peer
	pc, _ := NewPeerConnection(remotePubkey, transport, priv)
	pm.mu.Lock()
	pm.peers[remotePubkey] = pc
	pm.mu.Unlock()

	// Есть peer
	gotPC, exists := pm.GetPeer(remotePubkey)
	if !exists {
		t.Error("expected peer to exist")
	}
	if gotPC != pc {
		t.Error("peer mismatch")
	}
}

func TestPeerManager_Peers(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()

	pm, err := NewPeerManager(transport, priv, nil)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	// Нет peers
	if len(pm.Peers()) != 0 {
		t.Error("expected empty peers list")
	}

	// Добавляем peers
	for range 3 {
		remotePub, _ := generateTestKeys()
		remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)

		pc, _ := NewPeerConnection(remotePubkey, transport, priv)
		pm.mu.Lock()
		pm.peers[remotePubkey] = pc
		pm.mu.Unlock()
	}

	// Проверяем список
	peers := pm.Peers()
	if len(peers) != 3 {
		t.Errorf("expected 3 peers, got %d", len(peers))
	}
}

func TestPeerManager_ConnectedPeers(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()

	pm, err := NewPeerManager(transport, priv, nil)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	// Добавляем peers с разными состояниями
	states := []ConnectionState{StateConnected, StateConnecting, StateRelayFallback, StateFailed}
	for _, state := range states {
		remotePub, _ := generateTestKeys()
		remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)

		pc, _ := NewPeerConnection(remotePubkey, transport, priv)
		pc.mu.Lock()
		pc.state = state
		pc.mu.Unlock()

		pm.mu.Lock()
		pm.peers[remotePubkey] = pc
		pm.mu.Unlock()
	}

	// Только Connected и RelayFallback должны быть в списке
	connected := pm.ConnectedPeers()
	if len(connected) != 2 {
		t.Errorf("expected 2 connected peers, got %d", len(connected))
	}
}

func TestPeerManager_HandleOffer_AccessDenied(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()
	access := newMockAccessChecker()

	remotePub, remotePriv := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)
	access.Deny(remotePubkey)

	var eventReceived Event
	var eventMu sync.Mutex

	pm, err := NewPeerManager(
		transport,
		priv,
		access,
		WithOnEvent(func(e Event) {
			eventMu.Lock()
			eventReceived = e
			eventMu.Unlock()
		}),
	)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	// Создаём валидный offer
	offer, err := signaling.CreateSignedOffer(testSDP, remotePriv)
	if err != nil {
		t.Fatalf("CreateSignedOffer: %v", err)
	}

	// Вызываем handleOffer
	pm.handleOffer(remotePubkey, offer)

	// Ждём обработки
	time.Sleep(10 * time.Millisecond)

	// Проверяем событие
	eventMu.Lock()
	defer eventMu.Unlock()

	if eventReceived == nil {
		t.Error("expected access denied event")
	} else if e, ok := eventReceived.(EventAccessDenied); !ok {
		t.Errorf("expected EventAccessDenied, got %T", eventReceived)
	} else if e.RemotePubkey != remotePubkey {
		t.Error("wrong pubkey in event")
	}
}

func TestPeerManager_HandleOffer_GlareLocalWins(t *testing.T) {
	// Генерируем ключи так, чтобы local < remote (local wins)
	var localPub ed25519.PublicKey
	var localPriv ed25519.PrivateKey
	var remotePub ed25519.PublicKey
	var remotePriv ed25519.PrivateKey

	for {
		pub1, priv1, _ := ed25519.GenerateKey(rand.Reader)
		pub2, priv2, _ := ed25519.GenerateKey(rand.Reader)

		pubkey1, _ := protocol.PubkeyFromEd25519(pub1)
		pubkey2, _ := protocol.PubkeyFromEd25519(pub2)

		// local < remote
		if bytes.Compare(pubkey1.Bytes(), pubkey2.Bytes()) < 0 {
			localPub = pub1
			localPriv = priv1
			remotePub = pub2
			remotePriv = priv2
			break
		}
	}

	localPubkey, _ := protocol.PubkeyFromEd25519(localPub)
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)

	transport := newMockSignalingTransport()

	pm, err := NewPeerManager(transport, localPriv, nil)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	// Создаём существующий peer в состоянии connecting
	existingPC, _ := NewPeerConnection(remotePubkey, transport, localPriv)
	existingPC.mu.Lock()
	existingPC.state = StateConnecting
	existingPC.mu.Unlock()

	pm.mu.Lock()
	pm.peers[remotePubkey] = existingPC
	pm.mu.Unlock()

	// Создаём offer от remote
	offer, err := signaling.CreateSignedOffer(testSDP, remotePriv)
	if err != nil {
		t.Fatalf("CreateSignedOffer: %v", err)
	}

	// handleOffer должен игнорировать offer (local wins)
	pm.handleOffer(remotePubkey, offer)

	// Ждём обработки
	time.Sleep(10 * time.Millisecond)

	// Проверяем что существующий peer не заменён
	pm.mu.RLock()
	currentPC := pm.peers[remotePubkey]
	pm.mu.RUnlock()

	if currentPC != existingPC {
		t.Error("existing peer should not be replaced when local wins glare resolution")
	}

	_ = localPubkey // для проверки что local < remote
}

func TestPeerManager_HandleOffer_GlareRemoteWins(t *testing.T) {
	// Генерируем ключи так, чтобы local > remote (remote wins)
	var localPriv ed25519.PrivateKey
	var remotePub ed25519.PublicKey
	var remotePriv ed25519.PrivateKey

	for {
		pub1, priv1, _ := ed25519.GenerateKey(rand.Reader)
		pub2, priv2, _ := ed25519.GenerateKey(rand.Reader)

		pubkey1, _ := protocol.PubkeyFromEd25519(pub1)
		pubkey2, _ := protocol.PubkeyFromEd25519(pub2)

		// local > remote (remote wins)
		if bytes.Compare(pubkey1.Bytes(), pubkey2.Bytes()) > 0 {
			localPriv = priv1
			remotePub = pub2
			remotePriv = priv2
			break
		}
	}

	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)

	transport := newMockSignalingTransport()

	pm, err := NewPeerManager(transport, localPriv, nil)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	// Создаём существующий peer в состоянии connecting
	existingPC, _ := NewPeerConnection(remotePubkey, transport, localPriv)
	existingPC.mu.Lock()
	existingPC.state = StateConnecting
	existingPC.mu.Unlock()

	pm.mu.Lock()
	pm.peers[remotePubkey] = existingPC
	pm.mu.Unlock()

	// Создаём offer от remote
	offer, err := signaling.CreateSignedOffer(testSDP, remotePriv)
	if err != nil {
		t.Fatalf("CreateSignedOffer: %v", err)
	}

	// handleOffer должен закрыть старый peer и принять новый (remote wins)
	pm.handleOffer(remotePubkey, offer)

	// Ждём обработки
	time.Sleep(50 * time.Millisecond)

	// Проверяем что peer заменён
	pm.mu.RLock()
	currentPC := pm.peers[remotePubkey]
	pm.mu.RUnlock()

	if currentPC == existingPC {
		t.Error("existing peer should be replaced when remote wins glare resolution")
	}
}

func TestPeerManager_HandleAnswer_UnknownPeer(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()

	pm, err := NewPeerManager(transport, priv, nil)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	remotePub, remotePriv := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)

	answer, err := signaling.CreateSignedAnswer(testSDP, remotePriv)
	if err != nil {
		t.Fatalf("CreateSignedAnswer: %v", err)
	}

	// handleAnswer для неизвестного peer должен просто вернуться без паники
	pm.handleAnswer(remotePubkey, answer)
}

func TestPeerManager_HandleCandidate_UnknownPeer(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()

	pm, err := NewPeerManager(transport, priv, nil)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)

	candidate := signaling.NewICECandidate(nil)

	// handleCandidate для неизвестного peer должен просто вернуться без паники
	pm.handleCandidate(remotePubkey, candidate)
}

func TestPeerManager_Close(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()

	pm, err := NewPeerManager(transport, priv, nil)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	// Добавляем peers
	for range 3 {
		remotePub, _ := generateTestKeys()
		remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)

		pc, _ := NewPeerConnection(remotePubkey, transport, priv)
		pm.mu.Lock()
		pm.peers[remotePubkey] = pc
		pm.mu.Unlock()
	}

	// Close
	if err := pm.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}

	// Peers должны быть пустыми
	pm.mu.RLock()
	peersCount := len(pm.peers)
	pm.mu.RUnlock()

	if peersCount != 0 {
		t.Errorf("expected 0 peers after close, got %d", peersCount)
	}
}

func TestPeerManager_Events_StateChange(t *testing.T) {
	_, priv := generateTestKeys()
	transport := newMockSignalingTransport()

	var events []Event
	var eventsMu sync.Mutex

	pm, err := NewPeerManager(
		transport,
		priv,
		nil,
		WithOnEvent(func(e Event) {
			eventsMu.Lock()
			events = append(events, e)
			eventsMu.Unlock()
		}),
	)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)

	// Проверяем разные состояния
	pm.handleStateChange(remotePubkey, StateConnecting)
	pm.handleStateChange(remotePubkey, StateConnected)
	pm.handleStateChange(remotePubkey, StateRelayFallback)
	pm.handleStateChange(remotePubkey, StateFailed)
	pm.handleStateChange(remotePubkey, StateDisconnected)

	// Ждём обработки
	time.Sleep(10 * time.Millisecond)

	eventsMu.Lock()
	defer eventsMu.Unlock()

	// Проверяем события
	if len(events) < 5 {
		t.Errorf("expected at least 5 events, got %d", len(events))
	}

	// Проверяем типы
	expectedTypes := []string{
		"EventICEProgress",
		"EventConnected",
		"EventConnectionTypeChanged",
		"EventError",
		"EventDisconnected",
	}

	for i, expectedType := range expectedTypes {
		if i >= len(events) {
			break
		}
		switch expectedType {
		case "EventICEProgress":
			if _, ok := events[i].(EventICEProgress); !ok {
				t.Errorf("event %d: expected EventICEProgress, got %T", i, events[i])
			}
		case "EventConnected":
			if _, ok := events[i].(EventConnected); !ok {
				t.Errorf("event %d: expected EventConnected, got %T", i, events[i])
			}
		case "EventConnectionTypeChanged":
			if _, ok := events[i].(EventConnectionTypeChanged); !ok {
				t.Errorf("event %d: expected EventConnectionTypeChanged, got %T", i, events[i])
			}
		case "EventError":
			if _, ok := events[i].(EventError); !ok {
				t.Errorf("event %d: expected EventError, got %T", i, events[i])
			}
		case "EventDisconnected":
			if _, ok := events[i].(EventDisconnected); !ok {
				t.Errorf("event %d: expected EventDisconnected, got %T", i, events[i])
			}
		}
	}
}
