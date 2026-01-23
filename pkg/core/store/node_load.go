package store

// NodeLoad содержит метрики нагрузки ноды.
type NodeLoad struct {
	Connections uint32
	MsgPerSec   float64
	BytesPerSec uint32
	CPUPercent  uint8
}

// LoadScoreConfig содержит конфигурацию для вычисления score нагрузки.
type LoadScoreConfig struct {
	// Веса метрик (сумма должна быть 1.0)
	WeightConnections float64
	WeightMsgPerSec   float64
	WeightBytesPerSec float64
	WeightCPU         float64

	// Нормализующие значения
	MaxConnections uint32  // default: 10000
	MaxMsgPerSec   float64 // default: 1000
	MaxBytesPerSec uint32  // default: 10*1024 KB/s (10 MB/s)
}

// DefaultLoadScoreConfig возвращает конфигурацию по умолчанию из ADR-0003.
func DefaultLoadScoreConfig() LoadScoreConfig {
	return LoadScoreConfig{
		WeightConnections: 0.3,
		WeightMsgPerSec:   0.3,
		WeightBytesPerSec: 0.2,
		WeightCPU:         0.2,
		MaxConnections:    10000,
		MaxMsgPerSec:      1000,
		MaxBytesPerSec:    10 * 1024, // 10 MB/s в KB/s
	}
}

// Score вычисляет композитную метрику нагрузки.
// Возвращает значение от 0.0 (нет нагрузки) до ~1.0 (полная нагрузка).
// Использует конфигурацию по умолчанию из ADR-0003.
func (n NodeLoad) Score() float64 {
	return n.ScoreWith(DefaultLoadScoreConfig())
}

// ScoreWith вычисляет композитную метрику нагрузки с указанной конфигурацией.
func (n NodeLoad) ScoreWith(cfg LoadScoreConfig) float64 {
	// Нормализация метрик к 0-1
	var connNorm, msgNorm, bytesNorm, cpuNorm float64

	if cfg.MaxConnections > 0 {
		connNorm = float64(n.Connections) / float64(cfg.MaxConnections)
	}

	if cfg.MaxMsgPerSec > 0 {
		msgNorm = n.MsgPerSec / cfg.MaxMsgPerSec
	}

	if cfg.MaxBytesPerSec > 0 {
		bytesNorm = float64(n.BytesPerSec) / float64(cfg.MaxBytesPerSec)
	}

	// CPUPercent уже в 0-100, нормализуем к 0-1
	cpuNorm = float64(n.CPUPercent) / 100.0

	// Ограничиваем сверху (может превышать 1.0 при высокой нагрузке)
	connNorm = min(connNorm, 1.0)
	msgNorm = min(msgNorm, 1.0)
	bytesNorm = min(bytesNorm, 1.0)
	cpuNorm = min(cpuNorm, 1.0)

	return cfg.WeightConnections*connNorm +
		cfg.WeightMsgPerSec*msgNorm +
		cfg.WeightBytesPerSec*bytesNorm +
		cfg.WeightCPU*cpuNorm
}
