package testing

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/quill-im/quill/pkg/p2p"
	"github.com/quill-im/quill/pkg/protocol"
)

// TestPeer объединяет PeerManager с его ключами для удобства тестирования.
type TestPeer struct {
	Pubkey     protocol.Pubkey
	PrivateKey ed25519.PrivateKey
	Manager    *p2p.PeerManager
	Transport  *MemoryTransport
	Events     *EventCollector
}

// EventCollector собирает события для assertions.
type EventCollector struct {
	mu     sync.Mutex
	events []p2p.Event
	waitCh chan struct{}
}

// NewEventCollector создаёт новый EventCollector.
func NewEventCollector() *EventCollector {
	return &EventCollector{
		events: make([]p2p.Event, 0),
		waitCh: make(chan struct{}, 100),
	}
}

// Collect добавляет событие в коллектор.
func (c *EventCollector) Collect(e p2p.Event) {
	c.mu.Lock()
	c.events = append(c.events, e)
	c.mu.Unlock()

	select {
	case c.waitCh <- struct{}{}:
	default:
	}
}

// All возвращает все собранные события.
func (c *EventCollector) All() []p2p.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]p2p.Event{}, c.events...)
}

// Clear очищает собранные события.
func (c *EventCollector) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = c.events[:0]
}

// RemoveMarkerEvents удаляет маркерные события используемые для проверки ready.
func (c *EventCollector) RemoveMarkerEvents() {
	c.mu.Lock()
	defer c.mu.Unlock()

	marker := []byte("__dc_ready_check__")
	filtered := c.events[:0]
	for _, e := range c.events {
		if msg, ok := e.(p2p.EventMessageReceived); ok {
			if string(msg.Data) == string(marker) {
				continue
			}
		}
		filtered = append(filtered, e)
	}
	c.events = filtered
}

// WaitForEvent ждёт события указанного типа.
func (c *EventCollector) WaitForEvent(eventType reflect.Type, timeout time.Duration) (p2p.Event, bool) {
	deadline := time.Now().Add(timeout)

	for {
		c.mu.Lock()
		for _, e := range c.events {
			if reflect.TypeOf(e) == eventType {
				c.mu.Unlock()
				return e, true
			}
		}
		c.mu.Unlock()

		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, false
		}

		select {
		case <-c.waitCh:
		case <-time.After(remaining):
			return nil, false
		}
	}
}

// WaitForConnected ждёт EventConnected для указанного pubkey.
func (c *EventCollector) WaitForConnected(pubkey protocol.Pubkey, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)

	for {
		c.mu.Lock()
		for _, e := range c.events {
			if ec, ok := e.(p2p.EventConnected); ok && ec.RemotePubkey == pubkey {
				c.mu.Unlock()
				return true
			}
		}
		c.mu.Unlock()

		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false
		}

		select {
		case <-c.waitCh:
		case <-time.After(remaining):
			return false
		}
	}
}

// HasEvent проверяет наличие события указанного типа.
func (c *EventCollector) HasEvent(eventType reflect.Type) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	for _, e := range c.events {
		if reflect.TypeOf(e) == eventType {
			return true
		}
	}
	return false
}

// GenerateTestKeys генерирует пару ключей для тестов.
func GenerateTestKeys() (ed25519.PublicKey, ed25519.PrivateKey) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	return pub, priv
}

// CreateTestPeer создаёт полностью настроенный TestPeer.
func CreateTestPeer(t *testing.T, hub *SignalingHub, access p2p.AccessChecker) *TestPeer {
	t.Helper()

	pub, priv := GenerateTestKeys()
	pubkey, err := protocol.PubkeyFromEd25519(pub)
	if err != nil {
		t.Fatalf("PubkeyFromEd25519: %v", err)
	}

	transport := NewMemoryTransport(hub, pubkey)
	events := NewEventCollector()

	manager, err := p2p.NewPeerManager(
		transport,
		priv,
		access,
		p2p.WithOnEvent(events.Collect),
	)
	if err != nil {
		t.Fatalf("NewPeerManager: %v", err)
	}

	return &TestPeer{
		Pubkey:     pubkey,
		PrivateKey: priv,
		Manager:    manager,
		Transport:  transport,
		Events:     events,
	}
}

// CreateTestPeers создаёт N peers, подключённых к одному hub.
func CreateTestPeers(t *testing.T, n int, hub *SignalingHub) []*TestPeer {
	t.Helper()

	peers := make([]*TestPeer, n)
	for i := range n {
		peers[i] = CreateTestPeer(t, hub, nil)
	}
	return peers
}

// CreateOrderedTestPeers создаёт два peers с известным порядком pubkeys.
// Возвращает (smaller, larger) где smaller.Pubkey < larger.Pubkey.
func CreateOrderedTestPeers(t *testing.T, hub *SignalingHub) (*TestPeer, *TestPeer) {
	t.Helper()

	p1 := CreateTestPeer(t, hub, nil)
	p2 := CreateTestPeer(t, hub, nil)

	if bytes.Compare(p1.Pubkey.Bytes(), p2.Pubkey.Bytes()) < 0 {
		return p1, p2
	}
	return p2, p1
}

// StartPeers запускает все переданные peers.
func StartPeers(t *testing.T, ctx context.Context, peers ...*TestPeer) {
	t.Helper()

	for _, p := range peers {
		if err := p.Manager.Start(ctx); err != nil {
			t.Fatalf("Start peer %s: %v", p.Pubkey.String()[:8], err)
		}
	}
}

// WaitConnected ждёт установки соединения между двумя peers.
// Включает ожидание готовности data channel.
func WaitConnected(t *testing.T, p1, p2 *TestPeer, timeout time.Duration) {
	t.Helper()

	deadline := time.Now().Add(timeout)

	// Ждём EventConnected на обеих сторонах.
	done := make(chan struct{})

	go func() {
		if !p1.Events.WaitForConnected(p2.Pubkey, timeout) {
			return
		}
		if !p2.Events.WaitForConnected(p1.Pubkey, timeout) {
			return
		}
		close(done)
	}()

	select {
	case <-done:
		// OK, connection established
	case <-time.After(timeout):
		t.Fatalf("timeout waiting for connection between %s and %s",
			p1.Pubkey.String()[:8], p2.Pubkey.String()[:8])
	}

	// Ждём готовности data channel на обеих сторонах.
	// Data channel открывается асинхронно после ICE connected.
	WaitDataChannelReady(t, p1, p2, time.Until(deadline))
}

// WaitDataChannelReady ждёт пока data channel станет ready на обеих сторонах.
func WaitDataChannelReady(t *testing.T, p1, p2 *TestPeer, timeout time.Duration) {
	t.Helper()

	deadline := time.Now().Add(timeout)

	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timeout waiting for data channel ready")
		}

		// Проверяем готовность через Send с маркером.
		// Используем специальный маркер который фильтруем.
		marker := []byte("__dc_ready_check__")

		err1 := p1.Manager.Send(p2.Pubkey, marker)
		err2 := p2.Manager.Send(p1.Pubkey, marker)

		if err1 == nil && err2 == nil {
			// Data channels готовы. Ждём доставку маркеров.
			time.Sleep(50 * time.Millisecond)
			// Удаляем только маркерные события.
			p1.Events.RemoveMarkerEvents()
			p2.Events.RemoveMarkerEvents()
			return
		}

		time.Sleep(10 * time.Millisecond)
	}
}

// CreateConnectedPeers создаёт два подключённых peers.
func CreateConnectedPeers(t *testing.T, hub *SignalingHub) (*TestPeer, *TestPeer) {
	t.Helper()

	alice := CreateTestPeer(t, hub, nil)
	bob := CreateTestPeer(t, hub, nil)

	ctx := context.Background()
	StartPeers(t, ctx, alice, bob)

	if err := alice.Manager.Connect(ctx, bob.Pubkey); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	WaitConnected(t, alice, bob, 10*time.Second)

	return alice, bob
}

// AssertEventReceived проверяет что событие было получено.
func AssertEventReceived(t *testing.T, collector *EventCollector, eventType reflect.Type, timeout time.Duration) p2p.Event {
	t.Helper()

	event, ok := collector.WaitForEvent(eventType, timeout)
	if !ok {
		t.Fatalf("expected event %s not received within %v", eventType.Name(), timeout)
	}
	return event
}

// AssertNoEvent проверяет что событие НЕ было получено.
func AssertNoEvent(t *testing.T, collector *EventCollector, eventType reflect.Type, duration time.Duration) {
	t.Helper()

	time.Sleep(duration)
	if collector.HasEvent(eventType) {
		t.Fatalf("unexpected event %s received", eventType.Name())
	}
}
