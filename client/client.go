// Package client предоставляет клиентскую логику Quill.
package client

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/pion/webrtc/v4"

	coreclient "github.com/quill-im/quill/pkg/core/client"
	pb "github.com/quill-im/quill/pkg/core/proto/v1"
	"github.com/quill-im/quill/pkg/p2p"
	"github.com/quill-im/quill/pkg/p2p/signaling"
	"github.com/quill-im/quill/pkg/protocol"
)

// Client errors.
var (
	ErrNotStarted     = errors.New("client not started")
	ErrAlreadyStarted = errors.New("client already started")
	ErrNotConnected   = errors.New("not connected to core")
)

// Client высокоуровневый клиент Quill.
// Объединяет подключение к ядру и P2P функциональность.
type Client struct {
	config Config

	// Core connection.
	conn *coreclient.Connection

	// P2P layer.
	signalingTransport signaling.Transport
	peerManager        *p2p.PeerManager

	// Access control.
	accessController *AccessController

	// Event handling.
	mu       sync.RWMutex
	onEvent  func(Event)
	started  bool
	stopCh   chan struct{}
	stoppedC chan struct{}
}

// Config конфигурация Client.
type Config struct {
	// PrivateKey приватный ключ клиента (ed25519).
	PrivateKey ed25519.PrivateKey

	// Nodes список нод ядра для подключения.
	Nodes []coreclient.NodeConfig

	// DB база данных для хранения (access control, контакты и т.д.).
	DB *sql.DB

	// ICEServers STUN/TURN серверы для WebRTC.
	ICEServers []webrtc.ICEServer

	// DataChannelLabel название WebRTC data channel.
	DataChannelLabel string
}

// DefaultICEServers возвращает публичные STUN серверы по умолчанию.
func DefaultICEServers() []webrtc.ICEServer {
	return []webrtc.ICEServer{
		{URLs: []string{"stun:stun.l.google.com:19302"}},
		{URLs: []string{"stun:stun1.l.google.com:19302"}},
	}
}

// New создаёт новый Client.
func New(config Config) (*Client, error) {
	if config.PrivateKey == nil {
		return nil, errors.New("private key is required")
	}
	if len(config.Nodes) == 0 {
		return nil, errors.New("at least one node is required")
	}
	if config.DB == nil {
		return nil, errors.New("database is required")
	}

	// Создаём storage и access controller.
	storage := NewStorage(config.DB)
	accessController, err := NewAccessController(storage)
	if err != nil {
		return nil, fmt.Errorf("create access controller: %w", err)
	}

	// Создаём core connection.
	connConfig := coreclient.ConnectionConfig{
		PrivateKey:        config.PrivateKey,
		Nodes:             config.Nodes,
		DialTimeout:       coreclient.DefaultConnectionConfig().DialTimeout,
		ReconnectInterval: coreclient.DefaultConnectionConfig().ReconnectInterval,
		EnableFallback:    true,
	}
	conn := coreclient.NewConnection(connConfig)

	return &Client{
		config:           config,
		conn:             conn,
		accessController: accessController,
		stopCh:           make(chan struct{}),
		stoppedC:         make(chan struct{}),
	}, nil
}

// Start подключается к ядру и запускает P2P layer.
func (c *Client) Start(ctx context.Context) error {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return ErrAlreadyStarted
	}
	c.started = true
	c.mu.Unlock()

	// Подключаемся к ядру.
	if err := c.conn.Connect(ctx); err != nil {
		c.mu.Lock()
		c.started = false
		c.mu.Unlock()
		return fmt.Errorf("connect to core: %w", err)
	}

	slog.Info("connected to core",
		slog.String("transport", c.conn.TransportType().String()),
	)

	// Создаём signaling transport.
	// Connection реализует signaling.MessageTransport через IncomeCh() и Send().
	c.signalingTransport = signaling.NewTransport(
		&connectionAdapter{conn: c.conn},
		c.config.PrivateKey,
	)

	// Создаём PeerManager.
	iceServers := c.config.ICEServers
	if len(iceServers) == 0 {
		iceServers = DefaultICEServers()
	}

	opts := []p2p.ManagerOption{
		p2p.WithManagerICEServers(iceServers),
		p2p.WithOnEvent(c.handleP2PEvent),
	}
	if c.config.DataChannelLabel != "" {
		opts = append(opts, p2p.WithManagerDataChannelLabel(c.config.DataChannelLabel))
	}

	peerManager, err := p2p.NewPeerManager(
		c.signalingTransport,
		c.config.PrivateKey,
		c.accessController,
		opts...,
	)
	if err != nil {
		if closeErr := c.conn.Close(); closeErr != nil {
			slog.Error("close connection after peer manager error",
				slog.String("error", closeErr.Error()),
			)
		}
		c.mu.Lock()
		c.started = false
		c.mu.Unlock()
		return fmt.Errorf("create peer manager: %w", err)
	}
	c.peerManager = peerManager

	// Запускаем signaling transport (начинает читать из IncomeCh).
	if err := c.signalingTransport.Start(ctx); err != nil {
		if closeErr := c.conn.Close(); closeErr != nil {
			slog.Error("close connection after signaling start error",
				slog.String("error", closeErr.Error()),
			)
		}
		c.mu.Lock()
		c.started = false
		c.mu.Unlock()
		return fmt.Errorf("start signaling transport: %w", err)
	}

	// Запускаем PeerManager.
	if err := c.peerManager.Start(ctx); err != nil {
		if closeErr := c.signalingTransport.Close(); closeErr != nil {
			slog.Error("close signaling after peer manager start error",
				slog.String("error", closeErr.Error()),
			)
		}
		if closeErr := c.conn.Close(); closeErr != nil {
			slog.Error("close connection after peer manager start error",
				slog.String("error", closeErr.Error()),
			)
		}
		c.mu.Lock()
		c.started = false
		c.mu.Unlock()
		return fmt.Errorf("start peer manager: %w", err)
	}

	slog.Info("client started")
	return nil
}

// Stop останавливает клиент и закрывает все соединения.
func (c *Client) Stop() error {
	c.mu.Lock()
	if !c.started {
		c.mu.Unlock()
		return nil
	}
	c.started = false
	close(c.stopCh)
	c.mu.Unlock()

	var errs []error

	// Закрываем PeerManager.
	if c.peerManager != nil {
		if err := c.peerManager.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close peer manager: %w", err))
		}
	}

	// Закрываем signaling.
	if c.signalingTransport != nil {
		if err := c.signalingTransport.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close signaling: %w", err))
		}
	}

	// Закрываем соединение с ядром.
	if c.conn != nil {
		if err := c.conn.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close connection: %w", err))
		}
	}

	close(c.stoppedC)
	slog.Info("client stopped")

	return errors.Join(errs...)
}

// Pubkey возвращает публичный ключ клиента.
func (c *Client) Pubkey() (protocol.Pubkey, error) {
	return protocol.PubkeyFromEd25519(c.config.PrivateKey.Public().(ed25519.PublicKey))
}

// IsConnected возвращает true если клиент подключён к ядру.
func (c *Client) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.started && c.conn != nil && c.conn.IsConnected()
}

// Connect инициирует P2P соединение с peer.
func (c *Client) Connect(ctx context.Context, remotePubkey protocol.Pubkey) error {
	c.mu.RLock()
	pm := c.peerManager
	started := c.started
	c.mu.RUnlock()

	if !started || pm == nil {
		return ErrNotStarted
	}

	return pm.Connect(ctx, remotePubkey)
}

// Disconnect разрывает P2P соединение с peer.
func (c *Client) Disconnect(remotePubkey protocol.Pubkey) error {
	c.mu.RLock()
	pm := c.peerManager
	started := c.started
	c.mu.RUnlock()

	if !started || pm == nil {
		return ErrNotStarted
	}

	return pm.Disconnect(remotePubkey)
}

// Send отправляет данные peer через P2P.
func (c *Client) Send(remotePubkey protocol.Pubkey, data []byte) error {
	c.mu.RLock()
	pm := c.peerManager
	started := c.started
	c.mu.RUnlock()

	if !started || pm == nil {
		return ErrNotStarted
	}

	return pm.Send(remotePubkey, data)
}

// ConnectedPeers возвращает список подключённых peers.
func (c *Client) ConnectedPeers() []protocol.Pubkey {
	c.mu.RLock()
	pm := c.peerManager
	c.mu.RUnlock()

	if pm == nil {
		return nil
	}

	return pm.ConnectedPeers()
}

// GetPeerConnection возвращает информацию о соединении с peer.
func (c *Client) GetPeerConnection(remotePubkey protocol.Pubkey) (*p2p.PeerConnection, bool) {
	c.mu.RLock()
	pm := c.peerManager
	c.mu.RUnlock()

	if pm == nil {
		return nil, false
	}

	return pm.GetPeer(remotePubkey)
}

// AccessController возвращает access controller для управления доступом.
func (c *Client) AccessController() *AccessController {
	return c.accessController
}

// OnEvent регистрирует callback для событий клиента.
func (c *Client) OnEvent(fn func(Event)) {
	c.mu.Lock()
	c.onEvent = fn
	c.mu.Unlock()
}

// handleP2PEvent обрабатывает события от PeerManager.
func (c *Client) handleP2PEvent(p2pEvent p2p.Event) {
	c.mu.RLock()
	onEvent := c.onEvent
	c.mu.RUnlock()

	if onEvent == nil {
		return
	}

	// Конвертируем p2p.Event в client.Event.
	var event Event
	switch e := p2pEvent.(type) {
	case p2p.EventIncomingRequest:
		event = EventIncomingRequest{RemotePubkey: e.RemotePubkey}
	case p2p.EventICEProgress:
		event = EventICEProgress{RemotePubkey: e.RemotePubkey, State: e.State}
	case p2p.EventConnected:
		event = EventConnected{RemotePubkey: e.RemotePubkey, Direct: e.Direct}
	case p2p.EventDisconnected:
		event = EventDisconnected{RemotePubkey: e.RemotePubkey, Reason: e.Reason}
	case p2p.EventConnectionTypeChanged:
		event = EventConnectionTypeChanged{RemotePubkey: e.RemotePubkey, Direct: e.Direct}
	case p2p.EventError:
		event = EventError{RemotePubkey: e.RemotePubkey, Error: e.Error}
	case p2p.EventAccessDenied:
		event = EventAccessDenied{RemotePubkey: e.RemotePubkey, Reason: e.Reason}
	case p2p.EventMessageReceived:
		event = EventMessageReceived{RemotePubkey: e.RemotePubkey, Data: e.Data}
	default:
		slog.Debug("unknown p2p event type", slog.String("type", fmt.Sprintf("%T", p2pEvent)))
		return
	}

	onEvent(event)
}

// connectionAdapter адаптирует coreclient.Connection к signaling.MessageTransport.
type connectionAdapter struct {
	conn *coreclient.Connection
}

// Compile-time interface check.
var _ signaling.MessageTransport = (*connectionAdapter)(nil)

// Send реализует signaling.MessageSender.
func (a *connectionAdapter) Send(ctx context.Context, env *pb.Envelope) error {
	return a.conn.Send(ctx, env)
}

// IncomeCh реализует signaling.MessageReceiver.
func (a *connectionAdapter) IncomeCh() <-chan *pb.Envelope {
	return a.conn.IncomeCh()
}
