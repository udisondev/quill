package p2p

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/p2p/signaling"
	"github.com/quill-im/quill/pkg/protocol"
)

// mockSignalingTransport реализует signaling.Transport для тестов.
type mockSignalingTransport struct {
	mu            sync.Mutex
	sentOffers    []*signaling.SignedOffer
	sentAnswers   []*signaling.SignedAnswer
	sentCandidates []*signaling.ICECandidate

	onOffer     func(protocol.Pubkey, *signaling.SignedOffer)
	onAnswer    func(protocol.Pubkey, *signaling.SignedAnswer)
	onCandidate func(protocol.Pubkey, *signaling.ICECandidate)

	started atomic.Bool
}

func newMockSignalingTransport() *mockSignalingTransport {
	return &mockSignalingTransport{}
}

func (m *mockSignalingTransport) SendOffer(ctx context.Context, toPubkey protocol.Pubkey, offer *signaling.SignedOffer) error {
	m.mu.Lock()
	m.sentOffers = append(m.sentOffers, offer)
	m.mu.Unlock()
	return nil
}

func (m *mockSignalingTransport) SendAnswer(ctx context.Context, toPubkey protocol.Pubkey, answer *signaling.SignedAnswer) error {
	m.mu.Lock()
	m.sentAnswers = append(m.sentAnswers, answer)
	m.mu.Unlock()
	return nil
}

func (m *mockSignalingTransport) SendCandidate(ctx context.Context, toPubkey protocol.Pubkey, candidate *signaling.ICECandidate) error {
	m.mu.Lock()
	m.sentCandidates = append(m.sentCandidates, candidate)
	m.mu.Unlock()
	return nil
}

func (m *mockSignalingTransport) OnOffer(fn func(protocol.Pubkey, *signaling.SignedOffer)) {
	m.mu.Lock()
	m.onOffer = fn
	m.mu.Unlock()
}

func (m *mockSignalingTransport) OnAnswer(fn func(protocol.Pubkey, *signaling.SignedAnswer)) {
	m.mu.Lock()
	m.onAnswer = fn
	m.mu.Unlock()
}

func (m *mockSignalingTransport) OnCandidate(fn func(protocol.Pubkey, *signaling.ICECandidate)) {
	m.mu.Lock()
	m.onCandidate = fn
	m.mu.Unlock()
}

func (m *mockSignalingTransport) Start(ctx context.Context) error {
	m.started.Store(true)
	return nil
}

func (m *mockSignalingTransport) Close() error {
	return nil
}

func (m *mockSignalingTransport) SentOffers() []*signaling.SignedOffer {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*signaling.SignedOffer{}, m.sentOffers...)
}

func (m *mockSignalingTransport) SentAnswers() []*signaling.SignedAnswer {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*signaling.SignedAnswer{}, m.sentAnswers...)
}

func (m *mockSignalingTransport) SentCandidates() []*signaling.ICECandidate {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*signaling.ICECandidate{}, m.sentCandidates...)
}

// mockAccessChecker реализует AccessChecker для тестов.
type mockAccessChecker struct {
	allowed map[protocol.Pubkey]bool
}

func newMockAccessChecker() *mockAccessChecker {
	return &mockAccessChecker{
		allowed: make(map[protocol.Pubkey]bool),
	}
}

func (m *mockAccessChecker) Allow(pubkey protocol.Pubkey) {
	m.allowed[pubkey] = true
}

func (m *mockAccessChecker) Deny(pubkey protocol.Pubkey) {
	m.allowed[pubkey] = false
}

func (m *mockAccessChecker) CanConnect(ctx context.Context, pubkey protocol.Pubkey) bool {
	allowed, exists := m.allowed[pubkey]
	if !exists {
		return true // По умолчанию разрешаем
	}
	return allowed
}

func generateTestKeys() (ed25519.PublicKey, ed25519.PrivateKey) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	return pub, priv
}

func TestNewPeerConnection(t *testing.T) {
	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)
	_, localPriv := generateTestKeys()

	transport := newMockSignalingTransport()

	pc, err := NewPeerConnection(remotePubkey, transport, localPriv)
	if err != nil {
		t.Fatalf("NewPeerConnection: %v", err)
	}

	if pc.RemotePubkey() != remotePubkey {
		t.Error("remote pubkey mismatch")
	}

	if pc.State() != StateDisconnected {
		t.Errorf("expected StateDisconnected, got %v", pc.State())
	}
}

func TestNewPeerConnection_ZeroPubkey(t *testing.T) {
	_, localPriv := generateTestKeys()
	transport := newMockSignalingTransport()

	_, err := NewPeerConnection(protocol.Pubkey{}, transport, localPriv)
	if err == nil {
		t.Error("expected error for zero pubkey")
	}
}

func TestNewPeerConnection_NilSignaling(t *testing.T) {
	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)
	_, localPriv := generateTestKeys()

	_, err := NewPeerConnection(remotePubkey, nil, localPriv)
	if !errors.Is(err, ErrNilSignaling) {
		t.Errorf("expected ErrNilSignaling, got %v", err)
	}
}

func TestNewPeerConnection_NilPrivateKey(t *testing.T) {
	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)
	transport := newMockSignalingTransport()

	_, err := NewPeerConnection(remotePubkey, transport, nil)
	if !errors.Is(err, ErrNilPrivateKey) {
		t.Errorf("expected ErrNilPrivateKey, got %v", err)
	}
}

func TestPeerConnection_Options(t *testing.T) {
	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)
	_, localPriv := generateTestKeys()
	transport := newMockSignalingTransport()
	accessChecker := newMockAccessChecker()

	var messageReceived []byte
	var stateChanged ConnectionState

	pc, err := NewPeerConnection(
		remotePubkey,
		transport,
		localPriv,
		WithICETimeout(60*time.Second),
		WithDataChannelLabel("test-channel"),
		WithAccessChecker(accessChecker),
		WithOnMessage(func(data []byte) {
			messageReceived = data
		}),
		WithOnStateChange(func(state ConnectionState) {
			stateChanged = state
		}),
		WithICEServers([]webrtc.ICEServer{
			{URLs: []string{"stun:stun.l.google.com:19302"}},
		}),
	)
	if err != nil {
		t.Fatalf("NewPeerConnection: %v", err)
	}

	if pc.config.ICETimeout != 60*time.Second {
		t.Errorf("ICETimeout: got %v, want 60s", pc.config.ICETimeout)
	}

	if pc.config.DataChannelLabel != "test-channel" {
		t.Errorf("DataChannelLabel: got %v, want test-channel", pc.config.DataChannelLabel)
	}

	if pc.config.Access != accessChecker {
		t.Error("Access checker mismatch")
	}

	// Проверяем callbacks
	if pc.config.OnMessage != nil {
		pc.config.OnMessage([]byte("test"))
		if string(messageReceived) != "test" {
			t.Error("OnMessage callback not working")
		}
	}

	if pc.config.OnStateChange != nil {
		pc.config.OnStateChange(StateConnected)
		if stateChanged != StateConnected {
			t.Error("OnStateChange callback not working")
		}
	}
}

func TestPeerConnection_AccessDenied(t *testing.T) {
	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)
	_, localPriv := generateTestKeys()
	transport := newMockSignalingTransport()
	accessChecker := newMockAccessChecker()
	accessChecker.Deny(remotePubkey)

	pc, err := NewPeerConnection(
		remotePubkey,
		transport,
		localPriv,
		WithAccessChecker(accessChecker),
	)
	if err != nil {
		t.Fatalf("NewPeerConnection: %v", err)
	}

	ctx := context.Background()
	err = pc.Dial(ctx)
	if err != ErrAccessDenied {
		t.Errorf("expected ErrAccessDenied, got %v", err)
	}
}

func TestPeerConnection_Close(t *testing.T) {
	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)
	_, localPriv := generateTestKeys()
	transport := newMockSignalingTransport()

	pc, err := NewPeerConnection(remotePubkey, transport, localPriv)
	if err != nil {
		t.Fatalf("NewPeerConnection: %v", err)
	}

	// First close
	if err := pc.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}

	// Second close should not error
	if err := pc.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	// State should be disconnected
	if pc.State() != StateDisconnected {
		t.Errorf("expected StateDisconnected, got %v", pc.State())
	}
}

func TestPeerConnection_SendBeforeConnected(t *testing.T) {
	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)
	_, localPriv := generateTestKeys()
	transport := newMockSignalingTransport()

	pc, err := NewPeerConnection(remotePubkey, transport, localPriv)
	if err != nil {
		t.Fatalf("NewPeerConnection: %v", err)
	}

	err = pc.Send([]byte("test"))
	if err != ErrInvalidState {
		t.Errorf("expected ErrInvalidState, got %v", err)
	}
}

func TestPeerConnection_AddICECandidateBeforePC(t *testing.T) {
	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)
	_, localPriv := generateTestKeys()
	transport := newMockSignalingTransport()

	pc, err := NewPeerConnection(remotePubkey, transport, localPriv)
	if err != nil {
		t.Fatalf("NewPeerConnection: %v", err)
	}

	candidate := signaling.NewICECandidate(&v1.ICECandidate{
		Candidate:     "candidate:1 1 UDP 2130706431 192.168.1.1 54321 typ host",
		SdpMid:        "0",
		SdpMlineIndex: 0,
	})

	err = pc.AddICECandidate(candidate)
	if err != ErrInvalidState {
		t.Errorf("expected ErrInvalidState, got %v", err)
	}
}

func TestPeerConnection_ClosedOperations(t *testing.T) {
	remotePub, _ := generateTestKeys()
	remotePubkey, _ := protocol.PubkeyFromEd25519(remotePub)
	_, localPriv := generateTestKeys()
	transport := newMockSignalingTransport()

	pc, err := NewPeerConnection(remotePubkey, transport, localPriv)
	if err != nil {
		t.Fatalf("NewPeerConnection: %v", err)
	}

	if err := pc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Dial after close
	ctx := context.Background()
	if err := pc.Dial(ctx); err != ErrPeerConnectionClosed {
		t.Errorf("Dial: expected ErrPeerConnectionClosed, got %v", err)
	}

	// Send after close
	if err := pc.Send([]byte("test")); err != ErrPeerConnectionClosed {
		t.Errorf("Send: expected ErrPeerConnectionClosed, got %v", err)
	}

	// AddICECandidate after close
	candidate := signaling.NewICECandidate(&v1.ICECandidate{
		Candidate: "candidate:1 1 UDP 2130706431 192.168.1.1 54321 typ host",
	})
	if err := pc.AddICECandidate(candidate); err != ErrPeerConnectionClosed {
		t.Errorf("AddICECandidate: expected ErrPeerConnectionClosed, got %v", err)
	}
}

func TestConnectionState_String(t *testing.T) {
	tests := []struct {
		state ConnectionState
		want  string
	}{
		{StateDisconnected, "disconnected"},
		{StateConnecting, "connecting"},
		{StateConnected, "connected"},
		{StateFailed, "failed"},
		{StateRelayFallback, "relay_fallback"},
		{ConnectionState(99), "unknown(99)"},
	}

	for _, tt := range tests {
		got := tt.state.String()
		if got != tt.want {
			t.Errorf("ConnectionState(%d).String() = %q, want %q", tt.state, got, tt.want)
		}
	}
}

func TestVerifySignedOffer(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	pubkey, _ := protocol.PubkeyFromEd25519(pub)

	offer, err := signaling.CreateSignedOffer(testSDP, priv)
	if err != nil {
		t.Fatalf("CreateSignedOffer: %v", err)
	}

	// Valid verification
	if err := VerifySignedOffer(offer, pubkey); err != nil {
		t.Errorf("VerifySignedOffer: %v", err)
	}

	// Wrong pubkey
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	otherPubkey, _ := protocol.PubkeyFromEd25519(otherPub)
	if err := VerifySignedOffer(offer, otherPubkey); err == nil {
		t.Error("expected error for wrong pubkey")
	}
}

func TestVerifySignedAnswer(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	pubkey, _ := protocol.PubkeyFromEd25519(pub)

	answer, err := signaling.CreateSignedAnswer(testSDP, priv)
	if err != nil {
		t.Fatalf("CreateSignedAnswer: %v", err)
	}

	// Valid verification
	if err := VerifySignedAnswer(answer, pubkey); err != nil {
		t.Errorf("VerifySignedAnswer: %v", err)
	}

	// Wrong pubkey
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	otherPubkey, _ := protocol.PubkeyFromEd25519(otherPub)
	if err := VerifySignedAnswer(answer, otherPubkey); err == nil {
		t.Error("expected error for wrong pubkey")
	}
}

func TestVerifyRemoteFingerprintFromSDP(t *testing.T) {
	fingerprint := []byte{1, 2, 3, 4, 5, 6, 7, 8}

	// Same fingerprint
	if err := VerifyRemoteFingerprintFromSDP(fingerprint, fingerprint); err != nil {
		t.Errorf("same fingerprint: %v", err)
	}

	// Different fingerprint
	other := []byte{8, 7, 6, 5, 4, 3, 2, 1}
	if err := VerifyRemoteFingerprintFromSDP(fingerprint, other); err != ErrFingerprintMismatch {
		t.Errorf("expected ErrFingerprintMismatch, got %v", err)
	}
}

// testSDP валидный SDP с DTLS fingerprint для тестов.
const testSDP = `v=0
o=- 1234567890 2 IN IP4 127.0.0.1
s=-
t=0 0
a=group:BUNDLE 0
a=extmap-allow-mixed
a=msid-semantic: WMS
m=application 9 UDP/DTLS/SCTP webrtc-datachannel
c=IN IP4 0.0.0.0
a=ice-ufrag:abcd
a=ice-pwd:abcdefghijklmnopqrstuvwx
a=ice-options:trickle
a=fingerprint:sha-256 AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89
a=setup:actpass
a=mid:0
a=sctp-port:5000
a=max-message-size:262144
`
