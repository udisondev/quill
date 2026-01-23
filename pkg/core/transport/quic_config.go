package transport

import (
	"time"

	"github.com/quic-go/quic-go"
)

// QuicConfig содержит параметры QUIC соединения.
// Значения по умолчанию соответствуют ADR-0003.
type QuicConfig struct {
	// MaxIncomingStreams — максимум входящих bidirectional streams.
	MaxIncomingStreams int

	// MaxIncomingUniStreams — максимум входящих unidirectional streams.
	MaxIncomingUniStreams int

	// InitialStreamReceiveWindow — начальный размер окна приёма для stream.
	InitialStreamReceiveWindow uint64

	// MaxStreamReceiveWindow — максимальный размер окна приёма для stream.
	MaxStreamReceiveWindow uint64

	// InitialConnectionReceiveWindow — начальный размер окна приёма для соединения.
	InitialConnectionReceiveWindow uint64

	// MaxConnectionReceiveWindow — максимальный размер окна приёма для соединения.
	MaxConnectionReceiveWindow uint64

	// MaxIdleTimeout — таймаут простоя соединения.
	MaxIdleTimeout time.Duration

	// HandshakeIdleTimeout — таймаут на TLS handshake.
	HandshakeIdleTimeout time.Duration

	// KeepAlivePeriod — интервал keep-alive пакетов.
	KeepAlivePeriod time.Duration

	// Allow0RTT разрешает 0-RTT session resumption.
	// 0-RTT включен для быстрого reconnect, но application data
	// должны приниматься только после завершения handshake.
	Allow0RTT bool
}

// DefaultQuicConfig возвращает конфигурацию по умолчанию из ADR-0003.
func DefaultQuicConfig() QuicConfig {
	return QuicConfig{
		MaxIncomingStreams:             256,
		MaxIncomingUniStreams:          256,
		InitialStreamReceiveWindow:     1 << 20,  // 1 MB
		MaxStreamReceiveWindow:         6 << 20,  // 6 MB
		InitialConnectionReceiveWindow: 2 << 20,  // 2 MB
		MaxConnectionReceiveWindow:     15 << 20, // 15 MB
		MaxIdleTimeout:                 5 * time.Minute,
		HandshakeIdleTimeout:           10 * time.Second,
		KeepAlivePeriod:                30 * time.Second,
		Allow0RTT:                      true,
	}
}

// QuicConfigOption — functional option для конфигурации QUIC.
type QuicConfigOption func(*QuicConfig)

// WithMaxIncomingStreams устанавливает максимум входящих bidirectional streams.
func WithMaxIncomingStreams(n int) QuicConfigOption {
	return func(c *QuicConfig) {
		c.MaxIncomingStreams = n
	}
}

// WithMaxIncomingUniStreams устанавливает максимум входящих unidirectional streams.
func WithMaxIncomingUniStreams(n int) QuicConfigOption {
	return func(c *QuicConfig) {
		c.MaxIncomingUniStreams = n
	}
}

// With0RTT включает или выключает 0-RTT session resumption.
func With0RTT(enabled bool) QuicConfigOption {
	return func(c *QuicConfig) {
		c.Allow0RTT = enabled
	}
}

// WithMaxIdleTimeout устанавливает таймаут простоя соединения.
func WithMaxIdleTimeout(d time.Duration) QuicConfigOption {
	return func(c *QuicConfig) {
		c.MaxIdleTimeout = d
	}
}

// WithHandshakeIdleTimeout устанавливает таймаут на TLS handshake.
func WithHandshakeIdleTimeout(d time.Duration) QuicConfigOption {
	return func(c *QuicConfig) {
		c.HandshakeIdleTimeout = d
	}
}

// WithKeepAlivePeriod устанавливает интервал keep-alive пакетов.
func WithKeepAlivePeriod(d time.Duration) QuicConfigOption {
	return func(c *QuicConfig) {
		c.KeepAlivePeriod = d
	}
}

// WithStreamReceiveWindow устанавливает параметры окна приёма для streams.
func WithStreamReceiveWindow(initial, max uint64) QuicConfigOption {
	return func(c *QuicConfig) {
		c.InitialStreamReceiveWindow = initial
		c.MaxStreamReceiveWindow = max
	}
}

// WithConnectionReceiveWindow устанавливает параметры окна приёма для соединения.
func WithConnectionReceiveWindow(initial, max uint64) QuicConfigOption {
	return func(c *QuicConfig) {
		c.InitialConnectionReceiveWindow = initial
		c.MaxConnectionReceiveWindow = max
	}
}

// NewQuicConfig создаёт конфигурацию с применением опций.
func NewQuicConfig(opts ...QuicConfigOption) QuicConfig {
	cfg := DefaultQuicConfig()
	for _, opt := range opts {
		opt(&cfg)
	}
	return cfg
}

// ToQuicGoConfig конвертирует в конфигурацию quic-go.
func (c QuicConfig) ToQuicGoConfig() *quic.Config {
	return &quic.Config{
		MaxIncomingStreams:             int64(c.MaxIncomingStreams),
		MaxIncomingUniStreams:          int64(c.MaxIncomingUniStreams),
		InitialStreamReceiveWindow:     c.InitialStreamReceiveWindow,
		MaxStreamReceiveWindow:         c.MaxStreamReceiveWindow,
		InitialConnectionReceiveWindow: c.InitialConnectionReceiveWindow,
		MaxConnectionReceiveWindow:     c.MaxConnectionReceiveWindow,
		MaxIdleTimeout:                 c.MaxIdleTimeout,
		HandshakeIdleTimeout:           c.HandshakeIdleTimeout,
		KeepAlivePeriod:                c.KeepAlivePeriod,
		Allow0RTT:                      c.Allow0RTT,
	}
}
