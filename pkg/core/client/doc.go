// Package client предоставляет клиентскую логику для подключения к Quill Core кластеру.
//
// Пакет реализует:
//   - Подключение к нодам кластера через QUIC или WebSocket
//   - Challenge-response аутентификацию с ed25519 ключами
//   - Отправку и получение Envelope сообщений
//   - Автоматический fallback между транспортами
//   - Reconnect при потере соединения
//
// Пример использования:
//
//	config := client.DefaultConnectionConfig()
//	config.PrivateKey = privateKey
//	config.Nodes = []client.NodeConfig{
//	    {WebSocketURL: "wss://node1.example.com:8443"},
//	    {WebSocketURL: "wss://node2.example.com:8443"},
//	}
//
//	conn := client.NewConnection(config)
//	if err := conn.Connect(ctx); err != nil {
//	    return err
//	}
//	defer conn.Close()
//
//	// Отправка сообщения
//	if err := conn.Send(ctx, envelope); err != nil {
//	    return err
//	}
//
//	// Получение через канал
//	for env := range conn.IncomeCh() {
//	    // обработка env
//	}
package client
