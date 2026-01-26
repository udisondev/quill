package testing

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/quill-im/quill/pkg/p2p/signaling"
	"github.com/quill-im/quill/pkg/protocol"
)

// MemoryTransport реализует signaling.Transport для тестов.
// Отправляет сообщения через SignalingHub.
type MemoryTransport struct {
	hub    *SignalingHub
	pubkey protocol.Pubkey

	mu          sync.RWMutex
	onOffer     func(protocol.Pubkey, *signaling.SignedOffer)
	onAnswer    func(protocol.Pubkey, *signaling.SignedAnswer)
	onCandidate func(protocol.Pubkey, *signaling.ICECandidate)

	started atomic.Bool
	closed  atomic.Bool
}

// NewMemoryTransport создаёт MemoryTransport и регистрирует его в hub.
func NewMemoryTransport(hub *SignalingHub, pubkey protocol.Pubkey) *MemoryTransport {
	t := &MemoryTransport{
		hub:    hub,
		pubkey: pubkey,
	}
	hub.Register(pubkey, t)
	return t
}

// SendOffer отправляет offer через hub.
func (t *MemoryTransport) SendOffer(ctx context.Context, toPubkey protocol.Pubkey, offer *signaling.SignedOffer) error {
	if t.closed.Load() {
		return nil
	}
	t.hub.RouteOffer(t.pubkey, toPubkey, offer)
	return nil
}

// SendAnswer отправляет answer через hub.
func (t *MemoryTransport) SendAnswer(ctx context.Context, toPubkey protocol.Pubkey, answer *signaling.SignedAnswer) error {
	if t.closed.Load() {
		return nil
	}
	t.hub.RouteAnswer(t.pubkey, toPubkey, answer)
	return nil
}

// SendCandidate отправляет ICE candidate через hub.
func (t *MemoryTransport) SendCandidate(ctx context.Context, toPubkey protocol.Pubkey, candidate *signaling.ICECandidate) error {
	if t.closed.Load() {
		return nil
	}
	t.hub.RouteCandidate(t.pubkey, toPubkey, candidate)
	return nil
}

// OnOffer регистрирует callback для входящих offer.
func (t *MemoryTransport) OnOffer(fn func(protocol.Pubkey, *signaling.SignedOffer)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.onOffer = fn
}

// OnAnswer регистрирует callback для входящих answer.
func (t *MemoryTransport) OnAnswer(fn func(protocol.Pubkey, *signaling.SignedAnswer)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.onAnswer = fn
}

// OnCandidate регистрирует callback для входящих ICE candidates.
func (t *MemoryTransport) OnCandidate(fn func(protocol.Pubkey, *signaling.ICECandidate)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.onCandidate = fn
}

// Start запускает transport.
func (t *MemoryTransport) Start(ctx context.Context) error {
	t.started.Store(true)
	return nil
}

// Close закрывает transport.
func (t *MemoryTransport) Close() error {
	if t.closed.Swap(true) {
		return nil
	}
	t.hub.Unregister(t.pubkey)
	return nil
}

// deliverOffer доставляет offer от hub.
func (t *MemoryTransport) deliverOffer(from protocol.Pubkey, offer *signaling.SignedOffer) {
	t.mu.RLock()
	fn := t.onOffer
	t.mu.RUnlock()

	if fn != nil && !t.closed.Load() {
		fn(from, offer)
	}
}

// deliverAnswer доставляет answer от hub.
func (t *MemoryTransport) deliverAnswer(from protocol.Pubkey, answer *signaling.SignedAnswer) {
	t.mu.RLock()
	fn := t.onAnswer
	t.mu.RUnlock()

	if fn != nil && !t.closed.Load() {
		fn(from, answer)
	}
}

// deliverCandidate доставляет ICE candidate от hub.
func (t *MemoryTransport) deliverCandidate(from protocol.Pubkey, candidate *signaling.ICECandidate) {
	t.mu.RLock()
	fn := t.onCandidate
	t.mu.RUnlock()

	if fn != nil && !t.closed.Load() {
		fn(from, candidate)
	}
}
