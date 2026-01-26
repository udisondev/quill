//go:build integration

package p2p_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/quill-im/quill/pkg/p2p"
	ptesting "github.com/quill-im/quill/pkg/p2p/testing"
)

// TestIntegration_FullConnectionCycle тестирует полный цикл соединения.
// bd-1bw: offerer → answerer → connected.
func TestIntegration_FullConnectionCycle(t *testing.T) {
	hub := ptesting.NewSignalingHub()
	defer hub.Close()

	alice := ptesting.CreateTestPeer(t, hub, nil)
	bob := ptesting.CreateTestPeer(t, hub, nil)
	defer alice.Manager.Close()
	defer bob.Manager.Close()

	ctx := context.Background()
	ptesting.StartPeers(t, ctx, alice, bob)

	// Alice connects to Bob (Alice = offerer).
	if err := alice.Manager.Connect(ctx, bob.Pubkey); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// Wait for connection on both sides.
	ptesting.WaitConnected(t, alice, bob, 30*time.Second)

	// Verify states.
	alicePeer, ok := alice.Manager.GetPeer(bob.Pubkey)
	if !ok {
		t.Fatal("alice: peer not found")
	}
	if state := alicePeer.State(); state != p2p.StateConnected {
		t.Errorf("alice: expected StateConnected, got %v", state)
	}

	bobPeer, ok := bob.Manager.GetPeer(alice.Pubkey)
	if !ok {
		t.Fatal("bob: peer not found")
	}
	if state := bobPeer.State(); state != p2p.StateConnected {
		t.Errorf("bob: expected StateConnected, got %v", state)
	}

	// Verify events.
	if !alice.Events.HasEvent(reflect.TypeOf(p2p.EventConnected{})) {
		t.Error("alice: EventConnected not received")
	}
	if !bob.Events.HasEvent(reflect.TypeOf(p2p.EventConnected{})) {
		t.Error("bob: EventConnected not received")
	}
}

// TestIntegration_DataChannelMessaging тестирует обмен сообщениями.
// bd-2id: bidirectional messaging через data channel.
func TestIntegration_DataChannelMessaging(t *testing.T) {
	hub := ptesting.NewSignalingHub()
	defer hub.Close()

	alice, bob := ptesting.CreateConnectedPeers(t, hub)
	defer alice.Manager.Close()
	defer bob.Manager.Close()

	// Send message from Alice to Bob.
	testMsg := []byte("Hello from Alice!")
	if err := alice.Manager.Send(bob.Pubkey, testMsg); err != nil {
		t.Fatalf("Send: %v", err)
	}

	// Wait for message on Bob's side.
	event := ptesting.AssertEventReceived(t, bob.Events,
		reflect.TypeOf(p2p.EventMessageReceived{}), 5*time.Second)
	msgEvent := event.(p2p.EventMessageReceived)

	if msgEvent.RemotePubkey != alice.Pubkey {
		t.Errorf("wrong sender: got %s, want %s",
			msgEvent.RemotePubkey.String()[:8], alice.Pubkey.String()[:8])
	}
	if string(msgEvent.Data) != string(testMsg) {
		t.Errorf("wrong message: got %q, want %q", msgEvent.Data, testMsg)
	}

	// Clear Bob's events for next check.
	bob.Events.Clear()

	// Send reply from Bob to Alice.
	replyMsg := []byte("Hello from Bob!")
	if err := bob.Manager.Send(alice.Pubkey, replyMsg); err != nil {
		t.Fatalf("Send reply: %v", err)
	}

	event = ptesting.AssertEventReceived(t, alice.Events,
		reflect.TypeOf(p2p.EventMessageReceived{}), 5*time.Second)
	msgEvent = event.(p2p.EventMessageReceived)

	if msgEvent.RemotePubkey != bob.Pubkey {
		t.Errorf("wrong sender: got %s, want %s",
			msgEvent.RemotePubkey.String()[:8], bob.Pubkey.String()[:8])
	}
	if string(msgEvent.Data) != string(replyMsg) {
		t.Errorf("wrong message: got %q, want %q", msgEvent.Data, replyMsg)
	}

	// Test large message (64KB).
	alice.Events.Clear()
	bob.Events.Clear()

	largeMsg := make([]byte, 64*1024)
	if _, err := rand.Read(largeMsg); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}

	if err := alice.Manager.Send(bob.Pubkey, largeMsg); err != nil {
		t.Fatalf("Send large: %v", err)
	}

	event = ptesting.AssertEventReceived(t, bob.Events,
		reflect.TypeOf(p2p.EventMessageReceived{}), 10*time.Second)
	msgEvent = event.(p2p.EventMessageReceived)

	if len(msgEvent.Data) != len(largeMsg) {
		t.Errorf("large message size: got %d, want %d", len(msgEvent.Data), len(largeMsg))
	}
}

// TestIntegration_GlareResolution тестирует разрешение glare.
// bd-3uv: одновременные Connect от обеих сторон.
func TestIntegration_GlareResolution(t *testing.T) {
	hub := ptesting.NewSignalingHub()
	defer hub.Close()

	// Create peers with known pubkey order.
	smaller, larger := ptesting.CreateOrderedTestPeers(t, hub)
	defer smaller.Manager.Close()
	defer larger.Manager.Close()

	ctx := context.Background()
	ptesting.StartPeers(t, ctx, smaller, larger)

	// Synchronize simultaneous Connect via barrier.
	var wg sync.WaitGroup
	barrier := make(chan struct{})

	wg.Add(2)
	go func() {
		defer wg.Done()
		<-barrier
		_ = smaller.Manager.Connect(ctx, larger.Pubkey)
	}()
	go func() {
		defer wg.Done()
		<-barrier
		_ = larger.Manager.Connect(ctx, smaller.Pubkey)
	}()

	close(barrier) // Release both goroutines simultaneously.
	wg.Wait()

	// Wait for connection.
	ptesting.WaitConnected(t, smaller, larger, 30*time.Second)

	// Verify only one connection established (not two).
	smallerPeer, ok := smaller.Manager.GetPeer(larger.Pubkey)
	if !ok {
		t.Fatal("smaller: peer not found")
	}
	if state := smallerPeer.State(); state != p2p.StateConnected {
		t.Errorf("smaller: expected StateConnected, got %v", state)
	}

	largerPeer, ok := larger.Manager.GetPeer(smaller.Pubkey)
	if !ok {
		t.Fatal("larger: peer not found")
	}
	if state := largerPeer.State(); state != p2p.StateConnected {
		t.Errorf("larger: expected StateConnected, got %v", state)
	}

	// Verify no duplicate connections.
	if len(smaller.Manager.Peers()) != 1 {
		t.Errorf("smaller: expected 1 peer, got %d", len(smaller.Manager.Peers()))
	}
	if len(larger.Manager.Peers()) != 1 {
		t.Errorf("larger: expected 1 peer, got %d", len(larger.Manager.Peers()))
	}
}

// TestIntegration_AccessControl тестирует интеграцию access control.
// bd-1ik: проверка блокировки соединений.
func TestIntegration_AccessControl(t *testing.T) {
	hub := ptesting.NewSignalingHub()
	defer hub.Close()

	// Alice only allows Bob.
	aliceAccess := ptesting.NewMockAccessChecker()
	alice := ptesting.CreateTestPeer(t, hub, aliceAccess)
	bob := ptesting.CreateTestPeer(t, hub, nil)
	charlie := ptesting.CreateTestPeer(t, hub, nil)
	defer alice.Manager.Close()
	defer bob.Manager.Close()
	defer charlie.Manager.Close()

	aliceAccess.Allow(bob.Pubkey)
	aliceAccess.Deny(charlie.Pubkey)

	ctx := context.Background()
	ptesting.StartPeers(t, ctx, alice, bob, charlie)

	// Bob can connect to Alice.
	if err := bob.Manager.Connect(ctx, alice.Pubkey); err != nil {
		t.Fatalf("Bob Connect: %v", err)
	}
	ptesting.WaitConnected(t, alice, bob, 30*time.Second)

	// Charlie cannot connect to Alice (Alice rejects offer).
	alice.Events.Clear()
	if err := charlie.Manager.Connect(ctx, alice.Pubkey); err != nil {
		t.Fatalf("Charlie Connect: %v", err)
	}

	// Wait for EventAccessDenied on Alice's side.
	ptesting.AssertEventReceived(t, alice.Events,
		reflect.TypeOf(p2p.EventAccessDenied{}), 5*time.Second)

	// Charlie should not be connected.
	if _, ok := alice.Manager.GetPeer(charlie.Pubkey); ok {
		t.Error("charlie should not be connected to alice")
	}

	// Alice cannot initiate connection to Charlie (denied locally).
	err := alice.Manager.Connect(ctx, charlie.Pubkey)
	if err != p2p.ErrAccessDenied {
		t.Errorf("expected ErrAccessDenied, got %v", err)
	}
}

// TestIntegration_AccessControl_Blacklist тестирует blacklist режим.
// AccessModeOpen + blacklist: разрешает всех кроме blacklist.
func TestIntegration_AccessControl_Blacklist(t *testing.T) {
	hub := ptesting.NewSignalingHub()
	defer hub.Close()

	// Alice в режиме Open, блокирует только charlie.
	aliceAccess := ptesting.NewMockAccessChecker() // Open mode by default
	alice := ptesting.CreateTestPeer(t, hub, aliceAccess)
	bob := ptesting.CreateTestPeer(t, hub, nil)
	charlie := ptesting.CreateTestPeer(t, hub, nil)
	defer alice.Manager.Close()
	defer bob.Manager.Close()
	defer charlie.Manager.Close()

	// Charlie в blacklist.
	aliceAccess.Deny(charlie.Pubkey)
	// Bob не указан — разрешён по умолчанию.

	ctx := context.Background()
	ptesting.StartPeers(t, ctx, alice, bob, charlie)

	// Bob может подключиться (не в blacklist).
	if err := bob.Manager.Connect(ctx, alice.Pubkey); err != nil {
		t.Fatalf("Bob Connect: %v", err)
	}
	ptesting.WaitConnected(t, alice, bob, 30*time.Second)

	// Charlie не может (в blacklist).
	alice.Events.Clear()
	if err := charlie.Manager.Connect(ctx, alice.Pubkey); err != nil {
		t.Fatalf("Charlie Connect: %v", err)
	}

	event := ptesting.AssertEventReceived(t, alice.Events,
		reflect.TypeOf(p2p.EventAccessDenied{}), 5*time.Second)
	denied := event.(p2p.EventAccessDenied)
	if denied.RemotePubkey != charlie.Pubkey {
		t.Errorf("wrong pubkey in EventAccessDenied")
	}
}

// TestIntegration_AccessControl_WhitelistOnly тестирует whitelist режим.
// AccessModeWhitelistOnly: разрешает только из whitelist.
func TestIntegration_AccessControl_WhitelistOnly(t *testing.T) {
	hub := ptesting.NewSignalingHub()
	defer hub.Close()

	// Alice в режиме WhitelistOnly.
	aliceAccess := ptesting.NewStrictMockAccessChecker() // Deny by default
	alice := ptesting.CreateTestPeer(t, hub, aliceAccess)
	bob := ptesting.CreateTestPeer(t, hub, nil)
	charlie := ptesting.CreateTestPeer(t, hub, nil)
	defer alice.Manager.Close()
	defer bob.Manager.Close()
	defer charlie.Manager.Close()

	// Только Bob в whitelist.
	aliceAccess.Allow(bob.Pubkey)

	ctx := context.Background()
	ptesting.StartPeers(t, ctx, alice, bob, charlie)

	// Bob может подключиться (в whitelist).
	if err := bob.Manager.Connect(ctx, alice.Pubkey); err != nil {
		t.Fatalf("Bob Connect: %v", err)
	}
	ptesting.WaitConnected(t, alice, bob, 30*time.Second)

	// Charlie не может (не в whitelist).
	alice.Events.Clear()
	if err := charlie.Manager.Connect(ctx, alice.Pubkey); err != nil {
		t.Fatalf("Charlie Connect: %v", err)
	}

	ptesting.AssertEventReceived(t, alice.Events,
		reflect.TypeOf(p2p.EventAccessDenied{}), 5*time.Second)

	if _, ok := alice.Manager.GetPeer(charlie.Pubkey); ok {
		t.Error("charlie should not be connected")
	}
}

// TestIntegration_AccessControl_DoNotDisturb тестирует DND режим.
// AccessModeDoNotDisturb: блокирует всех.
func TestIntegration_AccessControl_DoNotDisturb(t *testing.T) {
	hub := ptesting.NewSignalingHub()
	defer hub.Close()

	// Alice в режиме DND — блокирует всех.
	aliceAccess := ptesting.NewStrictMockAccessChecker()
	alice := ptesting.CreateTestPeer(t, hub, aliceAccess)
	bob := ptesting.CreateTestPeer(t, hub, nil)
	defer alice.Manager.Close()
	defer bob.Manager.Close()

	// Не добавляем никого — все заблокированы.

	ctx := context.Background()
	ptesting.StartPeers(t, ctx, alice, bob)

	// Bob не может подключиться.
	alice.Events.Clear()
	if err := bob.Manager.Connect(ctx, alice.Pubkey); err != nil {
		t.Fatalf("Bob Connect: %v", err)
	}

	ptesting.AssertEventReceived(t, alice.Events,
		reflect.TypeOf(p2p.EventAccessDenied{}), 5*time.Second)

	if _, ok := alice.Manager.GetPeer(bob.Pubkey); ok {
		t.Error("bob should not be connected in DND mode")
	}

	// Alice тоже не может инициировать соединение.
	err := alice.Manager.Connect(ctx, bob.Pubkey)
	if err != p2p.ErrAccessDenied {
		t.Errorf("expected ErrAccessDenied, got %v", err)
	}
}

// TestIntegration_AccessControl_BlacklistPriority проверяет что blacklist
// имеет приоритет над whitelist.
func TestIntegration_AccessControl_BlacklistPriority(t *testing.T) {
	hub := ptesting.NewSignalingHub()
	defer hub.Close()

	// Alice: bob одновременно в whitelist и blacklist.
	aliceAccess := ptesting.NewMockAccessChecker()
	alice := ptesting.CreateTestPeer(t, hub, aliceAccess)
	bob := ptesting.CreateTestPeer(t, hub, nil)
	defer alice.Manager.Close()
	defer bob.Manager.Close()

	// Bob сначала разрешён, потом заблокирован.
	aliceAccess.Allow(bob.Pubkey)
	aliceAccess.Deny(bob.Pubkey) // Blacklist override

	ctx := context.Background()
	ptesting.StartPeers(t, ctx, alice, bob)

	// Bob не может подключиться (blacklist приоритет).
	alice.Events.Clear()
	if err := bob.Manager.Connect(ctx, alice.Pubkey); err != nil {
		t.Fatalf("Bob Connect: %v", err)
	}

	ptesting.AssertEventReceived(t, alice.Events,
		reflect.TypeOf(p2p.EventAccessDenied{}), 5*time.Second)

	if _, ok := alice.Manager.GetPeer(bob.Pubkey); ok {
		t.Error("bob should be blocked by blacklist")
	}
}

// TestIntegration_ReconnectAfterDisconnect тестирует reconnect.
// bd-wyq: disconnect → reconnect → messaging works.
func TestIntegration_ReconnectAfterDisconnect(t *testing.T) {
	hub := ptesting.NewSignalingHub()
	defer hub.Close()

	alice := ptesting.CreateTestPeer(t, hub, nil)
	bob := ptesting.CreateTestPeer(t, hub, nil)
	defer alice.Manager.Close()
	defer bob.Manager.Close()

	ctx := context.Background()
	ptesting.StartPeers(t, ctx, alice, bob)

	// First connection.
	if err := alice.Manager.Connect(ctx, bob.Pubkey); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	ptesting.WaitConnected(t, alice, bob, 30*time.Second)

	// Send message works.
	if err := alice.Manager.Send(bob.Pubkey, []byte("msg1")); err != nil {
		t.Fatalf("Send msg1: %v", err)
	}
	ptesting.AssertEventReceived(t, bob.Events,
		reflect.TypeOf(p2p.EventMessageReceived{}), 5*time.Second)

	// Disconnect.
	alice.Events.Clear()
	if err := alice.Manager.Disconnect(bob.Pubkey); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}

	// Wait for EventDisconnected.
	ptesting.AssertEventReceived(t, alice.Events,
		reflect.TypeOf(p2p.EventDisconnected{}), 5*time.Second)

	// Verify peer removed.
	if _, ok := alice.Manager.GetPeer(bob.Pubkey); ok {
		t.Error("peer should be removed after disconnect")
	}

	// Clear events for clean check.
	alice.Events.Clear()
	bob.Events.Clear()

	// Give some time for cleanup.
	time.Sleep(100 * time.Millisecond)

	// Reconnect.
	if err := alice.Manager.Connect(ctx, bob.Pubkey); err != nil {
		t.Fatalf("Reconnect: %v", err)
	}
	ptesting.WaitConnected(t, alice, bob, 30*time.Second)

	// Send message works again.
	if err := alice.Manager.Send(bob.Pubkey, []byte("msg2")); err != nil {
		t.Fatalf("Send msg2: %v", err)
	}

	event := ptesting.AssertEventReceived(t, bob.Events,
		reflect.TypeOf(p2p.EventMessageReceived{}), 5*time.Second)
	msgEvent := event.(p2p.EventMessageReceived)
	if string(msgEvent.Data) != "msg2" {
		t.Errorf("wrong message: got %q, want %q", msgEvent.Data, "msg2")
	}
}

// TestIntegration_MultiplePeers тестирует множественные соединения.
// bd-h4h: star topology + mesh topology.
func TestIntegration_MultiplePeers(t *testing.T) {
	hub := ptesting.NewSignalingHub()
	defer hub.Close()

	// Create 4 peers.
	peers := ptesting.CreateTestPeers(t, 4, hub)
	for _, p := range peers {
		defer p.Manager.Close()
	}

	ctx := context.Background()
	for _, p := range peers {
		if err := p.Manager.Start(ctx); err != nil {
			t.Fatalf("Start: %v", err)
		}
	}

	// Peer 0 connects to all others (star topology).
	for i := 1; i < len(peers); i++ {
		if err := peers[0].Manager.Connect(ctx, peers[i].Pubkey); err != nil {
			t.Fatalf("Connect to peer %d: %v", i, err)
		}
	}

	// Wait for all connections.
	for i := 1; i < len(peers); i++ {
		ptesting.WaitConnected(t, peers[0], peers[i], 30*time.Second)
	}

	// Verify connection count.
	if got := len(peers[0].Manager.ConnectedPeers()); got != 3 {
		t.Errorf("peer 0: expected 3 connected peers, got %d", got)
	}

	// Send message to each peer.
	for i := 1; i < len(peers); i++ {
		msg := []byte(fmt.Sprintf("Hello peer %d", i))
		if err := peers[0].Manager.Send(peers[i].Pubkey, msg); err != nil {
			t.Fatalf("Send to peer %d: %v", i, err)
		}
	}

	// Verify each peer received message.
	for i := 1; i < len(peers); i++ {
		event := ptesting.AssertEventReceived(t, peers[i].Events,
			reflect.TypeOf(p2p.EventMessageReceived{}), 5*time.Second)
		msgEvent := event.(p2p.EventMessageReceived)
		if msgEvent.RemotePubkey != peers[0].Pubkey {
			t.Errorf("peer %d: wrong sender", i)
		}
	}

	// Build mesh: each peer connects to every other.
	for i := 1; i < len(peers); i++ {
		for j := i + 1; j < len(peers); j++ {
			if err := peers[i].Manager.Connect(ctx, peers[j].Pubkey); err != nil {
				t.Fatalf("Mesh connect %d->%d: %v", i, j, err)
			}
		}
	}

	// Wait for all mesh connections.
	for i := 1; i < len(peers); i++ {
		for j := i + 1; j < len(peers); j++ {
			ptesting.WaitConnected(t, peers[i], peers[j], 30*time.Second)
		}
	}

	// Each peer should have 3 connections (full mesh).
	for i, p := range peers {
		if got := len(p.Manager.ConnectedPeers()); got != 3 {
			t.Errorf("peer %d: expected 3 connected peers, got %d", i, got)
		}
	}
}

// TestIntegration_GracefulShutdown тестирует graceful shutdown.
// bd-2gy: закрытие очищает все соединения.
func TestIntegration_GracefulShutdown(t *testing.T) {
	hub := ptesting.NewSignalingHub()
	defer hub.Close()

	alice := ptesting.CreateTestPeer(t, hub, nil)
	bob := ptesting.CreateTestPeer(t, hub, nil)
	charlie := ptesting.CreateTestPeer(t, hub, nil)

	ctx := context.Background()
	ptesting.StartPeers(t, ctx, alice, bob, charlie)

	// Establish connections.
	if err := alice.Manager.Connect(ctx, bob.Pubkey); err != nil {
		t.Fatalf("Connect to bob: %v", err)
	}
	if err := alice.Manager.Connect(ctx, charlie.Pubkey); err != nil {
		t.Fatalf("Connect to charlie: %v", err)
	}

	ptesting.WaitConnected(t, alice, bob, 30*time.Second)
	ptesting.WaitConnected(t, alice, charlie, 30*time.Second)

	if got := len(alice.Manager.Peers()); got != 2 {
		t.Errorf("expected 2 peers, got %d", got)
	}

	// Graceful shutdown Alice.
	if err := alice.Manager.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Verify all peers cleared.
	if got := len(alice.Manager.Peers()); got != 0 {
		t.Errorf("expected 0 peers after Close, got %d", got)
	}

	// Verify second Close is idempotent.
	if err := alice.Manager.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	// Cleanup others.
	if err := bob.Manager.Close(); err != nil {
		t.Fatalf("bob Close: %v", err)
	}
	if err := charlie.Manager.Close(); err != nil {
		t.Fatalf("charlie Close: %v", err)
	}
}
