package p2p

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/quill-im/quill/pkg/p2p/signaling"
	"github.com/quill-im/quill/pkg/protocol"
)

const (
	// DefaultICETimeout таймаут на установку ICE соединения.
	DefaultICETimeout = 30 * time.Second

	// DefaultDataChannelLabel название data channel.
	DefaultDataChannelLabel = "quill"
)

// ConnectionState состояние P2P соединения.
type ConnectionState int

const (
	// StateDisconnected соединение не установлено.
	StateDisconnected ConnectionState = iota

	// StateConnecting соединение устанавливается.
	StateConnecting

	// StateConnected соединение установлено.
	StateConnected

	// StateFailed соединение не удалось установить.
	StateFailed

	// StateRelayFallback соединение через relay (TURN).
	StateRelayFallback
)

// String возвращает строковое представление состояния.
func (s ConnectionState) String() string {
	switch s {
	case StateDisconnected:
		return "disconnected"
	case StateConnecting:
		return "connecting"
	case StateConnected:
		return "connected"
	case StateFailed:
		return "failed"
	case StateRelayFallback:
		return "relay_fallback"
	default:
		return fmt.Sprintf("unknown(%d)", s)
	}
}

// AccessChecker проверяет разрешение на подключение.
// Реализуется client.AccessController.
type AccessChecker interface {
	CanConnect(ctx context.Context, pubkey protocol.Pubkey) bool
}

// Config конфигурация PeerConnection.
type Config struct {
	// Signaling transport для обмена SDP и ICE candidates.
	// Обязательный параметр.
	Signaling signaling.Transport

	// PrivateKey для подписи fingerprint.
	// Обязательный параметр.
	PrivateKey ed25519.PrivateKey

	// Access checker для проверки разрешений.
	// Если nil, все соединения разрешены.
	Access AccessChecker

	// ICEServers список STUN/TURN серверов.
	// Если пустой, используется только host candidates.
	ICEServers []webrtc.ICEServer

	// ICETimeout таймаут на установку ICE соединения.
	// По умолчанию DefaultICETimeout.
	ICETimeout time.Duration

	// DataChannelLabel название data channel.
	// По умолчанию DefaultDataChannelLabel.
	DataChannelLabel string

	// OnMessage callback для входящих сообщений.
	OnMessage func(data []byte)

	// OnStateChange callback для изменения состояния соединения.
	OnStateChange func(state ConnectionState)
}

// Option функциональная опция для конфигурации.
type Option func(*Config)

// WithICEServers устанавливает STUN/TURN серверы.
func WithICEServers(servers []webrtc.ICEServer) Option {
	return func(c *Config) {
		c.ICEServers = servers
	}
}

// WithICETimeout устанавливает таймаут ICE соединения.
func WithICETimeout(timeout time.Duration) Option {
	return func(c *Config) {
		c.ICETimeout = timeout
	}
}

// WithAccessChecker устанавливает access checker.
func WithAccessChecker(checker AccessChecker) Option {
	return func(c *Config) {
		c.Access = checker
	}
}

// WithOnMessage устанавливает callback для входящих сообщений.
func WithOnMessage(fn func(data []byte)) Option {
	return func(c *Config) {
		c.OnMessage = fn
	}
}

// WithOnStateChange устанавливает callback для изменения состояния.
func WithOnStateChange(fn func(state ConnectionState)) Option {
	return func(c *Config) {
		c.OnStateChange = fn
	}
}

// WithDataChannelLabel устанавливает название data channel.
func WithDataChannelLabel(label string) Option {
	return func(c *Config) {
		c.DataChannelLabel = label
	}
}

// validate проверяет обязательные параметры.
func (c *Config) validate() error {
	if c.Signaling == nil {
		return ErrNilSignaling
	}
	if c.PrivateKey == nil {
		return ErrNilPrivateKey
	}
	return nil
}

// applyDefaults применяет значения по умолчанию.
func (c *Config) applyDefaults() {
	if c.ICETimeout == 0 {
		c.ICETimeout = DefaultICETimeout
	}
	if c.DataChannelLabel == "" {
		c.DataChannelLabel = DefaultDataChannelLabel
	}
}
