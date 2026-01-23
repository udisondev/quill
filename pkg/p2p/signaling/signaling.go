package signaling

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/protocol"
	"google.golang.org/protobuf/proto"
)

// transport реализует Transport через MessageTransport.
type transport struct {
	conn       MessageTransport
	privateKey ed25519.PrivateKey

	// Message counters for unique IDs
	msgCounter   atomic.Uint64
	nonceCounter atomic.Uint64

	// Callbacks
	mu          sync.RWMutex
	onOffer     func(protocol.Pubkey, *SignedOffer)
	onAnswer    func(protocol.Pubkey, *SignedAnswer)
	onCandidate func(protocol.Pubkey, *ICECandidate)

	// Rate limiting для candidates (per peer)
	candidateLimiters sync.Map // protocol.Pubkey -> *candidateLimiter

	// Lifecycle
	started atomic.Bool
	stopCh  chan struct{}
	wg      sync.WaitGroup
}

// candidateLimiter отслеживает rate limit для одного peer.
type candidateLimiter struct {
	mu          sync.Mutex
	count       int
	windowStart time.Time
	lastActive  time.Time
}

// NewTransport создаёт новый SignalingTransport.
func NewTransport(conn MessageTransport, privateKey ed25519.PrivateKey) Transport {
	return &transport{
		conn:       conn,
		privateKey: privateKey,
		stopCh:     make(chan struct{}),
	}
}

// SendOffer отправляет подписанный SDP offer.
func (t *transport) SendOffer(ctx context.Context, toPubkey protocol.Pubkey, offer *SignedOffer) error {
	if toPubkey.IsZero() {
		return ErrNoPubkey
	}

	if offer == nil || offer.SignedOffer == nil {
		return fmt.Errorf("offer is nil")
	}

	content, err := proto.Marshal(offer.Proto())
	if err != nil {
		return fmt.Errorf("marshal offer: %w", err)
	}

	msg := &pb.ClientMessage{
		Type:      pb.ClientMessage_TYPE_WEBRTC_OFFER,
		MsgId:     t.msgCounter.Add(1),
		Timestamp: time.Now().UnixMilli(),
		Content:   content,
	}

	return t.sendMessage(ctx, toPubkey, msg)
}

// SendAnswer отправляет подписанный SDP answer.
func (t *transport) SendAnswer(ctx context.Context, toPubkey protocol.Pubkey, answer *SignedAnswer) error {
	if toPubkey.IsZero() {
		return ErrNoPubkey
	}

	if answer == nil || answer.SignedAnswer == nil {
		return fmt.Errorf("answer is nil")
	}

	content, err := proto.Marshal(answer.Proto())
	if err != nil {
		return fmt.Errorf("marshal answer: %w", err)
	}

	msg := &pb.ClientMessage{
		Type:      pb.ClientMessage_TYPE_WEBRTC_ANSWER,
		MsgId:     t.msgCounter.Add(1),
		Timestamp: time.Now().UnixMilli(),
		Content:   content,
	}

	return t.sendMessage(ctx, toPubkey, msg)
}

// SendCandidate отправляет ICE candidate.
func (t *transport) SendCandidate(ctx context.Context, toPubkey protocol.Pubkey, candidate *ICECandidate) error {
	if toPubkey.IsZero() {
		return ErrNoPubkey
	}

	if candidate == nil || candidate.ICECandidate == nil {
		return fmt.Errorf("candidate is nil")
	}

	content, err := proto.Marshal(candidate.Proto())
	if err != nil {
		return fmt.Errorf("marshal candidate: %w", err)
	}

	msg := &pb.ClientMessage{
		Type:      pb.ClientMessage_TYPE_WEBRTC_CANDIDATE,
		MsgId:     t.msgCounter.Add(1),
		Timestamp: time.Now().UnixMilli(),
		Content:   content,
	}

	return t.sendMessage(ctx, toPubkey, msg)
}

// sendMessage отправляет ClientMessage через Envelope.
func (t *transport) sendMessage(ctx context.Context, toPubkey protocol.Pubkey, msg *pb.ClientMessage) error {
	payload, err := proto.Marshal(msg)
	if err != nil {
		return fmt.Errorf("marshal client message: %w", err)
	}

	env := &pb.Envelope{
		ToPubkey: toPubkey.Bytes(),
		Nonce:    t.nonceCounter.Add(1),
		Payload:  payload,
	}

	if err := t.conn.Send(ctx, env); err != nil {
		return fmt.Errorf("send envelope: %w", err)
	}

	return nil
}

// OnOffer регистрирует callback для входящих offer.
func (t *transport) OnOffer(fn func(protocol.Pubkey, *SignedOffer)) {
	t.mu.Lock()
	t.onOffer = fn
	t.mu.Unlock()
}

// OnAnswer регистрирует callback для входящих answer.
func (t *transport) OnAnswer(fn func(protocol.Pubkey, *SignedAnswer)) {
	t.mu.Lock()
	t.onAnswer = fn
	t.mu.Unlock()
}

// OnCandidate регистрирует callback для входящих ICE candidates.
func (t *transport) OnCandidate(fn func(protocol.Pubkey, *ICECandidate)) {
	t.mu.Lock()
	t.onCandidate = fn
	t.mu.Unlock()
}

// Start запускает обработку входящих сообщений.
func (t *transport) Start(ctx context.Context) error {
	if !t.started.CompareAndSwap(false, true) {
		return fmt.Errorf("transport already started")
	}

	inCh := t.conn.IncomeCh()

	t.wg.Add(2)
	go t.readLoop(ctx, inCh)
	go t.cleanupLoop(ctx)

	return nil
}

// cleanupLoop периодически очищает неактивные candidateLimiters.
func (t *transport) cleanupLoop(ctx context.Context) {
	defer t.wg.Done()

	const cleanupInterval = time.Minute
	ticker := time.NewTicker(cleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-t.stopCh:
			return
		case <-ticker.C:
			t.cleanupCandidateLimiters()
		}
	}
}

// readLoop обрабатывает входящие сообщения.
func (t *transport) readLoop(ctx context.Context, inCh <-chan *pb.Envelope) {
	defer t.wg.Done()

	for {
		select {
		case <-ctx.Done():
			return
		case <-t.stopCh:
			return
		case env, ok := <-inCh:
			if !ok {
				slog.Debug("signaling: income channel closed")
				return
			}
			t.handleEnvelope(env)
		}
	}
}

// handleEnvelope обрабатывает входящий Envelope.
func (t *transport) handleEnvelope(env *pb.Envelope) {
	if env == nil || len(env.Payload) == 0 {
		return
	}

	// Извлекаем pubkey отправителя
	fromPubkey, err := protocol.PubkeyFromBytes(env.FromPubkey)
	if err != nil {
		slog.Debug("signaling: invalid from_pubkey",
			slog.String("error", err.Error()),
		)
		return
	}

	// Декодируем ClientMessage
	var msg pb.ClientMessage
	if err := proto.Unmarshal(env.Payload, &msg); err != nil {
		slog.Debug("signaling: unmarshal client message",
			slog.String("error", err.Error()),
		)
		return
	}

	// Диспетчеризация по типу
	switch msg.Type {
	case pb.ClientMessage_TYPE_WEBRTC_OFFER:
		t.handleOffer(fromPubkey, msg.Content)
	case pb.ClientMessage_TYPE_WEBRTC_ANSWER:
		t.handleAnswer(fromPubkey, msg.Content)
	case pb.ClientMessage_TYPE_WEBRTC_CANDIDATE:
		t.handleCandidate(fromPubkey, msg.Content)
	default:
		// Не signaling сообщение — игнорируем
	}
}

// handleOffer обрабатывает входящий offer.
func (t *transport) handleOffer(fromPubkey protocol.Pubkey, content []byte) {
	t.mu.RLock()
	callback := t.onOffer
	t.mu.RUnlock()

	if callback == nil {
		return
	}

	var pbOffer pb.SignedOffer
	if err := proto.Unmarshal(content, &pbOffer); err != nil {
		slog.Debug("signaling: unmarshal offer",
			slog.String("error", err.Error()),
			slog.String("from", fromPubkey.String()),
		)
		return
	}

	offer := NewSignedOffer(&pbOffer)

	// Валидируем подпись
	if err := ValidateSignedOffer(offer, fromPubkey); err != nil {
		slog.Warn("signaling: invalid offer signature",
			slog.String("error", err.Error()),
			slog.String("from", fromPubkey.String()),
		)
		return
	}

	callback(fromPubkey, offer)
}

// handleAnswer обрабатывает входящий answer.
func (t *transport) handleAnswer(fromPubkey protocol.Pubkey, content []byte) {
	t.mu.RLock()
	callback := t.onAnswer
	t.mu.RUnlock()

	if callback == nil {
		return
	}

	var pbAnswer pb.SignedAnswer
	if err := proto.Unmarshal(content, &pbAnswer); err != nil {
		slog.Debug("signaling: unmarshal answer",
			slog.String("error", err.Error()),
			slog.String("from", fromPubkey.String()),
		)
		return
	}

	answer := NewSignedAnswer(&pbAnswer)

	// Валидируем подпись
	if err := ValidateSignedAnswer(answer, fromPubkey); err != nil {
		slog.Warn("signaling: invalid answer signature",
			slog.String("error", err.Error()),
			slog.String("from", fromPubkey.String()),
		)
		return
	}

	callback(fromPubkey, answer)
}

// handleCandidate обрабатывает входящий ICE candidate.
func (t *transport) handleCandidate(fromPubkey protocol.Pubkey, content []byte) {
	t.mu.RLock()
	callback := t.onCandidate
	t.mu.RUnlock()

	if callback == nil {
		return
	}

	// Rate limiting
	if !t.checkCandidateRateLimit(fromPubkey) {
		slog.Debug("signaling: candidate rate limited",
			slog.String("from", fromPubkey.String()),
		)
		return
	}

	var pbCandidate pb.ICECandidate
	if err := proto.Unmarshal(content, &pbCandidate); err != nil {
		slog.Debug("signaling: unmarshal candidate",
			slog.String("error", err.Error()),
			slog.String("from", fromPubkey.String()),
		)
		return
	}

	callback(fromPubkey, NewICECandidate(&pbCandidate))
}

// checkCandidateRateLimit проверяет rate limit для candidates от peer.
func (t *transport) checkCandidateRateLimit(fromPubkey protocol.Pubkey) bool {
	now := time.Now()

	limiterI, _ := t.candidateLimiters.LoadOrStore(fromPubkey, &candidateLimiter{
		windowStart: now,
		lastActive:  now,
	})
	limiter := limiterI.(*candidateLimiter)

	limiter.mu.Lock()
	defer limiter.mu.Unlock()

	limiter.lastActive = now

	// Новое окно
	if now.Sub(limiter.windowStart) >= time.Second {
		limiter.count = 1
		limiter.windowStart = now
		return true
	}

	// В текущем окне
	if limiter.count >= CandidateRateLimit {
		return false
	}

	limiter.count++
	return true
}

// cleanupCandidateLimiters удаляет неактивные limiters.
// Вызывается периодически для предотвращения утечки памяти.
func (t *transport) cleanupCandidateLimiters() {
	const limiterIdleExpiry = 5 * time.Minute
	now := time.Now()

	t.candidateLimiters.Range(func(key, value any) bool {
		limiter := value.(*candidateLimiter)
		limiter.mu.Lock()
		lastActive := limiter.lastActive
		limiter.mu.Unlock()

		if now.Sub(lastActive) > limiterIdleExpiry {
			t.candidateLimiters.Delete(key)
		}
		return true
	})
}

// Close останавливает transport.
func (t *transport) Close() error {
	if !t.started.CompareAndSwap(true, false) {
		return nil
	}

	close(t.stopCh)
	t.wg.Wait()

	return nil
}
