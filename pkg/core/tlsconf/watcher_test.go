package tlsconf

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// mockReloadable — mock для тестирования.
type mockReloadable struct {
	reloadCount atomic.Int32
	reloadErr   error
}

func (m *mockReloadable) Reload() error {
	m.reloadCount.Add(1)
	return m.reloadErr
}

func TestCertWatcher_Start_Stop(t *testing.T) {
	// Создаём временные файлы
	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")
	keyFile := filepath.Join(dir, "key.pem")

	if err := os.WriteFile(certFile, []byte("cert"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, []byte("key"), 0600); err != nil {
		t.Fatal(err)
	}

	mock := &mockReloadable{}
	watcher := NewCertWatcher(
		[]string{certFile, keyFile},
		mock,
		WithCheckInterval(10*time.Millisecond),
	)

	if err := watcher.Start(); err != nil {
		t.Fatalf("Start() error: %v", err)
	}

	// Даём время запуститься
	time.Sleep(20 * time.Millisecond)

	watcher.Stop()

	// Не должно быть перезагрузок без изменений
	if got := mock.reloadCount.Load(); got != 0 {
		t.Errorf("reloadCount = %d, want 0", got)
	}
}

func TestCertWatcher_DetectsChanges(t *testing.T) {
	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")

	if err := os.WriteFile(certFile, []byte("cert-v1"), 0600); err != nil {
		t.Fatal(err)
	}

	mock := &mockReloadable{}
	reloadCalled := make(chan struct{}, 1)

	watcher := NewCertWatcher(
		[]string{certFile},
		mock,
		WithCheckInterval(10*time.Millisecond),
		WithOnReload(func() {
			select {
			case reloadCalled <- struct{}{}:
			default:
			}
		}),
	)

	if err := watcher.Start(); err != nil {
		t.Fatal(err)
	}
	defer watcher.Stop()

	// Ждём первый цикл проверки
	time.Sleep(15 * time.Millisecond)

	// Изменяем файл
	time.Sleep(10 * time.Millisecond) // Для разницы в modtime
	if err := os.WriteFile(certFile, []byte("cert-v2"), 0600); err != nil {
		t.Fatal(err)
	}

	// Ждём обнаружения изменений
	select {
	case <-reloadCalled:
		// OK
	case <-time.After(100 * time.Millisecond):
		t.Error("reload not called after file change")
	}

	if got := mock.reloadCount.Load(); got < 1 {
		t.Errorf("reloadCount = %d, want >= 1", got)
	}
}

func TestCertWatcher_OnError(t *testing.T) {
	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")

	if err := os.WriteFile(certFile, []byte("cert-v1"), 0600); err != nil {
		t.Fatal(err)
	}

	expectedErr := errors.New("reload failed")
	mock := &mockReloadable{reloadErr: expectedErr}

	var gotErr error
	errorCalled := make(chan struct{}, 1)

	watcher := NewCertWatcher(
		[]string{certFile},
		mock,
		WithCheckInterval(10*time.Millisecond),
		WithOnError(func(err error) {
			gotErr = err
			select {
			case errorCalled <- struct{}{}:
			default:
			}
		}),
	)

	if err := watcher.Start(); err != nil {
		t.Fatal(err)
	}
	defer watcher.Stop()

	// Ждём первый цикл
	time.Sleep(15 * time.Millisecond)

	// Изменяем файл
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(certFile, []byte("cert-v2"), 0600); err != nil {
		t.Fatal(err)
	}

	// Ждём обработку ошибки
	select {
	case <-errorCalled:
		if !errors.Is(gotErr, expectedErr) {
			t.Errorf("got error %v, want %v", gotErr, expectedErr)
		}
	case <-time.After(100 * time.Millisecond):
		t.Error("error callback not called")
	}
}

func TestCertWatcher_ForceReload(t *testing.T) {
	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")

	if err := os.WriteFile(certFile, []byte("cert"), 0600); err != nil {
		t.Fatal(err)
	}

	mock := &mockReloadable{}
	watcher := NewCertWatcher(
		[]string{certFile},
		mock,
	)

	if err := watcher.Start(); err != nil {
		t.Fatal(err)
	}
	defer watcher.Stop()

	// Force reload
	if err := watcher.ForceReload(); err != nil {
		t.Errorf("ForceReload() error: %v", err)
	}

	if got := mock.reloadCount.Load(); got != 1 {
		t.Errorf("reloadCount = %d, want 1", got)
	}

	if got := watcher.ReloadCount(); got != 1 {
		t.Errorf("ReloadCount() = %d, want 1", got)
	}
}

func TestCertWatcher_ForceReload_Error(t *testing.T) {
	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")

	if err := os.WriteFile(certFile, []byte("cert"), 0600); err != nil {
		t.Fatal(err)
	}

	expectedErr := errors.New("reload failed")
	mock := &mockReloadable{reloadErr: expectedErr}

	watcher := NewCertWatcher(
		[]string{certFile},
		mock,
	)

	if err := watcher.Start(); err != nil {
		t.Fatal(err)
	}
	defer watcher.Stop()

	err := watcher.ForceReload()
	if !errors.Is(err, expectedErr) {
		t.Errorf("ForceReload() error = %v, want %v", err, expectedErr)
	}
}

func TestCertWatcher_Start_FileMissing(t *testing.T) {
	mock := &mockReloadable{}
	watcher := NewCertWatcher(
		[]string{"/nonexistent/file.pem"},
		mock,
	)

	err := watcher.Start()
	if err == nil {
		watcher.Stop()
		t.Error("Start() should fail for missing file")
	}
}

func TestNewCertWatcher_DefaultConfig(t *testing.T) {
	mock := &mockReloadable{}
	watcher := NewCertWatcher(nil, mock)

	if watcher.config.CheckInterval != time.Minute {
		t.Errorf("default CheckInterval = %v, want 1m", watcher.config.CheckInterval)
	}
}

func TestWithCheckInterval(t *testing.T) {
	mock := &mockReloadable{}
	watcher := NewCertWatcher(nil, mock, WithCheckInterval(5*time.Second))

	if watcher.config.CheckInterval != 5*time.Second {
		t.Errorf("CheckInterval = %v, want 5s", watcher.config.CheckInterval)
	}
}
