package core

import (
	"context"
	"log/slog"
	"math"
	"sync"
	"time"
)

// bytesPerKB — количество байт в килобайте.
const bytesPerKB = 1024

// ConnectionCounter предоставляет количество клиентских соединений.
// Реализуется ClientConnectionStore.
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
// Реализуется MemberlistMetaUpdater.
type MetaUpdater interface {
	// UpdateMeta распространяет обновлённую NodeMeta через gossip.
	UpdateMeta() error
}

// LoadTrackerConfig содержит настройки LoadTracker.
type LoadTrackerConfig struct {
	// MinPushInterval — минимальный интервал между push updates.
	// Default: 5s (ADR-0004 requirement).
	MinPushInterval time.Duration

	// ChangeThreshold — порог относительного изменения для trigger push (0.0-1.0).
	// Default: 0.1 (10%).
	ChangeThreshold float64

	// SampleInterval — интервал сэмплирования метрик.
	// Default: 1s.
	SampleInterval time.Duration

	// MinConnectionDiff — минимальное абсолютное изменение connections для push.
	// Default: 10 (из ADR-0004).
	MinConnectionDiff uint32

	// MinBytesDiff — минимальное абсолютное изменение BytesPerSec (KB/s) для push.
	// Default: 1024 (1 MB/s).
	MinBytesDiff uint32

	// CPUDiffThreshold — абсолютное изменение CPU% для push.
	// Default: 10.
	CPUDiffThreshold uint8
}

// LoadTrackerOption настраивает LoadTrackerConfig.
type LoadTrackerOption func(*LoadTrackerConfig)

// WithMinPushInterval устанавливает минимальный интервал между push.
func WithMinPushInterval(d time.Duration) LoadTrackerOption {
	return func(c *LoadTrackerConfig) { c.MinPushInterval = d }
}

// WithChangeThreshold устанавливает порог относительного изменения.
func WithChangeThreshold(t float64) LoadTrackerOption {
	return func(c *LoadTrackerConfig) { c.ChangeThreshold = t }
}

// WithSampleInterval устанавливает интервал сэмплирования.
func WithSampleInterval(d time.Duration) LoadTrackerOption {
	return func(c *LoadTrackerConfig) { c.SampleInterval = d }
}

// WithMinConnectionDiff устанавливает минимальное абсолютное изменение connections.
func WithMinConnectionDiff(d uint32) LoadTrackerOption {
	return func(c *LoadTrackerConfig) { c.MinConnectionDiff = d }
}

// LoadTracker отслеживает нагрузку ноды и обновляет gossip NodeMeta.
// Реализует интерфейс LoadProvider.
//
// LoadTracker собирает метрики из различных источников (connections, messages, CPU)
// и триггерит push NodeMeta когда нагрузка изменяется значительно (>10%).
type LoadTracker struct {
	config LoadTrackerConfig

	// Источники метрик
	connCounter ConnectionCounter
	msgCounter  MessageCounter
	cpuProvider CPUProvider
	metaUpdater MetaUpdater

	// State
	mu             sync.Mutex
	current        NodeLoad  // текущие метрики
	lastPushed     NodeLoad  // метрики при последнем push
	lastPushTime   time.Time // время последнего push
	lastSampleTime time.Time // время последнего сэмплирования

	// Lifecycle
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewLoadTracker создаёт новый LoadTracker.
//
// Все провайдеры могут быть nil — соответствующие метрики будут нулевыми.
// metaUpdater может быть nil при создании и установлен позже через SetMetaUpdater.
func NewLoadTracker(
	connCounter ConnectionCounter,
	msgCounter MessageCounter,
	cpuProvider CPUProvider,
	metaUpdater MetaUpdater,
	opts ...LoadTrackerOption,
) *LoadTracker {
	config := LoadTrackerConfig{
		MinPushInterval:   5 * time.Second,
		ChangeThreshold:   0.1,
		SampleInterval:    1 * time.Second,
		MinConnectionDiff: 10,
		MinBytesDiff:      1024,
		CPUDiffThreshold:  10,
	}

	for _, opt := range opts {
		opt(&config)
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &LoadTracker{
		config:         config,
		connCounter:    connCounter,
		msgCounter:     msgCounter,
		cpuProvider:    cpuProvider,
		metaUpdater:    metaUpdater,
		lastSampleTime: time.Now(),
		ctx:            ctx,
		cancel:         cancel,
	}
}

// SetMetaUpdater устанавливает MetaUpdater.
// Используется когда memberlist создаётся после LoadTracker.
func (t *LoadTracker) SetMetaUpdater(updater MetaUpdater) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.metaUpdater = updater
}

// CurrentLoad возвращает текущие метрики нагрузки.
// Реализует интерфейс LoadProvider.
func (t *LoadTracker) CurrentLoad() NodeLoad {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.current
}

// Start запускает background goroutine для периодического сбора метрик.
func (t *LoadTracker) Start() {
	t.wg.Add(1)
	go t.collectLoop()
}

// Stop останавливает LoadTracker и ожидает завершения goroutine.
func (t *LoadTracker) Stop() {
	t.cancel()
	t.wg.Wait()
}

func (t *LoadTracker) collectLoop() {
	defer t.wg.Done()

	ticker := time.NewTicker(t.config.SampleInterval)
	defer ticker.Stop()

	for {
		select {
		case <-t.ctx.Done():
			return
		case <-ticker.C:
			t.collect()
			t.pushIfNeeded()
		}
	}
}

// collect собирает метрики из всех источников.
func (t *LoadTracker) collect() {
	t.mu.Lock()
	defer t.mu.Unlock()

	// Connections
	if t.connCounter != nil {
		t.current.Connections = uint32(t.connCounter.CountConnections())
	}

	// Message stats
	if t.msgCounter != nil {
		t.updateMessageStats()
	}

	// CPU
	if t.cpuProvider != nil {
		t.current.CPUPercent = t.cpuProvider.CPUPercent()
	}
}

// updateMessageStats обновляет MsgPerSec и BytesPerSec.
// Вызывается под lock.
func (t *LoadTracker) updateMessageStats() {
	stats := t.msgCounter.Stats()
	elapsed := time.Since(t.lastSampleTime).Seconds()

	if elapsed > 0 {
		t.current.MsgPerSec = float64(stats.Count) / elapsed
		t.current.BytesPerSec = uint32(float64(stats.Bytes) / elapsed / bytesPerKB)
	}

	t.lastSampleTime = time.Now()
}

// pushIfNeeded проверяет и выполняет push при необходимости.
func (t *LoadTracker) pushIfNeeded() {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.metaUpdater == nil {
		return
	}

	if !t.shouldPush() {
		return
	}

	if err := t.metaUpdater.UpdateMeta(); err != nil {
		slog.Warn("update node meta failed", slog.String("error", err.Error()))
		return
	}

	t.lastPushed = t.current
	t.lastPushTime = time.Now()

	slog.Debug("node meta pushed",
		slog.Uint64("connections", uint64(t.current.Connections)),
		slog.Float64("msg_per_sec", t.current.MsgPerSec),
		slog.Uint64("bytes_per_sec", uint64(t.current.BytesPerSec)),
		slog.Uint64("cpu_percent", uint64(t.current.CPUPercent)),
	)
}

// shouldPush определяет нужен ли push update.
// Проверяет: cooldown + threshold по каждой метрике.
// Вызывается под lock.
func (t *LoadTracker) shouldPush() bool {
	// Cooldown check — предотвращает gossip storm
	if time.Since(t.lastPushTime) < t.config.MinPushInterval {
		return false
	}

	// Connections: абсолютное изменение >MinConnectionDiff или >threshold%
	if t.significantChange(
		float64(t.lastPushed.Connections),
		float64(t.current.Connections),
		float64(t.config.MinConnectionDiff),
	) {
		return true
	}

	// MsgPerSec: изменение >threshold%
	if t.relativeChange(t.lastPushed.MsgPerSec, t.current.MsgPerSec) > t.config.ChangeThreshold {
		return true
	}

	// BytesPerSec: изменение >threshold% или >MinBytesDiff
	if t.significantChange(
		float64(t.lastPushed.BytesPerSec),
		float64(t.current.BytesPerSec),
		float64(t.config.MinBytesDiff),
	) {
		return true
	}

	// CPUPercent: абсолютное изменение >CPUDiffThreshold
	cpuDiff := absDiffUint8(t.lastPushed.CPUPercent, t.current.CPUPercent)
	return cpuDiff > t.config.CPUDiffThreshold
}

// significantChange проверяет значительное изменение.
// Возвращает true если абсолютное изменение > minAbs или относительное > threshold.
func (t *LoadTracker) significantChange(old, new, minAbs float64) bool {
	diff := math.Abs(new - old)

	// Абсолютное изменение
	if diff > minAbs {
		return true
	}

	// Относительное изменение (защита от деления на 0)
	if old > 0 && diff/old > t.config.ChangeThreshold {
		return true
	}

	return false
}

// relativeChange вычисляет относительное изменение.
func (t *LoadTracker) relativeChange(old, new float64) float64 {
	if old == 0 {
		if new == 0 {
			return 0
		}
		return 1.0 // 100% изменение
	}
	return math.Abs(new-old) / old
}

// absDiffUint8 возвращает абсолютную разницу между двумя uint8.
func absDiffUint8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

// Compile-time check: LoadTracker реализует LoadProvider.
var _ LoadProvider = (*LoadTracker)(nil)
