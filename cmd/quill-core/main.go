package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const (
	defaultConfigPath     = "config.yaml"
	defaultShutdownTimeout = 30 * time.Second
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "quill-core: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	// Парсим флаги
	configPath := flag.String("config", defaultConfigPath, "path to YAML config file")
	flag.Parse()

	// Загружаем конфигурацию
	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// Настраиваем slog
	if err := setupLogger(cfg.Log); err != nil {
		return fmt.Errorf("setup logger: %w", err)
	}

	slog.Info("quill-core starting",
		slog.String("config", *configPath),
		slog.String("log_level", cfg.Log.Level),
		slog.String("log_format", cfg.Log.Format),
	)

	// Создаём сервер
	server, err := NewCoreServer(cfg)
	if err != nil {
		return fmt.Errorf("create server: %w", err)
	}

	// Запускаем сервер
	if err := server.Start(); err != nil {
		return fmt.Errorf("start server: %w", err)
	}

	// Настраиваем graceful shutdown по сигналам
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	// Ждём сигнал
	sig := <-sigCh
	slog.Info("received shutdown signal",
		slog.String("signal", sig.String()),
	)

	// Graceful shutdown с таймаутом
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
	defer shutdownCancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}

	return nil
}

// setupLogger настраивает slog согласно конфигурации.
func setupLogger(cfg LogConfig) error {
	// Определяем уровень логирования
	var level slog.Level
	switch cfg.Level {
	case "debug":
		level = slog.LevelDebug
	case "info":
		level = slog.LevelInfo
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}

	// Создаём handler согласно формату
	var handler slog.Handler
	opts := &slog.HandlerOptions{
		Level: level,
	}

	switch cfg.Format {
	case "json":
		handler = slog.NewJSONHandler(os.Stdout, opts)
	case "text":
		handler = slog.NewTextHandler(os.Stdout, opts)
	default:
		handler = slog.NewTextHandler(os.Stdout, opts)
	}

	// Устанавливаем default logger
	logger := slog.New(handler)
	slog.SetDefault(logger)

	return nil
}
