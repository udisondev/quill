package metrics

import "sync/atomic"

// MessageStatsCollector собирает статистику сообщений через atomic counters.
// Low overhead, подходит для hot path.
//
// Использование:
//
//	collector := NewMessageStatsCollector()
//	// В hot path:
//	collector.RecordMessage(msgSize)
//	// Периодически (из LoadTracker):
//	stats := collector.Stats()
type MessageStatsCollector struct {
	msgCount  atomic.Uint64
	byteCount atomic.Uint64
}

// NewMessageStatsCollector создаёт новый MessageStatsCollector.
func NewMessageStatsCollector() *MessageStatsCollector {
	return &MessageStatsCollector{}
}

// RecordMessage записывает одно обработанное сообщение.
// Вызывается на каждое обработанное сообщение (Router.Route или handler).
// Thread-safe, minimal overhead (atomic operations).
func (c *MessageStatsCollector) RecordMessage(size int) {
	c.msgCount.Add(1)
	if size > 0 {
		c.byteCount.Add(uint64(size))
	}
}

// RecordBytes записывает только байты без инкремента счётчика сообщений.
// Используется для записи дополнительного трафика (headers, etc.).
func (c *MessageStatsCollector) RecordBytes(bytes int) {
	if bytes > 0 {
		c.byteCount.Add(uint64(bytes))
	}
}

// Stats возвращает и сбрасывает накопленную статистику.
// Вызывается периодически из LoadTracker.
// Thread-safe через atomic Swap.
func (c *MessageStatsCollector) Stats() MessageStats {
	return MessageStats{
		Count: c.msgCount.Swap(0),
		Bytes: c.byteCount.Swap(0),
	}
}

// Peek возвращает текущую статистику без сброса.
// Используется для мониторинга и тестов.
func (c *MessageStatsCollector) Peek() MessageStats {
	return MessageStats{
		Count: c.msgCount.Load(),
		Bytes: c.byteCount.Load(),
	}
}

// Compile-time check: MessageStatsCollector реализует MessageCounter.
var _ MessageCounter = (*MessageStatsCollector)(nil)
