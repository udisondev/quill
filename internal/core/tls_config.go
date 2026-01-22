package core

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"sync"
)

var (
	// ErrNodeIDMismatch возвращается когда CN сертификата не совпадает с ожидаемым.
	ErrNodeIDMismatch = errors.New("certificate CN does not match expected node ID")
)

// TLSConfig содержит пути к сертификатам для node-to-node mTLS.
type TLSConfig struct {
	// CertFile — путь к сертификату ноды.
	CertFile string

	// KeyFile — путь к приватному ключу ноды.
	KeyFile string

	// CAFile — путь к Cluster CA.
	CAFile string

	// NodeID — опционально: ожидаемый node-id для валидации.
	// Если задан, CN сертификата должен совпадать с этим значением.
	NodeID string
}

// TLSConfigOption — functional option для конфигурации.
type TLSConfigOption func(*TLSConfig)

// WithNodeID устанавливает ожидаемый node-id для валидации.
func WithNodeID(nodeID string) TLSConfigOption {
	return func(c *TLSConfig) {
		c.NodeID = nodeID
	}
}

// NodeTLSProvider реализует TLSProvider для node-to-node mTLS.
type NodeTLSProvider struct {
	config TLSConfig

	mu     sync.RWMutex
	cert   *tls.Certificate
	caPool *x509.CertPool
	nodeID string
}

// NewNodeTLSProvider создаёт новый провайдер TLS конфигураций.
// Загружает сертификаты и валидирует их при создании.
func NewNodeTLSProvider(cfg TLSConfig, opts ...TLSConfigOption) (*NodeTLSProvider, error) {
	for _, opt := range opts {
		opt(&cfg)
	}

	p := &NodeTLSProvider{
		config: cfg,
	}

	if err := p.load(); err != nil {
		return nil, err
	}

	slog.Info("node TLS provider initialized",
		slog.String("node_id", p.nodeID),
		slog.String("cert_file", cfg.CertFile),
	)

	return p, nil
}

// load загружает сертификаты с диска.
func (p *NodeTLSProvider) load() error {
	// Загружаем сертификат ноды
	cert, err := tls.LoadX509KeyPair(p.config.CertFile, p.config.KeyFile)
	if err != nil {
		return fmt.Errorf("load node certificate: %w", err)
	}

	// Извлекаем node-id из сертификата
	nodeID, err := extractNodeIDFromCert(&cert)
	if err != nil {
		return fmt.Errorf("extract node ID: %w", err)
	}

	// Валидируем node-id если задан в конфиге
	if p.config.NodeID != "" && nodeID != p.config.NodeID {
		return fmt.Errorf("%w: got %q, want %q", ErrNodeIDMismatch, nodeID, p.config.NodeID)
	}

	// Загружаем CA pool
	caPool, err := loadCAPool(p.config.CAFile)
	if err != nil {
		return fmt.Errorf("load CA pool: %w", err)
	}

	p.mu.Lock()
	p.cert = &cert
	p.caPool = caPool
	p.nodeID = nodeID
	p.mu.Unlock()

	return nil
}

// ServerTLSConfig возвращает конфигурацию для входящих соединений.
// Настраивает:
// - TLS 1.3 минимум
// - RequireAndVerifyClientCert для mutual TLS
// - Кастомную верификацию peer сертификата.
func (p *NodeTLSProvider) ServerTLSConfig() (*tls.Config, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.cert == nil || p.caPool == nil {
		return nil, errors.New("TLS provider not initialized")
	}

	return &tls.Config{
		Certificates:          []tls.Certificate{*p.cert},
		ClientCAs:             p.caPool,
		ClientAuth:            tls.RequireAndVerifyClientCert,
		MinVersion:            tls.VersionTLS13,
		VerifyPeerCertificate: verifyPeerCertificate(p.caPool),
	}, nil
}

// ClientTLSConfig возвращает конфигурацию для исходящих соединений.
// Настраивает:
// - TLS 1.3 минимум
// - Верификацию сервера через CA pool
// - Кастомную верификацию peer сертификата.
func (p *NodeTLSProvider) ClientTLSConfig() (*tls.Config, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.cert == nil || p.caPool == nil {
		return nil, errors.New("TLS provider not initialized")
	}

	return &tls.Config{
		Certificates:          []tls.Certificate{*p.cert},
		RootCAs:               p.caPool,
		MinVersion:            tls.VersionTLS13,
		VerifyPeerCertificate: verifyPeerCertificate(p.caPool),
	}, nil
}

// NodeID возвращает идентификатор ноды из CN сертификата.
func (p *NodeTLSProvider) NodeID() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.nodeID
}

// Reload перезагружает сертификаты с диска.
// Используется для ротации сертификатов без перезапуска.
func (p *NodeTLSProvider) Reload() error {
	if err := p.load(); err != nil {
		return fmt.Errorf("reload certificates: %w", err)
	}

	slog.Info("TLS certificates reloaded",
		slog.String("node_id", p.nodeID),
	)

	return nil
}

// Compile-time проверка реализации интерфейса.
var _ TLSProvider = (*NodeTLSProvider)(nil)
