// Package testing предоставляет инфраструктуру для интеграционных тестов P2P.
//
// SignalingHub маршрутизирует signaling сообщения между MemoryTransport'ами,
// позволяя тестировать полный цикл WebRTC соединения без сети.
//
// Пример использования:
//
//	hub := testing.NewSignalingHub()
//	defer hub.Close()
//
//	alice := testing.CreateTestPeer(t, hub, nil)
//	bob := testing.CreateTestPeer(t, hub, nil)
//
//	err := alice.Manager.Connect(ctx, bob.Pubkey)
//	testing.WaitConnected(t, alice, bob, 10*time.Second)
package testing
