package testing

import (
	"sync"

	"github.com/quill-im/quill/pkg/p2p/signaling"
	"github.com/quill-im/quill/pkg/protocol"
)

// SignalingHub маршрутизирует signaling сообщения между участниками.
// Потокобезопасен.
type SignalingHub struct {
	mu         sync.RWMutex
	transports map[protocol.Pubkey]*MemoryTransport
	closed     bool
}

// NewSignalingHub создаёт новый hub.
func NewSignalingHub() *SignalingHub {
	return &SignalingHub{
		transports: make(map[protocol.Pubkey]*MemoryTransport),
	}
}

// Register регистрирует transport в hub.
func (h *SignalingHub) Register(pubkey protocol.Pubkey, transport *MemoryTransport) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.transports[pubkey] = transport
}

// Unregister удаляет transport из hub.
func (h *SignalingHub) Unregister(pubkey protocol.Pubkey) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.transports, pubkey)
}

// RouteOffer маршрутизирует offer к целевому transport.
func (h *SignalingHub) RouteOffer(from, to protocol.Pubkey, offer *signaling.SignedOffer) {
	h.mu.RLock()
	transport, ok := h.transports[to]
	h.mu.RUnlock()

	if !ok {
		return
	}

	transport.deliverOffer(from, offer)
}

// RouteAnswer маршрутизирует answer к целевому transport.
func (h *SignalingHub) RouteAnswer(from, to protocol.Pubkey, answer *signaling.SignedAnswer) {
	h.mu.RLock()
	transport, ok := h.transports[to]
	h.mu.RUnlock()

	if !ok {
		return
	}

	transport.deliverAnswer(from, answer)
}

// RouteCandidate маршрутизирует ICE candidate к целевому transport.
func (h *SignalingHub) RouteCandidate(from, to protocol.Pubkey, candidate *signaling.ICECandidate) {
	h.mu.RLock()
	transport, ok := h.transports[to]
	h.mu.RUnlock()

	if !ok {
		return
	}

	transport.deliverCandidate(from, candidate)
}

// Close закрывает hub и все зарегистрированные transports.
func (h *SignalingHub) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.closed {
		return nil
	}
	h.closed = true

	for _, t := range h.transports {
		_ = t.Close()
	}
	h.transports = make(map[protocol.Pubkey]*MemoryTransport)

	return nil
}
