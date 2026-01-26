package tlsconf

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"time"
)

// WatcherConfig содержит настройки для CertWatcher.
type WatcherConfig struct {
	// CheckInterval — интервал проверки изменений файлов.
	// По умолчанию 1 минута.
	CheckInterval time.Duration

	// OnReload — callback вызываемый после успешной перезагрузки.
	// Может быть nil.
	OnReload func()

	// OnError — callback вызываемый при ошибке перезагрузки.
	// Может быть nil.
	OnError func(error)
}

// WatcherOption настраивает CertWatcher.
type WatcherOption func(*WatcherConfig)

// WithCheckInterval устанавливает интервал проверки.
func WithCheckInterval(d time.Duration) WatcherOption {
	return func(c *WatcherConfig) {
		c.CheckInterval = d
	}
}

// WithOnReload устанавливает callback для успешной перезагрузки.
func WithOnReload(fn func()) WatcherOption {
	return func(c *WatcherConfig) {
		c.OnReload = fn
	}
}

// WithOnError устанавливает callback для ошибок.
func WithOnError(fn func(error)) WatcherOption {
	return func(c *WatcherConfig) {
		c.OnError = fn
	}
}

// Reloadable — интерфейс для объектов поддерживающих перезагрузку.
type Reloadable interface {
	Reload() error
}

// CertWatcher следит за изменениями файлов сертификатов и автоматически
// перезагружает их при обнаружении изменений.
//
// Использует polling вместо fsnotify для надёжности на всех файловых системах.
type CertWatcher struct {
	config    WatcherConfig
	provider  Reloadable
	files     []string
	modTimes  map[string]time.Time
	mu        sync.RWMutex
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	reloadCnt uint64
}

// NewCertWatcher создаёт новый watcher для указанных файлов.
//
// files — список путей к файлам для отслеживания (cert, key, ca).
// provider — объект с методом Reload() для перезагрузки сертификатов.
func NewCertWatcher(files []string, provider Reloadable, opts ...WatcherOption) *CertWatcher {
	config := WatcherConfig{
		CheckInterval: time.Minute,
	}

	for _, opt := range opts {
		opt(&config)
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &CertWatcher{
		config:   config,
		provider: provider,
		files:    files,
		modTimes: make(map[string]time.Time),
		ctx:      ctx,
		cancel:   cancel,
	}
}

// Start запускает фоновое отслеживание изменений.
// Сразу запоминает текущие modtime файлов.
func (w *CertWatcher) Start() error {
	// Инициализируем modtimes
	if err := w.initModTimes(); err != nil {
		return err
	}

	w.wg.Add(1)
	go w.watchLoop()

	slog.Info("certificate watcher started",
		slog.Duration("check_interval", w.config.CheckInterval),
		slog.Int("files_count", len(w.files)),
	)

	return nil
}

// Stop останавливает watcher и ожидает завершения горутины.
func (w *CertWatcher) Stop() {
	w.cancel()
	w.wg.Wait()
	slog.Info("certificate watcher stopped")
}

// ReloadCount возвращает количество успешных перезагрузок.
func (w *CertWatcher) ReloadCount() uint64 {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.reloadCnt
}

// ForceReload принудительно перезагружает сертификаты.
func (w *CertWatcher) ForceReload() error {
	if err := w.provider.Reload(); err != nil {
		return err
	}

	w.mu.Lock()
	w.reloadCnt++
	w.mu.Unlock()

	// Обновляем modtimes после успешной перезагрузки
	if err := w.initModTimes(); err != nil {
		slog.Warn("failed to update modtimes after force reload", slog.String("error", err.Error()))
	}

	if w.config.OnReload != nil {
		w.config.OnReload()
	}

	return nil
}

// initModTimes запоминает текущие modtime всех файлов.
func (w *CertWatcher) initModTimes() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	for _, file := range w.files {
		info, err := os.Stat(file)
		if err != nil {
			return err
		}
		w.modTimes[file] = info.ModTime()
	}

	return nil
}

// watchLoop — основной цикл проверки изменений.
func (w *CertWatcher) watchLoop() {
	defer w.wg.Done()

	ticker := time.NewTicker(w.config.CheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-w.ctx.Done():
			return
		case <-ticker.C:
			if w.checkAndReload() {
				slog.Info("certificates auto-reloaded")
			}
		}
	}
}

// checkAndReload проверяет изменения и перезагружает при необходимости.
// Возвращает true если была выполнена перезагрузка.
func (w *CertWatcher) checkAndReload() bool {
	changed := w.hasChanges()
	if !changed {
		return false
	}

	slog.Debug("certificate files changed, reloading")

	if err := w.provider.Reload(); err != nil {
		slog.Error("certificate reload failed", slog.String("error", err.Error()))
		if w.config.OnError != nil {
			w.config.OnError(err)
		}
		return false
	}

	w.mu.Lock()
	w.reloadCnt++
	w.mu.Unlock()

	// Обновляем modtimes после успешной перезагрузки
	if err := w.initModTimes(); err != nil {
		slog.Warn("failed to update modtimes", slog.String("error", err.Error()))
	}

	if w.config.OnReload != nil {
		w.config.OnReload()
	}

	return true
}

// hasChanges проверяет изменились ли файлы.
func (w *CertWatcher) hasChanges() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()

	for _, file := range w.files {
		info, err := os.Stat(file)
		if err != nil {
			// Файл недоступен — считаем изменением, чтобы попытаться перезагрузить
			slog.Warn("cannot stat certificate file",
				slog.String("file", file),
				slog.String("error", err.Error()),
			)
			return true
		}

		oldTime, ok := w.modTimes[file]
		if !ok || !info.ModTime().Equal(oldTime) {
			slog.Debug("certificate file modified",
				slog.String("file", file),
				slog.Time("old_time", oldTime),
				slog.Time("new_time", info.ModTime()),
			)
			return true
		}
	}

	return false
}

// WatchProvider создаёт watcher для NodeProvider.
// Удобный хелпер для типичного использования.
func WatchProvider(provider *NodeProvider, opts ...WatcherOption) *CertWatcher {
	files := []string{
		provider.config.CertFile,
		provider.config.KeyFile,
		provider.config.CAFile,
	}

	return NewCertWatcher(files, provider, opts...)
}
