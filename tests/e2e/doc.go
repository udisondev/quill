// Package e2e содержит end-to-end тесты для Quill.
//
// E2E тесты проверяют полный цикл работы системы:
// - Cross-node delivery (сообщения между нодами)
// - Multi-device delivery (доставка на несколько устройств)
// - Bidirectional communication
// - Error handling
//
// Запуск:
//
//	go test -v -tags=integration ./tests/e2e/...
package e2e
