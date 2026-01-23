// Package metrics предоставляет мониторинг нагрузки для Quill Core.
package metrics

// ConnectionCounter предоставляет количество клиентских соединений.
// Реализуется conn.Store.
type ConnectionCounter interface {
	CountConnections() int
}

// MessageStats содержит статистику сообщений за период.
type MessageStats struct {
	Count uint64
	Bytes uint64
}

// MessageCounter предоставляет статистику сообщений.
// Реализуется MessageStatsCollector.
type MessageCounter interface {
	// Stats возвращает и сбрасывает накопленную статистику.
	Stats() MessageStats
}

// CPUProvider предоставляет CPU usage процесса.
type CPUProvider interface {
	// CPUPercent возвращает процент использования CPU (0-100).
	CPUPercent() uint8
}

// MetaUpdater триггерит push NodeMeta в gossip.
// Реализуется cluster.MemberlistMetaUpdater.
type MetaUpdater interface {
	// UpdateMeta распространяет обновлённую NodeMeta через gossip.
	UpdateMeta() error
}
