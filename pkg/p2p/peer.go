package p2p

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/p2p/signaling"
	"github.com/quill-im/quill/pkg/protocol"
)

// PeerConnection обёртка над webrtc.PeerConnection для P2P соединений.
type PeerConnection struct {
	remotePubkey protocol.Pubkey
	config       Config

	mu          sync.RWMutex
	pc          *webrtc.PeerConnection
	dataChannel *webrtc.DataChannel
	state       ConnectionState

	// Expected remote fingerprint для верификации.
	expectedRemoteFingerprint []byte

	// Lifecycle.
	closed   atomic.Bool
	closedCh chan struct{}
}

// NewPeerConnection создаёт новый PeerConnection.
func NewPeerConnection(remotePubkey protocol.Pubkey, signalingTransport signaling.Transport, privateKey ed25519.PrivateKey, opts ...Option) (*PeerConnection, error) {
	if remotePubkey.IsZero() {
		return nil, fmt.Errorf("remote pubkey is zero")
	}

	cfg := Config{
		Signaling:  signalingTransport,
		PrivateKey: privateKey,
	}

	for _, opt := range opts {
		opt(&cfg)
	}

	cfg.applyDefaults()

	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("validate config: %w", err)
	}

	return &PeerConnection{
		remotePubkey: remotePubkey,
		config:       cfg,
		state:        StateDisconnected,
		closedCh:     make(chan struct{}),
	}, nil
}

// RemotePubkey возвращает pubkey удалённой стороны.
func (p *PeerConnection) RemotePubkey() protocol.Pubkey {
	return p.remotePubkey
}

// State возвращает текущее состояние соединения.
func (p *PeerConnection) State() ConnectionState {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.state
}

// setState устанавливает состояние и вызывает callback.
func (p *PeerConnection) setState(state ConnectionState) {
	p.mu.Lock()
	oldState := p.state
	p.state = state
	p.mu.Unlock()

	if oldState != state {
		slog.Debug("peer connection state changed",
			slog.String("remote", p.remotePubkey.String()),
			slog.String("old", oldState.String()),
			slog.String("new", state.String()),
		)

		if p.config.OnStateChange != nil {
			p.config.OnStateChange(state)
		}
	}
}

// Dial инициирует соединение с удалённым peer (offerer role).
func (p *PeerConnection) Dial(ctx context.Context) error {
	if p.closed.Load() {
		return ErrPeerConnectionClosed
	}

	p.mu.Lock()
	if p.state != StateDisconnected {
		p.mu.Unlock()
		if p.state == StateConnecting {
			return ErrAlreadyConnecting
		}
		return ErrAlreadyConnected
	}
	p.mu.Unlock()

	// Проверяем access control.
	if p.config.Access != nil && !p.config.Access.CanConnect(ctx, p.remotePubkey) {
		slog.Info("dial rejected by access control",
			slog.String("remote", p.remotePubkey.String()),
		)
		return ErrAccessDenied
	}

	p.setState(StateConnecting)

	// Создаём WebRTC PeerConnection.
	if err := p.createPeerConnection(); err != nil {
		p.setState(StateFailed)
		return fmt.Errorf("create peer connection: %w", err)
	}

	// Создаём data channel (offerer создаёт).
	if err := p.createDataChannel(); err != nil {
		p.setState(StateFailed)
		return fmt.Errorf("create data channel: %w", err)
	}

	// Создаём offer.
	offer, err := p.pc.CreateOffer(nil)
	if err != nil {
		p.setState(StateFailed)
		return fmt.Errorf("create offer: %w", err)
	}

	// Устанавливаем local description.
	if err := p.pc.SetLocalDescription(offer); err != nil {
		p.setState(StateFailed)
		return fmt.Errorf("set local description: %w", err)
	}

	// Ждём ICE gathering.
	gatherComplete := webrtc.GatheringCompletePromise(p.pc)

	select {
	case <-ctx.Done():
		p.setState(StateFailed)
		return ctx.Err()
	case <-p.closedCh:
		return ErrPeerConnectionClosed
	case <-gatherComplete:
	}

	// Проверяем что соединение не было закрыто (glare resolution).
	if p.closed.Load() {
		return ErrPeerConnectionClosed
	}

	// Создаём подписанный offer.
	p.mu.RLock()
	pc := p.pc
	p.mu.RUnlock()

	if pc == nil {
		return ErrPeerConnectionClosed
	}

	localDesc := pc.LocalDescription()
	if localDesc == nil {
		p.setState(StateFailed)
		return errors.New("local description not set")
	}

	signedOffer, err := signaling.CreateSignedOffer(localDesc.SDP, p.config.PrivateKey)
	if err != nil {
		p.setState(StateFailed)
		return fmt.Errorf("create signed offer: %w", err)
	}

	// Отправляем offer.
	if err := p.config.Signaling.SendOffer(ctx, p.remotePubkey, signedOffer); err != nil {
		p.setState(StateFailed)
		return fmt.Errorf("send offer: %w", err)
	}

	slog.Debug("offer sent",
		slog.String("remote", p.remotePubkey.String()),
	)

	return nil
}

// Accept принимает входящий offer и создаёт answer (answerer role).
func (p *PeerConnection) Accept(ctx context.Context, offer *signaling.SignedOffer) error {
	if p.closed.Load() {
		return ErrPeerConnectionClosed
	}

	p.mu.Lock()
	if p.state != StateDisconnected {
		p.mu.Unlock()
		if p.state == StateConnecting {
			return ErrAlreadyConnecting
		}
		return ErrAlreadyConnected
	}
	p.mu.Unlock()

	// Проверяем access control.
	if p.config.Access != nil && !p.config.Access.CanConnect(ctx, p.remotePubkey) {
		slog.Info("accept rejected by access control",
			slog.String("remote", p.remotePubkey.String()),
		)
		return ErrAccessDenied
	}

	p.setState(StateConnecting)

	// Сохраняем ожидаемый fingerprint для верификации.
	p.expectedRemoteFingerprint = offer.Fingerprint()

	// Создаём WebRTC PeerConnection.
	if err := p.createPeerConnection(); err != nil {
		p.setState(StateFailed)
		return fmt.Errorf("create peer connection: %w", err)
	}

	// Устанавливаем remote description.
	remoteDesc := webrtc.SessionDescription{
		Type: webrtc.SDPTypeOffer,
		SDP:  offer.SDP(),
	}
	if err := p.pc.SetRemoteDescription(remoteDesc); err != nil {
		p.setState(StateFailed)
		return fmt.Errorf("set remote description: %w", err)
	}

	// Создаём answer.
	answer, err := p.pc.CreateAnswer(nil)
	if err != nil {
		p.setState(StateFailed)
		return fmt.Errorf("create answer: %w", err)
	}

	// Устанавливаем local description.
	if err := p.pc.SetLocalDescription(answer); err != nil {
		p.setState(StateFailed)
		return fmt.Errorf("set local description: %w", err)
	}

	// Ждём ICE gathering.
	gatherComplete := webrtc.GatheringCompletePromise(p.pc)

	select {
	case <-ctx.Done():
		p.setState(StateFailed)
		return ctx.Err()
	case <-gatherComplete:
	}

	// Создаём подписанный answer.
	signedAnswer, err := signaling.CreateSignedAnswer(p.pc.LocalDescription().SDP, p.config.PrivateKey)
	if err != nil {
		p.setState(StateFailed)
		return fmt.Errorf("create signed answer: %w", err)
	}

	// Отправляем answer.
	if err := p.config.Signaling.SendAnswer(ctx, p.remotePubkey, signedAnswer); err != nil {
		p.setState(StateFailed)
		return fmt.Errorf("send answer: %w", err)
	}

	slog.Debug("answer sent",
		slog.String("remote", p.remotePubkey.String()),
	)

	return nil
}

// HandleAnswer обрабатывает входящий answer (для offerer).
func (p *PeerConnection) HandleAnswer(answer *signaling.SignedAnswer) error {
	if p.closed.Load() {
		return ErrPeerConnectionClosed
	}

	p.mu.RLock()
	pc := p.pc
	state := p.state
	p.mu.RUnlock()

	if state != StateConnecting {
		return ErrInvalidState
	}

	if pc == nil {
		return ErrInvalidState
	}

	// Сохраняем ожидаемый fingerprint для верификации.
	p.expectedRemoteFingerprint = answer.Fingerprint()

	// Устанавливаем remote description.
	remoteDesc := webrtc.SessionDescription{
		Type: webrtc.SDPTypeAnswer,
		SDP:  answer.SDP(),
	}
	if err := pc.SetRemoteDescription(remoteDesc); err != nil {
		return fmt.Errorf("set remote description: %w", err)
	}

	slog.Debug("answer received",
		slog.String("remote", p.remotePubkey.String()),
	)

	return nil
}

// AddICECandidate добавляет ICE candidate.
func (p *PeerConnection) AddICECandidate(candidate *signaling.ICECandidate) error {
	if p.closed.Load() {
		return ErrPeerConnectionClosed
	}

	p.mu.RLock()
	pc := p.pc
	p.mu.RUnlock()

	if pc == nil {
		return ErrInvalidState
	}

	sdpMLineIndex := uint16(candidate.SdpMlineIndex)
	iceCandidate := webrtc.ICECandidateInit{
		Candidate:     candidate.Candidate,
		SDPMid:        &candidate.SdpMid,
		SDPMLineIndex: &sdpMLineIndex,
	}

	if err := pc.AddICECandidate(iceCandidate); err != nil {
		return fmt.Errorf("add ICE candidate: %w", err)
	}

	return nil
}

// Send отправляет данные через data channel.
func (p *PeerConnection) Send(data []byte) error {
	if p.closed.Load() {
		return ErrPeerConnectionClosed
	}

	p.mu.RLock()
	dc := p.dataChannel
	state := p.state
	p.mu.RUnlock()

	if state != StateConnected && state != StateRelayFallback {
		return ErrInvalidState
	}

	if dc == nil {
		return ErrDataChannelNotReady
	}

	if dc.ReadyState() != webrtc.DataChannelStateOpen {
		return ErrDataChannelNotReady
	}

	if err := dc.Send(data); err != nil {
		return fmt.Errorf("send data: %w", err)
	}

	return nil
}

// Close закрывает соединение.
func (p *PeerConnection) Close() error {
	if !p.closed.CompareAndSwap(false, true) {
		return nil
	}

	close(p.closedCh)

	p.mu.Lock()
	pc := p.pc
	p.pc = nil
	p.dataChannel = nil
	p.mu.Unlock()

	p.setState(StateDisconnected)

	if pc != nil {
		if err := pc.Close(); err != nil {
			return fmt.Errorf("close peer connection: %w", err)
		}
	}

	slog.Debug("peer connection closed",
		slog.String("remote", p.remotePubkey.String()),
	)

	return nil
}

// createPeerConnection создаёт WebRTC PeerConnection.
func (p *PeerConnection) createPeerConnection() error {
	config := webrtc.Configuration{
		ICEServers: p.config.ICEServers,
	}

	pc, err := webrtc.NewPeerConnection(config)
	if err != nil {
		return fmt.Errorf("new peer connection: %w", err)
	}

	// Обработчик изменения состояния ICE.
	pc.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		slog.Debug("ICE connection state changed",
			slog.String("remote", p.remotePubkey.String()),
			slog.String("state", state.String()),
		)

		switch state {
		case webrtc.ICEConnectionStateConnected:
			// Проверяем fingerprint при установке соединения.
			if err := p.verifyRemoteFingerprint(); err != nil {
				slog.Warn("fingerprint verification failed",
					slog.String("remote", p.remotePubkey.String()),
					slog.String("error", err.Error()),
				)
				p.setState(StateFailed)
				_ = p.Close()
				return
			}
			p.setState(StateConnected)

		case webrtc.ICEConnectionStateFailed:
			p.setState(StateFailed)

		case webrtc.ICEConnectionStateDisconnected:
			p.setState(StateDisconnected)

		case webrtc.ICEConnectionStateClosed:
			p.setState(StateDisconnected)
		}
	})

	// Обработчик ICE candidates.
	pc.OnICECandidate(func(candidate *webrtc.ICECandidate) {
		if candidate == nil {
			return
		}

		// Конвертируем pion ICECandidate в наш protobuf ICECandidate.
		pbCandidate := &v1.ICECandidate{
			Candidate: candidate.ToJSON().Candidate,
		}
		if candidate.ToJSON().SDPMid != nil {
			pbCandidate.SdpMid = *candidate.ToJSON().SDPMid
		}
		if candidate.ToJSON().SDPMLineIndex != nil {
			pbCandidate.SdpMlineIndex = uint32(*candidate.ToJSON().SDPMLineIndex)
		}

		iceCandidate := signaling.NewICECandidate(pbCandidate)

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := p.config.Signaling.SendCandidate(ctx, p.remotePubkey, iceCandidate); err != nil {
			slog.Debug("send ICE candidate",
				slog.String("remote", p.remotePubkey.String()),
				slog.String("error", err.Error()),
			)
		}
	})

	// Обработчик входящих data channels (для answerer).
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		slog.Debug("data channel received",
			slog.String("remote", p.remotePubkey.String()),
			slog.String("label", dc.Label()),
		)

		p.setupDataChannel(dc)
	})

	p.mu.Lock()
	p.pc = pc
	p.mu.Unlock()

	return nil
}

// createDataChannel создаёт data channel (для offerer).
func (p *PeerConnection) createDataChannel() error {
	p.mu.RLock()
	pc := p.pc
	p.mu.RUnlock()

	if pc == nil {
		return ErrInvalidState
	}

	dc, err := pc.CreateDataChannel(p.config.DataChannelLabel, nil)
	if err != nil {
		return fmt.Errorf("create data channel: %w", err)
	}

	p.setupDataChannel(dc)

	return nil
}

// setupDataChannel настраивает обработчики data channel.
func (p *PeerConnection) setupDataChannel(dc *webrtc.DataChannel) {
	dc.OnOpen(func() {
		slog.Debug("data channel opened",
			slog.String("remote", p.remotePubkey.String()),
			slog.String("label", dc.Label()),
		)

		p.mu.Lock()
		p.dataChannel = dc
		p.mu.Unlock()
	})

	dc.OnClose(func() {
		slog.Debug("data channel closed",
			slog.String("remote", p.remotePubkey.String()),
			slog.String("label", dc.Label()),
		)

		p.mu.Lock()
		p.dataChannel = nil
		p.mu.Unlock()
	})

	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		if p.config.OnMessage != nil {
			p.config.OnMessage(msg.Data)
		}
	})

	dc.OnError(func(err error) {
		slog.Debug("data channel error",
			slog.String("remote", p.remotePubkey.String()),
			slog.String("error", err.Error()),
		)
	})
}

// verifyRemoteFingerprint проверяет fingerprint удалённой стороны на DTLS уровне.
// Это defense-in-depth проверка: fingerprint уже верифицирован на signaling уровне
// (подписан ed25519), здесь мы сверяем что DTLS certificate соответствует заявленному.
func (p *PeerConnection) verifyRemoteFingerprint() error {
	if p.expectedRemoteFingerprint == nil {
		// Нет ожидаемого fingerprint — пропускаем проверку.
		return nil
	}

	p.mu.RLock()
	pc := p.pc
	p.mu.RUnlock()

	if pc == nil {
		return ErrInvalidState
	}

	// Получаем DTLS transport через SCTP.
	sctp := pc.SCTP()
	if sctp == nil {
		slog.Debug("SCTP transport not available, skipping DTLS fingerprint verification",
			slog.String("remote", p.remotePubkey.String()),
		)
		return nil
	}

	dtls := sctp.Transport()
	if dtls == nil {
		slog.Debug("DTLS transport not available, skipping DTLS fingerprint verification",
			slog.String("remote", p.remotePubkey.String()),
		)
		return nil
	}

	// Получаем raw certificate удалённой стороны.
	remoteCertBytes := dtls.GetRemoteCertificate()
	if len(remoteCertBytes) == 0 {
		slog.Debug("remote certificate not yet available, skipping DTLS fingerprint verification",
			slog.String("remote", p.remotePubkey.String()),
		)
		return nil
	}

	// Парсим X.509 certificate.
	remoteCert, err := x509.ParseCertificate(remoteCertBytes)
	if err != nil {
		return fmt.Errorf("parse remote certificate: %w", err)
	}

	// Вычисляем SHA-256 fingerprint от DER-encoded certificate.
	actualFingerprint := sha256.Sum256(remoteCert.Raw)

	// Сравниваем с ожидаемым fingerprint в constant time.
	if subtle.ConstantTimeCompare(actualFingerprint[:], p.expectedRemoteFingerprint) != 1 {
		slog.Warn("DTLS fingerprint mismatch",
			slog.String("remote", p.remotePubkey.String()),
		)
		return ErrFingerprintMismatch
	}

	slog.Debug("DTLS fingerprint verified",
		slog.String("remote", p.remotePubkey.String()),
	)

	return nil
}

// WaitConnected ожидает установки соединения.
func (p *PeerConnection) WaitConnected(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.closedCh:
			return ErrPeerConnectionClosed
		case <-time.After(100 * time.Millisecond):
			state := p.State()
			switch state {
			case StateConnected, StateRelayFallback:
				return nil
			case StateFailed:
				return ErrICEFailed
			case StateDisconnected:
				// Может быть ещё не начали подключаться.
			}
		}
	}
}

// IsRelay возвращает true если соединение через relay (TURN).
func (p *PeerConnection) IsRelay() bool {
	p.mu.RLock()
	pc := p.pc
	p.mu.RUnlock()

	if pc == nil {
		return false
	}

	stats := pc.GetStats()
	for _, stat := range stats {
		if pair, ok := stat.(webrtc.ICECandidatePairStats); ok {
			if pair.State == webrtc.StatsICECandidatePairStateSucceeded {
				// Проверяем тип candidates.
				for _, s := range stats {
					if local, ok := s.(webrtc.ICECandidateStats); ok {
						if local.ID == pair.LocalCandidateID {
							return local.CandidateType == webrtc.ICECandidateTypeRelay
						}
					}
				}
			}
		}
	}

	return false
}

// VerifySignedOffer верифицирует подпись offer от указанного pubkey.
func VerifySignedOffer(offer *signaling.SignedOffer, fromPubkey protocol.Pubkey) error {
	return signaling.ValidateSignedOffer(offer, fromPubkey)
}

// VerifySignedAnswer верифицирует подпись answer от указанного pubkey.
func VerifySignedAnswer(answer *signaling.SignedAnswer, fromPubkey protocol.Pubkey) error {
	return signaling.ValidateSignedAnswer(answer, fromPubkey)
}

// VerifyRemoteFingerprintFromSDP проверяет что fingerprint в signed message
// совпадает с ожидаемым fingerprint удалённой стороны.
func VerifyRemoteFingerprintFromSDP(expectedFingerprint, actualFingerprint []byte) error {
	if subtle.ConstantTimeCompare(expectedFingerprint, actualFingerprint) != 1 {
		return ErrFingerprintMismatch
	}
	return nil
}
