package p2p

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"fmt"
	"log/slog"
	"sync"

	"github.com/pion/webrtc/v4"
	"github.com/quill-im/quill/pkg/p2p/signaling"
	"github.com/quill-im/quill/pkg/protocol"
)

// PeerManager управляет множеством P2P соединений.
// Потокобезопасен.
type PeerManager struct {
	signaling  signaling.Transport
	privateKey ed25519.PrivateKey
	access     AccessChecker

	mu    sync.RWMutex
	peers map[protocol.Pubkey]*PeerConnection

	// Конфигурация.
	iceServers       []webrtc.ICEServer
	dataChannelLabel string

	// Callbacks.
	onEvent func(Event)

	// Lifecycle.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// ManagerOption функциональная опция для PeerManager.
type ManagerOption func(*PeerManager)

// WithManagerICEServers устанавливает STUN/TURN серверы для всех соединений.
func WithManagerICEServers(servers []webrtc.ICEServer) ManagerOption {
	return func(m *PeerManager) {
		m.iceServers = servers
	}
}

// WithManagerDataChannelLabel устанавливает название data channel.
func WithManagerDataChannelLabel(label string) ManagerOption {
	return func(m *PeerManager) {
		m.dataChannelLabel = label
	}
}

// WithOnEvent устанавливает callback для событий.
func WithOnEvent(fn func(Event)) ManagerOption {
	return func(m *PeerManager) {
		m.onEvent = fn
	}
}

// NewPeerManager создаёт новый PeerManager.
func NewPeerManager(
	signalingTransport signaling.Transport,
	privateKey ed25519.PrivateKey,
	access AccessChecker,
	opts ...ManagerOption,
) (*PeerManager, error) {
	if signalingTransport == nil {
		return nil, ErrNilSignaling
	}
	if privateKey == nil {
		return nil, ErrNilPrivateKey
	}

	ctx, cancel := context.WithCancel(context.Background())

	m := &PeerManager{
		signaling:        signalingTransport,
		privateKey:       privateKey,
		access:           access,
		peers:            make(map[protocol.Pubkey]*PeerConnection),
		dataChannelLabel: DefaultDataChannelLabel,
		ctx:              ctx,
		cancel:           cancel,
	}

	for _, opt := range opts {
		opt(m)
	}

	// Регистрируем обработчики signaling.
	signalingTransport.OnOffer(m.handleOffer)
	signalingTransport.OnAnswer(m.handleAnswer)
	signalingTransport.OnCandidate(m.handleCandidate)

	return m, nil
}

// Start запускает PeerManager.
func (m *PeerManager) Start(ctx context.Context) error {
	return m.signaling.Start(ctx)
}

// Connect инициирует соединение с peer.
func (m *PeerManager) Connect(ctx context.Context, remotePubkey protocol.Pubkey) error {
	// Проверяем access control.
	if m.access != nil && !m.access.CanConnect(ctx, remotePubkey) {
		m.emitEvent(EventAccessDenied{
			RemotePubkey: remotePubkey,
			Reason:       "access_denied",
		})
		return ErrAccessDenied
	}

	// Проверяем существующее соединение.
	m.mu.RLock()
	existing, exists := m.peers[remotePubkey]
	m.mu.RUnlock()

	if exists {
		state := existing.State()
		if state == StateConnecting {
			return ErrAlreadyConnecting
		}
		if state == StateConnected || state == StateRelayFallback {
			return ErrAlreadyConnected
		}
	}

	// Создаём новое соединение.
	pc, err := m.createPeerConnection(remotePubkey)
	if err != nil {
		return fmt.Errorf("create peer connection: %w", err)
	}

	m.mu.Lock()
	m.peers[remotePubkey] = pc
	m.mu.Unlock()

	// Инициируем соединение.
	if err := pc.Dial(ctx); err != nil {
		m.mu.Lock()
		delete(m.peers, remotePubkey)
		m.mu.Unlock()
		return fmt.Errorf("dial: %w", err)
	}

	return nil
}

// Disconnect разрывает соединение с peer.
func (m *PeerManager) Disconnect(remotePubkey protocol.Pubkey) error {
	m.mu.Lock()
	pc, exists := m.peers[remotePubkey]
	if exists {
		delete(m.peers, remotePubkey)
	}
	m.mu.Unlock()

	if !exists {
		return nil
	}

	if err := pc.Close(); err != nil {
		return fmt.Errorf("close peer connection: %w", err)
	}

	m.emitEvent(EventDisconnected{
		RemotePubkey: remotePubkey,
		Reason:       "manual_disconnect",
	})

	return nil
}

// Send отправляет данные peer.
func (m *PeerManager) Send(remotePubkey protocol.Pubkey, data []byte) error {
	m.mu.RLock()
	pc, exists := m.peers[remotePubkey]
	m.mu.RUnlock()

	if !exists {
		return ErrPeerNotFound
	}

	if err := pc.Send(data); err != nil {
		return fmt.Errorf("send: %w", err)
	}

	return nil
}

// GetPeer возвращает PeerConnection по pubkey.
func (m *PeerManager) GetPeer(remotePubkey protocol.Pubkey) (*PeerConnection, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	pc, exists := m.peers[remotePubkey]
	return pc, exists
}

// Peers возвращает список всех активных peers.
func (m *PeerManager) Peers() []protocol.Pubkey {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]protocol.Pubkey, 0, len(m.peers))
	for pubkey := range m.peers {
		result = append(result, pubkey)
	}
	return result
}

// ConnectedPeers возвращает список подключённых peers.
func (m *PeerManager) ConnectedPeers() []protocol.Pubkey {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []protocol.Pubkey
	for pubkey, pc := range m.peers {
		state := pc.State()
		if state == StateConnected || state == StateRelayFallback {
			result = append(result, pubkey)
		}
	}
	return result
}

// Close останавливает PeerManager и закрывает все соединения.
func (m *PeerManager) Close() error {
	m.cancel()

	// Закрываем все peer connections.
	m.mu.Lock()
	peers := make([]*PeerConnection, 0, len(m.peers))
	for _, pc := range m.peers {
		peers = append(peers, pc)
	}
	m.peers = make(map[protocol.Pubkey]*PeerConnection)
	m.mu.Unlock()

	var lastErr error
	for _, pc := range peers {
		if err := pc.Close(); err != nil {
			lastErr = err
		}
	}

	m.wg.Wait()

	if err := m.signaling.Close(); err != nil && lastErr == nil {
		lastErr = err
	}

	return lastErr
}

// handleOffer обрабатывает входящий offer.
func (m *PeerManager) handleOffer(fromPubkey protocol.Pubkey, offer *signaling.SignedOffer) {
	slog.Debug("received offer",
		slog.String("from", fromPubkey.String()),
	)

	// Проверяем access control.
	if m.access != nil && !m.access.CanConnect(m.ctx, fromPubkey) {
		slog.Info("incoming offer rejected by access control",
			slog.String("from", fromPubkey.String()),
		)
		m.emitEvent(EventAccessDenied{
			RemotePubkey: fromPubkey,
			Reason:       "access_denied",
		})
		return
	}

	// Верифицируем подпись.
	if err := signaling.ValidateSignedOffer(offer, fromPubkey); err != nil {
		slog.Warn("invalid offer signature",
			slog.String("from", fromPubkey.String()),
			slog.String("error", err.Error()),
		)
		m.emitEvent(EventError{
			RemotePubkey: fromPubkey,
			Error:        fmt.Errorf("invalid offer signature: %w", err),
		})
		return
	}

	m.emitEvent(EventIncomingRequest{RemotePubkey: fromPubkey})

	// Проверяем существующее соединение.
	m.mu.RLock()
	existing, exists := m.peers[fromPubkey]
	m.mu.RUnlock()

	if exists {
		state := existing.State()
		if state == StateConnected || state == StateRelayFallback {
			slog.Debug("already connected, ignoring offer",
				slog.String("from", fromPubkey.String()),
			)
			return
		}
		// Если connecting — применяем glare resolution (меньший pubkey выигрывает).
		if state == StateConnecting {
			localPubkey, err := protocol.PubkeyFromEd25519(m.privateKey.Public().(ed25519.PublicKey))
			if err != nil {
				slog.Error("failed to convert local pubkey", slog.Any("error", err))
				return
			}
			if bytes.Compare(localPubkey.Bytes(), fromPubkey.Bytes()) < 0 {
				slog.Debug("glare resolution: local wins, ignoring offer",
					slog.String("from", fromPubkey.String()),
				)
				return
			}
			// Remote выигрывает — закрываем локальное соединение.
			slog.Debug("glare resolution: remote wins, closing local",
				slog.String("from", fromPubkey.String()),
			)
			_ = existing.Close()
		}
	}

	// Создаём новое соединение и принимаем offer.
	pc, err := m.createPeerConnection(fromPubkey)
	if err != nil {
		slog.Error("create peer connection",
			slog.String("from", fromPubkey.String()),
			slog.String("error", err.Error()),
		)
		m.emitEvent(EventError{
			RemotePubkey: fromPubkey,
			Error:        fmt.Errorf("create peer connection: %w", err),
		})
		return
	}

	m.mu.Lock()
	m.peers[fromPubkey] = pc
	m.mu.Unlock()

	if err := pc.Accept(m.ctx, offer); err != nil {
		slog.Error("accept offer",
			slog.String("from", fromPubkey.String()),
			slog.String("error", err.Error()),
		)
		m.mu.Lock()
		delete(m.peers, fromPubkey)
		m.mu.Unlock()
		_ = pc.Close()
		m.emitEvent(EventError{
			RemotePubkey: fromPubkey,
			Error:        fmt.Errorf("accept offer: %w", err),
		})
	}
}

// handleAnswer обрабатывает входящий answer.
func (m *PeerManager) handleAnswer(fromPubkey protocol.Pubkey, answer *signaling.SignedAnswer) {
	slog.Debug("received answer",
		slog.String("from", fromPubkey.String()),
	)

	m.mu.RLock()
	pc, exists := m.peers[fromPubkey]
	m.mu.RUnlock()

	if !exists {
		slog.Warn("received answer for unknown peer",
			slog.String("from", fromPubkey.String()),
		)
		return
	}

	// Верифицируем подпись.
	if err := signaling.ValidateSignedAnswer(answer, fromPubkey); err != nil {
		slog.Warn("invalid answer signature",
			slog.String("from", fromPubkey.String()),
			slog.String("error", err.Error()),
		)
		m.emitEvent(EventError{
			RemotePubkey: fromPubkey,
			Error:        fmt.Errorf("invalid answer signature: %w", err),
		})
		return
	}

	if err := pc.HandleAnswer(answer); err != nil {
		slog.Error("handle answer",
			slog.String("from", fromPubkey.String()),
			slog.String("error", err.Error()),
		)
		m.emitEvent(EventError{
			RemotePubkey: fromPubkey,
			Error:        fmt.Errorf("handle answer: %w", err),
		})
	}
}

// handleCandidate обрабатывает входящий ICE candidate.
func (m *PeerManager) handleCandidate(fromPubkey protocol.Pubkey, candidate *signaling.ICECandidate) {
	m.mu.RLock()
	pc, exists := m.peers[fromPubkey]
	m.mu.RUnlock()

	if !exists {
		slog.Debug("received candidate for unknown peer",
			slog.String("from", fromPubkey.String()),
		)
		return
	}

	if err := pc.AddICECandidate(candidate); err != nil {
		slog.Debug("add ICE candidate",
			slog.String("from", fromPubkey.String()),
			slog.String("error", err.Error()),
		)
	}
}

// createPeerConnection создаёт настроенный PeerConnection.
func (m *PeerManager) createPeerConnection(remotePubkey protocol.Pubkey) (*PeerConnection, error) {
	opts := []Option{
		WithOnMessage(func(data []byte) {
			m.emitEvent(EventMessageReceived{
				RemotePubkey: remotePubkey,
				Data:         data,
			})
		}),
		WithOnStateChange(func(state ConnectionState) {
			m.handleStateChange(remotePubkey, state)
		}),
	}

	if len(m.iceServers) > 0 {
		opts = append(opts, WithICEServers(m.iceServers))
	}

	if m.dataChannelLabel != "" {
		opts = append(opts, WithDataChannelLabel(m.dataChannelLabel))
	}

	if m.access != nil {
		opts = append(opts, WithAccessChecker(m.access))
	}

	return NewPeerConnection(remotePubkey, m.signaling, m.privateKey, opts...)
}

// handleStateChange обрабатывает изменение состояния соединения.
func (m *PeerManager) handleStateChange(remotePubkey protocol.Pubkey, state ConnectionState) {
	slog.Debug("peer state changed",
		slog.String("remote", remotePubkey.String()),
		slog.String("state", state.String()),
	)

	switch state {
	case StateConnecting:
		m.emitEvent(EventICEProgress{
			RemotePubkey: remotePubkey,
			State:        "connecting",
		})

	case StateConnected:
		m.mu.RLock()
		pc, exists := m.peers[remotePubkey]
		m.mu.RUnlock()

		direct := true
		if exists {
			direct = !pc.IsRelay()
		}

		m.emitEvent(EventConnected{
			RemotePubkey: remotePubkey,
			Direct:       direct,
		})

	case StateRelayFallback:
		m.emitEvent(EventConnectionTypeChanged{
			RemotePubkey: remotePubkey,
			Direct:       false,
		})

	case StateFailed:
		m.emitEvent(EventError{
			RemotePubkey: remotePubkey,
			Error:        ErrICEFailed,
		})
		// Удаляем из peers.
		m.mu.Lock()
		delete(m.peers, remotePubkey)
		m.mu.Unlock()

	case StateDisconnected:
		m.emitEvent(EventDisconnected{
			RemotePubkey: remotePubkey,
			Reason:       "disconnected",
		})
		// Удаляем из peers.
		m.mu.Lock()
		delete(m.peers, remotePubkey)
		m.mu.Unlock()
	}
}

// emitEvent отправляет событие в callback.
func (m *PeerManager) emitEvent(event Event) {
	if m.onEvent != nil {
		m.onEvent(event)
	}
}
